package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	defaultTaskLimit = 200
	maxTaskLimit     = 1000
)

const taskColumns = `id, type, pool_id, pool_name, file_id, object_key, target_volume_tag, target_slot, status, stage,
	progress_bytes, total_bytes, speed_bps, drive_id, volume_tag, staging_path, download_expires_at,
	reorg_force, error_message, created_at, started_at, finished_at, updated_at`

var (
	taskTypes = []string{
		TaskTypeArchive, TaskTypeRestore, TaskTypeScanTape, TaskTypeReorganizePool,
		TaskTypeLoadTape, TaskTypeUnloadTape, TaskTypeSyncHardware,
	}
	taskStatuses = []string{TaskStatusQueued, TaskStatusRunning, TaskStatusSucceeded, TaskStatusFailed, TaskStatusCancelled}
)

func (s *Store) downloadReady(t Task) bool {
	return t.Type == TaskTypeRestore && t.Status == TaskStatusSucceeded && t.StagingPath != "" &&
		t.DownloadExpiresAt != nil && t.DownloadExpiresAt.After(s.now())
}

func (s *Store) normalizeTask(t *Task) {
	t.CreatedAt = fromNanos(toNanos(t.CreatedAt))
	t.UpdatedAt = fromNanos(toNanos(t.UpdatedAt))
	t.StartedAt = fromNullNanos(toNullNanos(t.StartedAt))
	t.FinishedAt = fromNullNanos(toNullNanos(t.FinishedAt))
	t.DownloadExpiresAt = fromNullNanos(toNullNanos(t.DownloadExpiresAt))
	t.DownloadReady = s.downloadReady(*t)
}

func (s *Store) scanTask(row interface{ Scan(...any) error }, extra ...any) (Task, error) {
	var t Task
	var expires, started, finished sql.NullInt64
	var created, updated int64
	dest := []any{&t.ID, &t.Type, &t.PoolID, &t.PoolName, &t.FileID, &t.ObjectKey, &t.TargetVolumeTag, &t.TargetSlot, &t.Status,
		&t.Stage, &t.ProgressBytes, &t.TotalBytes, &t.SpeedBps, &t.DriveID, &t.VolumeTag, &t.StagingPath, &expires,
		&t.ReorgForce, &t.ErrorMessage, &created, &started, &finished, &updated}
	if err := row.Scan(append(dest, extra...)...); err != nil {
		return Task{}, err
	}
	t.DownloadExpiresAt = fromNullNanos(expires)
	t.CreatedAt = fromNanos(created)
	t.StartedAt = fromNullNanos(started)
	t.FinishedAt = fromNullNanos(finished)
	t.UpdatedAt = fromNanos(updated)
	t.DownloadReady = s.downloadReady(t)
	return t, nil
}

func (s *Store) getTask(ctx context.Context, q querier, id string) (Task, error) {
	t, err := s.scanTask(q.QueryRowContext(ctx, `SELECT `+taskColumns+` FROM tasks WHERE id = ?`, id))
	return t, notFound(err, "task "+id)
}

func insertTask(ctx context.Context, q querier, t *Task) error {
	_, err := q.ExecContext(ctx, `INSERT INTO tasks (`+taskColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.Type, t.PoolID, t.PoolName, t.FileID, t.ObjectKey, t.TargetVolumeTag, t.TargetSlot, t.Status, t.Stage,
		t.ProgressBytes, t.TotalBytes, t.SpeedBps, t.DriveID, t.VolumeTag, t.StagingPath, toNullNanos(t.DownloadExpiresAt),
		boolInt(t.ReorgForce), t.ErrorMessage, toNanos(t.CreatedAt), toNullNanos(t.StartedAt), toNullNanos(t.FinishedAt), toNanos(t.UpdatedAt))
	if err != nil {
		return fmt.Errorf("insert task: %w", err)
	}
	return nil
}

