package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ghoti-cat/octopus/internal/tape"
	"github.com/google/uuid"
)

const (
	defaultListLimit = 100
	maxListLimit     = 1000
	maxObjectKeyLen  = 1024
	fragmentChunk    = 500
)

const fileSelect = `
SELECT f.id, f.pool_id, COALESCE(p.name, ''), f.object_key, f.size_bytes, f.sha256, f.content_type,
	f.compression, f.status, f.created_at, f.stored_at, f.deleted_at
FROM files f LEFT JOIN pools p ON p.id = f.pool_id`

// NormalizeObjectKey trims leading slashes, collapses repeated slashes, and
// rejects empty keys, folder keys ending in "/", "." or ".." segments, and
// control characters.
func NormalizeObjectKey(key string) (string, error) {
	if strings.HasSuffix(key, "/") {
		return "", fmt.Errorf("%w: object key %q must not end with /", ErrInvalid, key)
	}
	segs, err := cleanSegments(key)
	if err != nil {
		return "", err
	}
	if len(segs) == 0 {
		return "", fmt.Errorf("%w: object key is empty", ErrInvalid)
	}
	out := strings.Join(segs, "/")
	if len(out) > maxObjectKeyLen {
		return "", fmt.Errorf("%w: object key longer than %d bytes", ErrInvalid, maxObjectKeyLen)
	}
	return out, nil
}

// normalizePrefix returns a cleaned folder prefix ending in "/" (or "").
func normalizePrefix(prefix string) (string, error) {
	segs, err := cleanSegments(prefix)
	if err != nil || len(segs) == 0 {
		return "", err
	}
	return strings.Join(segs, "/") + "/", nil
}

func cleanSegments(p string) ([]string, error) {
	if !utf8.ValidString(p) || strings.ContainsFunc(p, unicode.IsControl) {
		return nil, fmt.Errorf("%w: path %q contains invalid characters", ErrInvalid, p)
	}
	var segs []string
	for seg := range strings.SplitSeq(p, "/") {
		switch seg {
		case "":
			continue
		case ".", "..":
			return nil, fmt.Errorf("%w: path %q must not contain . or .. segments", ErrInvalid, p)
		}
		segs = append(segs, seg)
	}
	return segs, nil
}

// fragmentRow is a fragment plus the state of the tape holding it.
type fragmentRow struct {
	FileFragment
	location string
	status   string
}

func queryFiles(ctx context.Context, q querier, where string, args ...any) ([]FileRecord, error) {
	files, err := queryAll(ctx, q, func(rows *sql.Rows) (FileRecord, error) {
		var f FileRecord
		var created int64
		var stored, deleted sql.NullInt64
		if err := rows.Scan(&f.ID, &f.PoolID, &f.PoolName, &f.ObjectKey, &f.SizeBytes, &f.SHA256, &f.ContentType,
			&f.Compression, &f.Status, &created, &stored, &deleted); err != nil {
			return FileRecord{}, err
		}
		f.CreatedAt = fromNanos(created)
		f.StoredAt = fromNullNanos(stored)
		f.DeletedAt = fromNullNanos(deleted)
		return f, nil
	}, fileSelect+" "+where, args...)
	if err != nil {
		return nil, err
	}
	if err := attachFragments(ctx, q, files); err != nil {
		return nil, err
	}
	return files, nil
}

func getFile(ctx context.Context, q querier, id string) (FileRecord, error) {
	files, err := queryFiles(ctx, q, `WHERE f.id = ?`, id)
	if err != nil {
		return FileRecord{}, err
	}
	if len(files) == 0 {
		return FileRecord{}, fmt.Errorf("file %s: %w", id, ErrNotFound)
	}
	return files[0], nil
}

// attachFragments loads fragments for files and computes availability.
func attachFragments(ctx context.Context, q querier, files []FileRecord) error {
	byFile := map[string][]fragmentRow{}
	for chunk := range slices.Chunk(files, fragmentChunk) {
		ids := make([]string, len(chunk))
		for i, f := range chunk {
			ids[i] = f.ID
		}
		if err := loadFragments(ctx, q, ids, byFile); err != nil {
			return err
		}
	}
	for i := range files {
		applyFragments(&files[i], byFile[files[i].ID])
	}
	return nil
}

func loadFragments(ctx context.Context, q querier, ids []string, byFile map[string][]fragmentRow) error {
	clause, args := inClause("ff.file_id", ids)
	rows, err := q.QueryContext(ctx, `SELECT ff.id, ff.file_id, ff.fragment_index, ff.volume_tag, ff.tape_file_number,
			ff.fragment_offset, ff.size_bytes, ff.compressed_size_bytes, ff.fragment_sha256, ff.created_at,
			COALESCE(t.location_type, 'offline'), COALESCE(t.status, '')
		FROM file_fragments ff LEFT JOIN tapes t ON t.volume_tag = ff.volume_tag
		WHERE `+clause+` ORDER BY ff.file_id, ff.fragment_offset`, args...)
	if err != nil {
		return err
	}
	defer closeQuietly(rows)
	for rows.Next() {
		var r fragmentRow
		var created int64
		if err := rows.Scan(&r.ID, &r.FileID, &r.FragmentIndex, &r.VolumeTag, &r.TapeFileNumber, &r.FragmentOffset,
			&r.SizeBytes, &r.CompressedSizeBytes, &r.FragmentSHA256, &created, &r.location, &r.status); err != nil {
			return err
		}
		r.resolveCompressionSize()
		r.CreatedAt = fromNanos(created)
		byFile[r.FileID] = append(byFile[r.FileID], r)
	}
	return rows.Err()
}

