package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/ghoti-cat/octopus/internal/tape"
)

const effectiveFragBytes = `CASE WHEN ff.compressed_size_bytes > 0 THEN ff.compressed_size_bytes ELSE ff.size_bytes END`

const tapeSelect = `
SELECT t.volume_tag, COALESCE(t.pool_id, ''), COALESCE(p.name, ''), t.pool_seq, t.media_type, t.status,
	t.capacity_bytes, t.used_bytes, t.live_bytes, t.next_file_number, t.location_type, t.location_address,
	t.last_seen_at, t.updated_at, t.logical_live_bytes, t.live_fragments
FROM tapes t LEFT JOIN pools p ON p.id = t.pool_id`

// liveStatuses are file statuses whose fragments count as live tape data.
const liveStatuses = `('archiving','stored')`

// activeStatuses are file statuses that are not deleted, evicted, or failed.
const activeStatuses = `('staging','archiving','stored')`

// deadStatuses are file statuses whose fragments are dead tape data.
const deadStatuses = `('deleted','evicted','failed')`

// blankReset is the SET clause resetting a tape to blank in the catalog.
const blankReset = `used_bytes = 0, live_bytes = 0, logical_live_bytes = 0, live_fragments = 0, next_file_number = 0,
	status = CASE WHEN status = 'damaged' THEN 'damaged' ELSE 'blank' END`

func scanTape(row interface{ Scan(...any) error }) (Tape, error) {
	var t Tape
	var lastSeen sql.NullInt64
	var updated int64
	var liveFrags int
	err := row.Scan(&t.VolumeTag, &t.PoolID, &t.PoolName, &t.PoolSeq, &t.MediaType, &t.StoredStatus,
		&t.CapacityBytes, &t.UsedBytes, &t.LiveBytes, &t.NextFileNumber, &t.LocationType, &t.LocationAddress,
		&lastSeen, &updated, &t.LogicalLiveBytes, &liveFrags)
	if err != nil {
		return Tape{}, err
	}
	t.LastSeenAt = fromNullNanos(lastSeen)
	t.UpdatedAt = fromNanos(updated)
	t.DeadBytes = deadBytes(t.UsedBytes, t.LiveBytes, liveFrags)
	t.Status = t.StoredStatus
	online := t.LocationType != LocationOffline
	if !online && t.StoredStatus != TapeStatusDamaged {
		t.Status = TapeStatusOffline
	}
	t.Available = online && t.StoredStatus != TapeStatusDamaged
	return t, nil
}

func tapeSummaries(ctx context.Context, q querier, where string, args ...any) ([]Tape, error) {
	return queryAll(ctx, q, func(rows *sql.Rows) (Tape, error) {
		return scanTape(rows)
	}, tapeSelect+" "+where, args...)
}

func queryTapes(ctx context.Context, q querier, where string, args ...any) ([]Tape, error) {
	tapes, err := tapeSummaries(ctx, q, where, args...)
	if err != nil {
		return nil, err
	}
	if err := attachTapeSegments(ctx, q, tapes); err != nil {
		return nil, err
	}
	return tapes, nil
}

func appendSegment(segs []TapeSegment, kind string, bytes int64) []TapeSegment {
	if bytes <= 0 {
		return segs
	}
	if n := len(segs); n > 0 && segs[n-1].Kind == kind {
		segs[n-1].Bytes += bytes
		return segs
	}
	return append(segs, TapeSegment{Kind: kind, Bytes: bytes})
}

func loadTapeSegmentChunk(ctx context.Context, q querier, tags []string, byTag map[string][]TapeSegment) error {
	clause, args := inClause("ff.volume_tag", tags)
	rows, err := q.QueryContext(ctx, `SELECT ff.volume_tag, `+effectiveFragBytes+`, f.status
		FROM file_fragments ff JOIN files f ON f.id = ff.file_id
		WHERE `+clause+`
		ORDER BY ff.volume_tag, ff.tape_file_number, ff.id`, args...)
	if err != nil {
		return fmt.Errorf("query tape segments: %w", err)
	}
	defer closeQuietly(rows)
	for rows.Next() {
		var tag, status string
		var size int64
		if err := rows.Scan(&tag, &size, &status); err != nil {
			return fmt.Errorf("scan tape segment: %w", err)
		}
		kind := "reclaimable"
		if status == FileStatusStored || status == FileStatusArchiving {
			kind = "live"
		}
		byTag[tag] = appendSegment(byTag[tag], kind, size+FragmentOverheadBytes)
	}
	return rows.Err()
}

