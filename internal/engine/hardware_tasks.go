package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/ghoti-cat/octopus/internal/store"
	"github.com/ghoti-cat/octopus/internal/tape"
)

// SubmitSyncHardware queues an asynchronous sync_hardware task that refreshes
// the changer element map and reconciles tape locations in SQLite.
func (e *Engine) SubmitSyncHardware(ctx context.Context) (store.Task, error) {
	e.resetHardwareRetry()
	return e.createTask(ctx, store.Task{
		Type:  store.TaskTypeSyncHardware,
		Stage: stageQueued,
	})
}

func (e *Engine) runSyncHardware(ctx context.Context, task store.Task, begin func(string) error) error {
	if err := begin(stageSyncingHardware); err != nil {
		return err
	}
	attempt := 0
	for {
		_, err := e.SyncHardware(ctx)
		if err == nil {
			return nil
		}
		if !isHardwareBusy(err) {
			return err
		}
		if werr := e.waitHardwareRetry(ctx, task.ID, attempt, err); werr != nil {
			return werr
		}
		attempt++
		e.setStage(ctx, task.ID, stageSyncingHardware)
	}
}

// SubmitLoadDrive validates the request and queues an asynchronous load_tape
// task on driveID from slot. If another cartridge is mounted when the task
// executes, it is unloaded to its source slot automatically.
func (e *Engine) SubmitLoadDrive(ctx context.Context, driveID string, slot int) (store.Task, error) {
	drive := e.driveByID(driveID)
	if drive == nil {
		return store.Task{}, fmt.Errorf("%w: %s", ErrDriveNotFound, driveID)
	}
	if slot <= 0 {
		return store.Task{}, fmt.Errorf("%w: slot %d", tape.ErrInvalidAddress, slot)
	}
	st, err := e.currentChanger(ctx)
	if err != nil {
		return store.Task{}, err
	}
	s, err := validateLoadSlot(drive, st, slot)
	if err != nil {
		return store.Task{}, err
	}
	return e.createTask(ctx, store.Task{
		Type:            store.TaskTypeLoadTape,
		DriveID:         drive.ID(),
		TargetVolumeTag: s.VolumeTag,
		VolumeTag:       s.VolumeTag,
		TargetSlot:      slot,
		Stage:           stageQueued,
	})
}

// SubmitUnloadDrive validates the request and queues an asynchronous
// unload_tape task on driveID into slot (0 = source or first empty slot).
func (e *Engine) SubmitUnloadDrive(ctx context.Context, driveID string, slot int) (store.Task, error) {
	drive := e.driveByID(driveID)
	if drive == nil {
		return store.Task{}, fmt.Errorf("%w: %s", ErrDriveNotFound, driveID)
	}
	st, err := e.currentChanger(ctx)
	if err != nil {
		return store.Task{}, err
	}
	if slot > 0 {
		s := st.Slot(slot)
		if s == nil {
			return store.Task{}, fmt.Errorf("%w: slot %d", tape.ErrInvalidAddress, slot)
		}
		if s.Full {
			return store.Task{}, fmt.Errorf("%w: slot %d", tape.ErrSlotFull, slot)
		}
	}
	var volTag string
	if el := st.Drive(drive.ChangerAddress()); el != nil && el.Full {
		volTag = el.VolumeTag
	}
	if volTag == "" && !e.sched.isDriveBusy(drive.ID()) && !e.hasQueuedDriveTask(ctx, drive.ID(), store.TaskTypeLoadTape) {
		return store.Task{}, fmt.Errorf("%w: %s", tape.ErrDriveEmpty, drive.ID())
	}
	return e.createTask(ctx, store.Task{
		Type:            store.TaskTypeUnloadTape,
		DriveID:         drive.ID(),
		TargetVolumeTag: volTag,
		VolumeTag:       volTag,
		TargetSlot:      slot,
		Stage:           stageQueued,
	})
}

func (e *Engine) hasQueuedDriveTask(ctx context.Context, driveID, taskType string) bool {
	tasks, err := e.store.ListTasks(ctx, store.TaskFilter{Type: taskType, Status: store.TaskStatusQueued})
	if err != nil {
		return false
	}
	return slices.ContainsFunc(tasks, func(t store.Task) bool { return t.DriveID == driveID })
}

func validateLoadSlot(drive tape.Drive, st *tape.ChangerStatus, slot int) (tape.SlotStatus, error) {
	s := st.Slot(slot)
	if s == nil {
		return tape.SlotStatus{}, fmt.Errorf("%w: slot %d", tape.ErrInvalidAddress, slot)
	}
	if !s.Full {
		return tape.SlotStatus{}, fmt.Errorf("%w: slot %d", tape.ErrSlotEmpty, slot)
	}
	if s.Unsupported {
		return tape.SlotStatus{}, fmt.Errorf("%w: %s", tape.ErrUnsupportedMedia, s.Reason)
	}
	if !tape.IsMediaCompatible(drive.SupportedMedia(), s.MediaType) {
		return tape.SlotStatus{}, fmt.Errorf("%w: %s in %s", tape.ErrIncompatibleMedia, s.VolumeTag, drive.ID())
	}
	return *s, nil
}

