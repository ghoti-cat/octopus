# Octopus Architecture

## 1. Package Structure

- `cmd/octopus`: CLI flag parsing (`-config`), startup initialization, graceful shutdown.
- `internal/config`: TOML parsing and validation.
- `internal/store`: Authoritative SQLite catalog (`modernc.org/sqlite`, WAL mode): pools, ordered pool tapes, files, `folder_stats`, fragments, multipart uploads, tasks, `operation_logs`, and API keys, plus file availability, pseudo-folder listing, soft delete, eviction, scan recovery, and relocation helpers.
- `internal/tape`:
  - 4096-byte self-describing on-tape fragment header (`OCTOPUS1`) + streaming payload reader/writer.
  - `Changer` and `Drive` interfaces with two implementations:
    - `linux`: `mtx` for robotic slot/drive operations, `mt` (`mt-st`) + Linux `st` ioctls for rewind/offline/fsf/eod/weof/compression, SCSI `SG_IO` `LOG SENSE` for hardware compression counters, and `/dev/nst*` for direct block streaming.
    - `mock`: Disk-backed virtual changer and tape files enforcing finite per-tape capacity (`syscall.ENOSPC`) for deterministic tests and local development.
- `internal/engine`: Background worker scheduling drives, executing `archive`, `restore`, `scan_tape`, `reorganize_pool`, `load_tape`, `unload_tape`, and `sync_hardware` tasks, deferring on transient hardware-busy states (`waiting_hardware`), spanning files across cartridges on `ENOSPC`, and recycling cartridges via `auto_evict_oldest`.
- `internal/api`: API key authentication, `/api/v1` REST handlers, operation audit logging, short-lived HMAC download tokens for browser streaming, and embedded SPA static file serving (`web/`).
- `frontend`: React 19 + TypeScript + MUI v6 console (`light`/`dark`/`system` theme, `en`/`zh` i18n).

---

## 2. Configuration (`TOML`)

```toml
[server]
listen_addr = "0.0.0.0:8080"

[storage]
database_path = "/var/lib/octopus/octopus.db"
staging_dir = "/var/lib/octopus/staging"
restore_retention_minutes = 60
log_retention_days = 365
multipart_retention_hours = 72

[auth]
bootstrap_api_key = "" # Overridden by OCTOPUS_BOOTSTRAP_API_KEY; auto-generated on first boot if empty

[hardware]
driver = "linux"       # "linux" or "mock"
mtx_binary = "mtx"
mt_binary = "mt"
changer_device = "/dev/sg2"
default_tape_capacity_bytes = 2500000000000
block_size_bytes = 524288
command_timeout_sec = 600

[hardware.mock]
root_dir = "/var/lib/octopus/mock-library"
slot_count = 8
tape_capacity_bytes = 67108864
initial_tapes = ["OCT001L6", "OCT002L6", "OCT003L6", "CCTV01L5", "CLNU00L1", ""]

[[hardware.drives]]
id = "drive-0"
changer_address = 0
device = "/dev/nst0"
supported_media = ["L6", "L5"]
enabled = true
```

---

## 3. On-Tape Format & Multi-Tape Spanning

Each archived file (or file fragment when spanning multiple tapes) occupies **one native tape file** terminated by an EOF filemark (`weof 1`):

1. **4096-Byte Header Block**:
   - `0..7`: Magic `"OCTOPUS1"` (8 bytes)
   - `8..11`: Big-endian `uint32` JSON byte length `L` (`1 <= L <= 4052`)
   - `12..43`: 32-byte SHA-256 checksum of the JSON metadata
   - `44..44+L`: UTF-8 JSON metadata:
     ```json
     {
       "version": 1,
       "pool_name": "vm-backups",
       "volume_tag": "OCT001L6",
       "tape_file_number": 0,
       "file_id": "550e8400-e29b-41d4-a716-446655440000",
       "object_key": "pve/vm-101.vma.zst",
       "content_type": "application/zstd",
       "total_file_size": 10737418240,
       "file_sha256": "e3b0c442...",
       "fragment_index": 0,
       "fragment_offset": 0,
       "compression": true,
       "created_at": "2026-12-08T21:35:00Z",
       "metadata": {"vmid": 101}
     }
     ```
   - `metadata` is optional compact JSON object metadata cached in SQLite (`files.metadata`) and embedded in the 4 KiB header block so catalog queries and `scan_tape` recovery preserve caller attributes without tape I/O.
   - Remaining bytes up to `4096`: zero-padded.
