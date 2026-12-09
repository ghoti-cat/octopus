package engine

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"

	"github.com/ghoti-cat/octopus/internal/tape"
)

// scheduler arbitrates exclusive access to drives and cartridges. A task may
// perform physical I/O on a cartridge only while it holds both the cartridge
// lock and the lease of the drive the cartridge is mounted in.
type scheduler struct {
	mu      sync.Mutex
	changed chan struct{}
	drives  []tape.Drive
	busy    map[string]string // drive ID -> task ID
	tapes   map[string]string // volume tag -> task ID
	loaded  map[string]string // drive ID -> volume tag (hint, updated on mounts)
	pools   map[string]string // pool ID -> task ID
	present map[string]bool   // nil until changer refresh; false excludes drives absent from changer
}

func newScheduler(drives []tape.Drive) *scheduler {
	return &scheduler{
		changed: make(chan struct{}),
		drives:  drives,
		busy:    make(map[string]string),
		tapes:   make(map[string]string),
		loaded:  make(map[string]string),
		pools:   make(map[string]string),
	}
}

// notifyLocked wakes every waiter; s.mu must be held.
func (s *scheduler) notifyLocked() {
	close(s.changed)
	s.changed = make(chan struct{})
}

// wait blocks until try succeeds (called with s.mu held) or ctx ends.
func (s *scheduler) wait(ctx context.Context, try func() bool) error {
	for {
		s.mu.Lock()
		if try() {
			s.mu.Unlock()
			return nil
		}
		ch := s.changed
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch:
		}
	}
}

// lockPool serializes writers (archive and reorganize) within one pool.
func (s *scheduler) lockPool(ctx context.Context, poolID, taskID string) (func(), error) {
	err := s.wait(ctx, func() bool {
		if _, held := s.pools[poolID]; held {
			return false
		}
		s.pools[poolID] = taskID
		return true
	})
	if err != nil {
		return nil, err
	}
	return func() {
		s.mu.Lock()
		delete(s.pools, poolID)
		s.notifyLocked()
		s.mu.Unlock()
	}, nil
}

func (s *scheduler) isPresentLocked(driveID string) bool {
	return s.present == nil || s.present[driveID]
}

func (s *scheduler) setPresent(present map[string]bool) {
	s.mu.Lock()
	s.present = present
	s.notifyLocked()
	s.mu.Unlock()
}

// pickDriveLocked selects a free drive compatible with mediaType, preferring
// the drive that already holds volumeTag, then an empty drive.
func (s *scheduler) pickDriveLocked(volumeTag, mediaType string) tape.Drive {
	var free []tape.Drive
	for _, d := range s.drives {
		if !s.isPresentLocked(d.ID()) {
			continue
		}
		if _, held := s.busy[d.ID()]; held || !tape.IsMediaCompatible(d.SupportedMedia(), mediaType) {
			continue
		}
		if s.loaded[d.ID()] == volumeTag {
			return d
		}
		free = append(free, d)
	}
	if len(free) == 0 {
		return nil
	}
	if i := slices.IndexFunc(free, func(d tape.Drive) bool { return s.loaded[d.ID()] == "" }); i >= 0 {
		return free[i]
	}
	return free[0]
}

func (s *scheduler) hasCompatibleDrive(mediaType string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.drives, func(d tape.Drive) bool {
		return s.isPresentLocked(d.ID()) && tape.IsMediaCompatible(d.SupportedMedia(), mediaType)
	})
}

// claim locks volumeTag and leases a compatible drive for taskID. When block
// is false it returns errBusy instead of waiting.
func (s *scheduler) claim(ctx context.Context, taskID, volumeTag, mediaType string, block bool) (tape.Drive, error) {
	if !s.hasCompatibleDrive(mediaType) {
		return nil, ErrNoCompatibleDrive
	}
	var drive tape.Drive
	try := func() bool {
		if owner, held := s.tapes[volumeTag]; held && owner != taskID {
			return false
		}
		drive = s.pickDriveLocked(volumeTag, mediaType)
		if drive == nil {
			return false
		}
		s.tapes[volumeTag] = taskID
		s.busy[drive.ID()] = taskID
		return true
	}
	if block {
		if err := s.wait(ctx, try); err != nil {
			return nil, err
		}
		return drive, nil
	}
	s.mu.Lock()
	ok := try()
	s.mu.Unlock()
	if !ok {
		return nil, errBusy
	}
	return drive, nil
}

// release frees the drive lease and cartridge lock.
func (s *scheduler) release(driveID, volumeTag string) {
	s.mu.Lock()
	delete(s.busy, driveID)
	delete(s.tapes, volumeTag)
	s.notifyLocked()
	s.mu.Unlock()
}

// claimDrive blocks until the specific driveID is free and leases it for taskID.
func (s *scheduler) claimDrive(ctx context.Context, taskID, driveID string) (tape.Drive, error) {
	var drive tape.Drive
	for _, d := range s.drives {
		if d.ID() == driveID {
			drive = d
			break
		}
	}
	if drive == nil {
		return nil, ErrDriveNotFound
	}
	err := s.wait(ctx, func() bool {
		if _, held := s.busy[driveID]; held {
			return false
		}
		s.busy[driveID] = taskID
		return true
	})
	if err != nil {
		return nil, err
	}
	return drive, nil
}

func (s *scheduler) isDriveBusy(driveID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, held := s.busy[driveID]
	return held
}

func (s *scheduler) setLoaded(driveID, volumeTag string) {
	s.mu.Lock()
	if volumeTag == "" {
		delete(s.loaded, driveID)
	} else {
		s.loaded[driveID] = volumeTag
	}
	s.mu.Unlock()
}

// snapshot returns copies of the drive lease and loaded maps.
func (s *scheduler) snapshot() (busy, loaded map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.busy), maps.Clone(s.loaded)
}

var errBusy = errors.New("engine: resource busy")
