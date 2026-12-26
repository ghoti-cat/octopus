package tape

import (
	"bufio"
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Linux st driver MTIOCTOP operation codes (<linux/mtio.h>).
const (
	mtFSF         int16 = 1
	mtWEOF        int16 = 5
	mtREW         int16 = 6
	mtOFFL        int16 = 7
	mtEOM         int16 = 12
	mtSETBLK      int16 = 20
	mtCOMPRESSION int16 = 32
)

// Linux st driver MTIOCGET general status bits (<linux/mtio.h> GMT_*).
const (
	gmtEOF    uint64 = 0x80000000
	gmtBOT    uint64 = 0x40000000
	gmtEOT    uint64 = 0x20000000
	gmtEOD    uint64 = 0x08000000
	gmtWrProt uint64 = 0x04000000
	gmtOnline uint64 = 0x01000000
	gmtDrOpen uint64 = 0x00040000
)

// mtStatus is the subset of struct mtget used by LinuxDrive.
type mtStatus struct {
	fileNo int
	blkNo  int
	gstat  uint64
}

func (s mtStatus) driveStatus() *DriveStatus {
	return &DriveStatus{
		Online:         s.gstat&gmtOnline != 0,
		BOT:            s.gstat&gmtBOT != 0,
		EOF:            s.gstat&gmtEOF != 0,
		EOT:            s.gstat&gmtEOT != 0,
		EOD:            s.gstat&gmtEOD != 0,
		WriteProtected: s.gstat&gmtWrProt != 0,
		DoorOpen:       s.gstat&gmtDrOpen != 0,
		FileNumber:     s.fileNo,
		BlockNumber:    s.blkNo,
	}
}

var (
	mtxDriveRE   = regexp.MustCompile(`^Data Transfer Element (\d+):(Full|Empty)(?:\s*\((?:Storage Element (\d+)|Unknown Storage Element) Loaded\))?`)
	mtxSlotRE    = regexp.MustCompile(`^Storage Element (\d+)(\s+IMPORT/EXPORT)?:(Full|Empty)`)
	mtxTagRE     = regexp.MustCompile(`:VolumeTag\s*=\s*([^:]*)`)
	mtPositionRE = regexp.MustCompile(`File number=(-?\d+), block number=(-?\d+)`)
)

// ParseMtxStatus parses `mtx -f <dev> status` output. Full elements without a
// VolumeTag are reported as unlabeled media.
func ParseMtxStatus(output, changerDevice string, defaultCap int64) (*ChangerStatus, error) {
	st := &ChangerStatus{Device: changerDevice, Drives: []DriveElement{}, Slots: []SlotStatus{}}
	sc := bufio.NewScanner(strings.NewReader(output))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if m := mtxDriveRE.FindStringSubmatch(line); m != nil {
			d := DriveElement{Address: atoi(m[1]), Full: m[2] == "Full"}
			if d.Full {
				d.SourceSlot = atoi(m[3])
				d.MediaInfo = ClassifyVolumeTag(volumeTag(line), defaultCap)
			}
			st.Drives = append(st.Drives, d)
		} else if m := mtxSlotRE.FindStringSubmatch(line); m != nil {
			s := SlotStatus{Address: atoi(m[1]), ImportExport: m[2] != "", Full: m[3] == "Full"}
			if s.Full {
				s.MediaInfo = ClassifyVolumeTag(volumeTag(line), defaultCap)
			}
			st.Slots = append(st.Slots, s)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("tape: parse mtx status: %w", err)
	}
	if len(st.Drives) == 0 && len(st.Slots) == 0 {
		return nil, errors.New("tape: parse mtx status: no elements found")
	}
	return st, nil
}

func volumeTag(line string) string {
	if m := mtxTagRE.FindStringSubmatch(line); m != nil {
		return strings.TrimSpace(m[1])
	}
	return ""
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// checkLoad validates moving the cartridge in slot to driveAddr and returns
// the source slot's media.
func checkLoad(st *ChangerStatus, slot, driveAddr int) (MediaInfo, error) {
	s := st.Slot(slot)
	if s == nil {
		return MediaInfo{}, fmt.Errorf("%w: slot %d", ErrInvalidAddress, slot)
	}
	d := st.Drive(driveAddr)
	if d == nil {
		return MediaInfo{}, fmt.Errorf("%w: drive %d", ErrInvalidAddress, driveAddr)
	}
	switch {
	case !s.Full:
		return MediaInfo{}, fmt.Errorf("%w: slot %d", ErrSlotEmpty, slot)
	case s.Unsupported:
		return MediaInfo{}, fmt.Errorf("%w: slot %d (%s)", ErrUnsupportedMedia, slot, s.Reason)
	case d.Full:
		return MediaInfo{}, fmt.Errorf("%w: drive %d holds %q", ErrDriveFull, driveAddr, d.VolumeTag)
	}
	return s.MediaInfo, nil
}

// resolveUnload validates returning the cartridge in driveAddr to slot and
// returns the destination slot (the source slot when slot <= 0).
func resolveUnload(st *ChangerStatus, slot, driveAddr int) (int, error) {
	d := st.Drive(driveAddr)
	if d == nil {
		return 0, fmt.Errorf("%w: drive %d", ErrInvalidAddress, driveAddr)
	}
	if !d.Full {
		return 0, fmt.Errorf("%w: drive %d", ErrDriveEmpty, driveAddr)
	}
	if slot <= 0 {
		slot = d.SourceSlot
	}
	s := st.Slot(slot)
	if s == nil {
		return 0, fmt.Errorf("%w: slot %d", ErrInvalidAddress, slot)
	}
	if s.Full {
		return 0, fmt.Errorf("%w: slot %d", ErrSlotFull, slot)
	}
	return slot, nil
}

// resolveBinary finds name in PATH, then in /usr/sbin and /sbin. Paths that
// contain a separator are used as-is.
func resolveBinary(name string) string {
	if strings.ContainsRune(name, filepath.Separator) {
		return name
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	for _, dir := range []string{"/usr/sbin", "/sbin"} {
		p := filepath.Join(dir, name)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
	}
	return name
}

func isBusyErrno(err error) bool {
	return errors.Is(err, syscall.EBUSY) || errors.Is(err, syscall.EAGAIN)
}

func isUnitAttentionStderr(detail string) bool {
	lower := strings.ToLower(detail)
	return strings.Contains(lower, "unit attention") ||
		strings.Contains(lower, "medium may have changed") ||
		strings.Contains(lower, "import or export element accessed")
}

func isTransientToolStderr(detail string) bool {
	if isUnitAttentionStderr(detail) {
		return true
	}
	lower := strings.ToLower(detail)
	for _, needle := range [...]string{
		"not ready",
		"becoming ready",
		"manual intervention",
		"door open",
		"magazine",
		"device or resource busy",
		"resource temporarily unavailable",
		"reservation conflict",
		"status=busy",
		"scsi busy",
		"target busy",
		"is busy",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return strings.Contains(lower, "transport element") && strings.Contains(lower, "full")
}

func wrapBusy(prefix string, err error) error {
	if isBusyErrno(err) {
		return fmt.Errorf("%s: %w: %w", prefix, ErrDeviceBusy, err)
	}
	return fmt.Errorf("%s: %w", prefix, err)
}

func runTool(ctx context.Context, timeout time.Duration, binary string, args ...string) (string, error) {
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	out, err := exec.CommandContext(ctx, resolveBinary(binary), args...).Output()
	if err != nil {
		detail := ""
		if ee, ok := errors.AsType[*exec.ExitError](err); ok {
			detail = strings.TrimSpace(string(ee.Stderr))
		}
		if isBusyErrno(err) || isTransientToolStderr(detail) {
			return string(out), fmt.Errorf("tape: %s %s: %w: %w %s", binary, strings.Join(args, " "), ErrDeviceBusy, err, detail)
		}
		return string(out), fmt.Errorf("tape: %s %s: %w %s", binary, strings.Join(args, " "), err, detail)
	}
	return string(out), nil
}

// LinuxChangerConfig configures a LinuxChanger.
type LinuxChangerConfig struct {
	MtxBinary       string // defaults to "mtx"
	Device          string // SCSI generic changer device, e.g. /dev/sg2
	DefaultCapacity int64  // capacity for unrecognized media identifiers
	CommandTimeout  time.Duration
}

// LinuxChanger drives a SCSI media changer through mtx. Commands are
// serialized by a mutex.
type LinuxChanger struct {
	cfg LinuxChangerConfig
	mu  sync.Mutex
}

var _ Changer = (*LinuxChanger)(nil)

// NewLinuxChanger returns a LinuxChanger for cfg.
func NewLinuxChanger(cfg LinuxChangerConfig) (*LinuxChanger, error) {
	if cfg.Device == "" {
		return nil, errors.New("tape: empty changer device")
	}
	cfg.MtxBinary = cmp.Or(cfg.MtxBinary, "mtx")
	return &LinuxChanger{cfg: cfg}, nil
}

func (c *LinuxChanger) mtx(ctx context.Context, args ...string) (string, error) {
	return runTool(ctx, c.cfg.CommandTimeout, c.cfg.MtxBinary, append([]string{"-f", c.cfg.Device}, args...)...)
}

func (c *LinuxChanger) statusLocked(ctx context.Context) (*ChangerStatus, error) {
	out, err := c.mtx(ctx, "status")
	if err != nil && ctx.Err() == nil && isUnitAttentionStderr(err.Error()) {
		// External front-panel or mail-slot actions typically trigger a one-shot
		// SCSI Unit Attention that clears on the first command.
		out, err = c.mtx(ctx, "status")
	}
	if err != nil {
		return nil, err
	}
	return ParseMtxStatus(out, c.cfg.Device, c.cfg.DefaultCapacity)
}

// Status runs `mtx status`.
func (c *LinuxChanger) Status(ctx context.Context) (*ChangerStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.statusLocked(ctx)
}

// Load runs `mtx load <slot> <drive>` after validating the element map.
func (c *LinuxChanger) Load(ctx context.Context, slot, driveAddr int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	st, err := c.statusLocked(ctx)
	if err != nil {
		return err
	}
	if _, err := checkLoad(st, slot, driveAddr); err != nil {
		return err
	}
	_, err = c.mtx(ctx, "load", strconv.Itoa(slot), strconv.Itoa(driveAddr))
	return err
}

// Unload runs `mtx unload <slot> <drive>` after validating the element map.
func (c *LinuxChanger) Unload(ctx context.Context, slot, driveAddr int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	st, err := c.statusLocked(ctx)
	if err != nil {
		return err
	}
	if slot, err = resolveUnload(st, slot, driveAddr); err != nil {
		return err
	}
	_, err = c.mtx(ctx, "unload", strconv.Itoa(slot), strconv.Itoa(driveAddr))
	return err
}

// LinuxDriveConfig configures a LinuxDrive.
type LinuxDriveConfig struct {
	ID             string
	ChangerAddress int
	Device         string // non-rewinding device, e.g. /dev/nst0
	SupportedMedia []string
	MtBinary       string // defaults to "mt"; used when ioctls return ENOTTY
	CommandTimeout time.Duration
}

// LinuxDrive controls a Linux st tape drive through MTIOCTOP/MTIOCGET ioctls,
// falling back to the mt CLI when the device rejects them with ENOTTY.
//
// The st driver allows a single open file and writes a filemark on close after
// a write, so LinuxDrive keeps one session descriptor open (in variable block
// mode) from the first operation until Offline. Read and write handles share
// it and their Close does not close the device.
type LinuxDrive struct {
	cfg        LinuxDriveConfig
	mu         sync.Mutex
	f          *os.File
	readOnly   bool
	dirtyWrite atomic.Bool
}

var _ Drive = (*LinuxDrive)(nil)

// NewLinuxDrive validates cfg and returns a LinuxDrive.
func NewLinuxDrive(cfg LinuxDriveConfig) (*LinuxDrive, error) {
	if err := ValidateNonRewindingDevice(cfg.Device); err != nil {
		return nil, err
	}
	cfg.MtBinary = cmp.Or(cfg.MtBinary, "mt")
	return &LinuxDrive{cfg: cfg}, nil
}

// ID returns the configured drive identifier.
func (d *LinuxDrive) ID() string { return d.cfg.ID }

// ChangerAddress returns the changer data transfer element address.
func (d *LinuxDrive) ChangerAddress() int { return d.cfg.ChangerAddress }

// Device returns the non-rewinding device path.
func (d *LinuxDrive) Device() string { return d.cfg.Device }

// SupportedMedia returns the media types the drive accepts.
func (d *LinuxDrive) SupportedMedia() []string { return d.cfg.SupportedMedia }

func (d *LinuxDrive) sessionLocked(needWrite bool) (*os.File, error) {
	if d.f != nil {
		if !needWrite || !d.readOnly {
			return d.f, nil
		}
		_ = d.closeLocked()
	}
	f, err := os.OpenFile(d.cfg.Device, os.O_RDWR, 0)
	ro := false
	if !needWrite && (errors.Is(err, syscall.EROFS) || errors.Is(err, syscall.EACCES)) {
		f, err = os.OpenFile(d.cfg.Device, os.O_RDONLY, 0)
		ro = true
	}
	if err != nil {
		return nil, wrapBusy("tape: open "+d.cfg.Device, err)
	}
	if err := mtIoctlOp(f, mtSETBLK, 0); err != nil && !errors.Is(err, syscall.ENOTTY) {
		_ = f.Close()
		return nil, wrapBusy("tape: set variable block mode on "+d.cfg.Device, err)
	}
	d.f = f
	d.readOnly = ro
	d.dirtyWrite.Store(false)
	return f, nil
}

func (d *LinuxDrive) closeLocked() error {
	if d.f == nil {
		return nil
	}
	err := d.f.Close()
	d.f = nil
	d.readOnly = false
	d.dirtyWrite.Store(false)
	return err
}

func isCharDevice(f *os.File) bool {
	if f == nil {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// Close releases any open device session descriptor without ejecting the tape.
func (d *LinuxDrive) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.closeLocked()
}

func (d *LinuxDrive) op(ctx context.Context, op int16, count int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.opLocked(ctx, op, count)
}

func (d *LinuxDrive) opLocked(ctx context.Context, op int16, count int) error {
	if count < 0 {
		return fmt.Errorf("tape: negative count %d", count)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	f, err := d.sessionLocked(false)
	if err != nil {
		return err
	}
	args := mtArgs(op, count)
	err = mtIoctlOp(f, op, int32(count))
	if errors.Is(err, syscall.ENOTTY) {
		// Closing a written Linux st character device emits one implicit filemark.
		implicitEOF := op == mtWEOF && d.dirtyWrite.Load() && isCharDevice(f)
		// Not an st device (or ioctl rejected): release it and let the mt CLI handle the request.
		if err := d.closeLocked(); err != nil {
			return fmt.Errorf("tape: close %s before mt %s: %w", d.cfg.Device, args[0], err)
		}
		if implicitEOF {
			count--
			if count <= 0 {
				return nil
			}
			args = mtArgs(op, count)
		}
		_, err = runTool(ctx, d.cfg.CommandTimeout, d.cfg.MtBinary, append([]string{"-f", d.cfg.Device}, args...)...)
		return err
	}
	if err != nil {
		if !d.dirtyWrite.Load() {
			_ = d.closeLocked()
		}
		return wrapBusy(fmt.Sprintf("tape: %s %s", d.cfg.Device, args[0]), err)
	}
	if op == mtWEOF || op == mtREW || op == mtOFFL || op == mtFSF || op == mtEOM {
		d.dirtyWrite.Store(false)
	}
	return nil
}

func mtArgs(op int16, count int) []string {
	n := strconv.Itoa(count)
	switch op {
	case mtWEOF:
		return []string{"weof", n}
	case mtFSF:
		return []string{"fsf", n}
	case mtREW:
		return []string{"rewind"}
	case mtOFFL:
		return []string{"offline"}
	case mtEOM:
		return []string{"eod"}
	case mtSETBLK:
		return []string{"setblk", n}
	default:
		return []string{"compression", n}
	}
}

// Status reports drive position and state via MTIOCGET (or `mt status`).
func (d *LinuxDrive) Status(ctx context.Context) (*DriveStatus, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	st, err := d.ioctlStatusLocked()
	switch {
	case errors.Is(err, syscall.ENOTTY):
		_ = d.closeLocked()
		out, err := runTool(ctx, d.cfg.CommandTimeout, d.cfg.MtBinary, "-f", d.cfg.Device, "status")
		if err != nil {
			return nil, err
		}
		return parseMtStatus(out), nil
	case isNoMedium(err):
		return &DriveStatus{DoorOpen: true}, nil
	case err != nil:
		return nil, wrapBusy("tape: "+d.cfg.Device+" status", err)
	default:
		return st.driveStatus(), nil
	}
}

// ioctlStatusLocked queries MTIOCGET on the session descriptor, or on a
// transient non-blocking descriptor when no session is open.
func (d *LinuxDrive) ioctlStatusLocked() (mtStatus, error) {
	if d.f != nil {
		return mtIoctlGet(d.f)
	}
	f, err := os.OpenFile(d.cfg.Device, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return mtStatus{}, err
	}
	st, err := mtIoctlGet(f)
	return st, errors.Join(err, f.Close())
}

func parseMtStatus(out string) *DriveStatus {
	st := &DriveStatus{}
	if m := mtPositionRE.FindStringSubmatch(out); m != nil {
		st.FileNumber, st.BlockNumber = atoi(m[1]), atoi(m[2])
	}
	for w := range strings.FieldsSeq(out) {
		switch w {
		case "ONLINE":
			st.Online = true
		case "BOT":
			st.BOT = true
		case "EOF":
			st.EOF = true
		case "EOT":
			st.EOT = true
		case "EOD":
			st.EOD = true
		case "WR_PROT":
			st.WriteProtected = true
		case "DR_OPEN":
			st.DoorOpen = true
		}
	}
	return st
}

// Rewind rewinds to beginning of tape.
func (d *LinuxDrive) Rewind(ctx context.Context) error { return d.op(ctx, mtREW, 1) }

// Offline rewinds and ejects the cartridge, then releases the device. If no
// medium is threaded in the drive (ENOMEDIUM), it is already offline.
func (d *LinuxDrive) Offline(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	f := d.f
	transient := false
	if f == nil {
		var err error
		f, err = os.OpenFile(d.cfg.Device, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if isNoMedium(err) {
			return nil
		}
		if err != nil {
			return wrapBusy("tape: open "+d.cfg.Device, err)
		}
		transient = true
	}
	err := mtIoctlOp(f, mtOFFL, 1)
	if transient {
		_ = f.Close()
	}
	if errors.Is(err, syscall.ENOTTY) {
		_ = d.closeLocked()
		_, err = runTool(ctx, d.cfg.CommandTimeout, d.cfg.MtBinary, "-f", d.cfg.Device, "offline")
		if isNoMedium(err) {
			return nil
		}
		return err
	}
	if isNoMedium(err) {
		err = nil
	} else if err != nil {
		err = wrapBusy("tape: "+d.cfg.Device+" offline", err)
	}
	return errors.Join(err, d.closeLocked())
}

// ForwardSpaceFiles skips count filemarks forward.
func (d *LinuxDrive) ForwardSpaceFiles(ctx context.Context, count int) error {
	if count == 0 {
		return nil
	}
	return d.op(ctx, mtFSF, count)
}

// SpaceToEOD positions at end of recorded data for appending.
func (d *LinuxDrive) SpaceToEOD(ctx context.Context) error { return d.op(ctx, mtEOM, 1) }

// forwardFileCount trusts only an unambiguous position just past a filemark.
// Linux st reports this both after reading to EOF and after writing a filemark.
func (s mtStatus) forwardFileCount(target int) (int, bool) {
	const positionBits = gmtOnline | gmtEOF | gmtBOT | gmtEOT | gmtEOD | gmtDrOpen
	if s.gstat&positionBits != gmtOnline|gmtEOF || s.blkNo != 0 || s.fileNo <= 0 || s.fileNo > target {
		return 0, false
	}
	return target - s.fileNo, true
}

// SeekFile reuses a confirmed file boundary on the same open session.
// Unknown positions, backward seeks and file zero always start from BOT.
func (d *LinuxDrive) SeekFile(ctx context.Context, fileNumber int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if fileNumber > 0 && d.f != nil && !d.dirtyWrite.Load() {
		st, err := mtIoctlGet(d.f)
		if count, ok := st.forwardFileCount(fileNumber); err == nil && ok {
			if count == 0 {
				return ctx.Err()
			}
			return d.opLocked(ctx, mtFSF, count)
		}
	}
	if err := d.opLocked(ctx, mtREW, 1); err != nil || fileNumber == 0 {
		return err
	}
	return d.opLocked(ctx, mtFSF, fileNumber)
}

// SetCompression toggles drive hardware compression.
func (d *LinuxDrive) SetCompression(ctx context.Context, enabled bool) error {
	n := 0
	if enabled {
		n = 1
	}
	return d.op(ctx, mtCOMPRESSION, n)
}

// WriteEOF writes count filemarks.
func (d *LinuxDrive) WriteEOF(ctx context.Context, count int) error {
	return d.op(ctx, mtWEOF, count)
}

// WriteStats samples the drive's cumulative host and medium write counters.
func (d *LinuxDrive) WriteStats(ctx context.Context) (WriteStats, error) {
	if err := ctx.Err(); err != nil {
		return WriteStats{}, err
	}
	return readDriveWriteStats(ctx, d.cfg.Device)
}

// Prefer 64-bit Sequential Access Device counters, then standard and legacy
// Data Compression pages. Both samples in a measurement must use the same page.
func probeWriteStats(ctx context.Context, readPage func(byte) ([]byte, error)) (WriteStats, error) {
	var failures []error
	for _, page := range [...]byte{0x0c, 0x1b, 0x32} {
		if err := ctx.Err(); err != nil {
			return WriteStats{}, err
		}
		raw, err := readPage(page)
		if err == nil {
			var st WriteStats
			st, err = parseWriteLogPage(page, raw)
			if err == nil {
				return st, nil
			}
		}
		failures = append(failures, fmt.Errorf("LOG SENSE 0x%02x: %w", page, err))
	}
	return WriteStats{}, errors.Join(failures...)
}

func parseWriteLogPage(page byte, data []byte) (WriteStats, error) {
	if len(data) < 4 || data[0]&0x3f != page || data[1] != 0 {
		return WriteStats{}, errors.New("unexpected log page header")
	}
	end := 4 + int(binary.BigEndian.Uint16(data[2:4]))
	if end > len(data) {
		return WriteStats{}, errors.New("truncated log page")
	}
	var params [10][]byte
	for off := 4; off < end; {
		if off+4 > end || off+4+int(data[off+3]) > end {
			return WriteStats{}, errors.New("truncated log parameter")
		}
		code := int(binary.BigEndian.Uint16(data[off:]))
		next := off + 4 + int(data[off+3])
		if code < len(params) {
			params[code] = data[off+4 : next]
		}
		off = next
	}

	st := WriteStats{LogPage: page, Supported: true}
	switch page {
	case 0x0c:
		if len(params[0]) != 8 || len(params[1]) != 8 {
			return WriteStats{}, errors.New("missing 64-bit write counters")
		}
		st.BytesFromHost = int64(binary.BigEndian.Uint64(params[0]))
		st.BytesToMedium = int64(binary.BigEndian.Uint64(params[1]))
	case 0x1b, 0x32:
		for _, p := range params[6:10] {
			if len(p) != 4 {
				return WriteStats{}, errors.New("incomplete compression counters")
			}
		}
		// Megabytes are decimal and rounded, with a signed residual in bytes.
		counter := func(mb, residual []byte) int64 {
			return int64(binary.BigEndian.Uint32(mb))*1_000_000 + int64(int32(binary.BigEndian.Uint32(residual)))
		}
		st.BytesFromHost = counter(params[6], params[7])
		st.BytesToMedium = counter(params[8], params[9])
	default:
		return WriteStats{}, errors.New("unsupported write counter page")
	}
	if st.BytesFromHost < 0 || st.BytesToMedium < 0 {
		return WriteStats{}, errors.New("invalid write counters")
	}
	return st, nil
}

// OpenRead returns a reader over the session descriptor.
func (d *LinuxDrive) OpenRead(ctx context.Context) (io.ReadCloser, error) {
	f, err := d.openSession(ctx, false)
	if err != nil {
		return nil, err
	}
	return linuxReader{f: f}, nil
}

// OpenWrite returns a writer over the session descriptor.
func (d *LinuxDrive) OpenWrite(ctx context.Context) (io.WriteCloser, error) {
	f, err := d.openSession(ctx, true)
	if err != nil {
		return nil, err
	}
	return linuxWriter{f: f, dirty: &d.dirtyWrite}, nil
}

func (d *LinuxDrive) openSession(ctx context.Context, needWrite bool) (*os.File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.sessionLocked(needWrite)
}

type linuxReader struct{ f *os.File }

// Read reads one tape block, translating the st EOD condition to ErrEndOfData.
func (r linuxReader) Read(p []byte) (int, error) {
	n, err := r.f.Read(p)
	if n == 0 && (errors.Is(err, io.EOF) || errors.Is(err, syscall.EIO)) {
		if st, gerr := mtIoctlGet(r.f); gerr == nil && st.gstat&gmtEOD != 0 {
			return 0, ErrEndOfData
		}
	}
	return n, err
}

func (linuxReader) Close() error { return nil }

type linuxWriter struct {
	f     *os.File
	dirty *atomic.Bool
}

func (w linuxWriter) Write(p []byte) (int, error) {
	n, err := w.f.Write(p)
	if n > 0 && w.dirty != nil {
		w.dirty.Store(true)
	}
	return n, err
}

func (linuxWriter) Close() error { return nil }