2. **Raw Payload Stream**:
   - The file bytes stream directly in `block_size_bytes` chunks (`512 KiB` default) until the file completes or the drive returns `ENOSPC` (Early Warning EOT), followed by one EOF filemark.
   - Keeping raw bytes after the 4 KiB header aligns directly with native tape file divisions and even allows emergency recovery via standard `dd bs=4096 skip=1`.
3. **Spanning on `ENOSPC`**:
   - If the tape accepts no header bytes, the worker writes no filemark. If it accepts a partial header or a complete header without any of the expected payload, the worker writes one filemark and accounts for the accepted header bytes as reclaimable space. Neither case creates a fragment. The next cartridge gets the same fragment index and payload offset. At the beginning of a blank tape, a failure to fit any payload stops the task to avoid a recycling loop.
   - A genuine empty file occupies a complete header and one filemark. It has a valid zero-byte placement. Scans skip truncated headers and header-only records for nonempty files.
   - If `write()` hits `ENOSPC` after committing `B` payload bytes (`B > 0`), the worker writes an EOF filemark, records fragment `k` (`offset`, `size_bytes = B`) and marks the cartridge `full`. Only if payload remains does it load the next cartridge and start fragment `k+1` at `offset + B`. A close or filemark error fails the task before the worker commits the placement.
   Before marking an archive stored, the writer checks the committed payload byte count against the expected size. For a single fragment, the existing fragment SHA-256 also verifies the whole file. Spanned files retain their per-fragment digests and receive a whole-file hash check during restore.
4. **Catalog Recovery (`scan_tape`)**:
   - Rewinds a cartridge and reads sequential tape files until EOD, parsing each 4 KiB header and counting/hashing payload bytes up to the filemark to reconstruct pools, files, and fragments in SQLite. When multiple file IDs share a pool and object key, the latest original `created_at` wins. Equal timestamps favor the later physical file on the same tape, then the file ID as a deterministic tie-breaker. Scanning a fresh catalog cannot recover soft deletions. Previously cataloged file IDs retain their status on rescan. Each imported fragment updates live counters incrementally, with one reconciliation at the end of the tape.

---

## 4. Catalog Model & Tape Lifecycle

SQLite is the authoritative index. Physical tape is append-only: Octopus never writes deletion markers (tombstones) to tape and never mounts a cartridge just to erase it.

