// Package engine runs the asynchronous Octopus tape tasks (archive, restore,
// scan_tape, reorganize_pool) and arbitrates the changer and drives.
package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ghoti-cat/octopus/internal/store"
	"github.com/ghoti-cat/octopus/internal/tape"
)

// Engine errors.
var (
	ErrNoCompatibleDrive = errors.New("engine: no enabled drive supports this media type")
	ErrDriveBusy         = errors.New("engine: drive is busy")
	ErrDriveNotFound     = errors.New("engine: drive not found")
	ErrNoWritableTape    = errors.New("engine: no writable or blank tape available in pool")
	ErrTapeNotInLibrary  = errors.New("engine: tape is not present in the library")
	ErrTaskFinished      = errors.New("engine: task already finished")
	ErrVerifyFailed      = errors.New("engine: data verification failed")
)

// UnavailableError reports that a file cannot be restored because some of its
// fragment tapes are offline or damaged.
type UnavailableError struct {
	FileID         string
	Reason         string
	MissingVolumes []string
}

func (e *UnavailableError) Error() string {
	return fmt.Sprintf("file %s is unavailable (%s): missing volumes %s", e.FileID, e.Reason, strings.Join(e.MissingVolumes, ", "))
}

// Options configures an Engine.
type Options struct {
	StagingDir       string
	BlockSize        int
	RestoreRetention time.Duration
	LogRetention     time.Duration
	// DefaultCapacityBytes is used for cartridges with unknown media type.
	DefaultCapacityBytes int64
	// ProgressInterval throttles task progress writes (default 500ms).
	ProgressInterval time.Duration
	// PollInterval is the dispatcher fallback polling period (default 2s).
	PollInterval time.Duration
}

// Engine schedules and executes tape tasks.
type Engine struct {
	store   *store.Store
	changer tape.Changer
	drives  []tape.Drive
	opts    Options
	sched   *scheduler

	changerMu   sync.Mutex
	snapshotMu  sync.RWMutex
	lastChanger *tape.ChangerStatus

	mu           sync.Mutex
	running      map[string]context.CancelFunc
	reorgForce   map[string]bool
	lastLogPrune time.Time
	wake         chan struct{}
	wg           sync.WaitGroup
	stop         context.CancelFunc

	// relocated counts fragments moved by reorganize, per transfer mode.
	relocated struct{ direct, staged atomic.Int64 }
}

// New constructs an Engine and prepares the staging directories.
func New(st *store.Store, changer tape.Changer, drives []tape.Drive, opts Options) (*Engine, error) {
	if opts.BlockSize <= 0 {
		opts.BlockSize = tape.DefaultBlockSize
	}
	if opts.RestoreRetention <= 0 {
		opts.RestoreRetention = 24 * time.Hour
	}
	if opts.LogRetention <= 0 {
		opts.LogRetention = 365 * 24 * time.Hour
	}
	if opts.ProgressInterval <= 0 {
		opts.ProgressInterval = 500 * time.Millisecond
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = 2 * time.Second
	}
	for _, dir := range []string{uploadsDir, restoresDir, reorgDir} {
		if err := os.MkdirAll(filepath.Join(opts.StagingDir, dir), 0o750); err != nil {
			return nil, fmt.Errorf("engine: create staging dir: %w", err)
		}
	}
	return &Engine{
		store:      st,
		changer:    changer,
		drives:     drives,
		opts:       opts,
		sched:      newScheduler(drives),
		running:    make(map[string]context.CancelFunc),
		reorgForce: make(map[string]bool),
		wake:       make(chan struct{}, 1),
	}, nil
}

const (
	uploadsDir  = "uploads"
	restoresDir = "restores"
	reorgDir    = "reorganize"
)

// Start fails tasks interrupted by a previous shutdown, reconciles hardware,
// and launches the dispatcher. Close stops it.
func (e *Engine) Start(ctx context.Context) error {
	if n, err := e.store.FailInterruptedTasks(ctx); err != nil {
		return fmt.Errorf("engine: fail interrupted tasks: %w", err)
	} else if n > 0 {
		slog.Warn("marked interrupted tasks as failed", "count", n)
	}
	if _, err := e.SyncHardware(ctx); err != nil {
		slog.Warn("initial hardware sync failed", "error", err)
	}
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	e.stop = cancel
	e.wg.Go(func() { e.loop(runCtx) })
	return nil
}

// Close cancels running tasks, waits for the dispatcher to exit, and closes
// any open drive descriptors.
func (e *Engine) Close() {
	if e.stop != nil {
		e.stop()
	}
	e.wg.Wait()
	for _, d := range e.drives {
		if c, ok := d.(io.Closer); ok {
			_ = c.Close()
		}
	}
}

