package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"syscall"
	"time"

	"github.com/ghoti-cat/octopus/internal/store"
	"github.com/ghoti-cat/octopus/internal/tape"
)

const (
	postMoveRefreshTimeout = 30 * time.Second
	stageWaitingHardware   = "waiting_hardware"
)

func isHardwareBusy(err error) bool {
	return errors.Is(err, tape.ErrDeviceBusy) || errors.Is(err, syscall.EBUSY) || errors.Is(err, syscall.EAGAIN)
}

func (e *Engine) hardwareRetryDelay(attempt int) time.Duration {
	delay := e.opts.HardwareRetryInitial
	for range min(attempt, 10) {
		if delay >= e.opts.HardwareRetryMax {
			return e.opts.HardwareRetryMax
		}
		delay *= 2
	}
	return min(delay, e.opts.HardwareRetryMax)
}

func (e *Engine) resetHardwareRetry() {
	e.mu.Lock()
	e.hardwareRetryAt = time.Time{}
	e.mu.Unlock()
}

func (e *Engine) clearHardwareBusy() {
	e.mu.Lock()
	e.hardwareBusyAttempts = 0
	e.hardwareRetryAt = time.Time{}
	e.mu.Unlock()
}

func (e *Engine) waitHardwareRetry(ctx context.Context, taskID string, attempt int, cause error) error {
	delay := e.hardwareRetryDelay(attempt)
	if taskID != "" {
		e.setStage(ctx, taskID, stageWaitingHardware)
	}
	slog.Warn("hardware busy; deferring task", "task", taskID, "attempt", attempt+1, "retry_in", delay, "error", cause)
	timer := time.NewTimer(delay)
	defer timer.Stop()
	var shutdownCh <-chan struct{}
	e.mu.Lock()
	if e.taskCtx != nil {
		shutdownCh = e.taskCtx.Done()
	}
	e.mu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-shutdownCh:
		return context.Canceled
	case <-timer.C:
		return nil
	}
}

func (e *Engine) syncHardwareUntilReady(ctx context.Context, taskID string, attempt *int) error {
	for {
		_, err := e.SyncHardware(ctx)
		if err == nil {
			return nil
		}
		if !isHardwareBusy(err) {
			return err
		}
		if werr := e.waitHardwareRetry(ctx, taskID, *attempt, err); werr != nil {
			return werr
		}
		*attempt++
	}
}

func (e *Engine) retryDriveOp(ctx context.Context, taskID, stage string, fn func() error) error {
	attempt := 0
	for {
		err := fn()
		if err == nil || !isHardwareBusy(err) {
			return err
		}
		if werr := e.waitHardwareRetry(ctx, taskID, attempt, err); werr != nil {
			return werr
		}
		attempt++
		if taskID != "" && stage != "" {
			e.setStage(ctx, taskID, stage)
		}
	}
}

// DriveState is the API view of one configured drive.
type DriveState struct {
	ID             string   `json:"id"`
	Device         string   `json:"device"`
	ChangerAddress int      `json:"changer_address"`
	SupportedMedia []string `json:"supported_media"`
	Loaded         bool     `json:"loaded"`
	VolumeTag      string   `json:"volume_tag"`
	SourceSlot     int      `json:"source_slot"`
	Busy           bool     `json:"busy"`
	TaskID         string   `json:"task_id"`
}

// HardwareSnapshot is the changer element map plus configured drive states.
type HardwareSnapshot struct {
	Changer *tape.ChangerStatus
	Drives  []DriveState
}

// lease is a mounted cartridge held exclusively by one task.
type lease struct {
	drive tape.Drive
	tag   string
}

// SyncHardware reads the changer element map and reconciles tape locations in SQLite.
func (e *Engine) SyncHardware(ctx context.Context) (*HardwareSnapshot, error) {
	e.changerMu.Lock()
	defer e.changerMu.Unlock()
	st, err := e.refreshLocked(ctx)
	if err != nil {
		return nil, err
	}
	return &HardwareSnapshot{Changer: st, Drives: e.driveStates(st)}, nil
}

