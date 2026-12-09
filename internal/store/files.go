package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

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
	rows, err := q.QueryContext(ctx, fileSelect+" "+where, args...)
	if err != nil {
		return nil, err
	}
	files := []FileRecord{}
	for rows.Next() {
		var f FileRecord
		var created int64
		var stored, deleted sql.NullInt64
		if err := rows.Scan(&f.ID, &f.PoolID, &f.PoolName, &f.ObjectKey, &f.SizeBytes, &f.SHA256, &f.ContentType,
			&f.Compression, &f.Status, &created, &stored, &deleted); err != nil {
			_ = rows.Close()
			return nil, err
		}
		f.CreatedAt = fromNanos(created)
		f.StoredAt = fromNullNanos(stored)
		f.DeletedAt = fromNullNanos(deleted)
		files = append(files, f)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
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
	rows, err := q.QueryContext(ctx, `SELECT ff.id, ff.file_id, ff.fragment_index, ff.volume_tag, ff.tape_file_number,
			ff.fragment_offset, ff.size_bytes, ff.compressed_size_bytes, ff.fragment_sha256, ff.created_at,
			COALESCE(t.location_type, 'offline'), COALESCE(t.status, '')
		FROM file_fragments ff LEFT JOIN tapes t ON t.volume_tag = ff.volume_tag
		WHERE ff.file_id IN (`+placeholders(len(ids))+`) ORDER BY ff.file_id, ff.fragment_offset`, stringArgs(ids)...)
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
		if r.CompressedSizeBytes <= 0 {
			r.CompressedSizeBytes = r.SizeBytes
		}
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
	for _, r := range frags {
		f.Fragments = append(f.Fragments, r.FileFragment)
		if !slices.Contains(f.VolumeTags, r.VolumeTag) {
			f.VolumeTags = append(f.VolumeTags, r.VolumeTag)
		}
		contiguous = contiguous && r.FragmentOffset == next
		next = r.FragmentOffset + r.SizeBytes
		storedTotal += r.CompressedSizeBytes
		bad := r.location == LocationOffline || r.status == TapeStatusDamaged
		if bad && !slices.Contains(f.MissingVolumes, r.VolumeTag) {
			f.MissingVolumes = append(f.MissingVolumes, r.VolumeTag)
		}
		damaged = damaged || r.status == TapeStatusDamaged
	}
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
	case !contiguous || next != f.SizeBytes:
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
			return fmt.Errorf("%w: file %q already exists in pool %q; delete it before uploading again", ErrConflict, key, pool.Name)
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

// MarkFileStored marks a file stored and recomputes live bytes on its tapes.
func (s *Store) MarkFileStored(ctx context.Context, id string) error {
	return s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := getFile(ctx, tx, id); err != nil {
			return err
		}
		now := s.now().UnixNano()
		if _, err := tx.ExecContext(ctx, `UPDATE files SET status = 'stored', stored_at = ?, deleted_at = NULL WHERE id = ?`, now, id); err != nil {
			return fmt.Errorf("mark file stored: %w", err)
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

// AddFragment records a newly written fragment: the tape's used_bytes grows
// by SizeBytes + FragmentOverheadBytes, next_file_number advances past
// TapeFileNumber, and a blank tape becomes writable.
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
		return recomputeLive(ctx, tx, []string{frag.VolumeTag})
	})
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
		frag.FragmentOffset, frag.SizeBytes, effectiveBytes, frag.FragmentSHA256, toNanos(frag.CreatedAt))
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
	n := utf8.RuneCountInString(prefix)
	where := `WHERE f.pool_id = ?`
	args := []any{pool.ID}
	if prefix != "" {
		where += ` AND substr(f.object_key, 1, ?) = ?`
		args = append(args, n, prefix)
	}
	if !p.IncludeDeleted {
		where += ` AND f.status NOT IN ('deleted','evicted')`
	}
	if p.Delimiter == "/" && p.Query == "" {
		if res.Folders, err = listFolders(ctx, s.db, prefix, where, args); err != nil {
			return FileListResult{}, err
		}
		where += ` AND instr(substr(f.object_key, ?), '/') = 0`
		args = append(args, n+1)
	} else if p.Query != "" {
		where += ` AND instr(lower(f.object_key), lower(?)) > 0`
		args = append(args, p.Query)
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM files f `+where, args...).Scan(&res.Total); err != nil {
		return FileListResult{}, err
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

func listFolders(ctx context.Context, q querier, prefix, where string, args []any) ([]FolderEntry, error) {
	query := `SELECT substr(rest, 1, instr(rest, '/')) AS folder, COUNT(*), COALESCE(SUM(size_bytes), 0)
		FROM (SELECT substr(f.object_key, ?) AS rest, f.size_bytes FROM files f ` + where + `)
		WHERE instr(rest, '/') > 0 GROUP BY folder ORDER BY folder`
	rows, err := q.QueryContext(ctx, query, append([]any{utf8.RuneCountInString(prefix) + 1}, args...)...)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(rows)
	folders := []FolderEntry{}
	for rows.Next() {
		var e FolderEntry
		var name string
		if err := rows.Scan(&name, &e.FileCount, &e.TotalBytes); err != nil {
			return nil, err
		}
		e.Prefix = prefix + name
		e.Name = strings.TrimSuffix(name, "/")
		folders = append(folders, e)
	}
	return folders, rows.Err()
}

// SoftDeleteFile marks a stored or failed file deleted and lowers live_bytes
// on its tapes; used_bytes and next_file_number stay untouched (no tape I/O).
// Deleting an already deleted or evicted file is a no-op; staging and
// archiving files cannot be deleted (ErrConflict).
func (s *Store) SoftDeleteFile(ctx context.Context, poolID, fileID string) error {
	return s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		pool, err := getPool(ctx, tx, poolID)
		if err != nil {
			return err
		}
		f, err := getFile(ctx, tx, fileID)
		if err != nil {
			return err
		}
		if f.PoolID != pool.ID {
			return fmt.Errorf("file %s in pool %q: %w", fileID, pool.Name, ErrNotFound)
		}
		switch f.Status {
		case FileStatusStaging, FileStatusArchiving:
			return fmt.Errorf("%w: file %s is still %s", ErrConflict, fileID, f.Status)
		case FileStatusDeleted, FileStatusEvicted:
			return nil
		}
		_, err = markDead(ctx, tx, FileStatusDeleted, s.now().UnixNano(), `id = ?`, f.ID)
		return err
	})
}

// SoftDeletePrefix soft-deletes every stored or failed file under the folder
// prefix and returns how many were deleted. An empty prefix is rejected.
func (s *Store) SoftDeletePrefix(ctx context.Context, poolID, prefix string) (int, error) {
	norm, err := normalizePrefix(prefix)
	if err != nil {
		return 0, err
	}
	if norm == "" {
		return 0, fmt.Errorf("%w: prefix is required", ErrInvalid)
	}
	var n int
	err = s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		pool, err := getPool(ctx, tx, poolID)
		if err != nil {
			return err
		}
		n, err = markDead(ctx, tx, FileStatusDeleted, s.now().UnixNano(), `pool_id = ? AND substr(object_key, 1, ?) = ?`,
			pool.ID, utf8.RuneCountInString(norm), norm)
		return err
	})
	return n, err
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
		if !slices.Contains(out, norm) {
			out = append(out, norm)
		}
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
			parts = append(parts, `id IN (`+placeholders(len(explicitIDs))+`)`)
			args = append(args, stringArgs(explicitIDs)...)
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

// EvictOldestFilesUntilTapeEmpty evicts the pool's oldest stored files
// (created_at ASC, id ASC) until a full, present, healthy candidate tape has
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

func evictUntilEmpty(ctx context.Context, tx *sql.Tx, poolID string, now int64, opts EvictOptions, evicted *[]FileRecord) (string, error) {
	if opts.RestrictMedia && len(opts.CompatibleMedia) == 0 {
		return "", fmt.Errorf("%w: no compatible drive available to recycle a tape", ErrNoEvictableTape)
	}
	conds := []string{
		`t.pool_id = ?`,
		`t.status = 'full'`,
		`t.location_type != 'offline'`,
		`NOT EXISTS (SELECT 1 FROM file_fragments ff JOIN files f ON f.id = ff.file_id
			WHERE ff.volume_tag = t.volume_tag AND f.status IN ('staging','archiving'))`,
	}
	args := []any{poolID}
	if opts.RestrictMedia {
		upper := make([]string, len(opts.CompatibleMedia))
		for i, m := range opts.CompatibleMedia {
			upper[i] = strings.ToUpper(m)
		}
		conds = append(conds, `UPPER(t.media_type) IN (`+placeholders(len(upper))+`)`)
		args = append(args, stringArgs(upper)...)
	}
	if len(opts.ProtectedTapes) > 0 {
		conds = append(conds, `t.volume_tag NOT IN (`+placeholders(len(opts.ProtectedTapes))+`)`)
		args = append(args, stringArgs(opts.ProtectedTapes)...)
	}

	query := `SELECT t.volume_tag, newest.created_at, newest.id
		FROM tapes t
		LEFT JOIN (
			SELECT ff.volume_tag, f.created_at, f.id,
				ROW_NUMBER() OVER (PARTITION BY ff.volume_tag ORDER BY f.created_at DESC, f.id DESC) AS rn
			FROM file_fragments ff
			JOIN files f ON f.id = ff.file_id
			WHERE f.pool_id = ? AND f.status = 'stored'
		) newest ON newest.volume_tag = t.volume_tag AND newest.rn = 1
		WHERE ` + strings.Join(conds, " AND ") + `
		ORDER BY (newest.created_at IS NOT NULL) ASC, newest.created_at ASC, newest.id ASC, t.pool_seq ASC
		LIMIT 1`
	var tag string
	var maxCreated sql.NullInt64
	var maxID sql.NullString
	err := tx.QueryRowContext(ctx, query, append([]any{poolID}, args...)...).Scan(&tag, &maxCreated, &maxID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("%w: no full online healthy tape to recycle", ErrNoEvictableTape)
	}
	if err != nil {
		return "", fmt.Errorf("select evictable tape: %w", err)
	}
	if !maxCreated.Valid {
		return tag, nil
	}
	cutoffCond := `pool_id = ? AND status = 'stored' AND (created_at < ? OR (created_at = ? AND id <= ?))`
	cutoffArgs := []any{poolID, maxCreated.Int64, maxCreated.Int64, maxID.String}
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
	return tag, nil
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
		return a.Fragment.TapeFileNumber - b.Fragment.TapeFileNumber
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
// header's pool at the end of pool_seq. An existing fragment at the same file
// offset is kept. Tape counters are set later by FinishTapeScan.
func (s *Store) UpsertScannedFragment(ctx context.Context, sf ScannedFragment) error {
	if sf.FileID == "" || !isDataTag(sf.VolumeTag) {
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
		if err := ensureScannedFile(ctx, tx, poolID, key, sf, now); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO file_fragments (file_id, fragment_index, volume_tag, tape_file_number, fragment_offset, size_bytes, fragment_sha256, created_at)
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
		return recomputeLive(ctx, tx, []string{sf.VolumeTag})
	})
}

func ensureScannedPool(ctx context.Context, tx *sql.Tx, sf ScannedFragment, now int64) (string, error) {
	pool, err := getPool(ctx, tx, sf.PoolName)
	if err == nil {
		return pool.ID, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return "", err
	}
	return insertPool(ctx, tx, PoolInput{Name: sf.PoolName, Compression: sf.Compression}, now)
}

func ensureScannedTape(ctx context.Context, tx *sql.Tx, poolID, tag string, now int64) error {
	t, err := getTape(ctx, tx, tag)
	if err != nil {
		return err
	}
	switch t.PoolID {
	case poolID:
		return nil
	case "":
		_, err = tx.ExecContext(ctx, `UPDATE tapes SET pool_id = ?,
			pool_seq = (SELECT COALESCE(MAX(pool_seq), 0) + 1 FROM tapes WHERE pool_id = ?), updated_at = ? WHERE volume_tag = ?`,
			poolID, poolID, now, tag)
		return err
	default:
		return fmt.Errorf("%w: tape %s belongs to pool %q", ErrConflict, tag, t.PoolName)
	}
}

func ensureScannedFile(ctx context.Context, tx *sql.Tx, poolID, key string, sf ScannedFragment, now time.Time) error {
	var existingPool string
	err := tx.QueryRowContext(ctx, `SELECT pool_id FROM files WHERE id = ?`, sf.FileID).Scan(&existingPool)
	switch {
	case err == nil && existingPool != poolID:
		return fmt.Errorf("%w: file %s belongs to another pool", ErrConflict, sf.FileID)
	case err == nil:
		return nil
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	created := sf.CreatedAt
	if created.IsZero() {
		created = now
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO files (id, pool_id, object_key, size_bytes, sha256, content_type, compression, status, created_at, stored_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, 'stored', ?, ?)`, sf.FileID, poolID, key, sf.TotalFileSize, sf.FileSHA256,
		sf.ContentType, boolInt(sf.Compression), toNanos(created), toNanos(now))
	if err != nil {
		return fmt.Errorf("insert scanned file: %w", err)
	}
	return nil
}
