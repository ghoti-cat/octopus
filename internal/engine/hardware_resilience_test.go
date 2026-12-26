package engine

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/ghoti-cat/octopus/internal/store"
	"github.com/ghoti-cat/octopus/internal/tape"
)

type busyChanger struct {
	tape.Changer
	statusBusy  atomic.Bool
	loadBusy    atomic.Bool
	statusCalls atomic.Int64
	loadCalls   atomic.Int64
}

func (c *busyChanger) Status(ctx context.Context) (*tape.ChangerStatus, error) {
	c.statusCalls.Add(1)
	if c.statusBusy.Load() {
		return nil, tape.ErrDeviceBusy
	}
	return c.Changer.Status(ctx)
}

func (c *busyChanger) Load(ctx context.Context, slot, driveAddr int) error {
	c.loadCalls.Add(1)
	if c.loadBusy.Load() {
		return tape.ErrDeviceBusy
	}
	return c.Changer.Load(ctx, slot, driveAddr)
}

type busyDrive struct {
	tape.Drive
	rewindBusy atomic.Int64
	openBusy   atomic.Int64
	closeCalls atomic.Int64
}

func (d *busyDrive) Rewind(ctx context.Context) error {
	if d.rewindBusy.Add(-1) >= 0 {
		return syscall.EBUSY
	}
	return d.Drive.Rewind(ctx)
}

func (d *busyDrive) OpenWrite(ctx context.Context) (io.WriteCloser, error) {
	if d.openBusy.Add(-1) >= 0 {
		return nil, syscall.EBUSY
	}
	return d.Drive.OpenWrite(ctx)
}

func (d *busyDrive) Close() error {
	d.closeCalls.Add(1)
	return nil
}

func newResilienceRig(t *testing.T, tapes []string) (*rig, *busyChanger, *busyDrive) {
	t.Helper()
	ctx := t.Context()
	root := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "octopus.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	lib, err := tape.NewMockLibrary(tape.MockConfig{
		RootDir:           filepath.Join(root, "mock"),
		SlotCount:         len(tapes) + 4,
		TapeCapacityBytes: testCap,
		InitialTapes:      tapes,
		Drives:            []tape.MockDriveConfig{{ID: "drive-0", ChangerAddress: 0}},
	})
	if err != nil {
		t.Fatalf("mock library: %v", err)
	}
	ch := &busyChanger{Changer: lib}
	drv := &busyDrive{Drive: lib.Drives()[0]}
	eng, err := New(st, ch, []tape.Drive{drv}, Options{
		StagingDir:           filepath.Join(root, "staging"),
		BlockSize:            testBlock,
		RestoreRetention:     time.Hour,
		ProgressInterval:     time.Millisecond,
		PollInterval:         15 * time.Millisecond,
		HardwareRetryInitial: 10 * time.Millisecond,
		HardwareRetryMax:     25 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("engine: %v", err)
	}
	if err := eng.Start(ctx); err != nil {
		t.Fatalf("start engine: %v", err)
	}
	t.Cleanup(eng.Close)
	return &rig{t: t, ctx: ctx, root: root, st: st, lib: lib, eng: eng}, ch, drv
}

func waitTaskStage(t *testing.T, st *store.Store, ctx context.Context, id, wantStage string) store.Task {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		task, err := st.GetTask(ctx, id)
		if err != nil {
			t.Fatalf("get task %s: %v", id, err)
		}
		if task.Stage == wantStage {
			return task
		}
		time.Sleep(5 * time.Millisecond)
	}
	task, _ := st.GetTask(ctx, id)
	t.Fatalf("task %s did not reach stage %q (last status=%s stage=%s err=%s)", id, wantStage, task.Status, task.Stage, task.ErrorMessage)
	return store.Task{}
}

