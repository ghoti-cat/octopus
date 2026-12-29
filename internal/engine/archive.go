package engine

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/ghoti-cat/octopus/internal/store"
	"github.com/ghoti-cat/octopus/internal/tape"
)

// StagedUpload holds a streamed upload temp file before catalog registration.
type StagedUpload struct {
	path      string
	sizeBytes int64
	sha256    string
}

// Discard deletes an uncommitted staged upload temp file.
func (u *StagedUpload) Discard() {
	if u != nil && u.path != "" {
		_ = os.Remove(u.path)
		u.path = ""
	}
}

// StageUpload streams body into the uploads staging directory while enforcing
// the staging free-space reserve and computing its SHA-256 digest.
func (e *Engine) StageUpload(ctx context.Context, body io.Reader) (*StagedUpload, error) {
	dir := filepath.Join(e.opts.StagingDir, uploadsDir)
	path, size, sum, err := e.stageStreamToTemp(ctx, dir, "upload-*.part", body, true)
	if err != nil {
		return nil, fmt.Errorf("engine: stage upload: %w", err)
	}
	return &StagedUpload{path: path, sizeBytes: size, sha256: sum}, nil
}

// CommitArchive registers a previously staged upload in the catalog, moves it
// to its permanent staging name, and queues an archive task. Ownership of
// staged transfers to CommitArchive on success.
func (e *Engine) CommitArchive(ctx context.Context, poolID, objectKey, contentType string, metadata json.RawMessage, staged *StagedUpload) (store.Task, store.FileRecord, error) {
	pool, err := e.store.GetPool(ctx, poolID)
	if err != nil {
		return store.Task{}, store.FileRecord{}, err
	}
	key, err := store.NormalizeObjectKey(objectKey)
	if err != nil {
		return store.Task{}, store.FileRecord{}, err
	}
	return e.enqueueStagedArchive(ctx, store.FileRecord{
		PoolID: pool.ID, ObjectKey: key, SizeBytes: staged.sizeBytes, SHA256: staged.sha256,
		ContentType: contentType, Metadata: metadata, Compression: pool.Compression,
	}, staged.path, ".bin", func(string) {
		staged.path = "" // ownership moved to dest
	})
}

// enqueueStagedArchive creates a staging file record, renames srcPath into
// uploads/<fileID><ext> (invoking onMoved if non-nil), and enqueues an archive
// task. Rollback uses an uncanceled context so a canceled request never leaves
// an orphaned staging file row blocking future uploads to the same key.
func (e *Engine) enqueueStagedArchive(
	ctx context.Context,
	rec store.FileRecord,
	srcPath, ext string,
	onMoved func(dest string),
) (store.Task, store.FileRecord, error) {
	rec.ContentType = cmp.Or(rec.ContentType, "application/octet-stream")
	file, err := e.store.CreateFile(ctx, rec)
	if err != nil {
		return store.Task{}, store.FileRecord{}, err
	}
	bg := context.WithoutCancel(ctx)
	dest := filepath.Join(e.opts.StagingDir, uploadsDir, file.ID+ext)
	if err := os.Rename(srcPath, dest); err != nil {
		_ = e.store.SetFileStatus(bg, file.ID, store.FileStatusFailed)
		return store.Task{}, store.FileRecord{}, fmt.Errorf("engine: stage upload: %w", err)
	}
	if onMoved != nil {
		onMoved(dest)
	}
	task, err := e.createTask(ctx, store.Task{
		Type:        store.TaskTypeArchive,
		PoolID:      file.PoolID,
		FileID:      file.ID,
		ObjectKey:   file.ObjectKey,
		TotalBytes:  file.SizeBytes,
		StagingPath: dest,
		Stage:       stageQueued,
	})
	if err != nil {
		_ = os.RemoveAll(dest)
		_ = e.store.SetFileStatus(bg, file.ID, store.FileStatusFailed)
		return store.Task{}, store.FileRecord{}, err
	}
	return task, file, nil
}

