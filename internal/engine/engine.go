// Package engine runs the asynchronous Octopus tape tasks (archive, restore,
// scan_tape, reorganize_pool) and arbitrates the changer and drives.
package engine

import (
	"cmp"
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
	StagingDir         string
	BlockSize          int
	RestoreRetention   time.Duration
	LogRetention       time.Duration
	MultipartRetention time.Duration
	// DefaultCapacityBytes is used for cartridges with unknown media type.
	DefaultCapacityBytes int64
	// ProgressInterval throttles task progress writes (default 500ms).
	ProgressInterval time.Duration
	// PollInterval is the dispatcher fallback polling period (default 2s).
	PollInterval time.Duration
	// ShutdownDrainTimeout is how long Close waits for active tasks to finish
	// before canceling them. A non-positive value cancels immediately.
	ShutdownDrainTimeout time.Duration
	// StartupSyncRetryDelay is the base backoff between initial SyncHardware
	// retries on transient changer errors (default 1s).
	StartupSyncRetryDelay time.Duration
	// HardwareRetryInitial is the initial backoff when the changer or drive is
	// temporarily busy or not ready (default 5s).
	HardwareRetryInitial time.Duration
	// HardwareRetryMax caps exponential backoff while waiting for busy
	// hardware to become ready (default 30s).
	HardwareRetryMax time.Duration
}

// Engine schedules and executes tape tasks.
type Engine struct {
	// Immutable configuration and dependencies initialized in New.
	store   *store.Store
	changer tape.Changer
	drives  []tape.Drive
	opts    Options
	sched   *scheduler
	wake    chan struct{}

	// diskSpaceFn overrides diskSpace in tests.
	diskSpaceFn func(string) (int64, int64, error)

	// changerMu serializes physical changer queries, robotic moves, and catalog reconciliation.
	changerMu sync.Mutex

	// mu guards active task lifecycle, hardware-busy backoff state, and shutdown cancel funcs.
	mu                   sync.Mutex
	running              map[string]activeTask
	hardwareBusyAttempts int
	hardwareRetryAt      time.Time
	taskCtx              context.Context
	stopLoop             context.CancelFunc
	stopTasks            context.CancelFunc

	// multipartMu guards per-upload reference-counted RWMutexes in multipartLocks.
	multipartMu    sync.Mutex
	multipartLocks map[string]*uploadLock

	// Owned exclusively by the single background dispatcher loop goroutine.
	queue        dispatchQueue
	lastLogPrune time.Time

	// WaitGroups and atomic state shared across goroutines without locks.
	wg              sync.WaitGroup
	taskWg          sync.WaitGroup
	lastChanger     atomic.Pointer[tape.ChangerStatus]
	dispatchStalled atomic.Bool
	shuttingDown    atomic.Bool
	relocated       struct{ direct, staged atomic.Int64 }
}

// New constructs an Engine and prepares the staging directories.
func New(st *store.Store, changer tape.Changer, drives []tape.Drive, opts Options) (*Engine, error) {
	opts.BlockSize = cmp.Or(max(0, opts.BlockSize), tape.DefaultBlockSize)
	opts.RestoreRetention = cmp.Or(max(0, opts.RestoreRetention), 60*time.Minute)
	opts.LogRetention = cmp.Or(max(0, opts.LogRetention), 365*24*time.Hour)
	opts.MultipartRetention = cmp.Or(max(0, opts.MultipartRetention), 72*time.Hour)
	opts.ProgressInterval = cmp.Or(max(0, opts.ProgressInterval), 500*time.Millisecond)
	opts.PollInterval = cmp.Or(max(0, opts.PollInterval), 2*time.Second)
	opts.StartupSyncRetryDelay = cmp.Or(max(0, opts.StartupSyncRetryDelay), time.Second)
	opts.HardwareRetryInitial = cmp.Or(max(0, opts.HardwareRetryInitial), 5*time.Second)
	opts.HardwareRetryMax = max(cmp.Or(max(0, opts.HardwareRetryMax), 30*time.Second), opts.HardwareRetryInitial)
	for _, dir := range []string{uploadsDir, restoresDir, reorgDir, multipartDir} {
		if err := os.MkdirAll(filepath.Join(opts.StagingDir, dir), 0o750); err != nil {
			return nil, fmt.Errorf("engine: create staging dir: %w", err)
		}
	}
	return &Engine{
		store:          st,
		changer:        changer,
		drives:         drives,
		opts:           opts,
		sched:          newScheduler(drives),
		running:        make(map[string]activeTask),
		multipartLocks: make(map[string]*uploadLock),
		wake:           make(chan struct{}, 1),
	}, nil
}

