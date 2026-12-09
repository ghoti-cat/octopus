package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/ghoti-cat/octopus/internal/store"
	"github.com/ghoti-cat/octopus/internal/tape"
)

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

// Hardware returns the current changer status without modifying the catalog.
func (e *Engine) Hardware(ctx context.Context) (*HardwareSnapshot, error) {
	e.changerMu.Lock()
	defer e.changerMu.Unlock()
	st, err := e.changer.Status(ctx)
	if err != nil {
		return nil, fmt.Errorf("engine: changer status: %w", err)
	}
	e.syncSchedulerHints(st, false)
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
	if err := e.store.SyncDiscoveredTapes(ctx, found); err != nil {
		return nil, fmt.Errorf("engine: reconcile tapes: %w", err)
	}
	return st, nil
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
	for _, d := range e.drives {
		if d.ChangerAddress() == addr {
			return d
		}
	}
	return nil
}

func (e *Engine) driveByID(id string) tape.Drive {
	for _, d := range e.drives {
		if d.ID() == id {
			return d
		}
	}
	return nil
}

// mount claims a drive and the cartridge for taskID and loads it. When block
// is false and resources are busy it returns errBusy.
func (e *Engine) mount(ctx context.Context, taskID string, t store.Tape, block bool) (*lease, error) {
	if !t.Available {
		return nil, fmt.Errorf("%w: %s", ErrTapeNotInLibrary, t.VolumeTag)
	}
	if block {
		e.setStage(ctx, taskID, "waiting_for_drive")
	}
	drive, err := e.sched.claim(ctx, taskID, t.VolumeTag, t.MediaType, block)
	if err != nil {
		return nil, err
	}
	e.setStage(ctx, taskID, "loading_tape")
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
	if el := st.Drive(drive.ChangerAddress()); el != nil && el.Full {
		if el.VolumeTag == volumeTag {
			e.sched.setLoaded(drive.ID(), volumeTag)
			return nil
		}
		if err := e.unloadToSlotLocked(ctx, st, drive.ChangerAddress(), 0); err != nil {
			return err
		}
	}
	slot, err := e.locateLocked(ctx, volumeTag)
	if err != nil {
		return err
	}
	if err := e.changer.Load(ctx, slot, drive.ChangerAddress()); err != nil {
		return fmt.Errorf("engine: load %s from slot %d into %s: %w", volumeTag, slot, drive.ID(), err)
	}
	if _, err := e.refreshLocked(ctx); err != nil {
		slog.Warn("refresh after load", "error", err)
	}
	return nil
}

// locateLocked returns the storage slot holding volumeTag, first unloading it
// from another drive when needed.
func (e *Engine) locateLocked(ctx context.Context, volumeTag string) (int, error) {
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
		if err := e.unloadToSlotLocked(ctx, st, st.Drives[i].Address, 0); err != nil {
			return 0, err
		}
	}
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
	if drv := e.driveByAddress(addr); drv != nil {
		if err := drv.Offline(ctx); err != nil {
			return fmt.Errorf("engine: offline %s: %w", drv.ID(), err)
		}
		defer e.sched.setLoaded(drv.ID(), "")
	}
	if err := e.changer.Unload(ctx, slot, addr); err != nil {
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

// LoadDrive manually loads the cartridge in slot into an idle drive.
func (e *Engine) LoadDrive(ctx context.Context, driveID string, slot int) (*HardwareSnapshot, error) {
	return e.manual(ctx, driveID, func(drive tape.Drive, st *tape.ChangerStatus) error {
		s := st.Slot(slot)
		if s == nil {
			return fmt.Errorf("%w: slot %d", tape.ErrInvalidAddress, slot)
		}
		if !s.Full {
			return fmt.Errorf("%w: slot %d", tape.ErrSlotEmpty, slot)
		}
		if s.Unsupported {
			return fmt.Errorf("%w: %s", tape.ErrUnsupportedMedia, s.Reason)
		}
		if !tape.IsMediaCompatible(drive.SupportedMedia(), s.MediaType) {
			return fmt.Errorf("%w: %s in %s", tape.ErrIncompatibleMedia, s.VolumeTag, drive.ID())
		}
		if el := st.Drive(drive.ChangerAddress()); el != nil && el.Full {
			return fmt.Errorf("%w: %s holds %s", tape.ErrDriveFull, drive.ID(), el.VolumeTag)
		}
		return e.changer.Load(ctx, slot, drive.ChangerAddress())
	})
}

// UnloadDrive manually unloads an idle drive into slot (0 = source slot).
func (e *Engine) UnloadDrive(ctx context.Context, driveID string, slot int) (*HardwareSnapshot, error) {
	return e.manual(ctx, driveID, func(drive tape.Drive, st *tape.ChangerStatus) error {
		el := st.Drive(drive.ChangerAddress())
		if el == nil || !el.Full {
			return fmt.Errorf("%w: %s", tape.ErrDriveEmpty, drive.ID())
		}
		return e.unloadToSlotLocked(ctx, st, drive.ChangerAddress(), slot)
	})
}

func (e *Engine) manual(ctx context.Context, driveID string, op func(tape.Drive, *tape.ChangerStatus) error) (*HardwareSnapshot, error) {
	drive := e.driveByID(driveID)
	if drive == nil {
		return nil, fmt.Errorf("%w: %s", ErrDriveNotFound, driveID)
	}
	if err := e.sched.leaseDrive(driveID, "manual"); err != nil {
		return nil, err
	}
	defer e.sched.release(driveID, "")
	e.changerMu.Lock()
	defer e.changerMu.Unlock()
	st, err := e.changer.Status(ctx)
	if err != nil {
		return nil, fmt.Errorf("engine: changer status: %w", err)
	}
	opErr := op(drive, st)
	st, err = e.refreshLocked(ctx)
	if err := errors.Join(opErr, err); err != nil {
		return nil, err
	}
	return &HardwareSnapshot{Changer: st, Drives: e.driveStates(st)}, nil
}