func (e *Engine) cacheChanger(st *tape.ChangerStatus) {
	if st == nil {
		return
	}
	cp := &tape.ChangerStatus{
		Device: st.Device,
		Drives: slices.Clone(st.Drives),
		Slots:  slices.Clone(st.Slots),
	}
	e.snapshotMu.Lock()
	e.lastChanger = cp
	e.snapshotMu.Unlock()
}

func (e *Engine) cachedChanger() *tape.ChangerStatus {
	e.snapshotMu.RLock()
	st := e.lastChanger
	e.snapshotMu.RUnlock()
	return st
}

// currentChanger returns the cached changer status once initialized, querying
// the physical changer only when no snapshot has been captured yet.
func (e *Engine) currentChanger(ctx context.Context) (*tape.ChangerStatus, error) {
	if st := e.cachedChanger(); st != nil {
		return st, nil
	}
	e.changerMu.Lock()
	defer e.changerMu.Unlock()
	if st := e.cachedChanger(); st != nil {
		return st, nil
	}
	st, err := e.changer.Status(ctx)
	if err != nil {
		return nil, fmt.Errorf("engine: changer status: %w", err)
	}
	e.cacheChanger(st)
	e.syncSchedulerHints(st, false)
	return st, nil
}

// refreshAfterMoveLocked reconciles changer and catalog state after a robotic
// move under a detached timeout so cancellation mid-move cannot leave the cache
// or SQLite tape locations stale. e.changerMu must be held.
func (e *Engine) refreshAfterMoveLocked(ctx context.Context) error {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), postMoveRefreshTimeout)
	defer cancel()
	_, err := e.refreshLocked(rctx)
	if err == nil {
		e.Wake()
	}
	return err
}

// Hardware returns the current changer status without modifying the catalog.
// While a robotic operation holds the changer lock, it returns the last known
// element map combined with live drive busy states so UI polling never stalls.
func (e *Engine) Hardware(ctx context.Context) (*HardwareSnapshot, error) {
	st, err := e.currentChanger(ctx)
	if err != nil {
		return nil, err
	}
	return &HardwareSnapshot{Changer: st, Drives: e.driveStates(st)}, nil
}

func (e *Engine) syncSchedulerHints(st *tape.ChangerStatus, warnMissing bool) {
	present := make(map[string]bool, len(st.Drives))
	for _, d := range st.Drives {
		if drv := e.driveByAddress(d.Address); drv != nil {
			present[drv.ID()] = true
			tag := ""
			if d.Full {
				tag = d.VolumeTag
			}
			e.sched.setLoaded(drv.ID(), tag)
		}
	}
	if warnMissing {
		for _, drv := range e.drives {
			if !present[drv.ID()] {
				slog.Warn("configured drive changer_address not present in changer; excluding from robotic scheduling",
					"drive", drv.ID(), "changer_address", drv.ChangerAddress())
			}
		}
	}
	e.sched.setPresent(present)
}

// refreshLocked reads the changer status, updates loaded-drive hints, and
// reconciles catalog tape locations. e.changerMu must be held.
func (e *Engine) refreshLocked(ctx context.Context) (*tape.ChangerStatus, error) {
	st, err := e.changer.Status(ctx)
	if err != nil {
		return nil, fmt.Errorf("engine: changer status: %w", err)
	}
	prev := e.cachedChanger()
	busy, _ := e.sched.snapshot()
	e.cacheChanger(st)
	var found []store.DiscoveredTape
	add := func(m tape.MediaInfo, loc string, addr int) {
		if m.Unsupported || m.VolumeTag == "" {
			return
		}
		capacity := m.CapacityBytes
		if capacity <= 0 {
			capacity = e.opts.DefaultCapacityBytes
		}
		found = append(found, store.DiscoveredTape{
			VolumeTag: m.VolumeTag, MediaType: m.MediaType, CapacityBytes: capacity,
			LocationType: loc, LocationAddress: addr,
		})
	}
	for _, s := range st.Slots {
		if !s.Full {
			continue
		}
		loc := store.LocationSlot
		if s.ImportExport {
			loc = store.LocationImportExport
		}
		add(s.MediaInfo, loc, s.Address)
	}
	for _, d := range st.Drives {
		if d.Full {
			add(d.MediaInfo, store.LocationDrive, d.Address)
		}
	}
	e.syncSchedulerHints(st, true)
	e.closeChangedIdleDrives(prev, st, busy)
	if err := e.store.SyncDiscoveredTapes(ctx, found); err != nil {
		return nil, fmt.Errorf("engine: reconcile tapes: %w", err)
	}
	return st, nil
}

