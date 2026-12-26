package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// PreviewEviction returns the current FIFO candidate without changing the catalog.
// Pass its volume tag as ExpectedVolumeTag when committing the eviction.
func (s *Store) PreviewEviction(ctx context.Context, poolID string, opts EvictOptions) (Tape, error) {
	var t Tape
	err := s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		pool, err := lookupPool(ctx, tx, poolID)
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
		pool, err := lookupPool(ctx, tx, poolID)
		if err != nil {
			return err
		}
		now := s.now().UnixNano()
		tag, err := evictUntilEmpty(ctx, tx, pool.ID, now, opt, &evicted)
		if err != nil {
			return err
		}
		if err := resetTapeBlank(ctx, tx, tag, true, false, now); err != nil {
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
		clause, inArgs := notInClause("t.volume_tag", opts.ProtectedTapes)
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