func attachTapeSegments(ctx context.Context, q querier, tapes []Tape) error {
	if len(tapes) == 0 {
		return nil
	}
	tags := make([]string, len(tapes))
	for i := range tapes {
		tapes[i].Segments = []TapeSegment{}
		tags[i] = tapes[i].VolumeTag
	}
	byTag := map[string][]TapeSegment{}
	for chunk := range slices.Chunk(tags, fragmentChunk) {
		if err := loadTapeSegmentChunk(ctx, q, chunk, byTag); err != nil {
			return err
		}
	}
	for i := range tapes {
		segs := byTag[tapes[i].VolumeTag]
		var covered int64
		for _, seg := range segs {
			covered += seg.Bytes
		}
		segs = appendSegment(segs, "reclaimable", tapes[i].UsedBytes-covered)
		if segs != nil {
			tapes[i].Segments = segs
		}
	}
	return nil
}

func getTape(ctx context.Context, q querier, tag string) (Tape, error) {
	t, err := scanTape(q.QueryRowContext(ctx, tapeSelect+` WHERE t.volume_tag = ?`, tag))
	return t, notFound(err, "tape "+tag)
}

// GetTapeSummary returns one tape without reading its physical space map.
func (s *Store) GetTapeSummary(ctx context.Context, tag string) (Tape, error) {
	return getTape(ctx, s.db, tag)
}

// GetTape returns one tape including its physical space map.
func (s *Store) GetTape(ctx context.Context, tag string) (Tape, error) {
	t, err := getTape(ctx, s.db, tag)
	if err != nil {
		return Tape{}, err
	}
	tapes := []Tape{t}
	err = attachTapeSegments(ctx, s.db, tapes)
	return tapes[0], err
}

// ListTapeSummaries omits the physical space maps. An empty poolID selects all tapes.
func (s *Store) ListTapeSummaries(ctx context.Context, poolID string) ([]Tape, error) {
	if poolID == "" {
		return tapeSummaries(ctx, s.db, "")
	}
	return tapeSummaries(ctx, s.db, `WHERE t.pool_id = ? ORDER BY t.pool_seq, t.volume_tag`, poolID)
}

// ListTapes returns every known tape ordered by volume tag.
func (s *Store) ListTapes(ctx context.Context) ([]Tape, error) {
	return queryTapes(ctx, s.db, `ORDER BY t.volume_tag`)
}

// ListPoolTapes returns the pool's tapes in write order (pool_seq ASC).
func (s *Store) ListPoolTapes(ctx context.Context, poolID string) ([]Tape, error) {
	return queryTapes(ctx, s.db, `WHERE t.pool_id = ? ORDER BY t.pool_seq, t.volume_tag`, poolID)
}

// ArchiveTape holds just the pool, media, status and capacity information
// used to predict the next archive destination before dispatch.
type ArchiveTape struct {
	Tape
	Compression bool
}

// ListArchiveTapes returns online archive candidates in write order without
// computing fragment statistics or changing tape state.
func (s *Store) ListArchiveTapes(ctx context.Context) ([]ArchiveTape, error) {
	return queryAll(ctx, s.db, func(rows *sql.Rows) (ArchiveTape, error) {
		var t ArchiveTape
		err := rows.Scan(&t.PoolID, &t.VolumeTag, &t.MediaType, &t.Status, &t.CapacityBytes, &t.UsedBytes, &t.Compression)
		return t, err
	}, `SELECT t.pool_id, t.volume_tag, t.media_type, t.status, t.capacity_bytes, t.used_bytes, p.compression
		FROM tapes t JOIN pools p ON p.id = t.pool_id
		WHERE t.location_type != 'offline' AND t.status IN ('writable', 'blank')
		ORDER BY t.status = 'blank', t.pool_seq, t.volume_tag`)
}