func (e *Engine) closeChangedIdleDrives(prev, cur *tape.ChangerStatus, busy map[string]string) {
	if prev == nil || cur == nil {
		return
	}
	for _, drv := range e.drives {
		if busy[drv.ID()] != "" {
			continue
		}
		if loadedVolumeTag(prev, drv.ChangerAddress()) == loadedVolumeTag(cur, drv.ChangerAddress()) {
			continue
		}
		if c, ok := drv.(io.Closer); ok {
			if err := c.Close(); err != nil {
				slog.Warn("close idle drive after media change", "drive", drv.ID(), "error", err)
			} else {
				slog.Info("closed idle drive session after external media change", "drive", drv.ID())
			}
		}
	}
}

func loadedVolumeTag(st *tape.ChangerStatus, addr int) string {
	if el := st.Drive(addr); el != nil && el.Full {
		return el.VolumeTag
	}
	return ""
}

func (e *Engine) driveStates(st *tape.ChangerStatus) []DriveState {
	busy, _ := e.sched.snapshot()
	out := make([]DriveState, 0, len(e.drives))
	for _, d := range e.drives {
		ds := DriveState{
			ID: d.ID(), Device: d.Device(), ChangerAddress: d.ChangerAddress(),
			SupportedMedia: d.SupportedMedia(), TaskID: busy[d.ID()],
		}
		if ds.SupportedMedia == nil {
			ds.SupportedMedia = []string{}
		}
		ds.Busy = ds.TaskID != ""
		if el := st.Drive(d.ChangerAddress()); el != nil && el.Full {
			ds.Loaded = true
			ds.VolumeTag = el.VolumeTag
			ds.SourceSlot = el.SourceSlot
		}
		out = append(out, ds)
	}
	return out
}

func (e *Engine) driveByAddress(addr int) tape.Drive {
	if i := slices.IndexFunc(e.drives, func(d tape.Drive) bool { return d.ChangerAddress() == addr }); i >= 0 {
		return e.drives[i]
	}
	return nil
}

func (e *Engine) driveByID(id string) tape.Drive {
	if i := slices.IndexFunc(e.drives, func(d tape.Drive) bool { return d.ID() == id }); i >= 0 {
		return e.drives[i]
	}
	return nil
}

// mount claims a drive and the cartridge for taskID and loads it. When block
// is false and resources are busy it returns errBusy. If onClaimed is non-nil
// it is invoked right after the scheduler lease is acquired (before robotic
// load), releasing the lease if onClaimed returns an error.
func (e *Engine) mount(ctx context.Context, taskID string, t store.Tape, block bool, onClaimed func() error) (*lease, error) {
	if !t.Available {
		return nil, fmt.Errorf("%w: %s", ErrTapeNotInLibrary, t.VolumeTag)
	}
	drive, err := e.sched.claim(ctx, taskID, t.VolumeTag, t.MediaType, block)
	if err != nil {
		return nil, err
	}
	if onClaimed != nil {
		if err := onClaimed(); err != nil {
			e.sched.release(drive.ID(), t.VolumeTag)
			return nil, err
		}
	} else {
		e.setStage(ctx, taskID, "loading_tape")
	}
	if err := e.loadInto(ctx, drive, t.VolumeTag); err != nil {
		e.sched.release(drive.ID(), t.VolumeTag)
		return nil, err
	}
	e.updateTask(ctx, taskID, func(task *store.Task) {
		task.DriveID = drive.ID()
		task.VolumeTag = t.VolumeTag
	})
	return &lease{drive: drive, tag: t.VolumeTag}, nil
}