// SubmitArchive streams body into the staging directory, registers the file
// in the catalog, and queues an archive task.
func (e *Engine) SubmitArchive(ctx context.Context, poolID, objectKey, contentType string, body io.Reader) (store.Task, store.FileRecord, error) {
	pool, key, err := e.store.CheckUploadTarget(ctx, poolID, objectKey)
	if err != nil {
		return store.Task{}, store.FileRecord{}, err
	}
	staged, err := e.StageUpload(ctx, body)
	if err != nil {
		return store.Task{}, store.FileRecord{}, err
	}
	defer staged.Discard()
	return e.CommitArchive(ctx, pool.ID, key, contentType, nil, staged)
}

// abandonArchive marks the file failed and removes its staged upload.
func (e *Engine) abandonArchive(ctx context.Context, task store.Task) {
	bg := context.WithoutCancel(ctx)
	if err := e.store.SetFileStatus(bg, task.FileID, store.FileStatusFailed); err != nil {
		slog.Warn("mark file failed", "file", task.FileID, "error", err)
	}
	if task.StagingPath != "" {
		if err := os.RemoveAll(task.StagingPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Warn("remove staged upload", "path", task.StagingPath, "error", err)
		}
	}
}

func (e *Engine) runArchive(ctx context.Context, task store.Task, begin func(string) error) (err error) {
	started := false
	committedCount := 0
	defer func() {
		if err == nil || errors.Is(err, errNotQueued) || errors.Is(err, errRequeueOnShutdown) {
			return
		}
		// On shutdown before any fragment has been committed to SQLite, keep
		// the staged .bin file intact and requeue the task for next startup.
		if e.shuttingDown.Load() && errors.Is(ctx.Err(), context.Canceled) && committedCount == 0 {
			err = errRequeueOnShutdown
			return
		}
		e.abandonArchive(ctx, task)
	}()
	file, err := e.store.GetFile(ctx, task.FileID)
	if err != nil {
		return err
	}
	pool, err := e.store.GetPool(ctx, task.PoolID)
	if err != nil {
		return err
	}
	unlock, err := e.sched.lockPool(ctx, pool.ID, task.ID)
	if err != nil {
		return err
	}
	defer unlock()
	src, closeSrc, err := openArchiveSource(task.StagingPath, file.SizeBytes)
	if err != nil {
		return err
	}
	defer func() { _ = closeSrc() }()

	if err := e.ensureFileSHA256(ctx, &file, src, begin); err != nil {
		return err
	}

	onClaimed := func() error {
		if err := begin(stageLoadingTape); err != nil {
			return err
		}
		if !started {
			started = true
			if err := e.store.SetFileStatus(ctx, file.ID, store.FileStatusArchiving); err != nil {
				return err
			}
		}
		return nil
	}

	w := &spanWriter{e: e, task: task, pool: pool, onClaimed: onClaimed}
	defer func() { e.unmount(w.lease) }()
	committedCount, err = w.writeArchive(ctx, src, file)
	if err != nil {
		return err
	}
	if w.prog != nil {
		w.prog.flush()
	}
	if err := e.store.MarkFileStored(ctx, file.ID); err != nil {
		return err
	}
	if err := os.RemoveAll(task.StagingPath); err != nil {
		slog.Warn("remove staged upload", "path", task.StagingPath, "error", err)
	}
	return nil
}

