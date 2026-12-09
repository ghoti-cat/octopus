package engine

import (
	"io/fs"
	"log/slog"
	"path/filepath"
)

// StagingUsage reports staging filesystem capacity and staged data volume.
type StagingUsage struct {
	Path        string `json:"path"`
	FreeBytes   int64  `json:"free_bytes"`
	TotalBytes  int64  `json:"total_bytes"`
	StagedBytes int64  `json:"staged_bytes"`
}

// StagingUsage returns the current staging directory usage.
func (e *Engine) StagingUsage() StagingUsage {
	u := StagingUsage{Path: e.opts.StagingDir}
	var err error
	u.FreeBytes, u.TotalBytes, err = diskSpace(e.opts.StagingDir)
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