func TestPreTaskSyncSkipsRemovedTapeAndFailsRestore(t *testing.T) {
	r, _, _ := newResilienceRig(t, []string{"OCT001L6", "OCT002L6"})
	p := r.pool("vm", false, "OCT001L6", "OCT002L6")

	// Archive first file onto OCT001L6, then unload it back to slot 1.
	data1 := testData(smallFile, 11)
	f1 := r.archive(p, "a.bin", data1)
	if len(f1.Fragments) != 1 || f1.Fragments[0].VolumeTag != "OCT001L6" {
		t.Fatalf("f1 fragments = %+v, want OCT001L6", f1.Fragments)
	}
	r.unloadAll()

	// Externally remove OCT001L6 without calling SyncHardware.
	if err := r.lib.RemoveCartridge("OCT001L6"); err != nil {
		t.Fatal(err)
	}

	// Next archive must pre-sync hardware, mark OCT001L6 offline, skip it, and write to OCT002L6.
	data2 := testData(smallFile, 12)
	f2 := r.archive(p, "b.bin", data2)
	if len(f2.Fragments) != 1 || f2.Fragments[0].VolumeTag != "OCT002L6" {
		t.Fatalf("f2 fragments = %+v, want OCT002L6", f2.Fragments)
	}
	t1, err := r.st.GetTape(r.ctx, "OCT001L6")
	if err != nil || t1.Status != store.TapeStatusOffline {
		t.Fatalf("OCT001L6 = %+v err=%v, want offline", t1, err)
	}

	// New restore request for file on the removed tape must be rejected immediately.
	if _, err := r.eng.SubmitRestore(r.ctx, p.ID, f1.ID); err == nil {
		t.Fatal("expected SubmitRestore to reject file on offline tape")
	} else if _, ok := errors.AsType[*UnavailableError](err); !ok {
		t.Fatalf("SubmitRestore err = %v, want *UnavailableError", err)
	}

	// Unload OCT002L6, queue a restore while catalog still thinks OCT002L6 is online,
	// then remove OCT002L6 before dispatch starts it: pre-task sync must fail the restore.
	r.unloadAll()
	r.eng.Close()
	eng2, err := New(r.st, r.lib, r.lib.Drives(), r.eng.opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng2.Close)
	r.eng = eng2

	restoreTask, err := r.eng.SubmitRestore(r.ctx, p.ID, f2.ID)
	if err != nil {
		t.Fatalf("SubmitRestore before external removal: %v", err)
	}
	if err := r.lib.RemoveCartridge("OCT002L6"); err != nil {
		t.Fatal(err)
	}
	if err := r.eng.Start(r.ctx); err != nil {
		t.Fatal(err)
	}
	failed := r.wait(restoreTask.ID, store.TaskStatusFailed)
	if failed.ErrorMessage == "" {
		t.Fatal("expected error message on failed restore")
	}
}

func TestHardwareBusyDefersQueuedTasksUntilReady(t *testing.T) {
	r, ch, _ := newResilienceRig(t, []string{"OCT001L6"})
	p := r.pool("vm", false, "OCT001L6")

	// Simulate front-panel operation leaving the changer not ready.
	ch.statusBusy.Store(true)
	payload := testData(smallFile, 21)
	task, file, err := r.eng.SubmitArchive(r.ctx, p.ID, "busy.bin", "application/octet-stream", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("SubmitArchive: %v", err)
	}

	waiting := waitTaskStage(t, r.st, r.ctx, task.ID, stageWaitingHardware)
	if waiting.Status != store.TaskStatusQueued {
		t.Fatalf("status while busy = %s, want queued", waiting.Status)
	}
	// Let multiple backoff attempts elapse to confirm indefinite deferral without losing staging.
	before := ch.statusCalls.Load()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && ch.statusCalls.Load() < before+3 {
		time.Sleep(5 * time.Millisecond)
	}
	if ch.statusCalls.Load() < before+3 {
		t.Fatalf("expected repeated busy probes, calls=%d before=%d", ch.statusCalls.Load(), before)
	}
	if _, err := os.Stat(task.StagingPath); err != nil {
		t.Fatalf("staged upload should remain intact while deferred: %v", err)
	}

	// Operator finishes on front panel; task resumes and completes automatically.
	ch.statusBusy.Store(false)
	r.wait(task.ID, store.TaskStatusSucceeded)

	r.restore(r.file(file.ID), payload)
}

func TestHardwareBusyDuringMountAndDriveOpRecovers(t *testing.T) {
	r, ch, drv := newResilienceRig(t, []string{"OCT001L6"})
	p := r.pool("vm", false, "OCT001L6")

	// Changer Status succeeds during dispatch, then Load fails busy and drive Rewind/OpenWrite return EBUSY.
	ch.loadBusy.Store(true)
	drv.rewindBusy.Store(2)
	drv.openBusy.Store(1)

	payload := testData(smallFile, 31)
	task, file, err := r.eng.SubmitArchive(r.ctx, p.ID, "mount-busy.bin", "application/octet-stream", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("SubmitArchive: %v", err)
	}
	waitTaskStage(t, r.st, r.ctx, task.ID, stageWaitingHardware)
	if ch.loadCalls.Load() < 1 {
		t.Fatal("expected Load to be attempted before entering waiting_hardware")
	}

	ch.loadBusy.Store(false)
	r.wait(task.ID, store.TaskStatusSucceeded)

	r.restore(r.file(file.ID), payload)
}