- **Cartridge Identification**: Tracked by `VolumeTag` barcode. Slots holding cartridges with an empty `VolumeTag` (`reason: "unlabeled_media"`) or a `CLN*` prefix (`reason: "cleaning_cartridge"`) are flagged `unsupported: true` in hardware status, are never cataloged in `tapes`, and are rejected from pool assignment and drive loading.
- **Write Order (`pool_seq`)**: Each pool tape has an integer `pool_seq`. Adding tapes (`AssignTapesToPool`) appends them to the end (`pool_seq = MAX(pool_seq) + 1`); tapes already in another pool are rejected. Archive writes pick the first `writable` tape with free space in `pool_seq` order, then the first `blank` tape, skipping offline and damaged tapes. `ReorderPoolTapes` rewrites `pool_seq = 1..N` atomically.
- **Tape Status**: stored lifecycle `blank` | `writable` | `full` | `damaged`. The API reports `status: "offline"` (and `available: false`) while `location_type == "offline"` and the tape is not damaged; the stored lifecycle is kept underneath.
- **Hardware Sync**: `SyncDiscoveredTapes` upserts every labeled data cartridge with its current `location_type`/`location_address`. Known cartridges missing from the snapshot become `location_type = "offline"` while keeping `pool_id`, `pool_seq`, `used_bytes`, `live_bytes`, and `next_file_number`. When the cartridge reappears in a slot or drive its files become available again immediately.
- **Byte Accounting & Tape Segments**: `used_bytes` grows by `effective fragment bytes + 4096` (header block) for every written fragment and only drops when the tape is reset to blank. Live counters track physical payload bytes (`live_bytes`), logical payload bytes (`logical_live_bytes`), and fragment counts (`live_fragments`) for `archiving` and `stored` files. Each append updates these counters in the same transaction as its fragment. The catalog reports `dead_bytes = max(0, used_bytes - live_bytes - 4096 * live_fragments)` per tape and per pool. Full tape views (`GetTape`, `ListTapes`, `ListPoolTapes`) also attach `segments: [{kind: "live" | "reclaimable", bytes}]` in physical write order; summary views (`GetTapeSummary`, `ListTapeSummaries`) omit segment maps for overview and drive selection.
- **Dynamic File Availability**: A `stored` file is `available: false` when any fragment lies on an offline tape (`unavailable_reason: "missing_tape"`) or a damaged tape (`"damaged_tape"`), listing those tapes in `missing_volumes`; incomplete fragment coverage (e.g. after a partial `scan_tape`) yields `"missing_fragments"`, and non-stored files report `"not_stored"`. Restores of unavailable files are rejected with `409`.
- **Soft Delete**: Deleting a file or a folder prefix only sets `status = "deleted"` and `deleted_at` in SQLite and lowers `live_bytes` of its tapes; `used_bytes` and `next_file_number` stay untouched. Space is reclaimed later by FIFO eviction or reorganization.
- **Zero-I/O Blank Reset**: `ResetTapeBlankInCatalog` (allowed only when no live fragments remain) sets `status = "blank"`, `used_bytes = live_bytes = next_file_number = 0`, purges dead file records whose fragments lived only on that tape, and optionally moves the tape to the `pool_seq` tail. No tape I/O happens; residual data is overwritten lazily: the next write to a blank tape (`next_file_number == 0`) rewinds to BOT and writes forward, and the new end-of-data makes old files unreachable.
- **Confirmed Tape Removal / Deletion**: `PreviewTapeImpact` lists every non-deleted file with at least one fragment on the tape (including files spanning other tapes). After explicit confirmation, `RemoveTapeFromPoolConfirmed` / `DeleteTapeConfirmed` permanently delete those files and all their fragments, recompute `live_bytes` on sibling tapes (their `used_bytes` and `next_file_number` are untouched), and either unassign the tape (`pool_id = NULL`, reset to blank) or delete the tape row.
- **Pseudo-Folders**: Object keys are normalized (leading `/` trimmed, repeated `/` collapsed, `.`/`..` segments and trailing `/` rejected). Listing with `delimiter=/` returns direct child folders (`prefix`, `name`, `file_count`, `total_bytes`) plus files directly under `prefix`; with `q` or no delimiter it returns matching files recursively. Deleted and evicted files are hidden unless `include_deleted=true`. Regular uploads require deleting the active file before reusing its key.
- **Hardware compression** — An archive captures `pool.compression` when it enters the queue. The worker applies that setting with `MTCOMPRESSION` or `mt compression 0|1` before writing each fragment, including during relocation. The file record and fragment header retain the same setting. A failed mode change aborts the write.
- **Linux startup** — Before opening the catalog, Octopus resolves each enabled drive's generic device through `/sys/dev/char/<major>:<minor>/device/scsi_generic`. Its `/dev/sgN` node must match the device number in sysfs and open for reading. The check requires no loaded cartridge and sends no SCSI commands.
- **Compression statistics** — Linux samples the drive's generic SCSI node before writing and after the filemark. It prefers the 64-bit host and medium counters on page `0x0c`, with fallback to pages `0x1b` and `0x32` (decimal megabytes plus signed byte remainders). Positive deltas from the same page give the ratio used to estimate payload bytes, capped at the logical size. Missing or inconsistent samples produce a warning and leave the archive readable.
- **Measurement availability** — For new writes the API exposes `compression_measured` for each fragment and for the complete file when all nonempty fragments have measurements. A zero `compressed_size_bytes` in SQLite means unknown. Capacity accounting and numeric API sizes fall back to logical bytes for that fragment. Older writers could store the logical size when counters were unavailable, so historical 1:1 ratios are ambiguous. A tape scan counts logical bytes and clears write-time measurements for the scanned tape.
- **FIFO oldest-file eviction (`pool.auto_evict_oldest`)** — Before the first write, the worker checks native capacity including fragment headers and whole streaming blocks. For uncompressed data, it skips a writable tail only when the archive needs that tape from the beginning. With compression it tries writable tails, blank tapes and tapes containing only dead data even if the logical upload exceeds native capacity.
  - Before evicting live files, the worker checks that the unwritten logical bytes fit the eligible tapes in FIFO order at native capacity. Only the final payload block can be short. The worker repeats this check in the eviction transaction after mounting, positioning and setting the compression mode. It counts savings already achieved on tape and assumes no savings on future blocks.
  - If the tails fill up and a full rewrite can fit at native capacity by reclaiming a tail, the worker retries once from staging. A failed trial consumes physical space until reclamation. During catalog recovery the scanner follows consecutive fragment offsets from zero. Once they cover the file, overlapping trial fragments are counted as dead space. A verified whole-file copy supersedes partial coverage of the same file and digest.
  - Recycling evicts the oldest `stored` files (`created_at ASC, id ASC`) until an eligible full or skipped writable tape has no live files. Offline, damaged, incompatible, pinned and in-progress tapes are excluded. The cleared tape moves to the end of `pool_seq` and the next write starts at BOT.

