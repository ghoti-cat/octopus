package engine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/ghoti-cat/octopus/internal/store"
	"github.com/ghoti-cat/octopus/internal/tape"
)

type waiter struct {
	try func() bool
	ch  chan struct{}
}

// scheduler arbitrates exclusive access to drives and cartridges. A task may
// perform physical I/O on a cartridge only while it holds both the cartridge
// lock and the lease of the drive the cartridge is mounted in.
type scheduler struct {
	mu      sync.Mutex
	waiters []*waiter
	drives  []tape.Drive
	busy    map[string]string   // drive ID -> task ID
	tapes   map[string]string   // volume tag -> task ID
	loaded  map[string]string   // drive ID -> volume tag (hint, updated on mounts)
	pools   map[string]string   // pool ID -> task ID
	pins    map[string][]string // task ID -> pinned volume tags (protected from eviction)
	present map[string]bool     // nil until changer refresh; false excludes drives absent from changer
}

func newScheduler(drives []tape.Drive) *scheduler {
	return &scheduler{
		drives: drives,
		busy:   make(map[string]string),
		tapes:  make(map[string]string),
		loaded: make(map[string]string),
		pools:  make(map[string]string),
		pins:   make(map[string][]string),
	}
}

// notifyLocked grants resources to waiting callers in strict FIFO order;
// s.mu must be held.
func (s *scheduler) notifyLocked() {
	kept := s.waiters[:0]
	for _, w := range s.waiters {
		if w.try() {
			close(w.ch)
		} else {
			kept = append(kept, w)
		}
	}
	clear(s.waiters[len(kept):])
	s.waiters = kept
}

// wait blocks in FIFO order until try succeeds (called with s.mu held) or ctx
// ends. If ctx ends after notifyLocked already granted the resource, undo is
// invoked under s.mu before returning ctx.Err().
func (s *scheduler) wait(ctx context.Context, try func() bool, undo func()) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	if try() {
		s.mu.Unlock()
		return nil
	}
	w := &waiter{try: try, ch: make(chan struct{})}
	s.waiters = append(s.waiters, w)
	s.mu.Unlock()

	select {
	case <-w.ch:
		return nil
	case <-ctx.Done():
		s.mu.Lock()
		if i := slices.Index(s.waiters, w); i >= 0 {
			s.waiters = slices.Delete(s.waiters, i, i+1)
		} else if undo != nil {
			undo()
			s.notifyLocked()
		}
		s.mu.Unlock()
		return ctx.Err()
	}
}