// applyFragments fills fragment fields and the dynamic availability of f.
func applyFragments(f *FileRecord, frags []fragmentRow) {
	f.Fragments = make([]FileFragment, 0, len(frags))
	f.VolumeTags = []string{}
	f.MissingVolumes = []string{}
	damaged := false
	var next, storedTotal int64
	contiguous := true
	measured := f.SizeBytes > 0
	for _, r := range frags {
		f.Fragments = append(f.Fragments, r.FileFragment)
		f.VolumeTags = appendUnique(f.VolumeTags, r.VolumeTag)
		contiguous = contiguous && r.FragmentOffset == next
		measured = measured && (r.SizeBytes == 0 || r.CompressionMeasured)
		next = r.FragmentOffset + r.SizeBytes
		storedTotal += r.CompressedSizeBytes
		bad := r.location == LocationOffline || r.status == TapeStatusDamaged
		if bad {
			f.MissingVolumes = appendUnique(f.MissingVolumes, r.VolumeTag)
		}
		damaged = damaged || r.status == TapeStatusDamaged
	}
	complete := contiguous && next == f.SizeBytes
	f.CompressionMeasured = complete && measured
	f.FragmentCount = len(frags)
	if len(frags) > 0 {
		f.StoredSizeBytes = storedTotal
	} else {
		f.StoredSizeBytes = f.SizeBytes
	}
	switch {
	case f.Status != FileStatusStored:
		f.UnavailableReason = ReasonNotStored
	case damaged:
		f.UnavailableReason = ReasonDamagedTape
	case len(f.MissingVolumes) > 0:
		f.UnavailableReason = ReasonMissingTape
	case !complete:
		f.UnavailableReason = ReasonMissingFragments
	default:
		f.Available = true
	}
}

func hasActiveFile(ctx context.Context, q querier, poolID, key string) (bool, error) {
	var n int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM files WHERE pool_id = ? AND object_key = ? AND status IN `+activeStatuses, poolID, key).Scan(&n); err != nil {
		return false, fmt.Errorf("check active file: %w", err)
	}
	return n > 0, nil
}

// HasActiveFile reports whether an active (staging, archiving, or stored) file
// with objectKey already exists in poolID (id or name).
func (s *Store) HasActiveFile(ctx context.Context, poolID, objectKey string) (bool, error) {
	key, err := NormalizeObjectKey(objectKey)
	if err != nil {
		return false, err
	}
	pool, err := getPool(ctx, s.db, poolID)
	if err != nil {
		return false, err
	}
	return hasActiveFile(ctx, s.db, pool.ID, key)
}

func activeFileConflictErr(key, poolName string) error {
	return fmt.Errorf("%w: file %q already exists in pool %q; delete it before uploading again", ErrConflict, key, poolName)
}

// CheckUploadTarget resolves poolID (id or name), normalizes objectKey, and
// verifies no active (staging, archiving, or stored) file with that key exists.
func (s *Store) CheckUploadTarget(ctx context.Context, poolID, objectKey string) (Pool, string, error) {
	pool, err := getPool(ctx, s.db, poolID)
	if err != nil {
		return Pool{}, "", err
	}
	key, err := NormalizeObjectKey(objectKey)
	if err != nil {
		return Pool{}, "", err
	}
	exists, err := hasActiveFile(ctx, s.db, pool.ID, key)
	if err != nil {
		return Pool{}, "", err
	}
	if exists {
		return Pool{}, "", activeFileConflictErr(key, pool.Name)
	}
	return pool, key, nil
}

// CreateFile inserts a file record in "staging" status. PoolID (id or
// name), ObjectKey, SizeBytes, SHA256, ContentType, and Compression are taken
// from in; ID and CreatedAt are generated unless set. Creating a duplicate
// active (staging, archiving, or stored) key in the same pool fails with
// ErrConflict.
func (s *Store) CreateFile(ctx context.Context, in FileRecord) (FileRecord, error) {
	key, err := NormalizeObjectKey(in.ObjectKey)
	if err != nil {
		return FileRecord{}, err
	}
	var out FileRecord
	err = s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		pool, err := getPool(ctx, tx, in.PoolID)
		if err != nil {
			return err
		}
		if exists, err := hasActiveFile(ctx, tx, pool.ID, key); err != nil {
			return err
		} else if exists {
			return activeFileConflictErr(key, pool.Name)
		}
		id := in.ID
		if id == "" {
			id = uuid.NewString()
		}
		created := in.CreatedAt
		if created.IsZero() {
			created = s.now()
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO files (id, pool_id, object_key, size_bytes, sha256, content_type, compression, status, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, 'staging', ?)`,
			id, pool.ID, key, in.SizeBytes, in.SHA256, in.ContentType, boolInt(in.Compression), toNanos(created))
		if err != nil {
			return fmt.Errorf("insert file: %w", err)
		}
		out, err = getFile(ctx, tx, id)
		return err
	})
	return out, err
}