### Task dispatch and tape positioning

SQLite lists queued tasks by `created_at`, then `id`. The dispatcher starts with the oldest eligible job in each pool. It groups archives in submission order and sorts pending restores starting on one cartridge by `tape_file_number` with FIFO ties. Each turn admits up to four tasks. Longer restore batches keep their sorted order when yielding to another pool. A spanned restore is scheduled by its offset-zero fragment and still reads all fragments in logical offset order.

Among new turns, a cartridge already mounted on a compatible drive gets preference. Existing turns keep their place. New submissions cannot extend a turn or repeatedly overtake an older restore. A blocked turn can be skipped while another drive works. Fairness is measured in task starts. Running operations, including multi-tape jobs, are never preempted. A restart rebuilds the in-memory order from queued jobs.

The dispatcher refreshes changer inventory before starting queued tasks (closing stale `/dev/nst*` sessions on idle drives whose media changed externally) and predicts archive targets from online pool tapes without changing the catalog. Workers select and lease the actual media at execution time. When the changer or a drive reports a transient busy/not-ready/unit-attention state (e.g. front-panel operation, open door, or inventorying), queued and mounting tasks transition their `Task.Stage` to `"waiting_hardware"` and defer indefinitely with exponential backoff (`5s`–`30s`) until hardware is ready or the task is canceled; missing/offline cartridges still fail queued tasks and reject new requests. Archives and reorganizations remain serialized within each pool. Explicit `load_tape` and `unload_tape` tasks retain their order per drive, while `sync_hardware` runs asynchronously through the task queue without a drive lease.

On an open Linux tape session, `SeekFile` checks `MTIOCGET` for a known file boundary before a forward seek. It skips only the intervening filemarks or continues at the current boundary. File zero, backward seeks and uncertain positions use the absolute rewind path.

---

## 5. Pool Reorganization (`reorganize_pool`)

Reclaims dead space left by soft deletes with minimum data movement. `PlanReorganize(pool, force)` is a dry run; executing it creates a `reorganize_pool` task. Only present, healthy pool tapes participate.

1. **Zero-I/O Reclaim**: Tapes with `live_bytes == 0 && used_bytes > 0` are reset to blank in SQLite and moved to the `pool_seq` tail without mounting.
2. **Greedy Candidate Selection**: Tapes with `dead_bytes == 0` are never touched. Fragmented tapes (`dead_bytes > 0 && live_bytes > 0`) are ranked by `dead_bytes / live_bytes` descending and selected only while packing their live bytes (plus clean writable tail space) frees at least one whole tape or grows usable writable tail capacity by at least 20% of a tape (`force=true` selects every fragmented tape). Work happens per fragment, so fragments of spanned files on untouched tapes are never rewritten.
3. **Execution**: Sources are processed by `live_bytes ASC`. Destinations are a clean `writable` tape (append after its existing data) or a `blank` tape. With no destination available, only the smallest source is staged to `staging_dir` and marked blank (`StageTapeForRewrite`), becoming the first destination. With two free compatible drives, fragments stream drive-to-drive through a bounded buffer; with one drive they batch through `staging_dir`. Each relocated fragment gets a fresh `OCTOPUS1` header plus `WriteEOF(1)` and an atomic catalog update (`RelocateFragment`); a copy that hits `ENOSPC` is split into several placements across tapes. Evacuated sources are purged of dead records and reset to blank (no erase) and become the next destinations.
4. **`pool_seq` Order**: untouched and newly packed `full` tapes first (by oldest live file `created_at`, preserving FIFO), then at most one partially filled `writable` tape, then all `blank` tapes.