// Wake nudges the dispatcher to look for queued tasks.
func (e *Engine) Wake() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

func (e *Engine) loop(ctx context.Context) {
	ticker := time.NewTicker(e.opts.PollInterval)
	defer ticker.Stop()
	for {
		e.dispatch(ctx)
		e.cleanupDownloads(ctx)
		e.cleanupLogs(ctx)
		select {
		case <-ctx.Done():
			return
		case <-e.wake:
		case <-ticker.C:
		}
	}
}

func (e *Engine) dispatch(ctx context.Context) {
	tasks, err := e.store.ListTasks(ctx, store.TaskFilter{Status: store.TaskStatusQueued})
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("list queued tasks", "error", err)
		}
		return
	}
	slices.Reverse(tasks) // oldest first
	for _, t := range tasks {
		e.mu.Lock()
		_, running := e.running[t.ID]
		if running {
			e.mu.Unlock()
			continue
		}
		taskCtx, cancel := context.WithCancel(ctx)
		e.running[t.ID] = cancel
		e.mu.Unlock()
		e.wg.Go(func() {
			defer cancel()
			e.run(taskCtx, t.ID)
			e.mu.Lock()
			delete(e.running, t.ID)
			e.mu.Unlock()
		})
	}
}

var errNotQueued = errors.New("engine: task is no longer queued")

func (e *Engine) run(ctx context.Context, taskID string) {
	now := time.Now().UTC()
	task, err := e.store.UpdateTask(ctx, taskID, func(t *store.Task) error {
		if t.Status != store.TaskStatusQueued {
			return errNotQueued
		}
		t.Status = store.TaskStatusRunning
		t.StartedAt = &now
		t.Stage = "waiting_for_resources"
		return nil
	})
	if err != nil {
		if !errors.Is(err, errNotQueued) && ctx.Err() == nil {
			slog.Error("start task", "task", taskID, "error", err)
		}
		return
	}
	slog.Info("task started", "task", task.ID, "type", task.Type)
	runErr := e.execute(ctx, task)
	e.finish(ctx, task, runErr)
}

func (e *Engine) execute(ctx context.Context, task store.Task) error {
	switch task.Type {
	case store.TaskTypeArchive:
		return e.runArchive(ctx, task)
	case store.TaskTypeRestore:
		return e.runRestore(ctx, task)
	case store.TaskTypeScanTape:
		return e.runScan(ctx, task)
	case store.TaskTypeReorganizePool:
		return e.runReorganize(ctx, task)
	case store.TaskTypeLoadTape:
		return e.runLoadTape(ctx, task)
	case store.TaskTypeUnloadTape:
		return e.runUnloadTape(ctx, task)
	case store.TaskTypeSyncHardware:
		return e.runSyncHardware(ctx, task)
	default:
		return fmt.Errorf("engine: unknown task type %q", task.Type)
	}
}

func (e *Engine) finish(ctx context.Context, task store.Task, runErr error) {
	canceled := runErr != nil && errors.Is(ctx.Err(), context.Canceled)
	bg := context.WithoutCancel(ctx)
	now := time.Now().UTC()
	updated, err := e.store.UpdateTask(bg, task.ID, func(t *store.Task) error {
		t.FinishedAt = &now
		t.SpeedBps = 0
		switch {
		case runErr == nil:
			t.Status = store.TaskStatusSucceeded
			t.Stage = "completed"
		case canceled:
			t.Status = store.TaskStatusCancelled
			t.Stage = store.TaskStatusCancelled
			t.ErrorMessage = store.TaskStatusCancelled
		default:
			t.Status = store.TaskStatusFailed
			t.Stage = "failed"
			t.ErrorMessage = runErr.Error()
		}
		return nil
	})
	if err != nil {
		slog.Error("finish task", "task", task.ID, "error", err)
	} else {
		e.recordTaskLog(bg, updated)
	}
	if runErr != nil {
		slog.Warn("task ended", "task", task.ID, "type", task.Type, "canceled", canceled, "error", runErr)
	} else {
		slog.Info("task succeeded", "task", task.ID, "type", task.Type)
	}
	e.Wake()
}