// GetFile returns a file with fragments and availability.
func (s *Store) GetFile(ctx context.Context, id string) (FileRecord, error) {
	return getFile(ctx, s.db, id)
}

// SetFileSHA256 updates the SHA-256 digest of a file record.
func (s *Store) SetFileSHA256(ctx context.Context, id, sha256Hex string) error {
	return s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE files SET sha256 = ? WHERE id = ?`, sha256Hex, id)
		if err != nil {
			return fmt.Errorf("set file sha256: %w", err)
		}
		return requireRow(res, "file "+id)
	})
}

// SetFileStatus moves a file to staging, archiving, failed, or stored
// (delegating to MarkFileStored). Use SoftDeleteFile to delete files.
func (s *Store) SetFileStatus(ctx context.Context, id, status string) error {
	switch status {
	case FileStatusStored:
		return s.MarkFileStored(ctx, id)
	case FileStatusStaging, FileStatusArchiving, FileStatusFailed:
	default:
		return fmt.Errorf("%w: file status %q", ErrInvalid, status)
	}
	return s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE files SET status = ? WHERE id = ?`, status, id)
		if err != nil {
			return fmt.Errorf("set file status: %w", err)
		}
		if err := requireRow(res, "file "+id); err != nil {
			return err
		}
		tags, err := fileTapes(ctx, tx, `?`, id)
		if err != nil {
			return err
		}
		return recomputeLive(ctx, tx, tags)
	})
}

// DiscardArchiveFragments releases the unfinished archive's tapes for FIFO
// recycling. Their physical usage stays unchanged until the next BOT write.
func (s *Store) DiscardArchiveFragments(ctx context.Context, id string) error {
	return s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		tags, err := fileTapes(ctx, tx, `SELECT id FROM files WHERE id = ? AND status = 'archiving'`, id)
		if err != nil {
			return err
		}
		if len(tags) == 0 {
			return fmt.Errorf("%w: no in-progress fragments for file %s", ErrConflict, id)
		}
		return discardFragments(ctx, tx, id, tags)
	})
}

func discardFragments(ctx context.Context, tx *sql.Tx, id string, tags []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM file_fragments WHERE file_id = ?`, id); err != nil {
		return fmt.Errorf("discard incomplete archive fragments: %w", err)
	}
	return recomputeLive(ctx, tx, tags)
}

// MarkFileStored keeps the live counters already recorded during archiving.
func (s *Store) MarkFileStored(ctx context.Context, id string) error {
	return s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var previous string
		if err := tx.QueryRowContext(ctx, `SELECT status FROM files WHERE id = ?`, id).Scan(&previous); err != nil {
			return notFound(err, "file "+id)
		}
		now := s.now().UnixNano()
		if _, err := tx.ExecContext(ctx, `UPDATE files SET status = 'stored', stored_at = ?, deleted_at = NULL WHERE id = ?`, now, id); err != nil {
			return fmt.Errorf("mark file stored: %w", err)
		}
		if previous == FileStatusArchiving || previous == FileStatusStored {
			return nil
		}
		tags, err := fileTapes(ctx, tx, `?`, id)
		if err != nil {
			return err
		}
		return recomputeLive(ctx, tx, tags)
	})
}

// FailOrphanedFiles marks files left in staging or archiving without a queued
// archive task as failed and recomputes live bytes on any tapes holding their
// partial fragments.
func (s *Store) FailOrphanedFiles(ctx context.Context) (int, error) {
	var n int
	err := s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		const cond = `status IN ('staging','archiving') AND NOT EXISTS (
			SELECT 1 FROM tasks t WHERE t.file_id = files.id AND t.type = 'archive' AND t.status = 'queued'
		)`
		tags, err := fileTapes(ctx, tx, `SELECT id FROM files WHERE `+cond)
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `UPDATE files SET status = 'failed' WHERE `+cond)
		if err != nil {
			return fmt.Errorf("fail orphaned files: %w", err)
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return err
		}
		n = int(affected)
		return recomputeLive(ctx, tx, tags)
	})
	return n, err
}

// markDead sets stored and failed files matching cond to deleted or evicted
// and recomputes live bytes of their tapes. Tape used bytes are untouched.
func markDead(ctx context.Context, tx *sql.Tx, status string, now int64, cond string, args ...any) (int, error) {
	cond = `(` + cond + `) AND status IN ('stored','failed')`
	tags, err := fileTapes(ctx, tx, `SELECT id FROM files WHERE `+cond, args...)
	if err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `UPDATE files SET status = ?, deleted_at = ? WHERE `+cond, append([]any{status, now}, args...)...)
	if err != nil {
		return 0, fmt.Errorf("mark files %s: %w", status, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	return int(n), recomputeLive(ctx, tx, tags)
}

// AddFragment records a newly written fragment. A zero CompressedSizeBytes
// means no measurement is available, so tape counters use the logical size.
func (s *Store) AddFragment(ctx context.Context, frag FileFragment) (FileFragment, error) {
	err := s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		f, err := getFile(ctx, tx, frag.FileID)
		if err != nil {
			return err
		}
		if err := checkFragmentTape(ctx, tx, f.PoolID, frag.VolumeTag); err != nil {
			return err
		}
		frag.CreatedAt = s.now()
		frag.ID, err = insertFragment(ctx, tx, frag)
		if err != nil {
			return err
		}
		if f.Status == FileStatusArchiving || f.Status == FileStatusStored {
			return addLiveFragment(ctx, tx, frag.VolumeTag, frag.SizeBytes, frag.CompressedSizeBytes)
		}
		return nil
	})
	frag.resolveCompressionSize()
	return frag, err
}

func checkFragmentTape(ctx context.Context, q querier, poolID, tag string) error {
	t, err := getTape(ctx, q, tag)
	if err != nil {
		return err
	}
	if t.PoolID != poolID {
		return fmt.Errorf("%w: tape %s is not in the file's pool", ErrConflict, tag)
	}
	return nil
}

// Retain measurement provenance before applying the numeric API fallback.
func (f *FileFragment) resolveCompressionSize() {
	f.CompressionMeasured = f.CompressedSizeBytes > 0
	f.CompressedSizeBytes = effectiveFragmentBytes(f.SizeBytes, f.CompressedSizeBytes)
}

func effectiveFragmentBytes(sizeBytes, compressedSizeBytes int64) int64 {
	if compressedSizeBytes > 0 {
		return compressedSizeBytes
	}
	return sizeBytes
}

func advanceTapeCounters(ctx context.Context, tx *sql.Tx, volumeTag string, effectiveBytes int64, tapeFileNumber int, now int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE tapes SET used_bytes = used_bytes + ?, next_file_number = MAX(next_file_number, ?),
		status = CASE WHEN status = 'blank' THEN 'writable' ELSE status END, updated_at = ? WHERE volume_tag = ?`,
		effectiveBytes+FragmentOverheadBytes, tapeFileNumber+1, now, volumeTag)
	if err != nil {
		return fmt.Errorf("update tape counters: %w", err)
	}
	return nil
}