// SyncDiscoveredTapes reconciles the catalog with a full hardware snapshot.
// Labeled non-cleaning cartridges are upserted with their current location;
// known cartridges absent from the snapshot become location_type "offline"
// while keeping their pool membership, sequence, and byte counters.
func (s *Store) SyncDiscoveredTapes(ctx context.Context, discovered []DiscoveredTape) error {
	return s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := s.now().UnixNano()
		seen := []string{}
		for _, d := range discovered {
			tag := strings.TrimSpace(d.VolumeTag)
			if !tape.IsDataVolumeTag(tag) || slices.Contains(seen, tag) {
				continue
			}
			loc := d.LocationType
			if loc == "" || loc == LocationOffline {
				loc = LocationSlot
			}
			_, err := tx.ExecContext(ctx, `INSERT INTO tapes (volume_tag, media_type, status, capacity_bytes, location_type, location_address, last_seen_at, updated_at)
				VALUES (?, ?, 'blank', ?, ?, ?, ?, ?)
				ON CONFLICT(volume_tag) DO UPDATE SET
					location_type = excluded.location_type,
					location_address = excluded.location_address,
					last_seen_at = excluded.last_seen_at,
					updated_at = excluded.updated_at,
					media_type = CASE WHEN tapes.media_type = '' THEN excluded.media_type ELSE tapes.media_type END,
					capacity_bytes = CASE WHEN tapes.capacity_bytes <= 0 THEN excluded.capacity_bytes ELSE tapes.capacity_bytes END`,
				tag, d.MediaType, d.CapacityBytes, loc, d.LocationAddress, now, now)
			if err != nil {
				return fmt.Errorf("upsert tape %s: %w", tag, err)
			}
			seen = appendUnique(seen, tag)
		}
		query := `UPDATE tapes SET location_type = 'offline', location_address = 0, updated_at = ? WHERE location_type != 'offline'`
		args := []any{now}
		if len(seen) > 0 {
			clause, inArgs := inClause("volume_tag NOT", seen)
			query += ` AND ` + clause
			args = append(args, inArgs...)
		}
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return fmt.Errorf("mark missing tapes offline: %w", err)
		}
		return nil
	})
}

// AssignTapesToPool appends tapes to the end of the pool's write sequence and
// returns all pool tapes in pool_seq order. Unlabeled, cleaning, unknown, or
// foreign-pool cartridges are rejected; tapes already in the pool are kept.
func (s *Store) AssignTapesToPool(ctx context.Context, poolID string, tags []string) ([]Tape, error) {
	var out []Tape
	err := s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		pool, err := getPool(ctx, tx, poolID)
		if err != nil {
			return err
		}
		if err := assignTapesInTx(ctx, tx, pool.ID, tags, s.now().UnixNano()); err != nil {
			return err
		}
		out, err = queryTapes(ctx, tx, `WHERE t.pool_id = ? ORDER BY t.pool_seq, t.volume_tag`, pool.ID)
		return err
	})
	return out, err
}

func assignTapesInTx(ctx context.Context, tx *sql.Tx, poolID string, tags []string, now int64) error {
	for _, raw := range tags {
		tag := strings.TrimSpace(raw)
		if !tape.IsDataVolumeTag(tag) {
			return fmt.Errorf("%w: volume tag %q is unlabeled or a cleaning cartridge", ErrInvalid, raw)
		}
		t, err := getTape(ctx, tx, tag)
		if err != nil {
			return err
		}
		if t.PoolID == poolID {
			continue
		}
		if t.PoolID != "" {
			return fmt.Errorf("%w: tape %s belongs to pool %q", ErrConflict, tag, t.PoolName)
		}
		seq, err := nextPoolSeqTx(ctx, tx, poolID)
		if err != nil {
			return fmt.Errorf("assign tape %s: %w", tag, err)
		}
		_, err = tx.ExecContext(ctx, `UPDATE tapes SET pool_id = ?, pool_seq = ?, updated_at = ? WHERE volume_tag = ?`, poolID, seq, now, tag)
		if err != nil {
			return fmt.Errorf("assign tape %s: %w", tag, err)
		}
	}
	return nil
}

