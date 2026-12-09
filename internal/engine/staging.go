package engine

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"path/filepath"
)

const (
	maxStagingReserveBytes  int64 = 256 << 20 // 256 MiB safety reserve
	stagingCheckStrideBytes int64 = 16 << 20  // re-check free space every 16 MiB while streaming
)

// ErrInsufficientStagingSpace is returned when staging_dir lacks enough free
// filesystem space above the safety reserve.
var ErrInsufficientStagingSpace = errors.New("engine: insufficient staging disk space")

// StagingUsage reports staging filesystem capacity and staged data volume.
type StagingUsage struct {
	Path        string `json:"path"`
	FreeBytes   int64  `json:"free_bytes"`
	TotalBytes  int64  `json:"total_bytes"`
	StagedBytes int64  `json:"staged_bytes"`
}

func (e *Engine) stagingSpace() (free, total int64, err error) {
	if e.diskSpaceFn != nil {
		return e.diskSpaceFn(e.opts.StagingDir)
	}
	return diskSpace(e.opts.StagingDir)
}

// checkStagingSpace verifies that staging_dir can accommodate needed bytes
// while preserving at least min(256 MiB, total/20) of free space.
func (e *Engine) checkStagingSpace(needed int64) error {
	free, total, err := e.stagingSpace()
	if err != nil || total <= 0 {
		return nil //nolint:nilerr // best-effort when filesystem stats are unavailable
	}
	reserve := min(maxStagingReserveBytes, total/20)
	if free-needed < reserve {
		return fmt.Errorf("%w: %d bytes free, need %d bytes plus %d bytes reserve",
			ErrInsufficientStagingSpace, free, needed, reserve)
	}
	return nil
}

// spaceGuardWriter wraps an io.Writer and periodically checks staging free
// space during streaming writes.
type spaceGuardWriter struct {
	e       *Engine
	w       io.Writer
	written int64
	next    int64
}

func (s *spaceGuardWriter) Write(p []byte) (int, error) {
	if s.written >= s.next {
		if err := s.e.checkStagingSpace(int64(len(p))); err != nil {
			return 0, err
		}
		s.next = s.written + stagingCheckStrideBytes
	}
	n, err := s.w.Write(p)
	s.written += int64(n)
	return n, err
}

// StagingUsage returns the current staging directory usage.
func (e *Engine) StagingUsage() StagingUsage {
	u := StagingUsage{Path: e.opts.StagingDir}
	var err error
	u.FreeBytes, u.TotalBytes, err = e.stagingSpace()
	if err != nil {
		slog.Warn("staging disk space", "error", err)
	}
	_ = filepath.WalkDir(e.opts.StagingDir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil //nolint:nilerr // best-effort accounting skips unreadable entries
		}
		if info, ierr := d.Info(); ierr == nil {
			u.StagedBytes += info.Size()
		}
		return nil
	})
	return u
}