func insertFragment(ctx context.Context, tx *sql.Tx, frag FileFragment) (int64, error) {
	if frag.SizeBytes < 0 || frag.FragmentOffset < 0 || frag.TapeFileNumber < 0 {
		return 0, fmt.Errorf("%w: negative fragment size, offset, or file number", ErrInvalid)
	}
	effectiveBytes := effectiveFragmentBytes(frag.SizeBytes, frag.CompressedSizeBytes)
	res, err := tx.ExecContext(ctx, `INSERT INTO file_fragments (file_id, fragment_index, volume_tag, tape_file_number, fragment_offset, size_bytes, compressed_size_bytes, fragment_sha256, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, frag.FileID, frag.FragmentIndex, frag.VolumeTag, frag.TapeFileNumber,
		frag.FragmentOffset, frag.SizeBytes, frag.CompressedSizeBytes, frag.FragmentSHA256, toNanos(frag.CreatedAt))
	if err != nil {
		return 0, fmt.Errorf("insert fragment: %w", err)
	}
	if err := advanceTapeCounters(ctx, tx, frag.VolumeTag, effectiveBytes, frag.TapeFileNumber, toNanos(frag.CreatedAt)); err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ListPoolFiles lists files in a pool. With Delimiter "/" and no Query it
// returns the direct child folders and files of Prefix; otherwise it returns
// matching files recursively under Prefix. Deleted and evicted files are
// hidden unless IncludeDeleted is set. Total counts the matching files.
func (s *Store) ListPoolFiles(ctx context.Context, p FileListParams) (FileListResult, error) {
	if p.Delimiter != "" && p.Delimiter != "/" {
		return FileListResult{}, fmt.Errorf("%w: delimiter must be empty or /", ErrInvalid)
	}
	prefix, err := normalizePrefix(p.Prefix)
	if err != nil {
		return FileListResult{}, err
	}
	pool, err := getPool(ctx, s.db, p.PoolID)
	if err != nil {
		return FileListResult{}, err
	}
	res := FileListResult{Prefix: prefix, Folders: []FolderEntry{}, Files: []FileRecord{}}
	where := `WHERE f.pool_id = ?`
	args := []any{pool.ID}
	if prefix != "" {
		// Normalized prefixes end in '/'. Its binary successor is '0'.
		where += ` AND f.object_key >= ? AND f.object_key < ?`
		args = append(args, prefix, strings.TrimSuffix(prefix, "/")+"0")
	}
	if !p.IncludeDeleted {
		where += ` AND f.status NOT IN ('deleted','evicted')`
	}
	if p.Query != "" {
		where += ` AND instr(lower(f.object_key), lower(?)) > 0`
		args = append(args, p.Query)
		err = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM files f `+where, args...).Scan(&res.Total)
	} else {
		count := "file_count"
		if p.Delimiter == "/" {
			res.Folders, err = listFolders(ctx, s.db, pool.ID, prefix, p.IncludeDeleted)
			if err != nil {
				return FileListResult{}, err
			}
			count = "direct_count"
			where += ` AND length(f.object_key) - length(replace(f.object_key, '/', '')) = ?`
			args = append(args, strings.Count(prefix, "/"))
		}
		totals := `SELECT COALESCE(SUM(` + count + `), 0) FROM folder_stats WHERE pool_id = ? AND prefix = ?`
		if !p.IncludeDeleted {
			totals += ` AND hidden = 0`
		}
		err = s.db.QueryRowContext(ctx, totals, pool.ID, prefix).Scan(&res.Total)
	}
	if err != nil {
		return FileListResult{}, err
	}
	if res.Total <= max(0, p.Offset) {
		return res, nil
	}
	limit := p.Limit
	if limit <= 0 {
		limit = defaultListLimit
	}
	limit = min(limit, maxListLimit)
	res.Files, err = queryFiles(ctx, s.db, where+` ORDER BY f.object_key, f.created_at DESC LIMIT ? OFFSET ?`,
		append(args, limit, max(0, p.Offset))...)
	return res, err
}

