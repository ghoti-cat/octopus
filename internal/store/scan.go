package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/ghoti-cat/octopus/internal/tape"
)

// UpsertScannedFragment imports a fragment header read by scan_tape. Missing
// pools and files are created (files as stored); unassigned tapes join the
// header's pool at the end of pool_seq. A complete verified copy supersedes
// incomplete trial writes. FinishTapeScan records the physical end of data.
func (s *Store) UpsertScannedFragment(ctx context.Context, sf ScannedFragment) error {
	if sf.FileID == "" || !tape.IsDataVolumeTag(sf.VolumeTag) {
		return fmt.Errorf("%w: scanned fragment needs a file id and data volume tag", ErrInvalid)
	}
	if sf.SizeBytes == 0 && sf.TotalFileSize > 0 {
		return nil // ignore 0-byte orphan header left by ENOSPC on first block
	}
	key, err := NormalizeObjectKey(sf.ObjectKey)
	if err != nil {
		return err
	}
	return s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := s.now()
		poolID, err := ensureScannedPool(ctx, tx, sf, now.UnixNano())
		if err != nil {
			return err
		}
		if err := ensureScannedTape(ctx, tx, poolID, sf.VolumeTag, now.UnixNano()); err != nil {
			return err
		}
		live, err := ensureScannedFile(ctx, tx, poolID, key, sf, now)
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO file_fragments (file_id, fragment_index, volume_tag, tape_file_number, fragment_offset, size_bytes, fragment_sha256, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(file_id, fragment_offset) DO UPDATE SET
				fragment_index = excluded.fragment_index,
				volume_tag = excluded.volume_tag,
				tape_file_number = excluded.tape_file_number,
				size_bytes = excluded.size_bytes,
				compressed_size_bytes = 0,
				fragment_sha256 = excluded.fragment_sha256,
				created_at = excluded.created_at
			WHERE file_fragments.size_bytes = 0 AND excluded.size_bytes > 0`,
			sf.FileID, sf.FragmentIndex, sf.VolumeTag, sf.TapeFileNumber, sf.FragmentOffset, sf.SizeBytes, sf.FragmentSHA256, toNanos(now))
		if err != nil {
			return fmt.Errorf("insert scanned fragment: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil || n == 0 || !live {
			return err
		}
		if err := addLiveFragment(ctx, tx, sf.VolumeTag, sf.SizeBytes, 0); err != nil {
			return err
		}
		if sf.SizeBytes < sf.TotalFileSize {
			return discardOverlappingScan(ctx, tx, sf)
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

func ensureScannedPool(ctx context.Context, tx *sql.Tx, sf ScannedFragment, now int64) (string, error) {
	var id string
	err := tx.QueryRowContext(ctx, `SELECT id FROM pools WHERE name = ?`, sf.PoolName).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	return insertPool(ctx, tx, PoolInput{Name: sf.PoolName, Compression: sf.Compression}, now)
}

func ensureScannedTape(ctx context.Context, tx *sql.Tx, poolID, tag string, now int64) error {
	var currentID, currentName string
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(t.pool_id, ''), COALESCE(p.name, '')
		FROM tapes t LEFT JOIN pools p ON p.id = t.pool_id
		WHERE t.volume_tag = ?`, tag).Scan(&currentID, &currentName)
	if err != nil {
		return notFound(err, "tape "+tag)
	}
	switch currentID {
	case poolID:
		return nil
	case "":
		seq, err := nextPoolSeqTx(ctx, tx, poolID)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE tapes SET pool_id = ?, pool_seq = ?, updated_at = ? WHERE volume_tag = ?`,
			poolID, seq, now, tag)
		return err
	default:
		return fmt.Errorf("%w: tape %s belongs to pool %q", ErrConflict, tag, cmp.Or(currentName, currentID))
	}
}

// ensureScannedFile returns whether this fragment contributes to live data.
// Known file IDs keep their catalog status, including previously deleted versions.
func ensureScannedFile(ctx context.Context, tx *sql.Tx, poolID, key string, sf ScannedFragment, now time.Time) (bool, error) {
	meta, err := NormalizeMetadata(sf.Metadata)
	if err != nil {
		return false, err
	}
	var existingPool, status, digest, existingMeta, emptyTag string
	var size int64
	err = tx.QueryRowContext(ctx, `SELECT f.pool_id, f.status, f.size_bytes, f.sha256, f.metadata, COALESCE(ff.volume_tag, '')
		FROM files f LEFT JOIN file_fragments ff ON ff.file_id = f.id AND ff.fragment_offset = ? AND ff.size_bytes = 0
		WHERE f.id = ?`, sf.FragmentOffset, sf.FileID).Scan(&existingPool, &status, &size, &digest, &existingMeta, &emptyTag)
	if err == nil {
		return reconcileExistingScannedFile(ctx, tx, poolID, sf, meta, existingPool, status, digest, existingMeta, emptyTag, size)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	created := sf.CreatedAt
	if created.IsZero() {
		created = now
	}
	live, err := claimScannedKey(ctx, tx, poolID, key, sf, toNanos(created), toNanos(now))
	if err != nil {
		return false, err
	}
	status = FileStatusStored
	var deletedAt sql.NullInt64
	if !live {
		status = FileStatusDeleted
		deletedAt = sql.NullInt64{Int64: toNanos(now), Valid: true}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO files (id, pool_id, object_key, size_bytes, sha256, content_type, metadata, compression, status, created_at, stored_at, deleted_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, sf.FileID, poolID, key, sf.TotalFileSize, sf.FileSHA256,
		sf.ContentType, string(meta), boolInt(sf.Compression), status, toNanos(created), toNanos(now), deletedAt)
	if err != nil {
		return false, fmt.Errorf("insert scanned file: %w", err)
	}
	return live, nil
}

func reconcileExistingScannedFile(
	ctx context.Context,
	tx *sql.Tx,
	poolID string,
	sf ScannedFragment,
	meta []byte,
	existingPool, status, digest, existingMeta, emptyTag string,
	size int64,
) (bool, error) {
	if existingPool != poolID {
		return false, fmt.Errorf("%w: file %s belongs to another pool", ErrConflict, sf.FileID)
	}
	if status == FileStatusStored && (size != sf.TotalFileSize || digest != sf.FileSHA256) {
		return false, fmt.Errorf("%w: scanned size or SHA-256 differs for file %s", ErrConflict, sf.FileID)
	}
	if existingMeta == "" && len(meta) > 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE files SET metadata = ? WHERE id = ?`, string(meta), sf.FileID); err != nil {
			return false, fmt.Errorf("backfill scanned file metadata: %w", err)
		}
	}
	live := status == FileStatusStored || status == FileStatusArchiving
	if status == FileStatusStored && emptyTag == "" && sf.FileSHA256 != "" {
		return true, discardPartialScan(ctx, tx, sf)
	}
	if live && emptyTag != "" && sf.SizeBytes > 0 {
		// Replacing a legacy empty placement may move it to a different tape.
		_, err := tx.ExecContext(ctx, `UPDATE tapes SET live_fragments = live_fragments - 1 WHERE volume_tag = ?`, emptyTag)
		return live, err
	}
	return live, nil
}

