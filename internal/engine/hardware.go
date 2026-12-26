package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/ghoti-cat/octopus/internal/store"
	"github.com/ghoti-cat/octopus/internal/tape"
)

const postMoveRefreshTimeout = 30 * time.Second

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

func (e *Engine) currentStage(ctx context.Context, taskID string) string {
	if taskID == "" {
		return ""
	}
	t, err := e.store.GetTask(context.WithoutCancel(ctx), taskID)
	if err != nil {
		return ""
	}
	return t.Stage
}

func (e *Engine) retryDriveOp(ctx context.Context, taskID string, fn func() error) error {
	var prevStage string
	attempt := 0
	for {
		err := fn()
		if err == nil || !isHardwareBusy(err) {
			return err
		}
		if attempt == 0 {
			prevStage = e.currentStage(ctx, taskID)
		}
		if werr := e.waitHardwareRetry(ctx, taskID, attempt, err); werr != nil {
			return werr
		}
		attempt++
		if taskID != "" && prevStage != "" {
			e.setStage(ctx, taskID, prevStage)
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

func (e *Engine) unlockChangerAndWake() {
	e.changerMu.Unlock()
	e.Wake()
}

// SyncHardware reads the changer element map and reconciles tape locations in SQLite.
func (e *Engine) SyncHardware(ctx context.Context) (*HardwareSnapshot, error) {
	e.changerMu.Lock()
	st, err := e.refreshLocked(ctx)
	if err == nil {
		e.clearHardwareBusy()
	}
	e.unlockChangerAndWake()
	if err != nil {
		return nil, err
	}
	return &HardwareSnapshot{Changer: st, Drives: e.driveStates(st)}, nil
}

func (e *Engine) cacheChanger(st *tape.ChangerStatus) {
	if st == nil {
		return
	}
	e.lastChanger.Store(&tape.ChangerStatus{
		Device: st.Device,
		Drives: slices.Clone(st.Drives),
		Slots:  slices.Clone(st.Slots),
	})
}

func (e *Engine) cachedChanger() *tape.ChangerStatus {
	return e.lastChanger.Load()
}

// currentChanger returns the cached changer status once initialized, querying
// the physical changer only when no snapshot has been captured yet.
func (e *Engine) currentChanger(ctx context.Context) (*tape.ChangerStatus, error) {
	if st := e.cachedChanger(); st != nil {
		return st, nil
	}
	e.changerMu.Lock()
	defer e.unlockChangerAndWake()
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
	busy := e.sched.busySnapshot()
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
	busy := e.sched.busySnapshot()
	out := make([]DriveState, 0, len(e.drives))
	for _, d := range e.drives {
		owner := busy[d.ID()]
		ds := DriveState{
			ID: d.ID(), Device: d.Device(), ChangerAddress: d.ChangerAddress(),
			SupportedMedia: d.SupportedMedia(), Busy: owner != "",
		}
		if !strings.HasPrefix(owner, "__") {
			ds.TaskID = owner
		}
		if ds.SupportedMedia == nil {
			ds.SupportedMedia = []string{}
		}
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
		e.setStage(ctx, taskID, stageLoadingTape)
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
	moved := false
	defer func() {
		if moved {
			if rerr := e.refreshAfterMoveLocked(ctx); rerr != nil {
				slog.Warn("refresh after load", "error", rerr)
			}
		}
		e.unlockChangerAndWake()
	}()
	st, err := e.changer.Status(ctx)
	if err != nil {
		return fmt.Errorf("engine: changer status: %w", err)
	}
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
