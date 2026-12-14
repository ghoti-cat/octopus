package tape

import (
	"compress/flate"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
)

// MockDriveConfig configures one virtual drive of a MockLibrary.
type MockDriveConfig struct {
	ID             string
	ChangerAddress int
	Device         string
	SupportedMedia []string
}

// MockConfig configures a disk-backed virtual tape library.
type MockConfig struct {
	RootDir           string
	SlotCount         int
	TapeCapacityBytes int64    // per-cartridge capacity; <= 0 means unlimited
	InitialTapes      []string // seeded into slots 1..N on first start; "" is unlabeled
	Drives            []MockDriveConfig
}

type mockElement struct {
	Address    int    `json:"address"`
	Full       bool   `json:"full"`
	VolumeTag  string `json:"volume_tag"`
	SourceSlot int    `json:"source_slot,omitempty"`
}

type mockState struct {
	Slots       []mockElement      `json:"slots"`
	Drives      []mockElement      `json:"drives"`
	MediumSizes map[string][]int64 `json:"medium_sizes,omitempty"`
}

// MockLibrary is a disk-backed Changer whose element map persists in
// RootDir/changer.json and whose tape files live in
// RootDir/tapes/<VOLTAG>/file_NNNNNN.bin.
type MockLibrary struct {
	cfg    MockConfig
	mu     sync.Mutex
	state  mockState
	drives []*MockDrive
}

var _ Changer = (*MockLibrary)(nil)

// NewMockLibrary opens (or seeds) the virtual library under cfg.RootDir.
func NewMockLibrary(cfg MockConfig) (*MockLibrary, error) {
	if cfg.RootDir == "" {
		return nil, errors.New("tape: mock root dir is empty")
	}
	if cfg.SlotCount < 1 || len(cfg.InitialTapes) > cfg.SlotCount {
		return nil, fmt.Errorf("tape: mock slot count %d cannot hold %d initial tapes", cfg.SlotCount, len(cfg.InitialTapes))
	}
	l := &MockLibrary{cfg: cfg}
	seen := map[int]bool{}
	for _, dc := range cfg.Drives {
		if seen[dc.ChangerAddress] {
			return nil, fmt.Errorf("tape: duplicate mock drive address %d", dc.ChangerAddress)
		}
		seen[dc.ChangerAddress] = true
		if dc.Device == "" {
			dc.Device = "mock:" + dc.ID
		}
		l.drives = append(l.drives, &MockDrive{lib: l, cfg: dc})
	}
	if err := os.MkdirAll(filepath.Join(cfg.RootDir, "tapes"), 0o750); err != nil {
		return nil, fmt.Errorf("tape: create mock library: %w", err)
	}
	if err := l.loadState(); err != nil {
		return nil, err
	}
	return l, l.saveLocked()
}

func (l *MockLibrary) statePath() string { return filepath.Join(l.cfg.RootDir, "changer.json") }

func (l *MockLibrary) loadState() error {
	data, err := os.ReadFile(l.statePath())
	switch {
	case errors.Is(err, fs.ErrNotExist):
		tags := map[string]bool{}
		for i, raw := range l.cfg.InitialTapes {
			tag := strings.TrimSpace(raw)
			if err := validateMockTag(tag); err != nil {
				return err
			}
			if tag != "" && tags[tag] {
				return fmt.Errorf("tape: duplicate mock tape %q", tag)
			}
			tags[tag] = true
			l.state.Slots = append(l.state.Slots, mockElement{Address: i + 1, Full: true, VolumeTag: tag})
		}
	case err != nil:
		return fmt.Errorf("tape: read mock state: %w", err)
	default:
		if err := json.Unmarshal(data, &l.state); err != nil {
			return fmt.Errorf("tape: parse mock state: %w", err)
		}
	}
	for addr := len(l.state.Slots) + 1; addr <= l.cfg.SlotCount; addr++ {
		l.state.Slots = append(l.state.Slots, mockElement{Address: addr})
	}
	for _, d := range l.drives {
		if l.driveElem(d.cfg.ChangerAddress) == nil {
			l.state.Drives = append(l.state.Drives, mockElement{Address: d.cfg.ChangerAddress})
		}
	}
	return nil
}

// WriteJSONFile marshals v as indented JSON and writes it atomically to path
// via a sibling temporary file, fsync, close, and rename.
func WriteJSONFile(path string, v any, perm os.FileMode) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	serr := f.Sync()
	cerr := f.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (l *MockLibrary) saveLocked() error {
	if err := WriteJSONFile(l.statePath(), l.state, 0o640); err != nil {
		return fmt.Errorf("tape: write mock state: %w", err)
	}
	return nil
}

