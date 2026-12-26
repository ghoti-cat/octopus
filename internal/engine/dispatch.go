package engine

import (
	"cmp"
	"context"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/ghoti-cat/octopus/internal/store"
	"github.com/ghoti-cat/octopus/internal/tape"
)

// A turn contains a fixed set of tasks. New arrivals cannot extend a turn,
// even if they need the loaded tape or have a lower tape file number.
const maxAffinityBatch = 4

type dispatchQueue struct {
	batches []dispatchBatch // owned by the dispatch loop
}

type dispatchBatch struct {
	ids  []string
	left int // starts remaining before yielding to other pools
}

// discardMissing drops canceled tasks without changing turn order.
func (q *dispatchQueue) discardMissing(queued map[string]bool) {
	for i := range q.batches {
		b := &q.batches[i]
		b.ids = slices.DeleteFunc(b.ids, func(id string) bool { return !queued[id] })
	}
	q.batches = slices.DeleteFunc(q.batches, func(b dispatchBatch) bool { return len(b.ids) == 0 })
}

type taskSlot struct {
	drive, tag, writerPool string
}

type activeTask struct {
	taskSlot
	cancel context.CancelFunc
}

type dispatchJob struct {
	*store.QueuedTask
	taskSlot
	mounted bool
}

// next keeps the remaining file order when a large restore batch yields.
// Temporarily blocked turns retain their place for the next free drive.
func (q *dispatchQueue) next(ready []*dispatchJob) *dispatchJob {
	if len(ready) == 0 {
		return nil
	}
	byID := make(map[string]*dispatchJob, len(ready))
	for _, job := range ready {
		byID[job.ID] = job
	}
	planned := make(map[string]bool)
	for _, batch := range q.batches {
		for _, id := range batch.ids {
			if job := byID[id]; job != nil {
				planned[job.PoolID] = true
				break
			}
		}
	}
	q.addBatches(ready, planned)
	for i, batch := range q.batches {
		j := slices.IndexFunc(batch.ids, func(id string) bool { return byID[id] != nil })
		if j < 0 {
			continue
		}
		job := byID[batch.ids[j]]
		batch.ids = slices.Delete(batch.ids, j, j+1)
		batch.left--
		switch {
		case len(batch.ids) == 0:
			q.batches = slices.Delete(q.batches, i, i+1)
		case batch.left == 0:
			batch.left = maxAffinityBatch
			q.batches = append(slices.Delete(q.batches, i, i+1), batch)
		default:
			q.batches[i] = batch
		}
		return job
	}
	return nil
}

// addBatches takes a fixed snapshot beginning at each pool's oldest ready
// task. Only newly admitted batches compete for mounted-tape preference.
func (q *dispatchQueue) addBatches(ready []*dispatchJob, planned map[string]bool) {
	var pools []string
	groups := make(map[string][]*dispatchJob)
	for _, job := range ready {
		pool := job.PoolID
		if planned[pool] {
			continue
		}
		group := groups[pool]
		switch {
		case len(group) == 0:
			pools = append(pools, pool)
		case group[0].Type != job.Type:
			planned[pool] = true
			continue
		case job.Type == store.TaskTypeRestore:
			if job.tag == "" || job.tag != group[0].tag {
				continue
			}
		case job.Type != store.TaskTypeArchive || len(group) >= maxAffinityBatch:
			planned[pool] = true
			continue
		}
		groups[pool] = append(group, job)
	}

	var cold []dispatchBatch
	for _, pool := range pools {
		group := groups[pool]
		if group[0].Type == store.TaskTypeRestore {
			slices.SortStableFunc(group, func(a, b *dispatchJob) int {
				return cmp.Compare(a.RestoreFileNumber, b.RestoreFileNumber)
			})
		}
		batch := dispatchBatch{ids: make([]string, len(group)), left: maxAffinityBatch}
		for i, job := range group {
			batch.ids[i] = job.ID
		}
		if group[0].mounted {
			q.batches = append(q.batches, batch)
		} else {
			cold = append(cold, batch)
		}
	}
	q.batches = append(q.batches, cold...)
}

