//go:build linux

package tape

import (
	"errors"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

func isNoMedium(err error) bool { return errors.Is(err, unix.ENOMEDIUM) }

// mtop mirrors struct mtop from <linux/mtio.h>.
type mtop struct {
	op    int16
	count int32
}

// mtget mirrors struct mtget from <linux/mtio.h>; Go int matches C long on
// Linux targets.
type mtget struct {
	_      [3]int // mt_type, mt_resid, mt_dsreg
	gstat  int
	_      int // mt_erreg
	fileno int32
	blkno  int32
}

const (
	iocWrite = 1
	iocRead  = 2
)

var (
	mtiocTop = ioc(iocWrite, 'm', 1, unsafe.Sizeof(mtop{}))
	mtiocGet = ioc(iocRead, 'm', 2, unsafe.Sizeof(mtget{}))
)

// ioc encodes an ioctl request number using the generic Linux layout.
func ioc(dir, typ, nr, size uintptr) uintptr {
	return dir<<30 | size<<16 | typ<<8 | nr
}

func ioctl(f *os.File, req uintptr, arg unsafe.Pointer) error {
	rc, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var errno unix.Errno
	if err := rc.Control(func(fd uintptr) {
		_, _, errno = unix.Syscall(unix.SYS_IOCTL, fd, req, uintptr(arg))
	}); err != nil {
		return err
	}
	if errno != 0 {
		return errno
	}
	return nil
}

func mtIoctlOp(f *os.File, op int16, count int32) error {
	arg := mtop{op: op, count: count}
	return ioctl(f, mtiocTop, unsafe.Pointer(&arg))
}

func mtIoctlGet(f *os.File) (mtStatus, error) {
	var arg mtget
	if err := ioctl(f, mtiocGet, unsafe.Pointer(&arg)); err != nil {
		return mtStatus{}, err
	}
	return mtStatus{fileNo: int(arg.fileno), blkNo: int(arg.blkno), gstat: uint64(arg.gstat)}, nil
}