// SetTapeStatus sets the lifecycle status to writable, full, damaged, or
// blank. Only an explicit status change clears a damage flag during a reset.
func (s *Store) SetTapeStatus(ctx context.Context, tag, status string) error {
	switch status {
	case TapeStatusBlank:
		return s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
			if err := resetTapeBlank(ctx, tx, tag, false, s.now().UnixNano()); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `UPDATE tapes SET status = 'blank' WHERE volume_tag = ? AND status = 'damaged'`, tag)
			return err
		})
	case TapeStatusWritable, TapeStatusFull, TapeStatusDamaged:
	default:
		return fmt.Errorf("%w: tape status %q", ErrInvalid, status)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE tapes SET status = ?, updated_at = ? WHERE volume_tag = ?`, status, s.now().UnixNano(), tag)
	if err != nil {
		return fmt.Errorf("set tape status: %w", err)
	}
	return requireRow(res, "tape "+tag)
}

// MarkTapeFull records end of medium. An orphan header occupies a tape file
// and consumes space, but contributes no live fragment.
func (s *Store) MarkTapeFull(ctx context.Context, tag string, orphanHeaderBytes int64) error {
	if orphanHeaderBytes < 0 || orphanHeaderBytes > FragmentOverheadBytes {
		return fmt.Errorf("%w: orphan header size %d", ErrInvalid, orphanHeaderBytes)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE tapes SET
		status = CASE WHEN status = 'damaged' THEN 'damaged' ELSE 'full' END,
		used_bytes = used_bytes + ?, next_file_number = next_file_number + ?, updated_at = ?
		WHERE volume_tag = ?`, orphanHeaderBytes, boolInt(orphanHeaderBytes > 0), s.now().UnixNano(), tag)
	if err != nil {
		return fmt.Errorf("mark tape full: %w", err)
	}
	return requireRow(res, "tape "+tag)
}

func requireRow(res sql.Result, what string) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("%s: %w", what, ErrNotFound)
	}
	return nil
}

// PreviewTapeImpact lists the staging, archiving, and stored files with at
// least one fragment on the tape (including spanned files).
func (s *Store) PreviewTapeImpact(ctx context.Context, tag string) ([]FileRecord, error) {
	if _, err := getTape(ctx, s.db, tag); err != nil {
		return nil, err
	}
	return impactedFiles(ctx, s.db, tag)
}

func impactedFiles(ctx context.Context, q querier, tag string) ([]FileRecord, error) {
	return queryFiles(ctx, q, `WHERE f.status IN `+activeStatuses+`
		AND f.id IN (SELECT file_id FROM file_fragments WHERE volume_tag = ?)
		ORDER BY f.object_key, f.created_at`, tag)
}

// RemoveTapeFromPoolConfirmed permanently deletes every file with a fragment
// on the tape, recomputes live bytes on sibling tapes, and unassigns the tape
// (reset to blank in the catalog). It returns the affected live files.
func (s *Store) RemoveTapeFromPoolConfirmed(ctx context.Context, poolID, tag string) ([]FileRecord, error) {
	var affected []FileRecord
	err := s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		pool, err := getPool(ctx, tx, poolID)
		if err != nil {
			return err
		}
		t, err := getTape(ctx, tx, tag)
		if err != nil {
			return err
		}
		if t.PoolID != pool.ID {
			return fmt.Errorf("tape %s in pool %q: %w", tag, pool.Name, ErrNotFound)
		}
		if affected, err = removeTapeData(ctx, tx, tag); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE tapes SET pool_id = NULL, pool_seq = 0, `+blankReset+`, updated_at = ? WHERE volume_tag = ?`,
			s.now().UnixNano(), tag)
		return err
	})
	return affected, err
}

// DeleteTapeConfirmed permanently deletes every file with a fragment on the
// tape, recomputes live bytes on sibling tapes, and deletes the tape row.
func (s *Store) DeleteTapeConfirmed(ctx context.Context, tag string) ([]FileRecord, error) {
	var affected []FileRecord
	err := s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := getTape(ctx, tx, tag); err != nil {
			return err
		}
		var err error
		if affected, err = removeTapeData(ctx, tx, tag); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM tapes WHERE volume_tag = ?`, tag)
		return err
	})
	return affected, err
}

