<p align="center">
  <img src="frontend/public/favicon.svg" width="64" alt="Octopus" />
</p>

<h1 align="center">Octopus</h1>

<p align="center">
  A single-binary Linux LTO tape library manager with an embedded bilingual (English / 简体中文) Web Console and REST API for VM backups, media archives, and surveillance retention.
</p>

---

Octopus turns a Linux-attached SCSI tape library (or autoloader) into a straightforward, self-hosted sequential archive service. Drop a single binary or container onto your tape host, point it at your changer and non-rewinding drive devices, and manage cartridges, storage pools, uploads, restores, and retention from your browser or automated backup scripts.

## Key Features

- **Storage Pools & Ordered Tape Sets** — Group labeled cartridges by `VolumeTag` into logical pools with virtual folder browsing, URL-synced folder navigation (Browser Back/Forward works across folders), drag-and-drop uploads with an active-upload leave guard, batch file/folder deletion, and explicit-delete protection against accidental same-name overwrites.
- **LTO Hardware Compression** — Configure compression per pool and view the estimated stored size and compression ratio when the drive provides write counters. Inspect live, reclaimable, and free capacity per tape and pool.
- **Multi-Tape Spanning, FIFO Eviction & Compaction** — Large files automatically span across cartridges when a tape hits `ENOSPC`. Optionally enable `auto_evict_oldest` per pool for hands-free FIFO surveillance/backup retention, or run **Tape Reorganization** with a dry-run preview to reclaim dead space from soft-deleted files.
- **Self-Describing Tapes & Catalog Recovery** — Every archived file or fragment starts with a 4 KiB JSON metadata header and is verified with SHA-256 on write and restore. Even if the SQLite catalog is lost, **Scan Tape** rebuilds pool, file, and fragment metadata directly from the cartridges.
- **Tape-Aware Task Queue** — The dispatcher groups up to four writes to a pool or restores from one cartridge per turn. It orders restores by tape file number and gives other ready pools a turn before continuing a longer batch. Independent drives can work in parallel. The active task list shows submission order, which can differ from execution order.
- **Audit Trail & Safe Restarts** — Robotic moves and data operations run asynchronously with operation logs, graceful shutdown drain, and crash recovery.
- **Scoped API Keys & Bilingual Console** — Issue `full_access` admin keys or `pool_scoped` keys with granular per-pool read/write permissions for backup scripts. The embedded Web UI supports Light, Dark, and System themes alongside English and Simplified Chinese initialized from your browser locale.

## Prerequisites & Discovering Tape Devices on Linux

Install the standard Linux SCSI changer and tape utilities:

```bash
# Debian / Ubuntu
sudo apt update && sudo apt install -y mtx mt-st lsscsi
```

If you run Octopus as a non-root user, add that user to the `tape` group and re-login (or start a new shell):

```bash
sudo usermod -aG tape "$USER"
```

### Find Your Changer and Drive Devices

Use `lsscsi -g` and `/dev/tape/by-id/` to identify your library changer and drives:

```bash
lsscsi -g
ls -l /dev/tape/by-id/
```

Verify that `mtx` can read your changer inventory:

```bash
mtx -f /dev/tape/by-id/<your-changer-symlink> status
```

Important device notes:

- **Always use non-rewinding drive paths** (`/dev/nst0`, or better, `/dev/tape/by-id/scsi-...-nst`). Rewinding paths (`/dev/st0`) rewind on close and are rejected by Octopus to prevent data loss.
- **Prefer `/dev/tape/by-id/` symlinks** over raw `/dev/sg2` or `/dev/nst0` names, which can shift across reboots or HBA rescans.
- **SCSI generic devices** — Give the service read/write access to the changer and the non-rewinding tape drive. Every enabled Linux drive also requires read access to its own `/dev/sg*` node. Find it on the same `lsscsi -g` row as `/dev/st0` for `/dev/nst0`. The changer has a separate generic node. Startup fails if a drive's paired node is missing, mismatched or inaccessible.

## Quick Start

### 1. Try Locally Without Hardware (Mock Tape Library)

Build the single binary (embedding the React console) and launch with the disk-backed mock library config:

```bash
make build
./bin/octopus -config ./configs/octopus.dev.toml
```

Open `http://127.0.0.1:8080` and sign in with `oct_dev_admin_key`.

### 2. Run the Native Binary on Linux

