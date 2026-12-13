package engine

import (
	"bytes"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/ghoti-cat/octopus/internal/store"
	"github.com/ghoti-cat/octopus/internal/tape"
)

// Replace the idle engine so the entire queue is visible on the first dispatch.
func prepareDispatcher(r *rig, drives []tape.Drive) func() {
	r.t.Helper()
	r.eng.Close()
	eng, err := New(r.st, r.lib, drives, r.eng.opts)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(eng.Close)
	r.eng = eng
	return func() {
		r.t.Helper()
		if err := eng.Start(r.ctx); err != nil {
			r.t.Fatal(err)
		}
	}
}

func queueArchive(r *rig, pool store.Pool, key string) store.Task {
	r.t.Helper()
	task, _, err := r.eng.SubmitArchive(r.ctx, pool.ID, key, "", bytes.NewBufferString(key))
	if err != nil {
		r.t.Fatal(err)
	}
	return task
}

// On one drive, each task starts only once it has acquired the drive lease.
func checkStartOrder(r *rig, tasks ...store.Task) {
	r.t.Helper()
	var prev time.Time
	for _, task := range tasks {
		done := r.wait(task.ID, store.TaskStatusSucceeded)
		if done.StartedAt == nil || !done.StartedAt.After(prev) {
			r.t.Fatalf("%s %s started at %v, want after %v", done.Type, done.ObjectKey, done.StartedAt, prev)
		}
		prev = *done.StartedAt
		if done.Type == store.TaskTypeRestore {
			got, err := os.ReadFile(done.StagingPath)
			if err != nil || string(got) != done.ObjectKey {
				r.t.Fatalf("restored %s = %q, err = %v", done.ObjectKey, got, err)
			}
		}
	}
}

func TestDispatcherGroupsWritesAndRestoresInTapeOrder(t *testing.T) {
	r := newRig(t, rigConfig{tapes: []string{"OCT001L6", "OCT002L6"}, drives: 1})
	a := r.pool("a", false, "OCT001L6")
	b := r.pool("b", false, "OCT002L6")
	start := prepareDispatcher(r, r.lib.Drives())
	first := queueArchive(r, a, "a0")
	other := queueArchive(r, b, "b0")
	second := queueArchive(r, a, "a1")
	start()
	checkStartOrder(r, first, second, other)

	r.unloadAll()
	start = prepareDispatcher(r, r.lib.Drives())
	restore := func(task store.Task) store.Task {
		t.Helper()
		read, err := r.eng.SubmitRestore(r.ctx, task.PoolID, task.FileID)
		if err != nil {
			t.Fatal(err)
		}
		return read
	}
	later := restore(second)
	between := restore(other)
	earlier := restore(first)
	start()
	checkStartOrder(r, earlier, later, between)
}

func TestDispatcherUsesSecondDriveDuringBlockedWrite(t *testing.T) {
	r := newRig(t, rigConfig{tapes: []string{"OCT001L6", "OCT002L6"}, drives: 2})
	a := r.pool("a", false, "OCT001L6")
	b := r.pool("b", false, "OCT002L6")
	drives := r.lib.Drives()
	blocked := &blockingWriteDrive{Drive: drives[0], entered: make(chan struct{}), release: make(chan struct{})}
	drives[0] = blocked
	prepareDispatcher(r, drives)()
	first := queueArchive(r, a, "a0")
	select {
	case <-blocked.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("first archive did not reach the drive")
	}
	second := queueArchive(r, a, "a1")
	other := queueArchive(r, b, "b0")
	r.wait(other.ID, store.TaskStatusSucceeded)
	close(blocked.release)
	checkStartOrder(r, first, second)
}

func TestDispatcherLimitsMountedArchiveBatch(t *testing.T) {
	r := newRig(t, rigConfig{tapes: []string{"OCT001L6", "OCT002L6"}, drives: 1})
	a := r.pool("a", false, "OCT001L6")
	b := r.pool("b", false, "OCT002L6")
	r.archive(a, "loaded", []byte("loaded"))
	start := prepareDispatcher(r, r.lib.Drives())
	waiting := queueArchive(r, b, "waiting")
	var order []store.Task
	for i := range maxAffinityBatch + 1 {
		if i == maxAffinityBatch {
			order = append(order, waiting)
		}
		order = append(order, queueArchive(r, a, fmt.Sprintf("a%d", i)))
	}
	start()
	checkStartOrder(r, order...)
}