// removeTapeData deletes all files having fragments on tag and recomputes the
// live bytes of the sibling tapes holding their other fragments.
func removeTapeData(ctx context.Context, tx *sql.Tx, tag string) ([]FileRecord, error) {
	affected, err := impactedFiles(ctx, tx, tag)
	if err != nil {
		return nil, err
	}
	siblings, err := queryStrings(ctx, tx, `SELECT DISTINCT volume_tag FROM file_fragments
		WHERE file_id IN (SELECT file_id FROM file_fragments WHERE volume_tag = ?) AND volume_tag != ?`, tag, tag)
	if err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM files WHERE id IN (SELECT file_id FROM file_fragments WHERE volume_tag = ?)`, tag)
	if err != nil {
		return nil, fmt.Errorf("delete tape files: %w", err)
	}
	if err := recomputeLive(ctx, tx, siblings); err != nil {
		return nil, err
	}
	return affected, nil
}

func addLiveFragment(ctx context.Context, q querier, tag string, size, compressed int64) error {
	_, err := q.ExecContext(ctx, `UPDATE tapes SET live_bytes = live_bytes + ?,
		logical_live_bytes = logical_live_bytes + ?, live_fragments = live_fragments + 1
		WHERE volume_tag = ?`, effectiveFragmentBytes(size, compressed), size, tag)
	return err
}

const recomputeTapeStats = `UPDATE tapes SET (live_bytes, logical_live_bytes, live_fragments) = (
	SELECT COALESCE(SUM(` + effectiveFragBytes + `), 0), COALESCE(SUM(ff.size_bytes), 0), COUNT(*)
	FROM file_fragments ff JOIN files f ON f.id = ff.file_id
	WHERE ff.volume_tag = tapes.volume_tag AND f.status IN ` + liveStatuses + `)`

// recomputeLive recalculates live statistics for the given tapes from fragments of
// archiving and stored files. used_bytes and next_file_number are untouched.
func recomputeLive(ctx context.Context, q querier, tags []string) error {
	if len(tags) == 0 {
		return nil
	}
	clause, args := inClause("volume_tag", tags)
	_, err := q.ExecContext(ctx, recomputeTapeStats+` WHERE `+clause, args...)
	if err != nil {
		return fmt.Errorf("recompute live bytes: %w", err)
	}
	return nil
}

// fileTapes returns the distinct volume tags holding fragments of the files
// selected by the subquery fileIDs (a SELECT returning file ids).
func fileTapes(ctx context.Context, q querier, fileIDs string, args ...any) ([]string, error) {
	return queryStrings(ctx, q, `SELECT DISTINCT volume_tag FROM file_fragments WHERE file_id IN (`+fileIDs+`)`, args...)
}

// ResetTapeBlankInCatalog marks a tape blank (used, live, and next file
// number zeroed) without any tape I/O, purging dead file records on it.
// A damaged tape retains its damage flag.
// When moveToEnd is set the tape moves to the end of its pool's sequence.
// It fails with ErrConflict while live fragments remain on the tape.
func (s *Store) ResetTapeBlankInCatalog(ctx context.Context, tag string, moveToEnd bool) error {
	return s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return resetTapeBlank(ctx, tx, tag, moveToEnd, s.now().UnixNano())
	})
}

func resetTapeBlank(ctx context.Context, tx *sql.Tx, tag string, moveToEnd bool, now int64) error {
	t, err := getTape(ctx, tx, tag)
	if err != nil {
		return err
	}
	var live int
	err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM file_fragments ff JOIN files f ON f.id = ff.file_id
		WHERE ff.volume_tag = ? AND f.status IN `+activeStatuses, tag).Scan(&live)
	if err != nil {
		return err
	}
	if live > 0 {
		return fmt.Errorf("%w: tape %s still holds %d live fragments", ErrConflict, tag, live)
	}
	if _, err := purgeDead(ctx, tx, tag); err != nil {
		return err
	}
	seq := t.PoolSeq
	if moveToEnd && t.PoolID != "" {
		if seq, err = nextPoolSeqTx(ctx, tx, t.PoolID); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE tapes SET `+blankReset+`, pool_seq = ?, updated_at = ? WHERE volume_tag = ?`, seq, now, tag)
	if err != nil {
		return fmt.Errorf("reset tape %s: %w", tag, err)
	}
	return nil
}

// StageTapeForRewrite prepares a tape whose live fragments the engine has
// staged to disk to be rewritten from BOT: dead records are purged and the
// tape becomes blank (used_bytes and next_file_number zeroed) while its live
// fragment rows and live_bytes are kept until RelocateFragment moves them.
func (s *Store) StageTapeForRewrite(ctx context.Context, tag string) error {
	return s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := getTape(ctx, tx, tag); err != nil {
			return err
		}
		if _, err := purgeDead(ctx, tx, tag); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE tapes SET status = 'blank', used_bytes = 0, next_file_number = 0, updated_at = ?
			WHERE volume_tag = ?`, s.now().UnixNano(), tag)
		if err != nil {
			return fmt.Errorf("stage tape %s: %w", tag, err)
		}
		return recomputeLive(ctx, tx, []string{tag})
	})
}

