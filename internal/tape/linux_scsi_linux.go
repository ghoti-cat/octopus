//go:build linux

package tape

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	sgIOIoctl      = 0x2285
	sgDxferFromDev = -3
	sgTimeoutMs    = 10000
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

// CheckSGDevice validates the drive's generic device without opening the tape
// or issuing SCSI commands. A cartridge need not be loaded.
func (d *LinuxDrive) CheckSGDevice() error {
	f, err := openDriveSG(d.cfg.Device)
	if err != nil {
		return err
	}
	return f.Close()
}

func charDeviceID(path string) (string, error) {
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		return "", &os.PathError{Op: "stat", Path: path, Err: err}
	}
	if st.Mode&unix.S_IFMT != unix.S_IFCHR {
		return "", fmt.Errorf("%s is not a character device", path)
	}
	return fmt.Sprintf("%d:%d", unix.Major(uint64(st.Rdev)), unix.Minor(uint64(st.Rdev))), nil //nolint:unconvert // Rdev width differs across arches
}

// A by-id path bind-mounted in Docker can be a device node rather than a
// symlink. Resolve the pairing by device number regardless of its filename.
func openDriveSG(tapePath string) (*os.File, error) {
	id, err := charDeviceID(tapePath)
	if err != nil {
		return nil, err
	}
	return openPairedSG(filepath.Join("/sys/dev/char", id, "device", "scsi_generic"), "/dev")
}

func openPairedSG(sgDir, devDir string) (*os.File, error) {
	entries, err := os.ReadDir(sgDir)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "sg") {
			continue
		}
		expected, err := os.ReadFile(filepath.Join(sgDir, name, "dev"))
		if err != nil {
			return nil, err
		}
		path := filepath.Join(devDir, name)
		actual, err := charDeviceID(path)
		if err != nil {
			return nil, err
		}
		if want := strings.TrimSpace(string(expected)); actual != want {
			return nil, fmt.Errorf("%s is device %s, expected %s", path, actual, want)
		}
		return os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
	}
	return nil, fmt.Errorf("no paired /dev/sg* device under %s", sgDir)
}

// Use one generic SCSI descriptor for all page queries in a sample.
func readDriveWriteStats(ctx context.Context, tapePath string) (WriteStats, error) {
	f, err := openDriveSG(tapePath)
	if err != nil {
		return WriteStats{}, fmt.Errorf("tape: access SCSI generic device for %s: %w", tapePath, err)
	}
	defer func() { _ = f.Close() }()
	st, err := probeWriteStats(ctx, func(page byte) ([]byte, error) {
		return readLogPage(f, page)
	})
	if err != nil {
		return WriteStats{}, fmt.Errorf("tape: read write counters from %s: %w", f.Name(), err)
	}
	return st, nil
}

func readLogPage(f *os.File, page byte) ([]byte, error) {
	buf := make([]byte, 4096)
	sense := make([]byte, 32)
	// LOG SENSE with PC=01b requests cumulative values.
	cdb := [10]byte{0x4D, 0x00, 0x40 | page}
	binary.BigEndian.PutUint16(cdb[7:9], uint16(len(buf)))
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
		return nil, fmt.Errorf("SCSI status=%d host=%d driver=%d", hdr.status, hdr.hostStatus, hdr.driverStatus)
	}
	n := len(buf) - int(hdr.resid)
	if n < 4 || n > len(buf) {
		return nil, fmt.Errorf("invalid LOG SENSE transfer size %d", n)
	}
	return buf[:n], nil
}