func (e *Engine) recordTaskLog(ctx context.Context, t store.Task) {
	target := t.ObjectKey
	if target == "" {
		target = t.TargetVolumeTag
	}
	if target == "" {
		target = t.PoolName
	}
	if target == "" {
		target = t.DriveID
	}
	detail := t.ErrorMessage
	if detail == "" {
		switch {
		case t.DriveID != "" && t.VolumeTag != "":
			detail = fmt.Sprintf("drive=%s tape=%s", t.DriveID, t.VolumeTag)
		case t.DriveID != "":
			detail = "drive=" + t.DriveID
		case t.PoolName != "":
			detail = "pool=" + t.PoolName
		}
	}
	if err := e.store.RecordLog(ctx, store.OperationLog{
		ActorName:  "system",
		Action:     "task." + t.Type,
		TargetType: "task",
		TargetID:   target,
		Status:     t.Status,
		Detail:     detail,
	}); err != nil {
		slog.Warn("record task operation log", "task", t.ID, "error", err)
	}
}

// Cancel cancels a queued or running task.
func (e *Engine) Cancel(ctx context.Context, taskID string) (store.Task, error) {
	now := time.Now().UTC()
	task, err := e.store.UpdateTask(ctx, taskID, func(t *store.Task) error {
		switch t.Status {
		case store.TaskStatusQueued:
			t.Status = store.TaskStatusCancelled
			t.Stage = store.TaskStatusCancelled
			t.FinishedAt = &now
		case store.TaskStatusRunning:
		default:
			return ErrTaskFinished
		}
		return nil
	})
	if err != nil {
		return store.Task{}, err
	}
	e.mu.Lock()
	cancel, ok := e.running[taskID]
	delete(e.reorgForce, taskID)
	e.mu.Unlock()
	if ok {
		cancel()
	}
	if task.Status == store.TaskStatusCancelled && task.Type == store.TaskTypeArchive {
		e.abandonArchive(ctx, task)
	}
	return task, nil
}

func (e *Engine) createTask(ctx context.Context, t store.Task) (store.Task, error) {
	task, err := e.store.CreateTask(ctx, t)
	if err != nil {
		return store.Task{}, err
	}
	e.Wake()
	return task, nil
}

func (e *Engine) setStage(ctx context.Context, taskID, stage string) {
	e.updateTask(ctx, taskID, func(t *store.Task) { t.Stage = stage })
}

func (e *Engine) updateTask(ctx context.Context, taskID string, fn func(*store.Task)) {
	_, err := e.store.UpdateTask(context.WithoutCancel(ctx), taskID, func(t *store.Task) error {
		fn(t)
		return nil
	})
	if err != nil {
		slog.Warn("update task", "task", taskID, "error", err)
	}
}

func (e *Engine) cleanupDownloads(ctx context.Context) {
	expired, err := e.store.ListExpiredDownloads(ctx, time.Now().UTC())
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("list expired downloads", "error", err)
		}
		return
	}
	for _, t := range expired {
		if t.StagingPath != "" {
			if err := os.Remove(t.StagingPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				slog.Warn("remove expired restore", "task", t.ID, "error", err)
				continue
			}
		}
		e.updateTask(ctx, t.ID, func(t *store.Task) { t.StagingPath = "" })
	}
}

func (e *Engine) cleanupLogs(ctx context.Context) {
	now := time.Now().UTC()
	if !e.lastLogPrune.IsZero() && now.Sub(e.lastLogPrune) < time.Hour {
		return
	}
	e.lastLogPrune = now
	n, err := e.store.PruneOldLogs(ctx, now.Add(-e.opts.LogRetention))
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("prune expired operation logs", "error", err)
		}
		return
	}
	if n > 0 {
		slog.Info("pruned expired operation logs", "count", n, "retention", e.opts.LogRetention)
	}
}

// progress throttles task progress and speed updates.
type progress struct {
	e        *Engine
	ctx      context.Context
	taskID   string
	base     int64
	start    time.Time
	last     time.Time
	interval time.Duration
}

func (e *Engine) newProgress(ctx context.Context, taskID string, total int64) *progress {
	e.updateTask(ctx, taskID, func(t *store.Task) {
		t.TotalBytes = total
		t.ProgressBytes = 0
	})
	now := time.Now()
	return &progress{e: e, ctx: ctx, taskID: taskID, start: now, last: now, interval: e.opts.ProgressInterval}
}

// add returns a callback reporting cumulative bytes of one stream step.
func (p *progress) step() func(int64) {
	base := p.base
	return func(n int64) {
		p.base = base + n
		now := time.Now()
		if now.Sub(p.last) < p.interval {
			return
		}
		p.last = now
		p.flush()
	}
}

func (p *progress) flush() {
	done := p.base
	elapsed := time.Since(p.start).Seconds()
	var speed int64
	if elapsed > 0 {
		speed = int64(float64(done) / elapsed)
	}
	p.e.updateTask(p.ctx, p.taskID, func(t *store.Task) {
		t.ProgressBytes = done
		t.SpeedBps = speed
	})
}