func validateMockTag(tag string) error {
	if strings.ContainsAny(tag, `/\`) || tag == "." || tag == ".." {
		return fmt.Errorf("tape: invalid mock volume tag %q", tag)
	}
	return nil
}

func (l *MockLibrary) driveElem(addr int) *mockElement {
	for i := range l.state.Drives {
		if l.state.Drives[i].Address == addr {
			return &l.state.Drives[i]
		}
	}
	return nil
}

func (l *MockLibrary) slotElem(addr int) *mockElement {
	for i := range l.state.Slots {
		if l.state.Slots[i].Address == addr {
			return &l.state.Slots[i]
		}
	}
	return nil
}

func (l *MockLibrary) driveByAddr(addr int) *MockDrive {
	for _, d := range l.drives {
		if d.cfg.ChangerAddress == addr {
			return d
		}
	}
	return nil
}

func (l *MockLibrary) media(tag string) MediaInfo {
	info := ClassifyVolumeTag(tag, l.cfg.TapeCapacityBytes)
	if !info.Unsupported && l.cfg.TapeCapacityBytes > 0 {
		info.CapacityBytes = l.cfg.TapeCapacityBytes
	}
	return info
}

func (l *MockLibrary) statusLocked() *ChangerStatus {
	st := &ChangerStatus{Device: "mock", Drives: []DriveElement{}, Slots: []SlotStatus{}}
	for _, e := range l.state.Drives {
		d := DriveElement{Address: e.Address, Full: e.Full}
		if e.Full {
			d.SourceSlot = e.SourceSlot
			d.MediaInfo = l.media(e.VolumeTag)
		}
		st.Drives = append(st.Drives, d)
	}
	for _, e := range l.state.Slots {
		s := SlotStatus{Address: e.Address, Full: e.Full}
		if e.Full {
			s.MediaInfo = l.media(e.VolumeTag)
		}
		st.Slots = append(st.Slots, s)
	}
	return st
}

// Drives returns the virtual drives in configuration order.
func (l *MockLibrary) Drives() []Drive {
	out := make([]Drive, 0, len(l.drives))
	for _, d := range l.drives {
		out = append(out, d)
	}
	return out
}

// Status returns the virtual element map.
func (l *MockLibrary) Status(ctx context.Context) (*ChangerStatus, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.statusLocked(), nil
}

// Load moves a cartridge from slot into the drive at driveAddr, enforcing
// ErrUnsupportedMedia and the drive's SupportedMedia (ErrIncompatibleMedia).
func (l *MockLibrary) Load(ctx context.Context, slot, driveAddr int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	media, err := checkLoad(l.statusLocked(), slot, driveAddr)
	if err != nil {
		return err
	}
	if d := l.driveByAddr(driveAddr); d != nil {
		if !IsMediaCompatible(d.cfg.SupportedMedia, media.MediaType) {
			return fmt.Errorf("%w: %s (%s) in drive %s", ErrIncompatibleMedia, media.VolumeTag, media.MediaType, d.cfg.ID)
		}
		d.resetLocked()
	}
	s, de := l.slotElem(slot), l.driveElem(driveAddr)
	*de = mockElement{Address: driveAddr, Full: true, VolumeTag: s.VolumeTag, SourceSlot: slot}
	*s = mockElement{Address: slot}
	return l.saveLocked()
}

// Unload returns the cartridge in driveAddr to slot (its source slot when
// slot <= 0).
func (l *MockLibrary) Unload(ctx context.Context, slot, driveAddr int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	slot, err := resolveUnload(l.statusLocked(), slot, driveAddr)
	if err != nil {
		return err
	}
	if d := l.driveByAddr(driveAddr); d != nil {
		d.resetLocked()
	}
	s, de := l.slotElem(slot), l.driveElem(driveAddr)
	*s = mockElement{Address: slot, Full: true, VolumeTag: de.VolumeTag}
	*de = mockElement{Address: driveAddr}
	return l.saveLocked()
}

// RemoveCartridge takes a cartridge out of its storage slot (simulating an
// operator removing it). Its recorded data is kept for InsertCartridge.
func (l *MockLibrary) RemoveCartridge(volumeTag string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.state.Drives {
		if e := l.state.Drives[i]; e.Full && e.VolumeTag == volumeTag {
			return fmt.Errorf("%w: %q is loaded in drive %d", ErrDriveFull, volumeTag, e.Address)
		}
	}
	for i := range l.state.Slots {
		if e := &l.state.Slots[i]; e.Full && e.VolumeTag == volumeTag {
			*e = mockElement{Address: e.Address}
			return l.saveLocked()
		}
	}
	return fmt.Errorf("tape: cartridge %q not found in any slot", volumeTag)
}

// InsertCartridge places a cartridge ("" for unlabeled) into an empty slot.
func (l *MockLibrary) InsertCartridge(slot int, volumeTag string) error {
	tag := strings.TrimSpace(volumeTag)
	if err := validateMockTag(tag); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.slotElem(slot)
	if s == nil {
		return fmt.Errorf("%w: slot %d", ErrInvalidAddress, slot)
	}
	if s.Full {
		return fmt.Errorf("%w: slot %d", ErrSlotFull, slot)
	}
	if tag != "" {
		for _, e := range slices.Concat(l.state.Slots, l.state.Drives) {
			if e.Full && e.VolumeTag == tag {
				return fmt.Errorf("tape: cartridge %q already in library", tag)
			}
		}
	}
	*s = mockElement{Address: slot, Full: true, VolumeTag: tag}
	return l.saveLocked()
}

// MockDrive is a virtual drive of a MockLibrary. Its position is a tape file
// number; all state is guarded by the library mutex.
type MockDrive struct {
	lib           *MockLibrary
	cfg           MockDriveConfig
	fileNumber    int
	pending       bool // a tape file was opened for write and not yet terminated
	compression   bool
	bytesFromHost int64
	bytesToMedium int64
}

var (
	_ Drive              = (*MockDrive)(nil)
	_ WriteStatsProvider = (*MockDrive)(nil)
)

// ID returns the configured drive identifier.
func (d *MockDrive) ID() string { return d.cfg.ID }

// ChangerAddress returns the virtual data transfer element address.
func (d *MockDrive) ChangerAddress() int { return d.cfg.ChangerAddress }

// Device returns the configured device name.
func (d *MockDrive) Device() string { return d.cfg.Device }

// SupportedMedia returns the media types the drive accepts.
func (d *MockDrive) SupportedMedia() []string { return d.cfg.SupportedMedia }

func (d *MockDrive) resetLocked() {
	d.fileNumber = 0
	d.pending = false
}

// settleLocked terminates a pending tape file, as the st driver does when the
// direction changes after a write.
func (d *MockDrive) settleLocked() {
	if d.pending {
		d.pending = false
		d.fileNumber++
	}
}

func (l *MockLibrary) setFileMediumSizeLocked(tag string, fileNumber int, size int64) {
	if l.state.MediumSizes == nil {
		l.state.MediumSizes = make(map[string][]int64)
	}
	sizes := l.state.MediumSizes[tag]
	for len(sizes) <= fileNumber {
		sizes = append(sizes, 0)
	}
	sizes[fileNumber] = size
	l.state.MediumSizes[tag] = sizes
	_ = l.saveLocked()
}

func (l *MockLibrary) truncateMediumSizesLocked(tag string, from int) {
	if l.state.MediumSizes == nil {
		return
	}
	if sizes, ok := l.state.MediumSizes[tag]; ok && len(sizes) > from {
		l.state.MediumSizes[tag] = sizes[:from]
		_ = l.saveLocked()
	}
}

func (d *MockDrive) tapeTagAndDirLocked() (string, string, error) {
	e := d.lib.driveElem(d.cfg.ChangerAddress)
	if e == nil || !e.Full {
		return "", "", fmt.Errorf("%w: %s", ErrDriveEmpty, d.cfg.ID)
	}
	return e.VolumeTag, filepath.Join(d.lib.cfg.RootDir, "tapes", e.VolumeTag), nil
}

func (d *MockDrive) tapeDirLocked() (string, error) {
	_, dir, err := d.tapeTagAndDirLocked()
	return dir, err
}

// with runs fn with the library locked and the loaded tape directory.
func (d *MockDrive) with(ctx context.Context, fn func(dir string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	d.lib.mu.Lock()
	defer d.lib.mu.Unlock()
	dir, err := d.tapeDirLocked()
	if err != nil {
		return err
	}
	return fn(dir)
}

func tapeFilePath(dir string, n int) string {
	return filepath.Join(dir, fmt.Sprintf("file_%06d.bin", n))
}

func countTapeFiles(dir string) int {
	n := 0
	for {
		if _, err := os.Stat(tapeFilePath(dir, n)); err != nil {
			return n
		}
		n++
	}
}

// truncateTape removes tape files numbered from onward (new data at a
// position invalidates everything after it) and returns the medium bytes used
// by the remaining files.
func (l *MockLibrary) truncateTapeLocked(tag, dir string, from int) (int64, error) {
	for n := from; ; n++ {
		err := os.Remove(tapeFilePath(dir, n))
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			return 0, fmt.Errorf("tape: truncate mock tape: %w", err)
		}
	}
	l.truncateMediumSizesLocked(tag, from)
	sizes := l.state.MediumSizes[tag]
	var used int64
	for n := range from {
		if n < len(sizes) && sizes[n] > 0 {
			used += sizes[n]
			continue
		}
		fi, err := os.Stat(tapeFilePath(dir, n))
		if err != nil {
			return 0, fmt.Errorf("tape: stat mock tape: %w", err)
		}
		used += fi.Size()
	}
	return used, nil
}

// Status reports the virtual position; Online is false when no tape is loaded.
func (d *MockDrive) Status(ctx context.Context) (*DriveStatus, error) {
	st := &DriveStatus{}
	err := d.with(ctx, func(dir string) error {
		n := countTapeFiles(dir)
		st.Online = true
		st.FileNumber = d.fileNumber
		st.BOT = d.fileNumber == 0 && !d.pending
		st.EOD = d.fileNumber >= n && !d.pending
		return nil
	})
	if errors.Is(err, ErrDriveEmpty) {
		return &DriveStatus{}, nil
	}
	return st, err
}

// Rewind positions at BOT.
func (d *MockDrive) Rewind(ctx context.Context) error {
	return d.with(ctx, func(string) error {
		d.resetLocked()
		return nil
	})
}

// Offline rewinds the virtual tape; the cartridge stays until Unload.
func (d *MockDrive) Offline(ctx context.Context) error { return d.Rewind(ctx) }

// ForwardSpaceFiles skips count tape files; spacing past EOD fails with EIO
// and leaves the tape at EOD.
func (d *MockDrive) ForwardSpaceFiles(ctx context.Context, count int) error {
	return d.with(ctx, func(dir string) error { return d.forwardLocked(dir, count) })
}

func (d *MockDrive) forwardLocked(dir string, count int) error {
	if count < 0 {
		return fmt.Errorf("tape: negative count %d", count)
	}
	d.settleLocked()
	n := countTapeFiles(dir)
	if d.fileNumber+count > n {
		d.fileNumber = n
		return fmt.Errorf("tape: forward space %d files past end of data: %w", count, syscall.EIO)
	}
	d.fileNumber += count
	return nil
}

// SpaceToEOD positions after the last tape file.
func (d *MockDrive) SpaceToEOD(ctx context.Context) error {
	return d.with(ctx, func(dir string) error {
		d.pending = false
		d.fileNumber = countTapeFiles(dir)
		return nil
	})
}

// SeekFile positions at the start of tape file fileNumber.
func (d *MockDrive) SeekFile(ctx context.Context, fileNumber int) error {
	return d.with(ctx, func(dir string) error {
		d.resetLocked()
		return d.forwardLocked(dir, fileNumber)
	})
}

// SetCompression records the compression setting.
func (d *MockDrive) SetCompression(ctx context.Context, enabled bool) error {
	return d.with(ctx, func(string) error {
		d.compression = enabled
		return nil
	})
}

// WriteEOF terminates the pending tape file (if any) and writes empty tape
// files for the remaining filemarks.
func (d *MockDrive) WriteEOF(ctx context.Context, count int) error {
	return d.with(ctx, func(dir string) error {
		if count < 0 {
			return fmt.Errorf("tape: negative count %d", count)
		}
		for range count {
			if d.pending {
				d.pending = false
			} else {
				tag, _, err := d.tapeTagAndDirLocked()
				if err != nil {
					return err
				}
				if _, err := d.lib.truncateTapeLocked(tag, dir, d.fileNumber); err != nil {
					return err
				}
				if err := os.WriteFile(tapeFilePath(dir, d.fileNumber), nil, 0o640); err != nil {
					return fmt.Errorf("tape: write filemark: %w", err)
				}
				d.lib.setFileMediumSizeLocked(tag, d.fileNumber, 0)
			}
			d.fileNumber++
		}
		return nil
	})
}

// WriteStats reports simulated cumulative host and medium byte counters.
func (d *MockDrive) WriteStats(ctx context.Context) (WriteStats, error) {
	if err := ctx.Err(); err != nil {
		return WriteStats{}, err
	}
	d.lib.mu.Lock()
	defer d.lib.mu.Unlock()
	return WriteStats{
		Supported:     true,
		BytesFromHost: d.bytesFromHost,
		BytesToMedium: d.bytesToMedium,
	}, nil
}

// OpenWrite starts a new tape file at the current position, discarding that
// file and every later one (overwriting from BOT reuses the whole tape).
func (d *MockDrive) OpenWrite(ctx context.Context) (io.WriteCloser, error) {
	var w *mockWriter
	err := d.with(ctx, func(dir string) error {
		d.settleLocked()
		tag, _, err := d.tapeTagAndDirLocked()
		if err != nil {
			return err
		}
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return fmt.Errorf("tape: create mock tape: %w", err)
		}
		used, err := d.lib.truncateTapeLocked(tag, dir, d.fileNumber)
		if err != nil {
			return err
		}
		f, err := os.OpenFile(tapeFilePath(dir, d.fileNumber), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
		if err != nil {
			return fmt.Errorf("tape: open mock tape file: %w", err)
		}
		d.pending = true
		mw := &mockWriter{f: f, drive: d, volTag: tag, fileNumber: d.fileNumber, used: used, capacity: d.lib.cfg.TapeCapacityBytes}
		if d.compression {
			mw.compCounter = &byteCounter{}
			mw.compWriter, _ = flate.NewWriter(mw.compCounter, flate.BestSpeed)
		}
		w = mw
		return nil
	})
	return w, err
}

// OpenRead streams the tape file at the current position. Reading to io.EOF
// and closing advances past its filemark; at EOD Read returns ErrEndOfData.
func (d *MockDrive) OpenRead(ctx context.Context) (io.ReadCloser, error) {
	var r io.ReadCloser
	err := d.with(ctx, func(dir string) error {
		d.settleLocked()
		f, err := os.Open(tapeFilePath(dir, d.fileNumber))
		if errors.Is(err, fs.ErrNotExist) {
			r = eodReader{}
			return nil
		}
		if err != nil {
			return fmt.Errorf("tape: open mock tape file: %w", err)
		}
		r = &mockReader{f: f, drive: d, fileNumber: d.fileNumber}
		return nil
	})
	return r, err
}

type byteCounter struct{ n int64 }

func (c *byteCounter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return len(p), nil
}

type mockWriter struct {
	f             *os.File
	drive         *MockDrive
	volTag        string
	fileNumber    int
	used          int64
	capacity      int64
	hostWritten   int64
	mediumWritten int64
	compCounter   *byteCounter
	compWriter    *flate.Writer
}

// Write writes whole blocks only, failing with ENOSPC once the block's medium
// size would exceed the cartridge capacity.
func (w *mockWriter) Write(p []byte) (int, error) {
	charge := int64(len(p))
	if w.compWriter != nil && len(p) > 0 {
		before := w.compCounter.n
		_, _ = w.compWriter.Write(p)
		_ = w.compWriter.Flush()
		compDelta := w.compCounter.n - before
		charge = min(int64(len(p)), max(1, compDelta))
	}
	if w.capacity > 0 && w.used+charge > w.capacity {
		return 0, &os.PathError{Op: "write", Path: w.f.Name(), Err: syscall.ENOSPC}
	}
	n, err := w.f.Write(p)
	if n > 0 {
		w.hostWritten += int64(n)
		if n < len(p) {
			charge = min(charge, int64(n))
		}
		w.used += charge
		w.mediumWritten += charge
	}
	return n, err
}

func (w *mockWriter) Close() error {
	if w.compWriter != nil {
		_ = w.compWriter.Close()
	}
	w.drive.lib.mu.Lock()
	defer w.drive.lib.mu.Unlock()
	// An open without a successful write does not create a tape file.
	if w.hostWritten == 0 && w.drive.pending && w.drive.fileNumber == w.fileNumber {
		w.drive.pending = false
		return errors.Join(w.f.Close(), os.Remove(w.f.Name()))
	}
	w.drive.bytesFromHost += w.hostWritten
	w.drive.bytesToMedium += w.mediumWritten
	w.drive.lib.setFileMediumSizeLocked(w.volTag, w.fileNumber, w.mediumWritten)
	return w.f.Close()
}

type mockReader struct {
	f          *os.File
	drive      *MockDrive
	fileNumber int
	eof        bool
}

func (r *mockReader) Read(p []byte) (int, error) {
	n, err := r.f.Read(p)
	if errors.Is(err, io.EOF) {
		r.eof = true
	}
	return n, err
}

func (r *mockReader) Close() error {
	if r.eof {
		r.drive.lib.mu.Lock()
		if r.drive.fileNumber == r.fileNumber && !r.drive.pending {
			r.drive.fileNumber++
		}
		r.drive.lib.mu.Unlock()
	}
	return r.f.Close()
}

type eodReader struct{}

func (eodReader) Read([]byte) (int, error) { return 0, ErrEndOfData }

func (eodReader) Close() error { return nil }