Fragment identity is `(file_id, fragment_offset)` and fragments are read in offset order. Split placements keep the original `fragment_index`, so restore verifies each header's `file_id`, `fragment_offset`, and `fragment_index` against the catalog and never needs to rewrite headers on untouched tapes.

---

## 6. SQLite Schema (`internal/store`)

Single connection (`SetMaxOpenConns(1)`), `PRAGMA journal_mode=WAL; synchronous=NORMAL; foreign_keys=ON; busy_timeout=5000`. Timestamps are stored as UTC Unix nanoseconds.

- `pools`: `id`, `name` (unique), `description`, `compression`, `auto_evict_oldest`, `created_at`, `updated_at`
- `tapes`: `volume_tag` (PK), `pool_id`, `pool_seq`, `media_type`, `status` (`blank` | `writable` | `full` | `damaged`), `capacity_bytes`, `used_bytes`, `live_bytes`, `logical_live_bytes`, `live_fragments`, `next_file_number`, `location_type` (`slot` | `drive` | `import_export` | `offline`), `location_address`, `last_seen_at`, `updated_at`
- `files`: `id`, `pool_id`, `object_key`, `size_bytes`, `sha256`, `content_type`, `metadata`, `compression`, `status` (`staging` | `archiving` | `stored` | `deleted` | `evicted` | `failed`), `created_at`, `stored_at`, `deleted_at`
- `folder_stats` tracks direct and recursive counts, logical bytes and stored file counts by pool, folder prefix and visibility. SQLite triggers update ancestor folders when files enter or leave a listing. A one-time migration builds the counters for existing catalogs. File pages use indexed key ranges and folder depth. Substring searches count matches within the requested prefix.
- `file_fragments` has `id`, `file_id`, `fragment_index`, `volume_tag`, `tape_file_number`, `fragment_offset`, `size_bytes`, `compressed_size_bytes`, `fragment_sha256` and `created_at`. The pair `(file_id, fragment_offset)` is unique.
- `tasks`: `id`, `type` (`archive` | `restore` | `scan_tape` | `reorganize_pool` | `load_tape` | `unload_tape` | `sync_hardware`), `pool_id`, `pool_name`, `file_id`, `object_key`, `target_volume_tag`, `target_slot`, `status` (`queued` | `running` | `succeeded` | `failed` | `cancelled`), `stage` (including `waiting_hardware` while deferred on busy/not-ready hardware), `progress_bytes`, `total_bytes`, `speed_bps`, `drive_id`, `volume_tag`, `staging_path`, `download_expires_at`, `reorg_force`, `error_message`, `created_at`, `started_at`, `finished_at`, `updated_at`
  Terminal archive tasks release their staging paths. Retention (`log_retention_days`) prunes expired terminal tasks and old `operation_logs`, including legacy archive rows with upload paths. Partial indexes cover queued tasks, active pool tasks, and expiring downloads.
- `operation_logs`: `id`, `actor_id`, `actor_name`, `action`, `target_type`, `target_id`, `status`, `detail`, `created_at`
- `api_keys`: `id`, `name`, `key_prefix`, `key_hash` (SHA-256, unique), `role` (`full_access` | `pool_scoped`), `last_used_at`, `created_at`
- `api_key_permissions`: `api_key_id`, `pool_id`, `can_read`, `can_write`
- `multipart_uploads`: `id`, `pool_id`, `object_key`, `content_type`, `metadata`, `created_at`, `updated_at`, `expires_at`
- `multipart_upload_parts`: `upload_id`, `part_number` (`1..10000`), `size_bytes`, `etag` (SHA-256 hex), `uploaded_at`

---