// SoftDeleteFile marks a stored or failed file deleted and lowers live_bytes
// on its tapes; used_bytes and next_file_number stay untouched (no tape I/O).
// Deleting an already deleted or evicted file is a no-op; staging and
// archiving files cannot be deleted (ErrConflict).
func (s *Store) SoftDeleteFile(ctx context.Context, poolID, fileID string) error {
	if strings.TrimSpace(fileID) == "" {
		return fmt.Errorf("file %s: %w", fileID, ErrNotFound)
	}
	_, err := s.SoftDeleteBatch(ctx, poolID, []string{fileID}, nil)
	return err
}

// SoftDeletePrefix soft-deletes every stored or failed file under the folder
// prefix and returns how many were deleted. An empty prefix is rejected.
func (s *Store) SoftDeletePrefix(ctx context.Context, poolID, prefix string) (int, error) {
	return s.SoftDeleteBatch(ctx, poolID, nil, []string{prefix})
}

func normalizeBatchPrefixes(prefixes []string) ([]string, error) {
	out := make([]string, 0, len(prefixes))
	for _, raw := range prefixes {
		norm, err := normalizePrefix(raw)
		if err != nil {
			return nil, err
		}
		if norm == "" {
			return nil, fmt.Errorf("%w: prefix is required", ErrInvalid)
		}
		out = appendUnique(out, norm)
	}
	return out, nil
}

func validateBatchFileIDs(ctx context.Context, q querier, pool Pool, fileIDs []string) ([]string, error) {
	explicitIDs := make([]string, 0, len(fileIDs))
	seen := make(map[string]bool, len(fileIDs))
	for _, raw := range fileIDs {
		fid := strings.TrimSpace(raw)
		if fid == "" {
			return nil, fmt.Errorf("%w: file_id is empty", ErrInvalid)
		}
		if seen[fid] {
			continue
		}
		seen[fid] = true
		f, err := getFile(ctx, q, fid)
		if err != nil {
			return nil, err
		}
		if f.PoolID != pool.ID {
			return nil, fmt.Errorf("file %s in pool %q: %w", fid, pool.Name, ErrNotFound)
		}
		switch f.Status {
		case FileStatusStaging, FileStatusArchiving:
			return nil, fmt.Errorf("%w: file %s is still %s", ErrConflict, fid, f.Status)
		case FileStatusDeleted, FileStatusEvicted:
			continue
		}
		explicitIDs = append(explicitIDs, f.ID)
	}
	return explicitIDs, nil
}

// SoftDeleteBatch atomically soft-deletes explicit fileIDs and all files under
// prefixes within poolID, counting each file at most once and recomputing live
// bytes on affected tapes. Explicit fileIDs that are missing, belong to another
// pool, or are in staging/archiving status fail the transaction.
func (s *Store) SoftDeleteBatch(ctx context.Context, poolID string, fileIDs, prefixes []string) (int, error) {
	if len(fileIDs) == 0 && len(prefixes) == 0 {
		return 0, fmt.Errorf("%w: at least one file_id or prefix is required", ErrInvalid)
	}
	normPrefixes, err := normalizeBatchPrefixes(prefixes)
	if err != nil {
		return 0, err
	}
	var n int
	err = s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		pool, err := getPool(ctx, tx, poolID)
		if err != nil {
			return err
		}
		explicitIDs, err := validateBatchFileIDs(ctx, tx, pool, fileIDs)
		if err != nil {
			return err
		}
		var parts []string
		var args []any
		if len(explicitIDs) > 0 {
			clause, inArgs := inClause("id", explicitIDs)
			parts = append(parts, clause)
			args = append(args, inArgs...)
		}
		for _, norm := range normPrefixes {
			parts = append(parts, `substr(object_key, 1, ?) = ?`)
			args = append(args, utf8.RuneCountInString(norm), norm)
		}
		if len(parts) == 0 {
			return nil
		}
		cond := `pool_id = ? AND (` + strings.Join(parts, ` OR `) + `)`
		n, err = markDead(ctx, tx, FileStatusDeleted, s.now().UnixNano(), cond, append([]any{pool.ID}, args...)...)
		return err
	})
	return n, err
}