const (
	uploadsDir   = "uploads"
	restoresDir  = "restores"
	reorgDir     = "reorganize"
	multipartDir = "multipart"
)

// Task stage names reported in store.Task.Stage.
const (
	stageQueued                = "queued"
	stagePlanning              = "planning"
	stageVerifying             = "verifying"
	stageWaitingHardware       = "waiting_hardware"
	stageLoadingTape           = "loading_tape"
	stageUnloadingTape         = "unloading_tape"
	stageSyncingHardware       = "syncing_hardware"
	stageEvictingOldest        = "evicting_oldest"
	stageWriting               = "writing"
	stageReading               = "reading"
	stageScanning              = "scanning"
	stageZeroIOReclaim         = "zero_io_reclaim"
	stageStagingToDisk         = "staging_to_disk"
	stageWritingFromStaging    = "writing_from_staging"
	stageStreamingDriveToDrive = "streaming_drive_to_drive"
	stageReorderingPool        = "reordering_pool"
	stageNothingToDo           = "nothing_to_do"
	stageCompleted             = "completed"
	stageFailed                = store.TaskStatusFailed
)

// Start recovers interrupted tasks, orphaned files, and staging directories,
// reconciles hardware, replays any incomplete in-place reorganization, and
// launches the dispatcher. Close stops it.
func (e *Engine) Start(ctx context.Context) error {
	if n, err := e.store.FailInterruptedTasks(ctx); err != nil {
		return fmt.Errorf("engine: fail interrupted tasks: %w", err)
	} else if n > 0 {
		slog.Warn("marked interrupted tasks as failed", "count", n)
	}
	if n, err := e.store.FailOrphanedFiles(ctx); err != nil {
		return fmt.Errorf("engine: fail orphaned files: %w", err)
	} else if n > 0 {
		slog.Warn("marked orphaned staging/archiving files as failed", "count", n)
	}
	e.sweepOrphanedStaging(ctx)
	e.syncHardwareStartup(ctx)
	e.recoverReorganize(ctx)
	baseCtx := context.WithoutCancel(ctx)
	loopCtx, stopLoop := context.WithCancel(baseCtx)
	taskCtx, stopTasks := context.WithCancel(baseCtx)
	e.mu.Lock()
	e.taskCtx = taskCtx
	e.stopLoop = stopLoop
	e.stopTasks = stopTasks
	e.mu.Unlock()
	e.shuttingDown.Store(false)
	e.wg.Go(func() { e.loop(loopCtx) })
	return nil
}

func (e *Engine) syncHardwareStartup(ctx context.Context) {
	const maxAttempts = 3
	var err error
	for attempt := range maxAttempts {
		if _, err = e.SyncHardware(ctx); err == nil {
			return
		}
		if attempt == maxAttempts-1 || ctx.Err() != nil {
			break
		}
		wait := e.opts.StartupSyncRetryDelay * time.Duration(attempt+1)
		slog.Warn("initial hardware sync failed; retrying", "attempt", attempt+1, "retry_in", wait, "error", err)
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
	slog.Warn("initial hardware sync failed", "error", err)
}

// BeginDrain stops dispatching new queued tasks while allowing already running
// tasks to continue until Close finishes draining or cancels them.
func (e *Engine) BeginDrain() {
	e.shuttingDown.Store(true)
	e.mu.Lock()
	stopLoop := e.stopLoop
	e.mu.Unlock()
	if stopLoop != nil {
		stopLoop()
	}
}

func (e *Engine) activeTaskCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.running)
}

func (e *Engine) cancelTasks() {
	e.mu.Lock()
	stopTasks := e.stopTasks
	e.mu.Unlock()
	if stopTasks != nil {
		stopTasks()
	}
}

