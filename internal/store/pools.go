package store

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"
)

var poolNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

const poolSelect = `
SELECT p.id, p.name, p.description, p.compression, p.auto_evict_oldest, p.created_at, p.updated_at,
	COUNT(t.volume_tag), COALESCE(root.stored_count, 0),
	COALESCE(SUM(t.capacity_bytes), 0), COALESCE(SUM(t.used_bytes), 0), COALESCE(SUM(t.live_bytes), 0),
	COALESCE(SUM(t.logical_live_bytes), 0), COALESCE(SUM(t.live_fragments), 0)
FROM pools p
LEFT JOIN tapes t ON t.pool_id = p.id
LEFT JOIN folder_stats root ON root.pool_id = p.id AND root.prefix = '' AND root.hidden = 0`

func scanPool(row interface{ Scan(...any) error }) (Pool, error) {
	var p Pool
	var created, updated int64
	var liveFrags int
	err := row.Scan(&p.ID, &p.Name, &p.Description, &p.Compression, &p.AutoEvictOldest, &created, &updated,
		&p.TapeCount, &p.FileCount, &p.TotalCapacityBytes, &p.UsedBytes, &p.LiveBytes, &p.LogicalLiveBytes, &liveFrags)
	if err != nil {
		return Pool{}, err
	}
	p.CreatedAt = fromNanos(created)
	p.UpdatedAt = fromNanos(updated)
	p.DeadBytes = deadBytes(p.UsedBytes, p.LiveBytes, liveFrags)
	return p, nil
}

// CreatePool inserts a new pool and optionally assigns initial tapes to it
// within the same transaction. Names must be unique and match
// [A-Za-z0-9][A-Za-z0-9._-]{0,63}.
func (s *Store) CreatePool(ctx context.Context, in PoolInput) (Pool, error) {
	var p Pool
	err := s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := s.now().UnixNano()
		id, err := insertPool(ctx, tx, in, now)
		if err != nil {
			return err
		}
		if len(in.VolumeTags) > 0 {
			if err := assignTapesInTx(ctx, tx, id, in.VolumeTags, now); err != nil {
				return err
			}
		}
		p, err = getPool(ctx, tx, id)
		return err
	})
	return p, err
}

func insertPool(ctx context.Context, q querier, in PoolInput, now int64) (string, error) {
	name := strings.TrimSpace(in.Name)
	if !poolNamePattern.MatchString(name) {
		return "", fmt.Errorf("%w: pool name %q must match %s", ErrInvalid, name, poolNamePattern)
	}
	var exists int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM pools WHERE name = ?`, name).Scan(&exists); err != nil {
		return "", err
	}
	if exists > 0 {
		return "", fmt.Errorf("%w: pool %q already exists", ErrConflict, name)
	}
	id := uuid.NewString()
	_, err := q.ExecContext(ctx, `INSERT INTO pools (id, name, description, compression, auto_evict_oldest, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, id, name, in.Description, boolInt(in.Compression), boolInt(in.AutoEvictOldest), now, now)
	if err != nil {
		return "", fmt.Errorf("insert pool: %w", err)
	}
	return id, nil
}

// GetPool returns the pool whose id or name equals idOrName.
func (s *Store) GetPool(ctx context.Context, idOrName string) (Pool, error) {
	return getPool(ctx, s.db, idOrName)
}

func getPool(ctx context.Context, q querier, idOrName string) (Pool, error) {
	row := q.QueryRowContext(ctx, poolSelect+` WHERE p.id = ? OR p.name = ? GROUP BY p.id ORDER BY p.id = ? DESC LIMIT 1`,
		idOrName, idOrName, idOrName)
	p, err := scanPool(row)
	return p, notFound(err, "pool "+idOrName)
}

