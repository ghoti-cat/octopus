package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/ghoti-cat/octopus/internal/store"
	"github.com/ghoti-cat/octopus/internal/tape"
)

// SubmitScan queues a scan_tape catalog-recovery task for a known cartridge.
func (e *Engine) SubmitScan(ctx context.Context, volumeTag string) (store.Task, error) {
	t, err := e.store.GetTapeSummary(ctx, volumeTag)
	if err != nil {
		return store.Task{}, err
	}
	if !t.Available {
		return store.Task{}, fmt.Errorf("tape %s is %s: %w", volumeTag, t.Status, store.ErrConflict)
	}
	if !e.sched.hasCompatibleDrive(t.MediaType) {
		return store.Task{}, fmt.Errorf("%w: %s", ErrNoCompatibleDrive, volumeTag)
	}
	return e.createTask(ctx, store.Task{
		Type: store.TaskTypeScanTape, PoolID: t.PoolID, TargetVolumeTag: t.VolumeTag, Stage: "queued",
	})
}

// runScan rewinds the cartridge and reads every tape file header until end of
// data, upserting the discovered pools, files, and fragments.
func (e *Engine) runScan(ctx context.Context, task store.Task, begin func(string) error) error {
	t, err := e.store.GetTapeSummary(ctx, task.TargetVolumeTag)
	if err != nil {
		return err
	}
	l, err := e.mount(ctx, task.ID, t, true, func() error { return begin("loading_tape") })
	if err != nil {
		return err
	}
	defer e.unmount(l)
	d := l.drive
	if err := d.SeekFile(ctx, 0); err != nil {
		return fmt.Errorf("engine: rewind %s: %w", t.VolumeTag, err)
	}
	e.setStage(ctx, task.ID, "scanning")
	prog := e.newProgress(ctx, task.ID, 0)
	var used int64
	fileNo := 0
	for ; ; fileNo++ {
		hdr, n, sum, err := e.scanFile(ctx, d, prog.step())
		if errors.Is(err, tape.ErrEndOfData) {
			break
		}
		if errors.Is(err, tape.ErrEmptyFile) {
			continue // bare filemark: the drive is already past it
		}
		if errors.Is(err, tape.ErrTruncatedHeader) {
			if partial, ok := errors.AsType[*tape.HeaderIOError](err); ok {
				used += int64(partial.Bytes)
			}
			slog.Warn("skipping truncated tape file", "volume", t.VolumeTag, "file", fileNo, "error", err)
			continue // io.ReadFull hit EOF and already advanced past the filemark
		}
		if isHeaderError(err) {
			slog.Warn("skipping tape file with unreadable header", "volume", t.VolumeTag, "file", fileNo, "error", err)
			if err := d.ForwardSpaceFiles(ctx, 1); err != nil {
				return fmt.Errorf("engine: skip %s file %d: %w", t.VolumeTag, fileNo, err)
			}
			continue
		}
		if err != nil {
			return fmt.Errorf("engine: scan %s file %d: %w", t.VolumeTag, fileNo, err)
		}
		if err := e.store.UpsertScannedFragment(ctx, store.ScannedFragment{
			PoolName: hdr.PoolName, VolumeTag: t.VolumeTag, TapeFileNumber: fileNo, FileID: hdr.FileID,
			ObjectKey: hdr.ObjectKey, ContentType: hdr.ContentType, TotalFileSize: hdr.TotalFileSize,
			FileSHA256: hdr.FileSHA256, FragmentIndex: hdr.FragmentIndex, FragmentOffset: hdr.FragmentOffset,
			Compression: hdr.Compression, CreatedAt: hdr.CreatedAt, SizeBytes: n, FragmentSHA256: sum,
		}); err != nil {
			return err
		}
		used += n + tape.HeaderSize
	}
	prog.flush()
	return e.store.FinishTapeScan(ctx, t.VolumeTag, fileNo, used)
}

func (e *Engine) scanFile(ctx context.Context, d tape.Drive, onProgress func(int64)) (tape.FragmentHeader, int64, string, error) {
	r, err := d.OpenRead(ctx)
	if err != nil {
		return tape.FragmentHeader{}, 0, "", err
	}
	defer func() { _ = r.Close() }()
	return tape.ReadFragment(ctx, r, nil, e.opts.BlockSize, onProgress)
}

func isHeaderError(err error) bool {
	return errors.Is(err, tape.ErrInvalidMagic) || errors.Is(err, tape.ErrHeaderChecksum) || errors.Is(err, tape.ErrInvalidHeader)
}