// PreviewEviction returns the current FIFO candidate without changing the catalog.
// Pass its volume tag as ExpectedVolumeTag when committing the eviction.
func (s *Store) PreviewEviction(ctx context.Context, poolID string, opts EvictOptions) (Tape, error) {
	var t Tape
	err := s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		pool, err := getPool(ctx, tx, poolID)
		if err != nil {
			return err
		}
		first, err := selectEviction(ctx, tx, pool.ID, opts)
		if err != nil {
			return err
		}
		t, err = getTape(ctx, tx, first.tag)
		return err
	})
	return t, err
}

// EvictOldestFilesUntilTapeEmpty evicts the pool's oldest stored files
// (created_at ASC, id ASC) until an eligible, present, healthy tape has
// no live files, then resets that tape to blank at the end of pool_seq without
// any tape I/O. It returns the reset tape and the evicted files.
func (s *Store) EvictOldestFilesUntilTapeEmpty(ctx context.Context, poolID string, opts ...EvictOptions) (Tape, []FileRecord, error) {
	var opt EvictOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	var tape Tape
	evicted := []FileRecord{}
	err := s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		pool, err := getPool(ctx, tx, poolID)
		if err != nil {
			return err
		}
		tag, err := evictUntilEmpty(ctx, tx, pool.ID, s.now().UnixNano(), opt, &evicted)
		if err != nil {
			return err
		}
		if err := resetTapeBlank(ctx, tx, tag, true, s.now().UnixNano()); err != nil {
			return err
		}
		tape, err = getTape(ctx, tx, tag)
		return err
	})
	return tape, evicted, err
}

type evictionCandidate struct {
	tag        string
	capacity   int64
	maxCreated sql.NullInt64
	maxID      sql.NullString
}

func evictionCandidates(ctx context.Context, tx *sql.Tx, poolID string, opts EvictOptions) ([]evictionCandidate, error) {
	if opts.RestrictMedia && len(opts.CompatibleMedia) == 0 {
		return nil, fmt.Errorf("%w: no compatible drive available to recycle a tape", ErrNoEvictableTape)
	}
	conds := []string{
		`t.pool_id = ?`,
		`t.location_type != 'offline'`,
		`NOT EXISTS (SELECT 1 FROM file_fragments ff JOIN files f ON f.id = ff.file_id
			WHERE ff.volume_tag = t.volume_tag AND f.status IN ('staging','archiving'))`,
	}
	args := []any{poolID}
	status := `t.status = 'full'`
	if len(opts.RecycleWritable) > 0 {
		clause, inArgs := inClause("t.volume_tag", opts.RecycleWritable)
		status = "(" + status + " OR (t.status = 'writable' AND " + clause + "))"
		args = append(args, inArgs...)
	}
	conds = append(conds, status)
	if opts.RestrictMedia {
		upper := make([]string, len(opts.CompatibleMedia))
		for i, m := range opts.CompatibleMedia {
			upper[i] = strings.ToUpper(m)
		}
		clause, inArgs := inClause("UPPER(t.media_type)", upper)
		conds = append(conds, clause)
		args = append(args, inArgs...)
	}
	if len(opts.ProtectedTapes) > 0 {
		clause, inArgs := inClause("t.volume_tag NOT", opts.ProtectedTapes)
		conds = append(conds, clause)
		args = append(args, inArgs...)
	}

	query := `SELECT t.volume_tag, t.capacity_bytes, newest.created_at, newest.id
		FROM tapes t
		LEFT JOIN (
			SELECT ff.volume_tag, f.created_at, f.id,
				ROW_NUMBER() OVER (PARTITION BY ff.volume_tag ORDER BY f.created_at DESC, f.id DESC) AS rn
			FROM file_fragments ff
			JOIN files f ON f.id = ff.file_id
			WHERE f.pool_id = ? AND f.status = 'stored'
		) newest ON newest.volume_tag = t.volume_tag AND newest.rn = 1
		WHERE ` + strings.Join(conds, " AND ") + `
		ORDER BY (newest.created_at IS NOT NULL) ASC, newest.created_at ASC, newest.id ASC, t.pool_seq ASC, t.volume_tag ASC`
	return queryAll(ctx, tx, func(rows *sql.Rows) (evictionCandidate, error) {
		var c evictionCandidate
		err := rows.Scan(&c.tag, &c.capacity, &c.maxCreated, &c.maxID)
		return c, err
	}, query, append([]any{poolID}, args...)...)
}