## 7. REST API (`/api/v1`)

Errors return `{"error": {"code": "...", "message": "..."}}`. Auth uses `Authorization: Bearer <key>` or `X-API-Key: <key>`. `{pool}` accepts a pool id or name.

### System & Auth
- `GET /api/v1/healthz` -> `{"status": "ok"}`
- `GET /api/v1/auth/me` -> `{id, name, key_prefix, role, permissions: [{pool_id, pool_name, can_read, can_write}], last_used_at, created_at}`
- `GET /api/v1/overview` -> `{pools: Pool[], drives: DriveState[], recent_tasks: Task[], active_task_count, staging: {path, free_bytes, total_bytes, staged_bytes}, tape_counts: {total, usable, assigned, idle, unsupported, offline}}`. `active_task_count` counts all queued and running tasks visible to the key; `recent_tasks` contains up to ten tasks.

### Pools & Tapes
- `GET /api/v1/pools` -> `{pools: Pool[]}` (`Pool` includes `compression`, `auto_evict_oldest`, `tape_count`, `file_count`, `total_capacity_bytes`, `used_bytes`, `live_bytes`, `logical_live_bytes`, `dead_bytes`)
- `POST /api/v1/pools` -> `{name, description, compression, auto_evict_oldest, volume_tags?}` -> `201` `Pool` [`full_access`]
- `GET /api/v1/pools/{pool}` -> `{pool: Pool, tapes: Tape[]}` (tapes ordered by `pool_seq`; each `Tape` includes `live_bytes`, `logical_live_bytes`, `dead_bytes`, `segments: [{kind: "live" | "reclaimable", bytes}]`)
- `PATCH /api/v1/pools/{pool}` -> `{description?, compression?, auto_evict_oldest?}` -> `200` `Pool` [`full_access`]
- `DELETE /api/v1/pools/{pool}` -> `204` (`409` while live files or queued/running pool tasks remain) [`full_access`]. After a successful deletion, the engine removes the pool's unfinished multipart uploads from staging.
- `POST /api/v1/pools/{pool}/tapes` -> `{volume_tags: string[]}` -> `200` `{tapes: Tape[]}` (appended to the end of `pool_seq`) [`full_access`]
- `GET /api/v1/pools/{pool}/tapes/{volumeTag}/removal-impact` -> `{volume_tag, affected_files: FileRecord[], requires_confirm}` [`full_access`]
- `DELETE /api/v1/pools/{pool}/tapes/{volumeTag}?confirm=true` -> `204` (`409` when affected files exist without `confirm=true`) [`full_access`]
- `GET|POST /api/v1/pools/{pool}/reorganize/plan` (`?force=true` or `{force}`) -> `{pool_id, pool_name, can_reorganize, strategy, zero_io_tapes, source_tapes, target_tapes, estimated_bytes_to_move, estimated_bytes_reclaimed, blank_tapes_freed, proposed_pool_seq}` [`full_access`]
- `POST /api/v1/pools/{pool}/reorganize` (`{force?}`) -> `202` `{task: Task, plan}` [`full_access`]

