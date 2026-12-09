package engine

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/ghoti-cat/octopus/internal/store"
	"github.com/ghoti-cat/octopus/internal/tape"
)

// SubmitRestore queues a restore task for a stored, available file. It
// returns *UnavailableError when any fragment tape is offline or damaged.
func (e *Engine) SubmitRestore(ctx context.Context, poolID, fileID string) (store.Task, error) {
	file, err := e.store.GetFile(ctx, fileID)
	if err != nil {
		return store.Task{}, err
	}
	if file.PoolID != poolID {
		return store.Task{}, fmt.Errorf("file %s: %w", fileID, store.ErrNotFound)
	}
	if file.Status != store.FileStatusStored {
		return store.Task{}, fmt.Errorf("file %s is %s, not stored: %w", fileID, file.Status, store.ErrConflict)
	}
	if !file.Available {
		return store.Task{}, &UnavailableError{FileID: file.ID, Reason: file.UnavailableReason, MissingVolumes: file.MissingVolumes}
	}
	return e.createTask(ctx, store.Task{
		Type: store.TaskTypeRestore, PoolID: file.PoolID, FileID: file.ID, ObjectKey: file.ObjectKey,
		TotalBytes: file.SizeBytes, Stage: "queued",
	})
}

func (e *Engine) runRestore(ctx context.Context, task store.Task) (err error) {
	file, err := e.store.GetFile(ctx, task.FileID)
	if err != nil {
		return err
	}
	if !file.Available {
		return &UnavailableError{FileID: file.ID, Reason: file.UnavailableReason, MissingVolumes: file.MissingVolumes}
	}
	path := filepath.Join(e.opts.StagingDir, restoresDir, task.ID+".bin")
	out, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("engine: create restore file: %w", err)
	}
	defer func() {
		if cerr := out.Close(); err == nil && cerr != nil {
			err = cerr
		}
		if err != nil {
			_ = os.Remove(path)
		}
	}()
	frags := slices.Clone(file.Fragments)
	slices.SortFunc(frags, func(a, b store.FileFragment) int { return cmp.Compare(a.FragmentOffset, b.FragmentOffset) })
	prog := e.newProgress(ctx, task.ID, file.SizeBytes)
	sum := sha256.New()
	dst := io.MultiWriter(out, sum)
	var l *lease
	defer func() { e.unmount(l) }()
	var written int64
	for _, f := range frags {
		if f.FragmentOffset != written {
			return fmt.Errorf("%w: fragment gap at offset %d (expected %d)", ErrVerifyFailed, f.FragmentOffset, written)
		}
		if l == nil || l.tag != f.VolumeTag {
			e.unmount(l)
			l = nil
			t, err := e.store.GetTape(ctx, f.VolumeTag)
			if err != nil {
				return err
			}
			if l, err = e.mount(ctx, task.ID, t, true); err != nil {
				return err
			}
		}
		e.setStage(ctx, task.ID, "reading")
		if err := e.readFragment(ctx, l.drive, file, f, dst, prog.step()); err != nil {
			return err
		}
		written += f.SizeBytes
	}
	if written != file.SizeBytes {
		return fmt.Errorf("%w: restored %d bytes, expected %d", ErrVerifyFailed, written, file.SizeBytes)
	}
	if got := hex.EncodeToString(sum.Sum(nil)); got != file.SHA256 {
		return fmt.Errorf("%w: file SHA-256 %s, expected %s", ErrVerifyFailed, got, file.SHA256)
	}
	if err := out.Sync(); err != nil {
		return fmt.Errorf("engine: sync restore file: %w", err)
	}
	prog.flush()
	expires := timeNow().Add(e.opts.RestoreRetention)
	e.updateTask(ctx, task.ID, func(t *store.Task) {
		t.StagingPath = path
		t.DownloadExpiresAt = &expires
	})
	return nil
}

// readFragment positions the drive at a fragment and streams its verified
// payload into dst.
func (e *Engine) readFragment(ctx context.Context, d tape.Drive, file store.FileRecord, f store.FileFragment, dst io.Writer, onProgress func(int64)) error {
	if err := d.SeekFile(ctx, f.TapeFileNumber); err != nil {
		return fmt.Errorf("engine: seek %s file %d: %w", f.VolumeTag, f.TapeFileNumber, err)
	}
	r, err := d.OpenRead(ctx)
	if err != nil {
		return fmt.Errorf("engine: open %s for read: %w", f.VolumeTag, err)
	}
	defer func() { _ = r.Close() }()
	hdr, n, sum, err := tape.ReadFragment(ctx, r, dst, e.opts.BlockSize, onProgress)
	if err != nil {
		return fmt.Errorf("engine: read %s file %d: %w", f.VolumeTag, f.TapeFileNumber, err)
	}
	return verifyFragment(file, f, hdr, n, sum)
}

func verifyFragment(file store.FileRecord, f store.FileFragment, hdr tape.FragmentHeader, n int64, sum string) error {
	switch {
	case hdr.FileID != file.ID:
		return fmt.Errorf("%w: %s file %d belongs to file %s, expected %s", ErrVerifyFailed, f.VolumeTag, f.TapeFileNumber, hdr.FileID, file.ID)
	case hdr.FragmentIndex != f.FragmentIndex || hdr.FragmentOffset != f.FragmentOffset:
		return fmt.Errorf("%w: %s file %d is fragment %d@%d, expected %d@%d", ErrVerifyFailed, f.VolumeTag, f.TapeFileNumber,
			hdr.FragmentIndex, hdr.FragmentOffset, f.FragmentIndex, f.FragmentOffset)
	case n != f.SizeBytes:
		return fmt.Errorf("%w: %s file %d has %d payload bytes, expected %d", ErrVerifyFailed, f.VolumeTag, f.TapeFileNumber, n, f.SizeBytes)
	case f.FragmentSHA256 != "" && sum != f.FragmentSHA256:
		return fmt.Errorf("%w: %s file %d fragment SHA-256 mismatch", ErrVerifyFailed, f.VolumeTag, f.TapeFileNumber)
	}
	return nil
}

// DownloadPath returns the local restore file of a download-ready task.
func (e *Engine) DownloadPath(ctx context.Context, taskID string) (store.Task, string, error) {
	t, err := e.store.GetTask(ctx, taskID)
	if err != nil {
		return store.Task{}, "", err
	}
	if !t.DownloadReady || t.StagingPath == "" {
		return t, "", fmt.Errorf("task %s has no download ready: %w", taskID, store.ErrConflict)
	}
	if _, err := os.Stat(t.StagingPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return t, "", fmt.Errorf("restore file for task %s expired: %w", taskID, store.ErrNotFound)
		}
		return t, "", err
	}
	return t, t.StagingPath, nil
}