// mountVolume mounts volumeTag, deferring indefinitely while the changer or
// drive reports a transient busy/not-ready condition. If hardware recovery
// reveals the cartridge was removed, it fails with ErrTapeNotInLibrary.
func (e *Engine) mountVolume(ctx context.Context, taskID, volumeTag string, onClaimed func() error) (*lease, error) {
	attempt := 0
	for {
		t, err := e.store.GetTapeSummary(ctx, volumeTag)
		if err != nil {
			return nil, err
		}
		l, err := e.mount(ctx, taskID, t, true, onClaimed)
		if err == nil || !isHardwareBusy(err) {
			return l, err
		}
		if werr := e.waitHardwareRetry(ctx, taskID, attempt, err); werr != nil {
			return nil, werr
		}
		attempt++
		if serr := e.syncHardwareUntilReady(ctx, taskID, &attempt); serr != nil {
			return nil, serr
		}
	}
}

// unmount releases a lease. The cartridge stays in the drive until another
// task needs the drive.
func (e *Engine) unmount(l *lease) {
	if l != nil {
		e.sched.release(l.drive.ID(), l.tag)
	}
}

// loadInto ensures volumeTag is loaded into drive.
func (e *Engine) loadInto(ctx context.Context, drive tape.Drive, volumeTag string) error {
	e.changerMu.Lock()
	defer e.changerMu.Unlock()
	st, err := e.changer.Status(ctx)
	if err != nil {
		return fmt.Errorf("engine: changer status: %w", err)
	}
	moved := false
	defer func() {
		if moved {
			if rerr := e.refreshAfterMoveLocked(ctx); rerr != nil {
				slog.Warn("refresh after load", "error", rerr)
			}
		}
	}()
	if el := st.Drive(drive.ChangerAddress()); el != nil && el.Full {
		if el.VolumeTag == volumeTag {
			e.sched.setLoaded(drive.ID(), volumeTag)
			return nil
		}
		moved = true
		if err := e.unloadToSlotLocked(ctx, st, drive.ChangerAddress(), 0); err != nil {
			return err
		}
	}
	slot, err := e.locateLocked(ctx, volumeTag, &moved)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	moved = true
	if err := e.changer.Load(context.WithoutCancel(ctx), slot, drive.ChangerAddress()); err != nil {
		return fmt.Errorf("engine: load %s from slot %d into %s: %w", volumeTag, slot, drive.ID(), err)
	}
	return nil
}

// locateLocked returns the storage slot holding volumeTag, first unloading it
// from another idle drive when needed.
func (e *Engine) locateLocked(ctx context.Context, volumeTag string, moved *bool) (int, error) {
	for range 2 {
		st, err := e.changer.Status(ctx)
		if err != nil {
			return 0, fmt.Errorf("engine: changer status: %w", err)
		}
		if i := slices.IndexFunc(st.Slots, func(s tape.SlotStatus) bool { return s.Full && s.VolumeTag == volumeTag }); i >= 0 {
			return st.Slots[i].Address, nil
		}
		i := slices.IndexFunc(st.Drives, func(d tape.DriveElement) bool { return d.Full && d.VolumeTag == volumeTag })
		if i < 0 {
			break
		}
		if drv := e.driveByAddress(st.Drives[i].Address); drv != nil && e.sched.isDriveBusy(drv.ID()) {
			return 0, fmt.Errorf("%w: drive %s holding %s is busy", ErrDriveBusy, drv.ID(), volumeTag)
		}
		*moved = true
		if err := e.unloadToSlotLocked(ctx, st, st.Drives[i].Address, 0); err != nil {
			return 0, err
		}
	}
	*moved = true
	return 0, fmt.Errorf("%w: %s", ErrTapeNotInLibrary, volumeTag)
}

