//go:build !linux

package tape

import (
	"context"
	"errors"
)

// CheckSGDevice requires the Linux SCSI generic interface.
func (d *LinuxDrive) CheckSGDevice() error {
	return errors.New("tape: SCSI generic devices are only supported on Linux")
}

func readDriveWriteStats(context.Context, string) (WriteStats, error) {
	return WriteStats{}, errors.New("tape: SCSI log sense is only supported on Linux")
}
