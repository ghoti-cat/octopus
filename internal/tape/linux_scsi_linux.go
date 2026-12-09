//go:build linux

package tape

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	sgIOIoctl        = 0x2285
	sgDxferFromDev   = -3
	scsiLogSensePage = 0x32
	sgTimeoutMs      = 10000
)

// sgIOHdr mirrors struct sg_io_hdr from <scsi/sg.h> on 64-bit and 32-bit Linux.
type sgIOHdr struct {
	interfaceID    int32
	dxferDirection int32
	cmdLen         uint8
	mxSbLen        uint8
	iovecCount     uint16
	dxferLen       uint32
	dxferp         unsafe.Pointer
	cmdp           unsafe.Pointer
	sbp            unsafe.Pointer
	timeout        uint32
	flags          uint32
	packID         int32
	usrPtr         unsafe.Pointer
	status         uint8
	maskedStatus   uint8
	msgStatus      uint8
	sbLenWr        uint8
	hostStatus     uint16
	driverStatus   uint16
	resid          int32
	duration       uint32
	info           uint32
}

// resolveSGDevice maps a Linux tape device path (e.g. /dev/nst0 or
// /dev/tape/by-id/...-nst) to its sibling SCSI generic node (/dev/sgX).
func resolveSGDevice(tapePath string) (string, error) {
	resolved, err := filepath.EvalSymlinks(tapePath)
	if err != nil {
		return "", err
	}
	base := filepath.Base(resolved)
	base = strings.TrimPrefix(base, "n")
	// Strip mode suffixes such as st0a, st0l, st0m -> st0.
	base = strings.TrimRight(base, "alm")
	if strings.HasPrefix(base, "st") {
		sgDir := filepath.Join("/sys/class/scsi_tape", base, "device", "scsi_generic")
		if sg, err := findSGInDir(sgDir); err == nil {
			return sg, nil
		}
	}
	fi, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return "", fmt.Errorf("tape: cannot inspect device numbers for %q", tapePath)
	}
	devID := fmt.Sprintf("%d:%d", unix.Major(uint64(st.Rdev)), unix.Minor(uint64(st.Rdev))) //nolint:unconvert // Rdev width differs across arches
	sgDir := filepath.Join("/sys/dev/char", devID, "device", "scsi_generic")
	return findSGInDir(sgDir)
}

func findSGInDir(sgDir string) (string, error) {
	entries, err := os.ReadDir(sgDir)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "sg") {
			return filepath.Join("/dev", entry.Name()), nil
		}
	}
	return "", fmt.Errorf("tape: no scsi_generic device under %s", sgDir)
}

// readCompressionLogPage32 issues a SCSI LOG SENSE for page 0x32 (Data
// Compression Log Page) via the drive's sibling /dev/sg* node.
func readCompressionLogPage32(tapePath string) ([]byte, error) {
	sgPath, err := resolveSGDevice(tapePath)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(sgPath, os.O_RDWR, 0)
	if err != nil {
		f, err = os.OpenFile(sgPath, os.O_RDONLY, 0)
		if err != nil {
			return nil, err
		}
	}
	defer func() { _ = f.Close() }()

	buf := make([]byte, 256)
	sense := make([]byte, 32)
	// LOG SENSE: opcode=0x4D, PC=01b (cumulative) | page=0x32 => 0x72, allocLen=256.
	cdb := [10]byte{0x4D, 0x00, 0x40 | scsiLogSensePage, 0x00, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00}
	hdr := sgIOHdr{
		interfaceID:    'S',
		dxferDirection: sgDxferFromDev,
		cmdLen:         uint8(len(cdb)),
		mxSbLen:        uint8(len(sense)),
		dxferLen:       uint32(len(buf)),
		dxferp:         unsafe.Pointer(&buf[0]),
		cmdp:           unsafe.Pointer(&cdb[0]),
		sbp:            unsafe.Pointer(&sense[0]),
		timeout:        sgTimeoutMs,
	}
	if err := ioctl(f, sgIOIoctl, unsafe.Pointer(&hdr)); err != nil {
		return nil, err
	}
	if hdr.status != 0 || hdr.hostStatus != 0 || hdr.driverStatus != 0 {
		return nil, fmt.Errorf("tape: scsi log sense 0x32 failed (status=%d host=%d driver=%d)", hdr.status, hdr.hostStatus, hdr.driverStatus)
	}
	n := len(buf) - int(hdr.resid)
	if n < 4 || n > len(buf) {
		n = len(buf)
	}
	return buf[:n], nil
}