// A file has at most one placement per offset. Follow exact boundaries from
// zero, even when an abandoned trial crosses a boundary of the final write.
const scannedCoverage = `WITH RECURSIVE coverage(pos) AS (
	SELECT 0 FROM files WHERE id = ?1 AND status = 'stored'
	UNION ALL
	SELECT pos + ff.size_bytes FROM coverage JOIN file_fragments ff
		ON ff.file_id = ?1 AND ff.fragment_offset = pos
	WHERE ff.size_bytes > 0 AND ff.size_bytes <= ?2 - pos
)`

// Keep all candidates until a chain reaches the end of the file. Removing
// trial rows changes live counters but leaves the physical bytes in use.
func discardOverlappingScan(ctx context.Context, tx *sql.Tx, sf ScannedFragment) error {
	tags, err := queryStrings(ctx, tx, scannedCoverage+`
		DELETE FROM file_fragments WHERE file_id = ?1
		AND EXISTS (SELECT 1 FROM coverage WHERE pos = ?2)
		AND fragment_offset NOT IN (SELECT pos FROM coverage WHERE pos < ?2)
		RETURNING volume_tag`, sf.FileID, sf.TotalFileSize)
	if err != nil {
		return fmt.Errorf("discard overlapping scan fragments: %w", err)
	}
	return recomputeLive(ctx, tx, tags)
}