### Files & Async Tasks
- `GET /api/v1/pools/{pool}/files?prefix=&delimiter=/&q=&include_deleted=false&limit=100&offset=0` -> `{prefix, folders: [{prefix, name, file_count, total_bytes}], files: FileRecord[], total}` [`can_read`]. Pagination and `total` apply to files only. Folders are returned separately on each page.
- `POST /api/v1/pools/{pool}/files?key=<objectKey>&content_type=<mime>` (raw stream with optional `X-Octopus-Metadata` JSON header, or `multipart/form-data` `file` + `key` + optional `metadata`) -> `202` `{task: Task, file: FileRecord}` [`can_write`]
- `POST /api/v1/pools/{pool}/files/batch-delete` -> `{file_ids?: string[], prefixes?: string[]}` -> `200` `{deleted_count}` (atomic soft delete of explicit file IDs and/or folder prefixes) [`can_write`]
- `GET /api/v1/pools/{pool}/uploads` -> `{uploads: MultipartUpload[]}` (active multipart uploads) [`can_write`]
- `POST /api/v1/pools/{pool}/uploads` -> `{object_key, content_type?, metadata?}` -> `201` `MultipartUpload` [`can_write`]
- `GET /api/v1/pools/{pool}/uploads/{uploadId}` -> `{upload: MultipartUpload, parts: MultipartPart[]}` [`can_write`]
- `PUT /api/v1/pools/{pool}/uploads/{uploadId}/parts/{partNumber}` (raw part stream, optional `X-Content-SHA256`) -> `200` `MultipartPart` + `ETag` header [`can_write`]
- `POST /api/v1/pools/{pool}/uploads/{uploadId}/complete` -> `{parts: [{part_number, etag}], metadata?}` -> `202` `{task: Task, file: FileRecord}` (zero-copy staged parts handoff; optional `metadata` replaces initial upload metadata; full-file SHA-256 computed in background archive task) [`can_write`]
- `DELETE /api/v1/pools/{pool}/uploads/{uploadId}` -> `204` (abort and delete staged parts) [`can_write`]
- `GET /api/v1/pools/{pool}/files/{fileId}` -> `FileRecord` (`size_bytes`, `stored_size_bytes`, `metadata`, `compression`, `compression_measured`, `available`, `unavailable_reason`, `missing_volumes`, `fragment_count`, `volume_tags`, `fragments`) [`can_read`]
- `PATCH /api/v1/pools/{pool}/files/{fileId}` -> `{metadata}` -> `200` `FileRecord` (updates cached SQLite metadata on active files) [`can_write`]
- `DELETE /api/v1/pools/{pool}/files/{fileId}` -> `204` (soft delete) [`can_write`]
- `POST /api/v1/pools/{pool}/folders/delete` -> `{prefix}` -> `{deleted_count}` (soft delete under prefix) [`can_write`]
- `POST /api/v1/pools/{pool}/files/{fileId}/restore` -> `202` `{task: Task}` (`409` when `available` is false) [`can_read`]
- `GET /api/v1/tasks?pool=&type=&status=&limit=200` -> `{tasks: Task[]}`
- `GET /api/v1/tasks/{taskId}` -> `Task` (includes `stage`, e.g. `waiting_hardware`, and `download_ready: boolean`)
- `POST /api/v1/tasks/{taskId}/cancel` -> `Task`
- `POST /api/v1/tasks/{taskId}/download-token` -> `{token: string, url: string, expires_at: string}` (HMAC-signed short-lived URL token for direct browser downloads) [`can_read`]
- `GET /api/v1/tasks/{taskId}/download` (header key or `?token=`) -> `http.ServeContent` stream with `Range` support

### Hardware, API Keys & Audit Logs [`full_access`]
- `GET /api/v1/hardware` -> `{driver, changer_device, drives: DriveState[], slots: SlotState[], tapes: Tape[]}`
- `POST /api/v1/hardware/sync` -> `202` `{task: Task}` (queues a `sync_hardware` task to refresh `mtx status` and reconcile tape locations)
- `POST /api/v1/hardware/drives/{driveId}/load` -> `{slot: number}` -> `202` `{task: Task}` (queues a `load_tape` task)
- `POST /api/v1/hardware/drives/{driveId}/unload` -> `{slot?: number}` -> `202` `{task: Task}` (queues an `unload_tape` task)
- `PATCH /api/v1/tapes/{volumeTag}` -> `{status}` (`damaged` | `writable` | `full` | `blank`) -> `200` `Tape`. Explicitly setting `blank` clears a damage flag if no live fragments remain. Automatic catalog resets preserve the flag.
- `GET /api/v1/tapes/{volumeTag}/delete-impact` -> `{volume_tag, affected_files: FileRecord[], requires_confirm}`
- `DELETE /api/v1/tapes/{volumeTag}?confirm=true` -> `204`
- `POST /api/v1/tapes/{volumeTag}/scan` -> `202` `{task: Task}`
- `GET /api/v1/keys` -> `{keys: APIKey[]}`
- `POST /api/v1/keys` -> `{name, role, permissions}` -> `201` `{key: APIKey, raw_key: string}`
- `DELETE /api/v1/keys/{keyId}` -> `204` (`409` for the current request's key or the last `full_access` key)
- `GET /api/v1/logs?action=&status=&q=&limit=200` -> `{logs: OperationLog[]}`