// writeArchive returns the committed fragment count even on failure so shutdown
// can distinguish untouched uploads from partially written archives.
func (w *spanWriter) writeArchive(ctx context.Context, src payloadSource, file store.FileRecord) (int, error) {
	hdr := fragmentHeader(w.pool.Name, file)
	var committedCount int
	var fragmentSHA256 string
	commit := func(p store.FragmentPlacement, offset int64, index int) error {
		_, err := w.e.store.AddFragment(ctx, store.FileFragment{
			FileID: file.ID, FragmentIndex: index, VolumeTag: p.VolumeTag, TapeFileNumber: p.TapeFileNumber,
			FragmentOffset: offset, SizeBytes: p.SizeBytes, CompressedSizeBytes: p.CompressedSizeBytes, FragmentSHA256: p.FragmentSHA256,
		})
		if err == nil {
			committedCount++
			fragmentSHA256 = p.FragmentSHA256
		}
		return err
	}
	written, err := w.write(ctx, src, hdr, file.SizeBytes, commit)
	// Compression can make a tail large enough. Only retry from BOT if the
	// drive actually ran out of room and the file fits at native capacity.
	if w.retryFromBOT && committedCount > 0 && errors.Is(err, store.ErrNoEvictableTape) {
		if err := w.e.store.DiscardArchiveFragments(ctx, file.ID); err != nil {
			return committedCount, err
		}
		w.prog = nil
		committedCount = 0
		written, err = w.write(ctx, src, hdr, file.SizeBytes, commit)
	}
	if err != nil {
		return committedCount, err
	}
	if written != file.SizeBytes {
		return committedCount, fmt.Errorf("%w: archived %d bytes, expected %d", ErrVerifyFailed, written, file.SizeBytes)
	}
	// Only a single fragment's digest covers the entire payload.
	if committedCount == 1 && fragmentSHA256 != file.SHA256 {
		return committedCount, fmt.Errorf("%w: archive SHA-256 %s, expected %s", ErrVerifyFailed, fragmentSHA256, file.SHA256)
	}
	return committedCount, nil
}

func (e *Engine) ensureFileSHA256(ctx context.Context, file *store.FileRecord, src payloadSource, begin func(string) error) error {
	if file.SHA256 != "" {
		return nil
	}
	if err := begin(stageVerifying); err != nil {
		return err
	}
	sum, err := hashPayloadSource(ctx, src, e.opts.BlockSize)
	if err != nil {
		return err
	}
	if err := e.store.SetFileSHA256(ctx, file.ID, sum); err != nil {
		return err
	}
	file.SHA256 = sum
	return nil
}

func openArchiveSource(stagingPath string, size int64) (payloadSource, func() error, error) {
	info, err := os.Stat(stagingPath)
	if err != nil {
		return nil, nil, fmt.Errorf("engine: open staged upload: %w", err)
	}
	if info.IsDir() {
		src, err := multipartSource(stagingPath)
		if err != nil {
			return nil, nil, err
		}
		return src, func() error { return nil }, nil
	}
	f, err := os.Open(stagingPath)
	if err != nil {
		return nil, nil, fmt.Errorf("engine: open staged upload: %w", err)
	}
	return fileSource(f, 0, size), f.Close, nil
}

func hashPayloadSource(ctx context.Context, src payloadSource, blockSize int) (string, error) {
	r, finish, err := src(ctx, 0)
	if err != nil {
		return "", err
	}
	sum := sha256.New()
	buf := make([]byte, blockSize)
	for {
		if ctx.Err() != nil {
			_ = finish(false)
			return "", ctx.Err()
		}
		n, rerr := r.Read(buf)
		if n > 0 {
			_, _ = sum.Write(buf[:n])
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			_ = finish(false)
			return "", fmt.Errorf("engine: hash staged upload: %w", rerr)
		}
	}
	if err := finish(true); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

func fragmentHeader(poolName string, f store.FileRecord) tape.FragmentHeader {
	return tape.FragmentHeader{
		PoolName: poolName, FileID: f.ID, ObjectKey: f.ObjectKey, ContentType: f.ContentType,
		TotalFileSize: f.SizeBytes, FileSHA256: f.SHA256, Compression: f.Compression,
		CreatedAt: f.CreatedAt.UTC(), Metadata: f.Metadata,
	}
}