// A verified whole copy replaces incomplete coverage. At a shared offset keep
// the longer prefix, regardless of which copy was written at the start of a tape.
func discardPartialScan(ctx context.Context, tx *sql.Tx, sf ScannedFragment) error {
	whole := sf.FragmentOffset == 0 && sf.SizeBytes == sf.TotalFileSize && sf.FragmentSHA256 == sf.FileSHA256
	if !whole && sf.SizeBytes >= sf.TotalFileSize {
		return nil
	}
	tags, err := queryStrings(ctx, tx, scannedCoverage+`
		DELETE FROM file_fragments WHERE file_id = ?1
		AND NOT EXISTS (SELECT 1 FROM coverage WHERE pos = ?2)
		AND (?3 OR (fragment_offset = ?4 AND size_bytes < ?5))
		RETURNING volume_tag`, sf.FileID, sf.TotalFileSize, whole, sf.FragmentOffset, sf.SizeBytes)
	if err != nil {
		return fmt.Errorf("replace partial scan fragments: %w", err)
	}
	return recomputeLive(ctx, tx, tags)
}

// claimScannedKey chooses one visible version regardless of tape scan order.
// For equal timestamps prefer the later physical file on the same tape, then
// use the file ID as a stable tie-breaker across different tapes.
func claimScannedKey(ctx context.Context, tx *sql.Tx, poolID, key string, sf ScannedFragment, created, now int64) (bool, error) {
	var id, status string
	var previous int64
	var position sql.NullInt64
	err := tx.QueryRowContext(ctx, `SELECT f.id, f.status, f.created_at,
		(SELECT MAX(CASE WHEN volume_tag = ? THEN tape_file_number END) FROM file_fragments WHERE file_id = f.id)
		FROM files f WHERE pool_id = ? AND object_key = ? AND status IN `+activeStatuses,
		sf.VolumeTag, poolID, key).Scan(&id, &status, &previous, &position)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	order := cmp.Compare(created, previous)
	if order == 0 && position.Valid {
		order = cmp.Compare(int64(sf.TapeFileNumber), position.Int64)
	}
	if status != FileStatusStored || cmp.Or(order, cmp.Compare(sf.FileID, id)) <= 0 {
		return false, nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE files SET status = 'deleted', deleted_at = ? WHERE id = ?`, now, id); err != nil {
		return false, err
	}
	// A superseded file can span already-scanned tapes. Deduct only its
	// fragments, avoiding a full pass over each tape for every replacement.
	_, err = tx.ExecContext(ctx, `UPDATE tapes SET live_bytes = live_bytes - old.stored,
			logical_live_bytes = logical_live_bytes - old.logical, live_fragments = live_fragments - old.fragments
		FROM (SELECT ff.volume_tag, SUM(`+effectiveFragBytes+`) AS stored, SUM(ff.size_bytes) AS logical, COUNT(*) AS fragments
			FROM file_fragments ff WHERE ff.file_id = ? GROUP BY ff.volume_tag) old
		WHERE tapes.volume_tag = old.volume_tag`, id)
	return true, err
}