// Close drains the dispatcher, optionally waits up to ShutdownDrainTimeout for
// active tasks to complete cleanly, cancels any remaining tasks, and closes
// open drive descriptors. Waiting or uncommitted archive tasks are left queued
// so they resume after restart.
func (e *Engine) Close() {
	e.BeginDrain()
	e.wg.Wait()
	if e.opts.ShutdownDrainTimeout > 0 {
		done := make(chan struct{})
		go func() {
			e.taskWg.Wait()
			close(done)
		}()
		if active := e.activeTaskCount(); active > 0 {
			slog.Info("draining active tasks before shutdown", "active", active, "timeout", e.opts.ShutdownDrainTimeout)
		}
		timer := time.NewTimer(e.opts.ShutdownDrainTimeout)
		select {
		case <-done:
			timer.Stop()
		case <-timer.C:
			slog.Warn("shutdown drain timeout reached; canceling remaining tasks", "active", e.activeTaskCount())
			e.cancelTasks()
			<-done
		}
	} else {
		e.cancelTasks()
		e.taskWg.Wait()
	}
	for _, d := range e.drives {
		if c, ok := d.(io.Closer); ok {
			_ = c.Close()
		}
	}
}

// sweepOrphanedStaging removes entries in staging/uploads, staging/restores,
// and staging/multipart that are not referenced by any queued/running task,
// unexpired restore, or active multipart upload.
func (e *Engine) sweepOrphanedStaging(ctx context.Context) {
	refs, err := e.store.ListReferencedStagingPaths(ctx, time.Now().UTC())
	if err != nil {
		slog.Warn("list referenced staging paths", "error", err)
		return
	}
	keep := make(map[string]bool, len(refs))
	for _, p := range refs {
		keep[filepath.Clean(p)] = true
	}
	for _, sub := range []string{uploadsDir, restoresDir} {
		dir := filepath.Join(e.opts.StagingDir, sub)
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() && sub != uploadsDir {
				continue
			}
			full := filepath.Clean(filepath.Join(dir, entry.Name()))
			if keep[full] {
				continue
			}
			if err := os.RemoveAll(full); err != nil && !errors.Is(err, os.ErrNotExist) {
				slog.Warn("remove orphaned staging entry", "path", full, "error", err)
			} else {
				slog.Info("removed orphaned staging entry", "path", full)
			}
		}
	}
	e.sweepOrphanedMultipart(ctx)
}

func (e *Engine) sweepOrphanedMultipart(ctx context.Context) {
	activeUploads, err := e.store.ListAllMultipartUploadIDs(ctx)
	if err != nil {
		slog.Warn("list active multipart uploads", "error", err)
		return
	}
	keepUploads := make(map[string]bool, len(activeUploads))
	for _, id := range activeUploads {
		keepUploads[id] = true
	}
	mpDir := filepath.Join(e.opts.StagingDir, multipartDir)
	entries, err := os.ReadDir(mpDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if keepUploads[entry.Name()] {
			continue
		}
		full := filepath.Join(mpDir, entry.Name())
		if err := os.RemoveAll(full); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Warn("remove orphaned multipart dir", "path", full, "error", err)
		} else {
			slog.Info("removed orphaned multipart dir", "path", full)
		}
	}
}

// appendUnique appends each value in vals not already present in s.
func appendUnique[T comparable](s []T, vals ...T) []T {
	for _, v := range vals {
		if !slices.Contains(s, v) {
			s = append(s, v)
		}
	}
	return s
}

func withTapeGuardValue[T any](s *scheduler, tag string, fn func() (T, error)) (T, error) {
	var out T
	err := s.withTapeGuard(tag, func() error {
		var ferr error
		out, ferr = fn()
		return ferr
	})
	return out, err
}

// SetTapeStatus updates a tape's status after verifying no active task holds
// or pins the cartridge.
func (e *Engine) SetTapeStatus(ctx context.Context, tag, status string) error {
	return e.sched.withTapeGuard(tag, func() error {
		return e.store.SetTapeStatus(ctx, tag, status)
	})
}

// RemoveTapeFromPoolConfirmed removes a tape from its pool after verifying no
// active task holds or pins the cartridge.
func (e *Engine) RemoveTapeFromPoolConfirmed(ctx context.Context, poolID, tag string) ([]store.FileRecord, error) {
	return withTapeGuardValue(e.sched, tag, func() ([]store.FileRecord, error) {
		return e.store.RemoveTapeFromPoolConfirmed(ctx, poolID, tag)
	})
}