// lookupPool resolves a pool by ID or name without joining tapes or folder_stats.
func lookupPool(ctx context.Context, q querier, idOrName string) (Pool, error) {
	var p Pool
	var created, updated int64
	err := q.QueryRowContext(ctx, `SELECT id, name, description, compression, auto_evict_oldest, created_at, updated_at
		FROM pools WHERE id = ? OR name = ? ORDER BY id = ? DESC LIMIT 1`,
		idOrName, idOrName, idOrName).
		Scan(&p.ID, &p.Name, &p.Description, &p.Compression, &p.AutoEvictOldest, &created, &updated)
	if err != nil {
		return Pool{}, notFound(err, "pool "+idOrName)
	}
	p.CreatedAt = fromNanos(created)
	p.UpdatedAt = fromNanos(updated)
	return p, nil
}

// ListPools returns all pools ordered by name.
func (s *Store) ListPools(ctx context.Context) ([]Pool, error) {
	return queryAll(ctx, s.db, func(rows *sql.Rows) (Pool, error) {
		return scanPool(rows)
	}, poolSelect+` GROUP BY p.id ORDER BY p.name`)
}

// UpdatePool applies the non-nil fields of upd.
func (s *Store) UpdatePool(ctx context.Context, id string, upd PoolUpdate) (Pool, error) {
	var p Pool
	err := s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		cur, err := lookupPool(ctx, tx, id)
		if err != nil {
			return err
		}
		if upd.Description != nil {
			cur.Description = *upd.Description
		}
		if upd.Compression != nil {
			cur.Compression = *upd.Compression
		}
		if upd.AutoEvictOldest != nil {
			cur.AutoEvictOldest = *upd.AutoEvictOldest
		}
		_, err = tx.ExecContext(ctx, `UPDATE pools SET description = ?, compression = ?, auto_evict_oldest = ?, updated_at = ? WHERE id = ?`,
			cur.Description, boolInt(cur.Compression), boolInt(cur.AutoEvictOldest), s.now().UnixNano(), cur.ID)
		if err != nil {
			return fmt.Errorf("update pool: %w", err)
		}
		p, err = getPool(ctx, tx, cur.ID)
		return err
	})
	return p, err
}

// DeletePool deletes a pool that has no staging, archiving, or stored files
// and no queued or running tasks. Its tapes are unassigned and reset to blank
// in the catalog; dead file records and folder_stats rows are purged. It
// returns the IDs of cascaded multipart uploads so their staged parts can be
// removed after the transaction commits.
func (s *Store) DeletePool(ctx context.Context, id string) ([]string, error) {
	var uploads []string
	err := s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		p, err := lookupPool(ctx, tx, id)
		if err != nil {
			return err
		}
		var live int
		err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM files WHERE pool_id = ? AND status IN `+activeStatuses, p.ID).Scan(&live)
		if err != nil {
			return err
		}
		if live > 0 {
			return fmt.Errorf("%w: pool %q still has %d live files", ErrConflict, p.Name, live)
		}
		var activeTasks int
		err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE pool_id = ? AND status IN ('queued','running')`, p.ID).Scan(&activeTasks)
		if err != nil {
			return err
		}
		if activeTasks > 0 {
			return fmt.Errorf("%w: pool %q still has %d active tasks", ErrConflict, p.Name, activeTasks)
		}
		uploads, err = queryStrings(ctx, tx, `SELECT id FROM multipart_uploads WHERE pool_id = ?`, p.ID)
		if err != nil {
			return fmt.Errorf("list pool uploads: %w", err)
		}
		_, err = tx.ExecContext(ctx, `UPDATE tapes SET pool_id = NULL, pool_seq = 0, `+blankReset+`, updated_at = ? WHERE pool_id = ?`, s.now().UnixNano(), p.ID)
		if err != nil {
			return fmt.Errorf("unassign pool tapes: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM pools WHERE id = ?`, p.ID); err != nil {
			return fmt.Errorf("delete pool: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM folder_stats WHERE pool_id = ?`, p.ID); err != nil {
			return fmt.Errorf("delete pool folder stats: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return uploads, nil
}
