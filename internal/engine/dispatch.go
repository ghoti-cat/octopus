package engine

import (
	"cmp"
	"context"
	"log/slog"
	"maps"
	"slices"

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

func (e *Engine) dispatch(ctx context.Context) {
	if e.shuttingDown.Load() {
		return
	}
	// Snapshot before querying SQLite: a worker can still be marked queued
	// while waiting for its first lease and finish before the query returns.
	e.mu.Lock()
	active := maps.Clone(e.running)
	e.mu.Unlock()
	tasks, err := e.store.ListQueuedTasks(ctx)
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("list queued tasks", "error", err)
		}
		return
	}
	slots := dispatchSlots{driveSet: e.sched.dispatchSnapshot(), writers: make(map[string]bool)}
	slots.trackActive(active)
	var pending []*store.QueuedTask
	queued := make(map[string]bool, len(tasks))
	for i := range tasks {
		t := &tasks[i]
		if _, ok := active[t.ID]; ok {
			continue
		}
		if t.Type == store.TaskTypeSyncHardware {
			e.startTask(ctx, t.Task, taskSlot{})
			continue
		}
		pending = append(pending, t)
		queued[t.ID] = true
	}
	e.queue.discardMissing(queued)

	var targets map[string]store.Tape
	if slices.ContainsFunc(pending, func(t *store.QueuedTask) bool { return t.Type == store.TaskTypeArchive }) {
		tapes, err := e.store.ListArchiveTapes(ctx)
		if err != nil {
			if ctx.Err() == nil {
				slog.Error("list archive candidates", "error", err)
			}
			return
		}
		targets = slots.archiveTargets(tapes)
	}
	for len(pending) > 0 && !e.shuttingDown.Load() {
		job := e.queue.next(slots.ready(pending, targets))
		if job == nil {
			return
		}
		i := slices.Index(pending, job.QueuedTask)
		pending = slices.Delete(pending, i, i+1)
		slots.reserve(job.ID, job.taskSlot)
		e.startTask(ctx, job.Task, job.taskSlot)
		if job.drive == "" {
			return
		}
	}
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