func (e *Engine) runDriveTask(
	ctx context.Context,
	task store.Task,
	stage string,
	begin func(string) error,
	exec func(context.Context, store.Task, tape.Drive, *[]string) ([]string, error),
) error {
	var wantTags []string
	if task.TargetVolumeTag != "" {
		wantTags = []string{task.TargetVolumeTag}
	}
	for {
		drive, locked, err := e.sched.claimDriveAndTapes(ctx, task.ID, task.DriveID, wantTags...)
		if err != nil {
			return err
		}
		retryTags, err := e.execDriveTaskLocked(ctx, task, stage, begin, drive, &locked, exec)
		e.sched.releaseDriveAndTapes(drive.ID(), task.ID, locked)
		if len(retryTags) == 0 {
			return err
		}
		wantTags = retryTags
	}
}

// execDriveTaskLocked retains the drive and cartridge leases across hardware-busy
// backoff retries so newly submitted tasks on the same drive cannot overtake an
// already-running load or unload operation.
func (e *Engine) execDriveTaskLocked(
	ctx context.Context,
	task store.Task,
	stage string,
	begin func(string) error,
	drive tape.Drive,
	locked *[]string,
	exec func(context.Context, store.Task, tape.Drive, *[]string) ([]string, error),
) ([]string, error) {
	if err := begin(stage); err != nil {
		return nil, err
	}
	attempt := 0
	for {
		retryTags, err := exec(ctx, task, drive, locked)
		if len(retryTags) > 0 || !isHardwareBusy(err) {
			return retryTags, err
		}
		if werr := e.waitHardwareRetry(ctx, task.ID, attempt, err); werr != nil {
			return nil, werr
		}
		attempt++
		e.setStage(ctx, task.ID, stage)
	}
}

func (e *Engine) runLoadTape(ctx context.Context, task store.Task, begin func(string) error) error {
	return e.runDriveTask(ctx, task, stageLoadingTape, begin, e.execLoadTape)
}

func (e *Engine) execLoadTape(ctx context.Context, task store.Task, drive tape.Drive, locked *[]string) ([]string, error) {
	e.changerMu.Lock()
	defer e.unlockChangerAndWake()
	st, err := e.changer.Status(ctx)
	if err != nil {
		return nil, fmt.Errorf("engine: changer status: %w", err)
	}
	s, err := validateLoadSlot(drive, st, task.TargetSlot)
	if err != nil {
		return nil, err
	}
	var displaced string
	if el := st.Drive(drive.ChangerAddress()); el != nil && el.Full {
		displaced = el.VolumeTag
	}
	for _, tag := range []string{s.VolumeTag, displaced} {
		if tag == "" || slices.Contains(*locked, tag) {
			continue
		}
		if !e.sched.tryLockTape(task.ID, tag) {
			// Another task holds this cartridge; release changerMu & retry atomically.
			retry := slices.Clone(*locked)
			for _, need := range []string{s.VolumeTag, displaced} {
				if need != "" {
					retry = appendUnique(retry, need)
				}
			}
			return retry, nil
		}
		*locked = append(*locked, tag)
	}
	if s.VolumeTag != task.VolumeTag {
		e.updateTask(ctx, task.ID, func(t *store.Task) {
			t.TargetVolumeTag = s.VolumeTag
			t.VolumeTag = s.VolumeTag
		})
	}
	if displaced != "" {
		if displaced == s.VolumeTag {
			return nil, e.refreshAfterMoveLocked(ctx)
		}
		e.setStage(ctx, task.ID, stageUnloadingTape)
		if err := e.unloadToSlotLocked(ctx, st, drive.ChangerAddress(), 0); err != nil {
			_ = e.refreshAfterMoveLocked(ctx)
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	e.setStage(ctx, task.ID, stageLoadingTape)
	moveCtx := context.WithoutCancel(ctx)
	opErr := e.changer.Load(moveCtx, task.TargetSlot, drive.ChangerAddress())
	refreshErr := e.refreshAfterMoveLocked(moveCtx)
	return nil, errors.Join(opErr, refreshErr)
}

func (e *Engine) runUnloadTape(ctx context.Context, task store.Task, begin func(string) error) error {
	return e.runDriveTask(ctx, task, stageUnloadingTape, begin, e.execUnloadTape)
}

func (e *Engine) execUnloadTape(ctx context.Context, task store.Task, drive tape.Drive, locked *[]string) ([]string, error) {
	e.changerMu.Lock()
	defer e.unlockChangerAndWake()
	st, err := e.changer.Status(ctx)
	if err != nil {
		return nil, fmt.Errorf("engine: changer status: %w", err)
	}
	el := st.Drive(drive.ChangerAddress())
	if el == nil || !el.Full {
		return nil, fmt.Errorf("%w: %s", tape.ErrDriveEmpty, drive.ID())
	}
	if el.VolumeTag != "" && !slices.Contains(*locked, el.VolumeTag) {
		if !e.sched.tryLockTape(task.ID, el.VolumeTag) {
			retry := append(slices.Clone(*locked), el.VolumeTag)
			return retry, nil
		}
		*locked = append(*locked, el.VolumeTag)
	}
	if task.VolumeTag == "" && el.VolumeTag != "" {
		e.updateTask(ctx, task.ID, func(t *store.Task) {
			t.TargetVolumeTag = el.VolumeTag
			t.VolumeTag = el.VolumeTag
		})
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	opErr := e.unloadToSlotLocked(ctx, st, drive.ChangerAddress(), task.TargetSlot)
	refreshErr := e.refreshAfterMoveLocked(context.WithoutCancel(ctx))
	return nil, errors.Join(opErr, refreshErr)
}