// unloadToSlotLocked ejects the cartridge in the drive at addr into slot (or
// its source slot / first empty storage slot when slot <= 0), validating the
// destination slot before putting the drive offline.
func (e *Engine) unloadToSlotLocked(ctx context.Context, st *tape.ChangerStatus, addr, slot int) error {
	el := st.Drive(addr)
	if el == nil || !el.Full {
		return nil
	}
	if slot > 0 {
		s := st.Slot(slot)
		if s == nil {
			return fmt.Errorf("%w: slot %d", tape.ErrInvalidAddress, slot)
		}
		if s.Full {
			return fmt.Errorf("%w: slot %d", tape.ErrSlotFull, slot)
		}
	} else {
		slot = pickUnloadSlot(st, el.SourceSlot)
		if slot == 0 {
			return fmt.Errorf("engine: no empty slot to unload drive %d", addr)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if drv := e.driveByAddress(addr); drv != nil {
		if err := drv.Offline(ctx); err != nil {
			return fmt.Errorf("engine: offline %s: %w", drv.ID(), err)
		}
		defer e.sched.setLoaded(drv.ID(), "")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := e.changer.Unload(context.WithoutCancel(ctx), slot, addr); err != nil {
		return fmt.Errorf("engine: unload drive %d to slot %d: %w", addr, slot, err)
	}
	return nil
}

func pickUnloadSlot(st *tape.ChangerStatus, source int) int {
	empty := func(s tape.SlotStatus) bool { return !s.Full && !s.ImportExport }
	if source > 0 {
		if s := st.Slot(source); s != nil && empty(*s) {
			return source
		}
	}
	if i := slices.IndexFunc(st.Slots, empty); i >= 0 {
		return st.Slots[i].Address
	}
	return 0
}

// SubmitSyncHardware queues an asynchronous sync_hardware task that refreshes
// the changer element map and reconciles tape locations in SQLite.
func (e *Engine) SubmitSyncHardware(ctx context.Context) (store.Task, error) {
	e.resetHardwareRetry()
	return e.createTask(ctx, store.Task{
		Type:  store.TaskTypeSyncHardware,
		Stage: "queued",
	})
}

func (e *Engine) runSyncHardware(ctx context.Context, task store.Task, begin func(string) error) error {
	if err := begin("syncing_hardware"); err != nil {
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
		e.setStage(ctx, task.ID, "syncing_hardware")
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
		Stage:           "queued",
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
		Stage:           "queued",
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
	wantTags := []string{}
	if task.TargetVolumeTag != "" {
		wantTags = append(wantTags, task.TargetVolumeTag)
	}
	attempt := 0
	for {
		drive, locked, err := e.sched.claimDriveAndTapes(ctx, task.ID, task.DriveID, wantTags...)
		if err != nil {
			return err
		}
		if err := begin(stage); err != nil {
			e.sched.releaseDriveAndTapes(drive.ID(), task.ID, locked)
			return err
		}
		retryTags, err := exec(ctx, task, drive, &locked)
		e.sched.releaseDriveAndTapes(drive.ID(), task.ID, locked)
		if len(retryTags) > 0 {
			wantTags = retryTags
			continue
		}
		if isHardwareBusy(err) {
			if werr := e.waitHardwareRetry(ctx, task.ID, attempt, err); werr != nil {
				return werr
			}
			attempt++
			continue
		}
		return err
	}
}

func (e *Engine) runLoadTape(ctx context.Context, task store.Task, begin func(string) error) error {
	return e.runDriveTask(ctx, task, "loading_tape", begin, e.execLoadTape)
}

func (e *Engine) execLoadTape(ctx context.Context, task store.Task, drive tape.Drive, locked *[]string) ([]string, error) {
	e.changerMu.Lock()
	defer e.changerMu.Unlock()
	st, err := e.changer.Status(ctx)
	if err != nil {
		return nil, fmt.Errorf("engine: changer status: %w", err)
	}
	e.cacheChanger(st)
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
		e.setStage(ctx, task.ID, "unloading_tape")
		if err := e.unloadToSlotLocked(ctx, st, drive.ChangerAddress(), 0); err != nil {
			_ = e.refreshAfterMoveLocked(ctx)
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	e.setStage(ctx, task.ID, "loading_tape")
	moveCtx := context.WithoutCancel(ctx)
	opErr := e.changer.Load(moveCtx, task.TargetSlot, drive.ChangerAddress())
	refreshErr := e.refreshAfterMoveLocked(moveCtx)
	return nil, errors.Join(opErr, refreshErr)
}

func (e *Engine) runUnloadTape(ctx context.Context, task store.Task, begin func(string) error) error {
	return e.runDriveTask(ctx, task, "unloading_tape", begin, e.execUnloadTape)
}

func (e *Engine) execUnloadTape(ctx context.Context, task store.Task, drive tape.Drive, locked *[]string) ([]string, error) {
	e.changerMu.Lock()
	defer e.changerMu.Unlock()
	st, err := e.changer.Status(ctx)
	if err != nil {
		return nil, fmt.Errorf("engine: changer status: %w", err)
	}
	e.cacheChanger(st)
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