// lockPool serializes writers (archive and reorganize) within one pool in FIFO order.
func (s *scheduler) lockPool(ctx context.Context, poolID, taskID string) (func(), error) {
	try := func() bool {
		if _, held := s.pools[poolID]; held {
			return false
		}
		s.pools[poolID] = taskID
		return true
	}
	undo := func() {
		if s.pools[poolID] == taskID {
			delete(s.pools, poolID)
		}
	}
	if err := s.wait(ctx, try, undo); err != nil {
		return nil, err
	}
	return func() {
		s.mu.Lock()
		undo()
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

// compatibleMediaTypes returns the distinct media types supported by present
// drives and whether media type restrictions apply. If any present drive has an
// empty SupportedMedia list, restrict is false (all data media types accepted).
func (s *scheduler) compatibleMediaTypes() (media []string, restrict bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := map[string]bool{}
	for _, d := range s.drives {
		if !s.isPresentLocked(d.ID()) {
			continue
		}
		sup := d.SupportedMedia()
		if len(sup) == 0 {
			return nil, false
		}
		for _, m := range sup {
			up := strings.ToUpper(strings.TrimSpace(m))
			if up != "" && !seen[up] {
				seen[up] = true
				media = append(media, up)
			}
		}
	}
	return media, true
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
	undo := func() {
		if drive != nil && s.busy[drive.ID()] == taskID {
			delete(s.busy, drive.ID())
		}
		if s.tapes[volumeTag] == taskID {
			delete(s.tapes, volumeTag)
		}
	}
	if block {
		if err := s.wait(ctx, try, undo); err != nil {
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
	if driveID != "" {
		delete(s.busy, driveID)
	}
	if volumeTag != "" {
		delete(s.tapes, volumeTag)
	}
	s.notifyLocked()
	s.mu.Unlock()
}

func (s *scheduler) findDrive(driveID string) tape.Drive {
	for _, d := range s.drives {
		if d.ID() == driveID {
			return d
		}
	}
	return nil
}

func (s *scheduler) collectWantedTagsLocked(driveID string, tags []string) []string {
	want := make([]string, 0, len(tags)+1)
	for _, tag := range tags {
		if tag != "" && !slices.Contains(want, tag) {
			want = append(want, tag)
		}
	}
	if cur := s.loaded[driveID]; cur != "" && !slices.Contains(want, cur) {
		want = append(want, cur)
	}
	return want
}

func (s *scheduler) tapesAvailableLocked(taskID string, tags []string) bool {
	for _, tag := range tags {
		if owner, held := s.tapes[tag]; held && owner != taskID {
			return false
		}
	}
	return true
}

// claimDriveAndTapes atomically leases driveID and locks every non-empty
// cartridge tag in tags (plus the cartridge currently hinted as loaded in
// driveID) for taskID in FIFO order. It returns the drive and the locked tags.
func (s *scheduler) claimDriveAndTapes(ctx context.Context, taskID, driveID string, tags ...string) (tape.Drive, []string, error) {
	drive := s.findDrive(driveID)
	if drive == nil {
		return nil, nil, ErrDriveNotFound
	}
	var locked []string
	try := func() bool {
		if _, held := s.busy[driveID]; held {
			return false
		}
		want := s.collectWantedTagsLocked(driveID, tags)
		if !s.tapesAvailableLocked(taskID, want) {
			return false
		}
		s.busy[driveID] = taskID
		for _, tag := range want {
			s.tapes[tag] = taskID
		}
		locked = want
		return true
	}
	undo := func() {
		s.releaseDriveAndTapesLocked(driveID, taskID, locked)
		locked = nil
	}
	if err := s.wait(ctx, try, undo); err != nil {
		return nil, nil, err
	}
	return drive, locked, nil
}

func (s *scheduler) releaseDriveAndTapesLocked(driveID, taskID string, tags []string) {
	if driveID != "" && s.busy[driveID] == taskID {
		delete(s.busy, driveID)
	}
	for _, tag := range tags {
		if tag != "" && s.tapes[tag] == taskID {
			delete(s.tapes, tag)
		}
	}
}

// tryLockTape non-blockingly acquires the cartridge lock for taskID.
func (s *scheduler) tryLockTape(taskID, tag string) bool {
	if tag == "" {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if owner, held := s.tapes[tag]; held && owner != taskID {
		return false
	}
	s.tapes[tag] = taskID
	return true
}

// releaseDriveAndTapes releases driveID and every tag owned by taskID.
func (s *scheduler) releaseDriveAndTapes(driveID, taskID string, tags []string) {
	s.mu.Lock()
	s.releaseDriveAndTapesLocked(driveID, taskID, tags)
	s.notifyLocked()
	s.mu.Unlock()
}

// pinTapes protects all volume tags of an active restore from auto-eviction.
func (s *scheduler) pinTapes(taskID string, tags []string) func() {
	s.mu.Lock()
	s.pins[taskID] = slices.Clone(tags)
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.pins, taskID)
		s.mu.Unlock()
	}
}

func (s *scheduler) pinnedTapes() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, tags := range s.pins {
		for _, tag := range tags {
			if tag != "" && !slices.Contains(out, tag) {
				out = append(out, tag)
			}
		}
	}
	return out
}

func (s *scheduler) isTapePinnedLocked(tag string) bool {
	for _, tags := range s.pins {
		if slices.Contains(tags, tag) {
			return true
		}
	}
	return false
}

// withTapeGuard runs fn while holding a temporary exclusive lock on tag,
// rejecting with store.ErrConflict if any task currently holds or pins tag.
func (s *scheduler) withTapeGuard(tag string, fn func() error) error {
	const adminOwner = "__admin__"
	s.mu.Lock()
	if owner, held := s.tapes[tag]; held {
		s.mu.Unlock()
		return fmt.Errorf("%w: tape %s is currently in use by task %s", store.ErrConflict, tag, owner)
	}
	if s.isTapePinnedLocked(tag) {
		s.mu.Unlock()
		return fmt.Errorf("%w: tape %s is pinned by an active restore", store.ErrConflict, tag)
	}
	s.tapes[tag] = adminOwner
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		if s.tapes[tag] == adminOwner {
			delete(s.tapes, tag)
		}
		s.notifyLocked()
		s.mu.Unlock()
	}()
	return fn()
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