// DeleteTapeConfirmed deletes a tape from the catalog after verifying no
// active task holds or pins the cartridge.
func (e *Engine) DeleteTapeConfirmed(ctx context.Context, tag string) ([]store.FileRecord, error) {
	return withTapeGuardValue(e.sched, tag, func() ([]store.FileRecord, error) {
		return e.store.DeleteTapeConfirmed(ctx, tag)
	})
}

// Wake nudges the dispatcher to look for queued tasks.
func (e *Engine) Wake() {
	e.dispatchStalled.Store(false)
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

func (e *Engine) loop(ctx context.Context) {
	ticker := time.NewTicker(e.opts.PollInterval)
	defer ticker.Stop()
	var retryTimer *time.Timer
	var retryCh <-chan time.Time
	defer func() {
		if retryTimer != nil {
			retryTimer.Stop()
		}
	}()
	for {
		retryIn := e.dispatch(ctx)
		if retryTimer != nil {
			retryTimer.Stop()
			retryCh = nil
		}
		if retryIn > 0 {
			if retryTimer == nil {
				retryTimer = time.NewTimer(retryIn)
			} else {
				retryTimer.Reset(retryIn)
			}
			retryCh = retryTimer.C
		}
		e.cleanupDownloads(ctx)
		e.cleanupMultipartUploads(ctx)
		e.cleanupLogs(ctx)
		select {
		case <-ctx.Done():
			return
		case <-e.wake:
		case <-retryCh:
		case <-ticker.C:
		}
	}
}

var (
	errNotQueued         = errors.New("engine: task is no longer queued")
	errRequeueOnShutdown = errors.New("engine: requeue task on shutdown")
)

func (e *Engine) requeueArchiveTask(ctx context.Context, task store.Task) {
	bg := context.WithoutCancel(ctx)
	if task.FileID != "" {
		if err := e.store.SetFileStatus(bg, task.FileID, store.FileStatusStaging); err != nil {
			slog.Warn("reset file to staging on shutdown", "file", task.FileID, "error", err)
		}
	}
	if _, err := e.store.UpdateTask(bg, task.ID, func(t *store.Task) error {
		if t.Status == store.TaskStatusCancelled {
			return nil
		}
		t.Status = store.TaskStatusQueued
		t.Stage = stageQueued
		t.StartedAt = nil
		t.ProgressBytes = 0
		t.SpeedBps = 0
		t.DriveID = ""
		t.VolumeTag = ""
		t.ErrorMessage = ""
		return nil
	}); err != nil {
		slog.Warn("requeue task on shutdown", "task", task.ID, "error", err)
		return
	}
	slog.Info("requeued uncommitted archive task for restart", "task", task.ID, "file", task.FileID)
}

func (e *Engine) run(ctx context.Context, task store.Task) {
	started := false
	begin := func(stage string) error {
		if started {
			e.setStage(ctx, task.ID, stage)
			return nil
		}
		now := time.Now().UTC()
		updated, err := e.store.UpdateTask(ctx, task.ID, func(t *store.Task) error {
			if t.Status != store.TaskStatusQueued {
				return errNotQueued
			}
			t.Status = store.TaskStatusRunning
			t.StartedAt = &now
			t.Stage = stage
			return nil
		})
		if err != nil {
			return err
		}
		task = updated
		started = true
		slog.Info("task started", "task", task.ID, "type", task.Type)
		return nil
	}
	runErr := e.execute(ctx, task, begin)
	if errors.Is(runErr, errNotQueued) {
		return
	}
	if errors.Is(runErr, errRequeueOnShutdown) {
		e.requeueArchiveTask(ctx, task)
		return
	}
	if !started && runErr != nil && e.shuttingDown.Load() && errors.Is(ctx.Err(), context.Canceled) {
		slog.Info("leaving queued task for restart", "task", task.ID, "type", task.Type)
		return
	}
	e.finish(ctx, task, runErr)
}

func (e *Engine) execute(ctx context.Context, task store.Task, begin func(string) error) error {
	switch task.Type {
	case store.TaskTypeArchive:
		return e.runArchive(ctx, task, begin)
	case store.TaskTypeRestore:
		return e.runRestore(ctx, task, begin)
	case store.TaskTypeScanTape:
		return e.runScan(ctx, task, begin)
	case store.TaskTypeReorganizePool:
		return e.runReorganize(ctx, task, begin)
	case store.TaskTypeLoadTape:
		return e.runLoadTape(ctx, task, begin)
	case store.TaskTypeUnloadTape:
		return e.runUnloadTape(ctx, task, begin)
	case store.TaskTypeSyncHardware:
		return e.runSyncHardware(ctx, task, begin)
	default:
		return fmt.Errorf("engine: unknown task type %q", task.Type)
	}
}

func (e *Engine) finish(ctx context.Context, task store.Task, runErr error) {
	canceled := runErr != nil && errors.Is(ctx.Err(), context.Canceled)
	bg := context.WithoutCancel(ctx)
	now := time.Now().UTC()
	updated, err := e.store.UpdateTask(bg, task.ID, func(t *store.Task) error {
		if t.Status == store.TaskStatusCancelled {
			return nil
		}
		t.FinishedAt = &now
		t.SpeedBps = 0
		switch {
		case runErr == nil:
			t.Status = store.TaskStatusSucceeded
			t.Stage = stageCompleted
		case canceled:
			t.Status = store.TaskStatusCancelled
			t.Stage = store.TaskStatusCancelled
			t.ErrorMessage = store.TaskStatusCancelled
		default:
			t.Status = store.TaskStatusFailed
			t.Stage = stageFailed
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
}

// recordTaskLog records a system operation log entry only when a background
// task fails, avoiding redundant duplicates for normal succeeded completions.
func (e *Engine) recordTaskLog(ctx context.Context, t store.Task) {
	if t.Status != store.TaskStatusFailed {
		return
	}
	target := cmp.Or(t.ObjectKey, t.TargetVolumeTag, t.PoolName, t.DriveID)
	if err := e.store.RecordLog(ctx, store.OperationLog{
		ActorName:  "system",
		Action:     "task." + t.Type,
		TargetType: "task",
		TargetID:   target,
		Status:     t.Status,
		Detail:     t.ErrorMessage,
	}); err != nil {
		slog.Warn("record task operation log", "task", t.ID, "error", err)
	}
}

// Cancel cancels a queued or running task.
func (e *Engine) Cancel(ctx context.Context, taskID string) (store.Task, error) {
	now := time.Now().UTC()
	var queued store.Task
	task, err := e.store.UpdateTask(ctx, taskID, func(t *store.Task) error {
		switch t.Status {
		case store.TaskStatusQueued:
			queued = *t // Keep the upload path for cleanup after the transaction.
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
	active, ok := e.running[taskID]
	e.mu.Unlock()
	if ok {
		active.cancel()
	}
	if queued.ID != "" {
		if queued.Type == store.TaskTypeArchive {
			e.abandonArchive(ctx, queued)
		}
		e.Wake()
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

func isTerminalTaskStatus(status string) bool {
	return status == store.TaskStatusSucceeded || status == store.TaskStatusFailed || status == store.TaskStatusCancelled
}

func (e *Engine) updateTask(ctx context.Context, taskID string, fn func(*store.Task)) {
	if taskID == "" {
		return
	}
	_, err := e.store.UpdateTask(context.WithoutCancel(ctx), taskID, func(t *store.Task) error {
		if isTerminalTaskStatus(t.Status) {
			return nil
		}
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
		if _, err := e.store.UpdateTask(context.WithoutCancel(ctx), t.ID, func(t *store.Task) error {
			t.StagingPath = ""
			return nil
		}); err != nil {
			slog.Warn("update task", "task", t.ID, "error", err)
		}
	}
}

func (e *Engine) cleanupLogs(ctx context.Context) {
	now := time.Now().UTC()
	if !e.lastLogPrune.IsZero() && now.Sub(e.lastLogPrune) < time.Hour {
		return
	}
	e.lastLogPrune = now
	cutoff := now.Add(-e.opts.LogRetention)
	n, err := e.store.PruneOldLogs(ctx, cutoff)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("prune expired operation logs", "error", err)
		}
	} else if n > 0 {
		slog.Info("pruned expired operation logs", "count", n, "retention", e.opts.LogRetention)
	}
	tn, err := e.store.PruneOldTasks(ctx, cutoff)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("prune expired tasks", "error", err)
		}
	} else if tn > 0 {
		slog.Info("pruned expired tasks", "count", tn, "retention", e.opts.LogRetention)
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