```bash
make build
sudo mkdir -p /etc/octopus /var/lib/octopus/staging
sudo cp configs/octopus.example.toml /etc/octopus/octopus.toml
# Edit /etc/octopus/octopus.toml with your changer_device and [[hardware.drives]]
./bin/octopus -config /etc/octopus/octopus.toml
```

> **Tip for non-root users on Debian/Ubuntu:** `/usr/sbin` is often excluded from a non-root user's default `$PATH`. Set `mtx_binary = "/usr/sbin/mtx"` and `mt_binary = "/usr/bin/mt-st"` in `octopus.toml` if Octopus reports `mtx` not found.

You can also pass the config path via the `OCTOPUS_CONFIG` environment variable (default: `/etc/octopus/octopus.toml`).

### 3. Run with Docker Compose

```bash
sudo mkdir -p /etc/octopus /var/lib/octopus/staging
sudo cp configs/octopus.example.toml /etc/octopus/octopus.toml
# Edit changer_device and drive devices in /etc/octopus/octopus.toml and docker-compose.yml
docker compose up -d --build
```

In [`docker-compose.yml`](docker-compose.yml), replace the example device paths with the ones on your host. Map each drive's generic node at its original path inside the container so Octopus can find it through sysfs. You can also mount a fast SSD/NVMe disk at `/var/lib/octopus/staging`.

### Missing compression statistics

Octopus enables compression through the tape device and reads the byte counters separately. If a compressed file shows **Compression stats unavailable**, check the service logs for `compression statistics unavailable` or `inconsistent compression counters`. Verify the drive's generic device mapping and permissions. After fixing access, check a new archive. Existing files without write-time measurements cannot recover their original compression ratios from a tape scan.

### First Sign-In

On first startup, if no `full_access` key exists and `bootstrap_api_key` / `OCTOPUS_BOOTSTRAP_API_KEY` is empty, Octopus generates a `superadmin` API key and prints it **once** to stderr / container logs:

```text
level=WARN msg="generated bootstrap full_access API key; store it now, it is shown only once" api_key=oct_...
```

Open `http://<host>:8080`, paste the API key to sign in, and create scoped keys under **API Keys** for automated backup jobs.

## Configuration Overview (`octopus.toml`)

See [`configs/octopus.example.toml`](configs/octopus.example.toml) for a complete annotated example. Octopus validates configuration strictly and rejects unknown keys so typos never fail silently.

| Section | Key | Default | Description |
| --- | --- | --- | --- |
| `[server]` | `listen_addr` | `"0.0.0.0:8080"` | HTTP bind address for both `/api/v1` and the Web Console. |
| `[storage]` | `database_path` | `"/var/lib/octopus/octopus.db"` | Path to the SQLite catalog database (WAL mode). |
| `[storage]` | `staging_dir` | `"/var/lib/octopus/staging"` | Local disk staging directory for uploads, restores, and in-place tape rewrites. |
| `[storage]` | `restore_retention_minutes` | `60` | Minutes a restored file remains staged for download before automatic cleanup. |
| `[storage]` | `log_retention_days` | `365` | Days to retain operation audit logs and old terminal task records. |
| `[storage]` | `multipart_retention_hours` | `72` | Hours an inactive multipart upload session and its staged parts are retained before automatic cleanup. |
| `[auth]` | `bootstrap_api_key` | `""` | Optional initial `superadmin` key (overridden by `OCTOPUS_BOOTSTRAP_API_KEY`). Auto-generated if empty. |
| `[hardware]` | `driver` | `"linux"` | `"linux"` for real SCSI changers/drives, or `"mock"` for disk-backed testing. |
| `[hardware]` | `mtx_binary` | `"mtx"` | Path or binary name for `mtx` (use `"/usr/sbin/mtx"` if `/usr/sbin` is not on `$PATH`). |
| `[hardware]` | `mt_binary` | `"mt"` | Path or binary name for `mt` / `mt-st`. |
| `[hardware]` | `changer_device` | `""` | SCSI media changer device (required for `driver = "linux"`, e.g. `/dev/tape/by-id/...-changer`). |
| `[hardware]` | `default_tape_capacity_bytes` | `2500000000000` | Fallback native capacity in bytes (2.5 TB) when media type cannot be inferred from the barcode suffix. |
| `[hardware]` | `block_size_bytes` | `524288` | Tape streaming block size (4 KiB – 16 MiB; default 512 KiB). |
| `[hardware]` | `command_timeout_sec` | `600` | Timeout in seconds for external `mtx`/`mt` commands. |
| `[[hardware.drives]]` | `id`, `changer_address`, `device`, `supported_media`, `enabled` | `enabled = true` | One entry per drive. `changer_address` matches the `Data Transfer Element` index in `mtx status`; `device` must be non-rewinding (`*-nst`). Set `enabled = false` for standalone or offline drives. |

