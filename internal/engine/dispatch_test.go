package engine

import (
	"fmt"
	"slices"
	"testing"

	"github.com/ghoti-cat/octopus/internal/store"
	"github.com/ghoti-cat/octopus/internal/tape"
)

func TestDispatchQueueBusyPoolYields(t *testing.T) {
	var queue dispatchQueue
	cold := func(pool string) *dispatchJob {
		return &dispatchJob{QueuedTask: &store.QueuedTask{
			ID: pool, PoolID: pool, Type: store.TaskTypeArchive,
		}}
	}
	// The older cold pools must both get a turn even as new requests
	// for earlier files on the mounted cartridge keep arriving.
	ready := []*dispatchJob{cold("b"), cold("c")}
	addRead := func(n int) {
		ready = append(ready, &dispatchJob{
			QueuedTask: &store.QueuedTask{
				ID: fmt.Sprint(n), PoolID: "a", Type: store.TaskTypeRestore,
				RestoreFileNumber: n,
			},
			tag: "AAA001L6", mounted: true,
		})
	}
	for i := range maxAffinityBatch + 2 {
		addRead(100 + maxAffinityBatch + 1 - i)
	}
	var order []string
	for i := range maxAffinityBatch {
		order = append(order, fmt.Sprint(100+i))
	}
	order = append(order, "b", "c", fmt.Sprint(100+maxAffinityBatch), fmt.Sprint(101+maxAffinityBatch))
	for i, want := range order {
		job := queue.next(ready)
		if job == nil || job.ID != want {
			t.Fatalf("dispatch %d = %+v, want %s", i, job, want)
		}
		idx := slices.Index(ready, job)
		ready = slices.Delete(ready, idx, idx+1)
		addRead(i)
	}
}

func TestDispatchSlotsFollowActualLeases(t *testing.T) {
	lib, err := tape.NewMockLibrary(tape.MockConfig{
		RootDir: t.TempDir(), SlotCount: 3,
		Drives: []tape.MockDriveConfig{
			{ID: "old", ChangerAddress: 0, SupportedMedia: []string{"L5"}},
			{ID: "new", ChangerAddress: 1, SupportedMedia: []string{"L6"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := newScheduler(lib.Drives())
	s.setLoaded("old", "AAA001L5")
	s.setLoaded("new", "AAA002L6")
	if _, err := s.claim(t.Context(), "span", "AAA002L6", "L6", false); err != nil {
		t.Fatal(err)
	}
	defer s.release("new", "AAA002L6")
	slots := dispatchSlots{driveSet: s.dispatchSnapshot(), writers: make(map[string]bool)}
	slots.trackActive(map[string]activeTask{"span": {taskSlot: taskSlot{drive: "old", tag: "AAA001L5", writerPool: "a"}}})
	read := &store.QueuedTask{Type: store.TaskTypeRestore, PoolID: "a", RestoreVolumeTag: "AAA001L5"}
	if got := slots.job(read, store.Tape{}); got == nil || got.drive != "old" || !got.mounted {
		t.Fatalf("previous tape should be free after spanning, got %+v", got)
	}
	read.RestoreVolumeTag = "BBB001L6"
	if got := slots.job(read, store.Tape{}); got != nil {
		t.Fatalf("only compatible drive busy, got %+v", got)
	}
	write := &store.QueuedTask{Type: store.TaskTypeArchive, PoolID: "a"}
	if got := slots.job(write, store.Tape{}); got != nil {
		t.Fatalf("second writer in active pool, got %+v", got)
	}
}

func TestDispatchPreservesWriterAndRobotOrder(t *testing.T) {
	r := newRig(t, rigConfig{tapes: []string{"OCT001L6"}, drives: 2})
	slots := dispatchSlots{driveSet: r.eng.sched.dispatchSnapshot(), writers: make(map[string]bool)}
	slots.loaded["drive-0"] = "OCT001L6"
	slots.reserve("swap", taskSlot{drive: "drive-0", tag: "OCT002L6"})
	if d, _ := slots.pickDrive("OCT001L6", "L6"); d != nil {
		t.Fatal("tried to move a cartridge from a drive during a swap")
	}
	first := &store.QueuedTask{PoolID: "p", Type: store.TaskTypeArchive}
	reorg := &store.QueuedTask{PoolID: "p", Type: store.TaskTypeReorganizePool}
	last := &store.QueuedTask{PoolID: "p", Type: store.TaskTypeArchive}
	load := &store.QueuedTask{DriveID: "drive-1", Type: store.TaskTypeLoadTape, TargetVolumeTag: "OCT002L6"}
	unload := &store.QueuedTask{DriveID: "drive-1", Type: store.TaskTypeUnloadTape}
	for _, want := range []*store.QueuedTask{first, reorg} {
		pending := []*store.QueuedTask{load, unload, reorg, last}
		if want == first {
			pending = append([]*store.QueuedTask{first}, pending...)
		}
		if got := slots.ready(pending, nil); len(got) != 1 || got[0].QueuedTask != want {
			t.Fatalf("ready = %+v, want only %s", got, want.Type)
		}
	}
}
