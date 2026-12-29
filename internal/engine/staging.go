package engine

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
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

// stageStreamToTemp streams body into a new temporary file in dir matching
// pattern, enforcing the staging free-space reserve and computing its SHA-256
// hex digest. When syncFile is true, the temporary file is fsynced before
// closing; uncommitted multipart parts pass false to avoid stalling on every
// part on spinning disks. Any partial temporary file is removed on error.
func (e *Engine) stageStreamToTemp(ctx context.Context, dir, pattern string, body io.Reader, syncFile bool) (path string, size int64, sha256Hex string, err error) {
	if err := e.checkStagingSpace(0); err != nil {
		return "", 0, "", err
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", 0, "", fmt.Errorf("create staging dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", 0, "", fmt.Errorf("create staging file: %w", err)
	}
	tmpPath := tmp.Name()
	sum := sha256.New()
	dst := &spaceGuardWriter{e: e, w: io.MultiWriter(tmp, sum)}
	n, copyErr := io.CopyBuffer(dst, body, make([]byte, e.opts.BlockSize))
	if copyErr == nil && ctx.Err() != nil {
		copyErr = ctx.Err()
	}
	var syncErr error
	if copyErr == nil && syncFile {
		syncErr = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err := cmp.Or(copyErr, syncErr, closeErr); err != nil {
		_ = os.Remove(tmpPath)
		return "", 0, "", err
	}
	return tmpPath, n, hex.EncodeToString(sum.Sum(nil)), nil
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