// dispatchSlots predicts initial resource use only. Actual tape selection,
// eviction, spanning and exclusive leases remain in the workers.
type dispatchSlots struct {
	driveSet
	writers map[string]bool
}

func (s *dispatchSlots) trackActive(active map[string]activeTask) {
	leased := make(map[string]bool, len(s.busy))
	for _, id := range s.busy {
		leased[id] = true
	}
	for id, task := range active {
		// A worker may have switched drives or spanned onto another tape.
		// Once leased, the actual resources supersede the initial hints.
		if leased[id] {
			task.drive, task.tag = "", ""
		}
		s.reserve(id, task.taskSlot)
	}
}

func (s *dispatchSlots) reserve(id string, slot taskSlot) {
	if slot.drive != "" {
		s.busy[slot.drive] = id
	}
	if slot.tag != "" {
		s.tapes[slot.tag] = id
	}
	if slot.writerPool != "" {
		s.writers[slot.writerPool] = true
	}
}

func (s *dispatchSlots) archiveTargets(tapes []store.ArchiveTape) map[string]store.Tape {
	targets := make(map[string]store.Tape)
	for _, t := range tapes {
		if targets[t.PoolID].VolumeTag != "" || !s.supports(t.MediaType) {
			continue
		}
		if t.Status == store.TapeStatusBlank || tapeHasWritableRoom(t.Tape, t.Compression, false) {
			targets[t.PoolID] = t.Tape
		}
	}
	return targets
}

func (s *dispatchSlots) job(t *store.QueuedTask, target store.Tape) *dispatchJob {
	job := &dispatchJob{QueuedTask: t}
	job.tag = cmp.Or(t.RestoreVolumeTag, t.TargetVolumeTag)
	media := tape.ClassifyVolumeTag(job.tag, 0).MediaType
	switch t.Type {
	case store.TaskTypeArchive:
		job.tag, media = target.VolumeTag, target.MediaType
		job.writerPool = t.PoolID
	case store.TaskTypeReorganizePool:
		job.writerPool = t.PoolID
	case store.TaskTypeLoadTape, store.TaskTypeUnloadTape:
		job.drive = t.DriveID
	}
	if s.writers[job.writerPool] || s.tapes[job.tag] != "" || s.busy[job.drive] != "" {
		return nil
	}
	if job.drive != "" {
		return job
	}
	d, compatible := s.pickDrive(job.tag, media)
	if !compatible {
		return job // Let the worker report the error instead of waiting forever.
	}
	if d == nil {
		return nil
	}
	job.drive = d.ID()
	job.mounted = job.tag != "" && s.loaded[job.drive] == job.tag
	return job
}

func (s *dispatchSlots) ready(tasks []*store.QueuedTask, targets map[string]store.Tape) []*dispatchJob {
	var ready []*dispatchJob
	writers := make(map[string]string)
	manual := make(map[string]bool)
	for _, t := range tasks {
		switch t.Type {
		case store.TaskTypeArchive, store.TaskTypeReorganizePool:
			// A queued reorganization separates earlier and later archives.
			prev := writers[t.PoolID]
			if prev == store.TaskTypeReorganizePool {
				continue
			}
			writers[t.PoolID] = t.Type
			if t.Type == store.TaskTypeReorganizePool && prev != "" {
				continue
			}
		case store.TaskTypeLoadTape, store.TaskTypeUnloadTape:
			if manual[t.DriveID] {
				continue
			}
			manual[t.DriveID] = true
		}
		if job := s.job(t, targets[t.PoolID]); job != nil {
			ready = append(ready, job)
		}
	}
	return ready
}

