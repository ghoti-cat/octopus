//go:build unix

package engine

import "golang.org/x/sys/unix"

// diskSpace returns free and total bytes of the filesystem holding path.
func diskSpace(path string) (free, total int64, err error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	bsize := uint64(st.Bsize)
	return int64(st.Bavail * bsize), int64(st.Blocks * bsize), nil
}