func selectEviction(ctx context.Context, tx *sql.Tx, poolID string, opts EvictOptions) (evictionCandidate, error) {
	candidates, err := evictionCandidates(ctx, tx, poolID, opts)
	if err != nil {
		return evictionCandidate{}, fmt.Errorf("select evictable tapes: %w", err)
	}
	if len(candidates) == 0 {
		return evictionCandidate{}, fmt.Errorf("%w: no eligible online healthy tape to recycle", ErrNoEvictableTape)
	}
	first := candidates[0]
	if opts.ExpectedVolumeTag != "" && first.tag != opts.ExpectedVolumeTag {
		return evictionCandidate{}, fmt.Errorf("%w: FIFO candidate changed from %s to %s", ErrConflict, opts.ExpectedVolumeTag, first.tag)
	}
	if !first.maxCreated.Valid || opts.RemainingBytes == 0 {
		return first, nil
	}
	if opts.RemainingBytes < 0 || opts.BlockSize <= 0 {
		return evictionCandidate{}, fmt.Errorf("%w: invalid remaining bytes or block size", ErrInvalid)
	}
	// Only the last fragment may end with a short block. Every preceding
	// cartridge must fit at least one whole block after its header.
	remaining := opts.RemainingBytes
	for _, c := range candidates {
		payload := c.capacity - FragmentOverheadBytes
		if remaining <= payload {
			return first, nil
		}
		if payload < opts.BlockSize {
			break
		}
		remaining -= payload / opts.BlockSize * opts.BlockSize
	}
	return evictionCandidate{}, fmt.Errorf("%w: %d remaining bytes exceed native FIFO capacity", ErrNoEvictableTape, opts.RemainingBytes)
}

func evictUntilEmpty(ctx context.Context, tx *sql.Tx, poolID string, now int64, opts EvictOptions, evicted *[]FileRecord) (string, error) {
	first, err := selectEviction(ctx, tx, poolID, opts)
	if err != nil {
		return "", err
	}
	if !first.maxCreated.Valid {
		return first.tag, nil
	}
	cutoffCond := `pool_id = ? AND status = 'stored' AND (created_at < ? OR (created_at = ? AND id <= ?))`
	cutoffArgs := []any{poolID, first.maxCreated.Int64, first.maxCreated.Int64, first.maxID.String}
	files, err := queryFiles(ctx, tx, `WHERE f.pool_id = ? AND f.status = 'stored' AND (f.created_at < ? OR (f.created_at = ? AND f.id <= ?)) ORDER BY f.created_at, f.id`, cutoffArgs...)
	if err != nil {
		return "", err
	}
	if _, err := markDead(ctx, tx, FileStatusEvicted, now, cutoffCond, cutoffArgs...); err != nil {
		return "", err
	}
	evictedAt := fromNanos(now)
	for i := range files {
		files[i].Status = FileStatusEvicted
		files[i].Available = false
		files[i].UnavailableReason = ReasonNotStored
		files[i].DeletedAt = new(evictedAt)
	}
	*evicted = append(*evicted, files...)
	return first.tag, nil
}

// ListLiveFragmentsOnTape returns fragments of stored files on the tape in
// tape_file_number order, each with its file metadata.
func (s *Store) ListLiveFragmentsOnTape(ctx context.Context, tag string) ([]LiveFragment, error) {
	files, err := queryFiles(ctx, s.db, `WHERE f.status = 'stored' AND f.id IN (SELECT file_id FROM file_fragments WHERE volume_tag = ?)`, tag)
	if err != nil {
		return nil, err
	}
	out := []LiveFragment{}
	for _, f := range files {
		for _, frag := range f.Fragments {
			if frag.VolumeTag == tag {
				out = append(out, LiveFragment{Fragment: frag, File: f})
			}
		}
	}
	slices.SortFunc(out, func(a, b LiveFragment) int {
		return cmp.Compare(a.Fragment.TapeFileNumber, b.Fragment.TapeFileNumber)
	})
	return out, nil
}