func updateTask(ctx context.Context, q querier, t *Task) error {
	res, err := q.ExecContext(ctx, `UPDATE tasks SET
		type = ?, pool_id = ?, pool_name = ?, file_id = ?, object_key = ?,
		target_volume_tag = ?, target_slot = ?, status = ?, stage = ?,
		progress_bytes = ?, total_bytes = ?, speed_bps = ?, drive_id = ?, volume_tag = ?,
		staging_path = ?, download_expires_at = ?, reorg_force = ?, error_message = ?,
		created_at = ?, started_at = ?, finished_at = ?, updated_at = ?
		WHERE id = ?`,
		t.Type, t.PoolID, t.PoolName, t.FileID, t.ObjectKey,
		t.TargetVolumeTag, t.TargetSlot, t.Status, t.Stage,
		t.ProgressBytes, t.TotalBytes, t.SpeedBps, t.DriveID, t.VolumeTag,
		t.StagingPath, toNullNanos(t.DownloadExpiresAt), boolInt(t.ReorgForce), t.ErrorMessage,
		toNanos(t.CreatedAt), toNullNanos(t.StartedAt), toNullNanos(t.FinishedAt), toNanos(t.UpdatedAt),
		t.ID)
	if err != nil {
		return fmt.Errorf("update task: %w", err)
	}
	return requireRow(res, "task "+t.ID)
}

// CreateTask inserts a queued task with a generated ID. PoolName is filled
// from PoolID when empty.
func (s *Store) CreateTask(ctx context.Context, t Task) (Task, error) {
	if !slices.Contains(taskTypes, t.Type) {
		return Task{}, fmt.Errorf("%w: task type %q", ErrInvalid, t.Type)
	}
	var out Task
	err := s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if t.PoolID != "" && t.PoolName == "" {
			pool, err := lookupPool(ctx, tx, t.PoolID)
			if err != nil {
				return err
			}
			t.PoolID, t.PoolName = pool.ID, pool.Name
		}
		t.ID = uuid.NewString()
		t.Status = TaskStatusQueued
		t.CreatedAt = s.now()
		t.UpdatedAt = t.CreatedAt
		t.StartedAt, t.FinishedAt = nil, nil
		if err := insertTask(ctx, tx, &t); err != nil {
			return err
		}
		s.normalizeTask(&t)
		out = t
		return nil
	})
	return out, err
}

// GetTask returns one task.
func (s *Store) GetTask(ctx context.Context, id string) (Task, error) {
	return s.getTask(ctx, s.db, id)
}

// CountActiveTasks counts queued and running tasks with the same pool scope as ListTasks.
func (s *Store) CountActiveTasks(ctx context.Context, poolIDs []string) (int, error) {
	query := `SELECT COUNT(*) FROM tasks WHERE status IN ('queued','running')`
	var args []any
	if poolIDs != nil {
		if len(poolIDs) == 0 {
			return 0, nil
		}
		clause, inArgs := inClause("pool_id", poolIDs)
		query += " AND " + clause
		args = inArgs
	}
	var count int
	err := s.db.QueryRowContext(ctx, query, args...).Scan(&count)
	return count, err
}

// ListTasks returns tasks matching f, newest first.
func (s *Store) ListTasks(ctx context.Context, f TaskFilter) ([]Task, error) {
	var conds []string
	var args []any
	for _, kv := range []struct{ col, val string }{
		{"pool_id", f.PoolID},
		{"type", f.Type},
		{"status", f.Status},
	} {
		if kv.val != "" {
			conds = append(conds, kv.col+" = ?")
			args = append(args, kv.val)
		}
	}
	if f.PoolIDs != nil {
		if len(f.PoolIDs) == 0 {
			return []Task{}, nil
		}
		clause, inArgs := inClause("pool_id", f.PoolIDs)
		conds = append(conds, clause)
		args = append(args, inArgs...)
	}
	query := `SELECT ` + taskColumns + ` FROM tasks`
	if len(conds) > 0 {
		query += ` WHERE ` + strings.Join(conds, " AND ")
	}
	limit := f.Limit
	if limit <= 0 {
		limit = defaultTaskLimit
	}
	query += ` ORDER BY created_at DESC, id LIMIT ?`
	return s.queryTasks(ctx, query, append(args, min(limit, maxTaskLimit))...)
}

func (s *Store) queryTasks(ctx context.Context, query string, args ...any) ([]Task, error) {
	return queryAll(ctx, s.db, func(rows *sql.Rows) (Task, error) {
		return s.scanTask(rows)
	}, query, args...)
}