func TestHardwareBusyTaskCanBeCanceled(t *testing.T) {
	r, ch, _ := newResilienceRig(t, []string{"OCT001L6"})
	p := r.pool("vm", false, "OCT001L6")

	ch.statusBusy.Store(true)
	task, _, err := r.eng.SubmitArchive(r.ctx, p.ID, "cancel-busy.bin", "application/octet-stream", bytes.NewReader(testData(smallFile, 41)))
	if err != nil {
		t.Fatalf("SubmitArchive: %v", err)
	}
	waitTaskStage(t, r.st, r.ctx, task.ID, stageWaitingHardware)

	canceled, err := r.eng.Cancel(r.ctx, task.ID)
	if err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if canceled.Status != store.TaskStatusCancelled {
		t.Fatalf("canceled status = %s, want cancelled", canceled.Status)
	}
	if _, err := os.Stat(task.StagingPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected staging file removed on cancel, err=%v", err)
	}
}

func TestHardwareBusyRecoveryFailsRestoreWhenTapeRemoved(t *testing.T) {
	r, ch, _ := newResilienceRig(t, []string{"OCT001L6"})
	p := r.pool("vm", false, "OCT001L6")
	f := r.archive(p, "gone.bin", testData(smallFile, 51))
	r.unloadAll()

	// Library becomes busy during load while operator removes OCT001L6 via front panel.
	ch.loadBusy.Store(true)
	rt, err := r.eng.SubmitRestore(r.ctx, p.ID, f.ID)
	if err != nil {
		t.Fatalf("SubmitRestore: %v", err)
	}
	waitTaskStage(t, r.st, r.ctx, rt.ID, stageWaitingHardware)

	if err := r.lib.RemoveCartridge("OCT001L6"); err != nil {
		t.Fatal(err)
	}
	ch.loadBusy.Store(false)

	r.wait(rt.ID, store.TaskStatusFailed)
	t1, err := r.st.GetTape(r.ctx, "OCT001L6")
	if err != nil || t1.Status != store.TapeStatusOffline {
		t.Fatalf("OCT001L6 = %+v err=%v, want offline", t1, err)
	}
}

func TestSyncHardwareClosesIdleDriveOnExternalMediaChange(t *testing.T) {
	r, _, drv := newResilienceRig(t, []string{"OCT001L6", "OCT002L6"})
	p := r.pool("vm", false, "OCT001L6", "OCT002L6")

	// Archive leaves OCT001L6 loaded in drive-0 and drive-0 idle.
	r.archive(p, "loaded.bin", testData(smallFile, 61))
	beforeClose := drv.closeCalls.Load()

	// Simulate operator unloading drive-0 directly on the tape library front panel.
	if err := r.lib.Unload(r.ctx, 0, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := r.eng.SyncHardware(r.ctx); err != nil {
		t.Fatalf("SyncHardware: %v", err)
	}
	if got := drv.closeCalls.Load(); got != beforeClose+1 {
		t.Fatalf("idle drive Close calls = %d, want %d", got, beforeClose+1)
	}

	// Reload OCT001L6 and simulate an active busy drive: SyncHardware must not close it.
	if err := r.lib.Load(r.ctx, 1, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := r.eng.SyncHardware(r.ctx); err != nil {
		t.Fatalf("SyncHardware: %v", err)
	}
	closeAfterReload := drv.closeCalls.Load()

	var wg sync.WaitGroup
	d, err := r.eng.sched.claim(r.ctx, "busy-task", "OCT001L6", "L6", true)
	if err != nil {
		t.Fatal(err)
	}
	wg.Go(func() {
		_ = r.lib.Unload(r.ctx, 0, 0)
		_, _ = r.eng.SyncHardware(r.ctx)
	})
	wg.Wait()
	r.eng.sched.release(d.ID(), "OCT001L6")
	if got := drv.closeCalls.Load(); got != closeAfterReload {
		t.Fatalf("busy drive Close calls = %d, want %d", got, closeAfterReload)
	}
}