// RelocateFragment replaces a stored file's fragment with one or more new
// placements written contiguously from the original offset (several when the
// copy spanned tapes on ENOSPC). Placements keep the original fragment_index;
// destination tape counters advance as in AddFragment. The source tape's
// used_bytes and next_file_number are untouched.
func (s *Store) RelocateFragment(ctx context.Context, fragmentID int64, placements []FragmentPlacement) error {
	return s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var src FileFragment
		err := tx.QueryRowContext(ctx, `SELECT file_id, fragment_index, volume_tag, fragment_offset, size_bytes FROM file_fragments WHERE id = ?`,
			fragmentID).Scan(&src.FileID, &src.FragmentIndex, &src.VolumeTag, &src.FragmentOffset, &src.SizeBytes)
		if err != nil {
			return notFound(err, fmt.Sprintf("fragment %d", fragmentID))
		}
		f, err := getFile(ctx, tx, src.FileID)
		if err != nil {
			return err
		}
		dead := f.Status == FileStatusDeleted || f.Status == FileStatusEvicted
		if f.Status != FileStatusStored && !dead {
			return fmt.Errorf("%w: file %s is %s", ErrConflict, f.ID, f.Status)
		}
		if err := checkPlacements(ctx, tx, f.PoolID, src.SizeBytes, placements); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM file_fragments WHERE id = ?`, fragmentID); err != nil {
			return fmt.Errorf("delete fragment: %w", err)
		}
		tags := []string{src.VolumeTag}
		now := s.now()
		if dead {
			// File was soft-deleted or evicted mid-copy: the bytes were already
			// physically written to the destination tape(s), so still advance
			// destination counters while dropping the source fragment.
			for _, pl := range placements {
				eff := effectiveFragmentBytes(pl.SizeBytes, pl.CompressedSizeBytes)
				if err := advanceTapeCounters(ctx, tx, pl.VolumeTag, eff, pl.TapeFileNumber, toNanos(now)); err != nil {
					return err
				}
				tags = append(tags, pl.VolumeTag)
			}
			return recomputeLive(ctx, tx, slices.Compact(slices.Sorted(slices.Values(tags))))
		}
		offset := src.FragmentOffset
		for _, pl := range placements {
			frag := FileFragment{FileID: src.FileID, FragmentIndex: src.FragmentIndex, VolumeTag: pl.VolumeTag,
				TapeFileNumber: pl.TapeFileNumber, FragmentOffset: offset, SizeBytes: pl.SizeBytes,
				CompressedSizeBytes: pl.CompressedSizeBytes, FragmentSHA256: pl.FragmentSHA256, CreatedAt: now}
			if _, err := insertFragment(ctx, tx, frag); err != nil {
				return err
			}
			offset += pl.SizeBytes
			tags = append(tags, pl.VolumeTag)
		}
		return recomputeLive(ctx, tx, slices.Compact(slices.Sorted(slices.Values(tags))))
	})
}

func checkPlacements(ctx context.Context, q querier, poolID string, size int64, placements []FragmentPlacement) error {
	if len(placements) == 0 {
		return fmt.Errorf("%w: at least one placement is required", ErrInvalid)
	}
	var total int64
	for _, pl := range placements {
		if err := checkFragmentTape(ctx, q, poolID, pl.VolumeTag); err != nil {
			return err
		}
		total += pl.SizeBytes
	}
	if total != size {
		return fmt.Errorf("%w: placements cover %d bytes, fragment has %d", ErrInvalid, total, size)
	}
	return nil
}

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
	var current string
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(pool_id, '') FROM tapes WHERE volume_tag = ?`, tag).Scan(&current)
	if err != nil {
		return notFound(err, "tape "+tag)
	}
	switch current {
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
		return fmt.Errorf("%w: tape %s belongs to pool %q", ErrConflict, tag, current)
	}
}

// ensureScannedFile returns whether this fragment contributes to live data.
// Known file IDs keep their catalog status, including previously deleted versions.
func ensureScannedFile(ctx context.Context, tx *sql.Tx, poolID, key string, sf ScannedFragment, now time.Time) (bool, error) {
	var existingPool, status, digest, emptyTag string
	var size int64
	err := tx.QueryRowContext(ctx, `SELECT f.pool_id, f.status, f.size_bytes, f.sha256, COALESCE(ff.volume_tag, '')
		FROM files f LEFT JOIN file_fragments ff ON ff.file_id = f.id AND ff.fragment_offset = ? AND ff.size_bytes = 0
		WHERE f.id = ?`, sf.FragmentOffset, sf.FileID).Scan(&existingPool, &status, &size, &digest, &emptyTag)
	switch {
	case err == nil && existingPool != poolID:
		return false, fmt.Errorf("%w: file %s belongs to another pool", ErrConflict, sf.FileID)
	case err == nil && status == FileStatusStored && (size != sf.TotalFileSize || digest != sf.FileSHA256):
		return false, fmt.Errorf("%w: scanned size or SHA-256 differs for file %s", ErrConflict, sf.FileID)
	case err == nil:
		live := status == FileStatusStored || status == FileStatusArchiving
		if status == FileStatusStored && emptyTag == "" && sf.FileSHA256 != "" {
			return true, discardPartialScan(ctx, tx, sf)
		}
		if live && emptyTag != "" && sf.SizeBytes > 0 {
			// Replacing a legacy empty placement may move it to a different tape.
			_, err = tx.ExecContext(ctx, `UPDATE tapes SET live_fragments = live_fragments - 1 WHERE volume_tag = ?`, emptyTag)
		}
		return live, err
	case !errors.Is(err, sql.ErrNoRows):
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
	_, err = tx.ExecContext(ctx, `INSERT INTO files (id, pool_id, object_key, size_bytes, sha256, content_type, compression, status, created_at, stored_at, deleted_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, sf.FileID, poolID, key, sf.TotalFileSize, sf.FileSHA256,
		sf.ContentType, boolInt(sf.Compression), status, toNanos(created), toNanos(now), deletedAt)
	if err != nil {
		return false, fmt.Errorf("insert scanned file: %w", err)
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