// UpdateTask applies fn to the stored task inside a transaction and saves
// it. StartedAt is set on the first transition to running and FinishedAt on
// the first transition to a terminal status.
func (s *Store) UpdateTask(ctx context.Context, id string, fn func(*Task) error) (Task, error) {
	var out Task
	err := s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		t, err := s.getTask(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := fn(&t); err != nil {
			return err
		}
		if !slices.Contains(taskStatuses, t.Status) {
			return fmt.Errorf("%w: task status %q", ErrInvalid, t.Status)
		}
		now := s.now()
		t.ID = id
		t.UpdatedAt = now
		if t.Status == TaskStatusRunning && t.StartedAt == nil {
			t.StartedAt = &now
		}
		if isTerminal(t.Status) {
			if t.FinishedAt == nil {
				t.FinishedAt = &now
			}
			// Archives only need the staged source while queued or running.
			if t.Type == TaskTypeArchive {
				t.StagingPath = ""
			}
		}
		if err := updateTask(ctx, tx, &t); err != nil {
			return err
		}
		s.normalizeTask(&t)
		out = t
		return nil
	})
	return out, err
}

func isTerminal(status string) bool {
	return status == TaskStatusSucceeded || status == TaskStatusFailed || status == TaskStatusCancelled
}

// FailInterruptedTasks marks tasks left running by a previous process as
// failed and returns how many were updated.
func (s *Store) FailInterruptedTasks(ctx context.Context) (int, error) {
	now := s.now().UnixNano()
	res, err := s.db.ExecContext(ctx, `UPDATE tasks SET status = 'failed', error_message = 'interrupted by service restart',
		staging_path = CASE WHEN type = 'archive' THEN '' ELSE staging_path END,
		finished_at = ?, updated_at = ? WHERE status = 'running'`, now, now)
	if err != nil {
		return 0, fmt.Errorf("fail interrupted tasks: %w", err)
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// QueuedTask includes the current physical starting position of a restore.
// An empty RestoreVolumeTag means the task has no known read position.
type QueuedTask struct {
	Task
	RestoreVolumeTag  string
	RestoreFileNumber int
}

// ListQueuedTasks returns every queued task in FIFO order. Use offset zero
// because a split fragment may have several placements with the same index.
func (s *Store) ListQueuedTasks(ctx context.Context) ([]QueuedTask, error) {
	return queryAll(ctx, s.db, func(rows *sql.Rows) (QueuedTask, error) {
		var q QueuedTask
		var err error
		q.Task, err = s.scanTask(rows, &q.RestoreVolumeTag, &q.RestoreFileNumber)
		return q, err
	}, `SELECT q.*, COALESCE(ff.volume_tag, ''), COALESCE(ff.tape_file_number, 0)
		FROM (SELECT `+taskColumns+` FROM tasks WHERE status = 'queued') q
		LEFT JOIN file_fragments ff ON q.type = ? AND ff.file_id = q.file_id AND ff.fragment_offset = 0
		ORDER BY q.created_at, q.id`, TaskTypeRestore)
}

// ListExpiredDownloads returns tasks whose staged download expired at or
// before now and still reference a staging path.
func (s *Store) ListExpiredDownloads(ctx context.Context, now time.Time) ([]Task, error) {
	return s.queryTasks(ctx, `SELECT `+taskColumns+` FROM tasks
		WHERE staging_path != '' AND download_expires_at IS NOT NULL AND download_expires_at <= ? ORDER BY download_expires_at`, toNanos(now))
}

// ListReferencedStagingPaths returns all staging_path values still referenced
// by queued/running tasks or unexpired download-ready restore tasks.
func (s *Store) ListReferencedStagingPaths(ctx context.Context, now time.Time) ([]string, error) {
	return queryStrings(ctx, s.db, `SELECT DISTINCT staging_path FROM tasks
		WHERE staging_path != '' AND (
			status IN ('queued','running')
			OR (type = 'restore' AND status = 'succeeded' AND download_expires_at IS NOT NULL AND download_expires_at > ?)
		)`, toNanos(now))
}

// PruneOldTasks deletes terminal tasks finished strictly before cutoff,
// preserving staged downloads. Older releases retained obsolete upload paths
// on terminal archives, which must not prevent pruning.
func (s *Store) PruneOldTasks(ctx context.Context, cutoff time.Time) (int, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM tasks
		WHERE status IN ('succeeded','failed','cancelled')
		  AND (type = 'archive' OR staging_path = '')
		  AND COALESCE(finished_at, updated_at) < ?`, toNanos(cutoff))
	if err != nil {
		return 0, fmt.Errorf("prune old tasks: %w", err)
	}
	n, err := res.RowsAffected()
	return int(n), err
}
