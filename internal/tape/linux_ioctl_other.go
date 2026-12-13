//go:build !linux

package tape

import (
	"os"
	"syscall"
)

func isNoMedium(error) bool { return false }

// On non-Linux platforms st ioctls are unavailable; ENOTTY routes every
// request to the mt CLI fallback.
func mtIoctlOp(*os.File, int16, int32) error { return syscall.ENOTTY }

func mtIoctlGet(*os.File) (mtStatus, error) { return mtStatus{}, syscall.ENOTTY }