func (s *dispatchSlots) hasIdleDrive() bool {
	if len(s.drives) == 0 {
		return true
	}
	for _, d := range s.drives {
		id := d.ID()
		if s.isPresent(id) && s.busy[id] == "" {
			return true
		}
	}
	return false
}

func (e *Engine) canDispatchAny(tasks []*store.QueuedTask, slots dispatchSlots) bool {
	idleDrive := slots.hasIdleDrive() || e.cachedChanger() == nil
	for _, t := range tasks {
		if t.Type == store.TaskTypeSyncHardware {
			return true
		}
		if (t.Type == store.TaskTypeArchive || t.Type == store.TaskTypeReorganizePool) && slots.writers[t.PoolID] {
			continue
		}
		if (t.Type == store.TaskTypeLoadTape || t.Type == store.TaskTypeUnloadTape) && slots.busy[t.DriveID] != "" {
			continue
		}
		if idleDrive {
			return true
		}
	}
	return false
}

func (e *Engine) syncBeforeDispatch(ctx context.Context) (ready bool, retryIn time.Duration) {
	now := time.Now().UTC()
	e.mu.Lock()
	retryAt := e.hardwareRetryAt
	e.mu.Unlock()
	if !retryAt.IsZero() && now.Before(retryAt) {
		return false, retryAt.Sub(now)
	}
	if !e.changerMu.TryLock() {
		// A running task is currently performing a robotic move and will
		// refresh the catalog and wake the dispatcher when it finishes.
		return false, 0
	}
	_, err := e.refreshLocked(ctx)
	e.changerMu.Unlock()
	if err == nil {
		e.mu.Lock()
		prevAttempts := e.hardwareBusyAttempts
		e.hardwareBusyAttempts = 0
		e.hardwareRetryAt = time.Time{}
		e.mu.Unlock()
		if prevAttempts > 0 {
			slog.Info("hardware ready; resuming task dispatch", "previous_attempts", prevAttempts)
		}
		return true, 0
	}
	if isHardwareBusy(err) {
		e.mu.Lock()
		attempt := e.hardwareBusyAttempts
		delay := e.hardwareRetryDelay(attempt)
		e.hardwareBusyAttempts++
		e.hardwareRetryAt = time.Now().UTC().Add(delay)
		e.mu.Unlock()
		slog.Warn("hardware busy before dispatch; deferring queued tasks", "attempt", attempt+1, "retry_in", delay, "error", err)
		return false, delay
	}
	if ctx.Err() != nil {
		return false, 0
	}
	e.clearHardwareBusy()
	slog.Warn("pre-task hardware sync failed", "error", err)
	return true, 0
}

func (e *Engine) setQueuedStage(ctx context.Context, taskID, stage string) {
	_, err := e.store.UpdateTask(context.WithoutCancel(ctx), taskID, func(t *store.Task) error {
		if t.Status != store.TaskStatusQueued || t.Stage == stage {
			return nil
		}
		t.Stage = stage
		return nil
	})
	if err != nil {
		slog.Warn("update queued task stage", "task", taskID, "stage", stage, "error", err)
	}
}

func (e *Engine) markTasksWaitingHardware(ctx context.Context, tasks []*store.QueuedTask) {
	for _, t := range tasks {
		if t.Stage != stageWaitingHardware {
			e.setQueuedStage(ctx, t.ID, stageWaitingHardware)
		}
	}
}