// PurgeDeadRecordsOnTape removes fragments of deleted, evicted, and failed
// files from the tape, deleting file records left without fragments. It
// returns the number of purged fragments; tape byte counters are untouched.
func (s *Store) PurgeDeadRecordsOnTape(ctx context.Context, tag string) (int, error) {
	var n int
	err := s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := getTape(ctx, tx, tag); err != nil {
			return err
		}
		var err error
		n, err = purgeDead(ctx, tx, tag)
		return err
	})
	return n, err
}

func purgeDead(ctx context.Context, tx *sql.Tx, tag string) (int, error) {
	const deadOnTape = `FROM file_fragments WHERE volume_tag = ? AND file_id IN (SELECT id FROM files WHERE status IN ` + deadStatuses + `)`
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) `+deadOnTape, tag).Scan(&n); err != nil {
		return 0, err
	}
	// Files whose fragments all sit on this tape disappear entirely.
	_, err := tx.ExecContext(ctx, `DELETE FROM files WHERE status IN `+deadStatuses+`
		AND id IN (SELECT file_id FROM file_fragments WHERE volume_tag = ?)
		AND NOT EXISTS (SELECT 1 FROM file_fragments ff WHERE ff.file_id = files.id AND ff.volume_tag != ?)`, tag, tag)
	if err != nil {
		return 0, fmt.Errorf("purge dead files: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE `+deadOnTape, tag); err != nil {
		return 0, fmt.Errorf("purge dead fragments: %w", err)
	}
	return n, nil
}

// ReorderPoolTapes sets pool_seq = 1..N following orderedVolumeTags, which
// must list every tape of the pool exactly once.
func (s *Store) ReorderPoolTapes(ctx context.Context, poolID string, orderedVolumeTags []string) error {
	return s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		pool, err := getPool(ctx, tx, poolID)
		if err != nil {
			return err
		}
		current, err := queryStrings(ctx, tx, `SELECT volume_tag FROM tapes WHERE pool_id = ?`, pool.ID)
		if err != nil {
			return err
		}
		want := slices.Sorted(slices.Values(orderedVolumeTags))
		slices.Sort(current)
		if !slices.Equal(want, current) {
			return fmt.Errorf("%w: reorder must list every tape of pool %q exactly once", ErrInvalid, pool.Name)
		}
		now := s.now().UnixNano()
		for i, tag := range orderedVolumeTags {
			if _, err := tx.ExecContext(ctx, `UPDATE tapes SET pool_seq = ?, updated_at = ? WHERE volume_tag = ?`, i+1, now, tag); err != nil {
				return fmt.Errorf("reorder tape %s: %w", tag, err)
			}
		}
		return nil
	})
}

// FinishTapeScan records the physical end of data found by scan_tape and
// recomputes live bytes. Status becomes blank for an empty tape, stays full
// or damaged, and otherwise becomes writable.
func (s *Store) FinishTapeScan(ctx context.Context, tag string, nextFileNumber int, usedBytes int64) error {
	return s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE tapes SET next_file_number = ?, used_bytes = ?,
			status = CASE WHEN status = 'damaged' THEN 'damaged' WHEN ? = 0 THEN 'blank' WHEN status = 'full' THEN 'full' ELSE 'writable' END,
			updated_at = ? WHERE volume_tag = ?`, nextFileNumber, usedBytes, nextFileNumber, s.now().UnixNano(), tag)
		if err != nil {
			return fmt.Errorf("finish tape scan: %w", err)
		}
		if err := requireRow(res, "tape "+tag); err != nil {
			return err
		}
		// scan_tape measures uncompressed payload bytes; reset stored compressed
		// sizes on this tape so used_bytes and live_bytes remain in identical units.
		if _, err := tx.ExecContext(ctx, `UPDATE file_fragments SET compressed_size_bytes = 0
			WHERE volume_tag = ? AND compressed_size_bytes != 0`, tag); err != nil {
			return fmt.Errorf("reset scanned fragment compressed sizes: %w", err)
		}
		return recomputeLive(ctx, tx, []string{tag})
	})
}