## Automation & REST API Examples

Authenticate requests with `Authorization: Bearer $OCTOPUS_KEY`. All endpoints are under `/api/v1` (with `GET /api/v1/healthz` unauthenticated for health checks).

### Stream-Upload a File (Raw Body or Multipart)

```bash
export OCTOPUS_URL="http://127.0.0.1:8080"
export OCTOPUS_KEY="oct_your_api_key"

# Raw streaming upload (returns 202 Accepted with {"task": ..., "file": ...})
curl -f -X POST "$OCTOPUS_URL/api/v1/pools/vm-backups/files?key=pve/node1/vm-101.vma.zst" \
  -H "Authorization: Bearer $OCTOPUS_KEY" \
  --data-binary @vm-101.vma.zst

# Multipart form upload (key field may appear before or after file)
curl -f -X POST "$OCTOPUS_URL/api/v1/pools/vm-backups/files" \
  -H "Authorization: Bearer $OCTOPUS_KEY" \
  -F "file=@vm-101.vma.zst" \
  -F "key=pve/node1/vm-101.vma.zst"
```

### Poll Task Status

```bash
curl -f "$OCTOPUS_URL/api/v1/tasks/<taskId>" \
  -H "Authorization: Bearer $OCTOPUS_KEY"
```

### Restore from Tape & Resumable Download

```bash
# 1. Queue a restore task from tape to local staging (returns 202 Accepted)
curl -f -X POST "$OCTOPUS_URL/api/v1/pools/vm-backups/files/<fileId>/restore" \
  -H "Authorization: Bearer $OCTOPUS_KEY"

# 2. Wait until GET /api/v1/tasks/<taskId> reports "status": "succeeded" and "download_ready": true

# 3. Stream download with HTTP Range resume support (curl -C -)
curl -f -C - -o vm-101.vma.zst \
  -H "Authorization: Bearer $OCTOPUS_KEY" \
  "$OCTOPUS_URL/api/v1/tasks/<taskId>/download"
```

### Batch Soft-Delete Files and Folders

```bash
curl -f -X POST "$OCTOPUS_URL/api/v1/pools/vm-backups/files/batch-delete" \
  -H "Authorization: Bearer $OCTOPUS_KEY" \
  -H "Content-Type: application/json" \
  -d '{"file_ids":["<fileId>"],"prefixes":["pve/old-backups/"]}'
```

## Good to Know (Operational Tips)

- **Staging Disk Sizing & Free-Space Reserve** — Size `staging_dir` to comfortably hold your largest concurrent uploads, staged restores (retained for `restore_retention_minutes`), and in-place tape rewrites during reorganization. Octopus enforces a minimum free-space reserve on `staging_dir` so uploads never fill the filesystem shared with SQLite; mounting a dedicated SSD/NVMe volume at `staging_dir` is recommended.
- **Unlabeled & Cleaning (`CLN*`) Cartridges** — Cartridges without a readable barcode label or with a `CLN*` barcode are surfaced in **Tape Library** with an unsupported badge and can never be assigned to a storage pool or written with archive data.
- **No Silent Same-Name Overwrites** — Uploading a file whose `object_key` already matches an active (`staging`, `archiving`, or `stored`) file in the same pool returns `409 Conflict` immediately before staging any bytes. Delete the existing file first if you intend to replace it; this prevents accidental tape churn.
- **Graceful Shutdown & Restart** — Sending `SIGTERM` or pressing `Ctrl+C` once stops dispatching new queued jobs, drains HTTP requests, and waits up to **2 minutes** for in-flight tape I/O and robotic `mtx` moves to finish cleanly (uncommitted archives are re-queued on disk rather than discarded). Sending a second `SIGINT`/`SIGTERM` exits immediately.

## Development

Requires **Go 1.27+** and **Node.js 24+** (see `.nvmrc`).

```bash
make build    # Build frontend bundle into web/dist and compile bin/octopus
make format   # Format Go (go fix + gofmt -s) and frontend (prettier)
make check    # Run all Go & frontend linters, deadcode, duplication, and unit tests
```

For package architecture, on-tape 4 KiB header framing, SQLite schema, and the full REST route table, see [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md).