func (e *Engine) dispatch(ctx context.Context) time.Duration {
	if e.shuttingDown.Load() {
		return 0
	}
	// Snapshot before querying SQLite: a worker can still be marked queued
	// while waiting for its first lease and finish before the query returns.
	e.mu.Lock()
	active := maps.Clone(e.running)
	busyAttempts := e.hardwareBusyAttempts
	e.mu.Unlock()
	tasks, err := e.store.ListQueuedTasks(ctx)
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("list queued tasks", "error", err)
		}
		return 0
	}
	unstarted := e.startQueuedSyncs(ctx, tasks, active)
	if len(unstarted) == 0 {
		e.clearHardwareBusy()
		e.queue.discardMissing(nil)
		return 0
	}
	slots := e.snapshotSlots(active)
	if e.canDispatchAny(unstarted, slots) && (busyAttempts > 0 || !e.dispatchStalled.Load()) {
		ready, retryIn := e.syncBeforeDispatch(ctx)
		if !ready {
			if retryIn > 0 {
				e.markTasksWaitingHardware(ctx, unstarted)
			}
			return retryIn
		}
		slots = e.snapshotSlots(active)
	}
	if !e.dispatchReady(ctx, unstarted, &slots) && e.canDispatchAny(unstarted, slots) {
		e.dispatchStalled.Store(true)
	}
	return 0
}

// startQueuedSyncs starts explicit sync_hardware tasks immediately so they run
// and defer on busy hardware themselves instead of triggering a duplicate
// pre-dispatch sync first. It returns the remaining unstarted tasks.
func (e *Engine) startQueuedSyncs(ctx context.Context, tasks []store.QueuedTask, active map[string]activeTask) []*store.QueuedTask {
	unstarted := make([]*store.QueuedTask, 0, len(tasks))
	for i := range tasks {
		t := &tasks[i]
		if _, ok := active[t.ID]; ok {
			continue
		}
		if t.Type == store.TaskTypeSyncHardware {
			e.startTask(ctx, t.Task, taskSlot{})
			continue
		}
		unstarted = append(unstarted, t)
	}
	return unstarted
}

func (e *Engine) snapshotSlots(active map[string]activeTask) dispatchSlots {
	slots := dispatchSlots{driveSet: e.sched.dispatchSnapshot(), writers: make(map[string]bool)}
	slots.trackActive(active)
	return slots
}

func (e *Engine) dispatchReady(ctx context.Context, unstarted []*store.QueuedTask, slots *dispatchSlots) bool {
	pending := slices.Clone(unstarted)
	queued := make(map[string]bool, len(unstarted))
	for _, t := range unstarted {
		queued[t.ID] = true
	}
	e.queue.discardMissing(queued)
	startedAny := false

	var targets map[string]store.Tape
	if slices.ContainsFunc(pending, func(t *store.QueuedTask) bool { return t.Type == store.TaskTypeArchive }) {
		tapes, err := e.store.ListArchiveTapes(ctx)
		if err != nil {
			if ctx.Err() == nil {
				slog.Error("list archive candidates", "error", err)
			}
			return false
		}
		targets = slots.archiveTargets(tapes)
	}
	for len(pending) > 0 && !e.shuttingDown.Load() {
		job := e.queue.next(slots.ready(pending, targets))
		if job == nil {
			break
		}
		i := slices.Index(pending, job.QueuedTask)
		pending = slices.Delete(pending, i, i+1)
		slots.reserve(job.ID, job.taskSlot)
		e.startTask(ctx, job.Task, job.taskSlot)
		startedAny = true
		if job.drive == "" {
			break
		}
	}
	for _, t := range pending {
		if t.Stage == stageWaitingHardware {
			e.setQueuedStage(ctx, t.ID, stageQueued)
		}
	}
	return startedAny
}

func (e *Engine) startTask(ctx context.Context, t store.Task, slot taskSlot) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.shuttingDown.Load() {
		return
	}
	taskCtx, cancel := context.WithCancel(cmp.Or(e.taskCtx, ctx))
	e.running[t.ID] = activeTask{taskSlot: slot, cancel: cancel}
	e.taskWg.Go(func() {
		defer cancel()
		defer func() {
			e.mu.Lock()
			delete(e.running, t.ID)
			e.mu.Unlock()
			if !e.shuttingDown.Load() {
				e.Wake()
			}
		}()
		e.run(taskCtx, t)
	})
}
