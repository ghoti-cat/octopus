package engine

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"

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
	if err := e.checkStagingSpace(0); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(filepath.Join(e.opts.StagingDir, uploadsDir), "upload-*.part")
	if err != nil {
		return nil, fmt.Errorf("engine: create staging file: %w", err)
	}
	u := &StagedUpload{path: tmp.Name()}
	keep := false
	defer func() {
		if !keep {
			u.Discard()
		}
	}()
	sum := sha256.New()
	dst := &spaceGuardWriter{e: e, w: io.MultiWriter(tmp, sum)}
	size, err := io.CopyBuffer(dst, body, make([]byte, e.opts.BlockSize))
	if err == nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, fmt.Errorf("engine: stage upload: %w", err)
	}
	u.sizeBytes = size
	u.sha256 = hex.EncodeToString(sum.Sum(nil))
	keep = true
	return u, nil
}

// CommitArchive registers a previously staged upload in the catalog, moves it
// to its permanent staging name, and queues an archive task. Ownership of
// staged transfers to CommitArchive on success.
func (e *Engine) CommitArchive(ctx context.Context, poolID, objectKey, contentType string, staged *StagedUpload) (store.Task, store.FileRecord, error) {
	pool, err := e.store.GetPool(ctx, poolID)
	if err != nil {
		return store.Task{}, store.FileRecord{}, err
	}
	key, err := store.NormalizeObjectKey(objectKey)
	if err != nil {
		return store.Task{}, store.FileRecord{}, err
	}
	contentType = cmp.Or(contentType, "application/octet-stream")
	file, err := e.store.CreateFile(ctx, store.FileRecord{
		PoolID: pool.ID, ObjectKey: key, SizeBytes: staged.sizeBytes, SHA256: staged.sha256,
		ContentType: contentType, Compression: pool.Compression,
	})
	if err != nil {
		return store.Task{}, store.FileRecord{}, err
	}
	dest := filepath.Join(e.opts.StagingDir, uploadsDir, file.ID+".bin")
	if err := os.Rename(staged.path, dest); err != nil {
		_ = e.store.SetFileStatus(ctx, file.ID, store.FileStatusFailed)
		return store.Task{}, store.FileRecord{}, fmt.Errorf("engine: stage upload: %w", err)
	}
	staged.path = "" // ownership moved to dest
	task, err := e.createTask(ctx, store.Task{
		Type: store.TaskTypeArchive, PoolID: pool.ID, FileID: file.ID, ObjectKey: key,
		TotalBytes: staged.sizeBytes, StagingPath: dest, Stage: "queued",
	})
	if err != nil {
		_ = os.Remove(dest)
		_ = e.store.SetFileStatus(ctx, file.ID, store.FileStatusFailed)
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
	return e.CommitArchive(ctx, pool.ID, key, contentType, staged)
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
		if err := begin("loading_tape"); err != nil {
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
	if err := begin("verifying"); err != nil {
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
		CreatedAt: f.CreatedAt.UTC(),
	}
}

// spanWriter writes payloads to the pool's writable tapes in pool_seq order,
// spanning onto the next tape on ENOSPC. dests, when non-nil, restricts the
// destination tapes (reorganize); otherwise the pool's writable or blank
// tapes are used, evicting the oldest files when the pool allows it.
type spanWriter struct {
	e            *Engine
	task         store.Task
	pool         store.Pool
	prog         *progress
	lease        *lease
	dests        *destQueue
	recycle      []string            // Writable tapes needed from BOT for this archive.
	eviction     *store.EvictOptions // Pending until the destination drive is ready.
	retryFromBOT bool
	onClaimed    func() error
	// noWait makes destination mounts fail with errBusy instead of waiting
	// (used while another drive is held for drive-to-drive streaming).
	noWait bool
}

// payloadSource opens a reader positioned skip bytes into a payload. finish
// is called after each write attempt with whether the payload was fully
// consumed; it releases the reader and reports source-side errors.
type payloadSource func(ctx context.Context, skip int64) (r io.Reader, finish func(complete bool) error, err error)

// fileSource reads size payload bytes starting at base of a staged file.
func fileSource(f io.ReadSeeker, base, size int64) payloadSource {
	return func(_ context.Context, skip int64) (io.Reader, func(bool) error, error) {
		if _, err := f.Seek(base+skip, io.SeekStart); err != nil {
			return nil, nil, fmt.Errorf("engine: seek staged data: %w", err)
		}
		return io.LimitReader(f, size-skip), func(bool) error { return nil }, nil
	}
}

// write streams the payload of src as one or more fragments, invoking commit
// for each committed piece with its payload offset and index. It returns the
// number of payload bytes committed, also on error.
func (w *spanWriter) write(ctx context.Context, src payloadSource, hdr tape.FragmentHeader, size int64,
	commit func(p store.FragmentPlacement, offset int64, index int) error,
) (int64, error) {
	var done int64
	index := hdr.FragmentIndex
	for {
		t, err := w.nextTape(ctx, size-done, hdr.Compression)
		if err != nil {
			return done, err
		}
		if w.prog == nil {
			w.prog = w.e.newProgress(ctx, w.task.ID, hdr.TotalFileSize)
		}
		h := hdr
		h.VolumeTag, h.TapeFileNumber = t.VolumeTag, t.NextFileNumber
		h.FragmentIndex, h.FragmentOffset = index, hdr.FragmentOffset+done
		r, finish, err := src(ctx, done)
		if err != nil {
			return done, err
		}
		result, err := w.writeOne(ctx, t, r, h)
		// A drive can accept the last byte and report ENOSPC together.
		complete := !result.full || (result.placement != nil && result.placement.SizeBytes == size-done)
		if ferr := finish(err == nil && complete); err == nil {
			err = ferr
		}
		if err != nil {
			return done, err
		}
		if p := result.placement; p != nil {
			if err := commit(*p, h.FragmentOffset, index); err != nil {
				return done, err
			}
			done += p.SizeBytes
			index = w.nextIndex(index)
		}
		if result.full {
			if err := w.recordFullTape(ctx, t, result); err != nil {
				return done, err
			}
		}
		if complete {
			return done, nil
		}
		slog.Info("tape full, spanning to next tape", "task", w.task.ID, "volume", t.VolumeTag, "committed", done)
	}
}

func (w *spanWriter) recordFullTape(ctx context.Context, t store.Tape, result fragmentWrite) error {
	if err := w.e.store.MarkTapeFull(ctx, t.VolumeTag, result.orphanHeaderBytes); err != nil {
		return err
	}
	if result.placement == nil && t.NextFileNumber == 0 {
		return fmt.Errorf("engine: blank tape %s hit ENOSPC with 0 payload bytes written: %w", t.VolumeTag, tape.ErrTapeFull)
	}
	if w.dests != nil {
		w.dests.drop(t.VolumeTag)
	}
	return nil
}

// nextIndex returns the fragment index for the next spanned piece: archive
// fragments are numbered consecutively, relocated split pieces keep the index.
func (w *spanWriter) nextIndex(index int) int {
	if w.dests != nil {
		return index
	}
	return index + 1
}

func sampleDriveWriteStats(ctx context.Context, d tape.Drive, enabled bool) tape.WriteStats {
	if !enabled {
		return tape.WriteStats{}
	}
	p, ok := d.(tape.WriteStatsProvider)
	if !ok {
		slog.Warn("drive does not expose compression counters", "drive", d.ID())
		return tape.WriteStats{}
	}
	st, err := p.WriteStats(ctx)
	if err != nil || !st.Supported {
		slog.Warn("compression statistics unavailable", "drive", d.ID(), "device", d.Device(), "error", err)
		return tape.WriteStats{}
	}
	return st
}

// compressedPayloadBytes apportions medium bytes to the payload, excluding
// header overhead and capping padding at the logical size. Zero means unknown.
func compressedPayloadBytes(before, after tape.WriteStats, payloadBytes int64) int64 {
	if payloadBytes <= 0 || !before.Supported || !after.Supported || before.LogPage != after.LogPage {
		return 0
	}
	deltaHost := after.BytesFromHost - before.BytesFromHost
	deltaMedium := after.BytesToMedium - before.BytesToMedium
	if deltaHost <= 0 || deltaMedium <= 0 {
		return 0
	}
	scaled := int64(float64(deltaMedium) * float64(payloadBytes) / float64(deltaHost))
	return min(payloadBytes, max(1, scaled))
}

// A full tape can contain a committed fragment, an abandoned header, or
// no new bytes at all. Only a committed placement advances the source.
type fragmentWrite struct {
	placement         *store.FragmentPlacement
	full              bool
	orphanHeaderBytes int64
}

func (w *spanWriter) prepareWrite(ctx context.Context, t store.Tape, h tape.FragmentHeader) (tape.WriteStats, error) {
	d := w.lease.drive
	if err := w.e.retryDriveOp(ctx, w.task.ID, "loading_tape", func() error {
		if t.NextFileNumber == 0 {
			return d.Rewind(ctx)
		}
		return d.SeekFile(ctx, t.NextFileNumber)
	}); err != nil {
		return tape.WriteStats{}, fmt.Errorf("engine: position %s at file %d: %w", t.VolumeTag, t.NextFileNumber, err)
	}
	if err := w.e.retryDriveOp(ctx, w.task.ID, "loading_tape", func() error {
		return d.SetCompression(ctx, h.Compression)
	}); err != nil {
		return tape.WriteStats{}, fmt.Errorf("engine: set compression: %w", err)
	}
	beforeStats := sampleDriveWriteStats(ctx, d, h.Compression)
	if w.eviction != nil {
		// Reject oversized metadata before the first destructive operation.
		if _, err := tape.EncodeHeader(h); err != nil {
			return tape.WriteStats{}, err
		}
		if err := w.reclaimTape(ctx); err != nil {
			return tape.WriteStats{}, err
		}
	}
	return beforeStats, nil
}

// writeOne positions the drive and writes one native tape file.
func (w *spanWriter) writeOne(ctx context.Context, t store.Tape, src io.Reader, h tape.FragmentHeader) (fragmentWrite, error) {
	d := w.lease.drive
	beforeStats, err := w.prepareWrite(ctx, t, h)
	if err != nil {
		return fragmentWrite{}, err
	}
	w.e.setStage(ctx, w.task.ID, "writing")
	var out io.WriteCloser
	if err := w.e.retryDriveOp(ctx, w.task.ID, "writing", func() error {
		var oerr error
		out, oerr = d.OpenWrite(ctx)
		return oerr
	}); err != nil {
		return fragmentWrite{}, fmt.Errorf("engine: open %s for write: %w", t.VolumeTag, err)
	}
	var stepFn func(int64)
	if w.prog != nil {
		stepFn = w.prog.step()
	}
	n, sum, werr := tape.WriteFragment(ctx, out, src, h, w.e.opts.BlockSize, stepFn)
	cerr := out.Close()
	full := errors.Is(werr, tape.ErrTapeFull)
	if werr != nil && !full {
		return fragmentWrite{}, errors.Join(werr, cerr)
	}
	if cerr != nil {
		return fragmentWrite{}, fmt.Errorf("engine: close %s: %w", t.VolumeTag, cerr)
	}
	headerBytes := int64(tape.HeaderSize)
	if headerErr, ok := errors.AsType[*tape.HeaderIOError](werr); ok {
		headerBytes = int64(headerErr.Bytes)
	}
	if headerBytes == 0 {
		return fragmentWrite{full: true}, nil
	}
	// A truncated header and a complete header without the first payload
	// block both need a filemark so a future scan can skip them safely.
	if err := d.WriteEOF(ctx, 1); err != nil {
		return fragmentWrite{}, fmt.Errorf("engine: write filemark on %s: %w", t.VolumeTag, err)
	}
	if full && n == 0 && (headerBytes < tape.HeaderSize || h.TotalFileSize > 0) {
		return fragmentWrite{full: true, orphanHeaderBytes: headerBytes}, nil
	}
	afterStats := sampleDriveWriteStats(ctx, d, beforeStats.Supported)
	compressed := compressedPayloadBytes(beforeStats, afterStats, n)
	if afterStats.Supported && n > 0 && compressed == 0 {
		slog.Warn("inconsistent compression counters", "drive", d.ID(), "task", w.task.ID,
			"before", beforeStats, "after", afterStats, "payload_bytes", n)
	}
	return fragmentWrite{full: full, placement: &store.FragmentPlacement{
		VolumeTag: t.VolumeTag, TapeFileNumber: t.NextFileNumber,
		SizeBytes: n, CompressedSizeBytes: compressed, FragmentSHA256: sum,
	}}, nil
}

// nextTape returns the current destination tape, mounted, re-reading its
// catalog row so that NextFileNumber reflects committed fragments. When the
// library is temporarily busy (and noWait is false), it defers indefinitely
// and re-syncs hardware before re-selecting the destination tape.
func (w *spanWriter) nextTape(ctx context.Context, remaining int64, compression bool) (store.Tape, error) {
	attempt := 0
	for {
		w.eviction = nil
		var t store.Tape
		var err error
		if w.dests != nil {
			t, err = w.dests.current(ctx, compression, remaining == 0)
		} else {
			t, err = w.selectWritableTape(ctx, remaining, compression)
		}
		if err != nil {
			return store.Tape{}, err
		}
		if w.lease != nil && w.lease.tag == t.VolumeTag {
			return t, nil
		}
		w.e.unmount(w.lease)
		w.lease = nil
		l, err := w.e.mount(ctx, w.task.ID, t, !w.noWait, w.onClaimed)
		if err == nil {
			w.lease = l
			return t, nil
		}
		if w.noWait || !isHardwareBusy(err) {
			return store.Tape{}, err
		}
		if werr := w.e.waitHardwareRetry(ctx, w.task.ID, attempt, err); werr != nil {
			return store.Tape{}, werr
		}
		attempt++
		if serr := w.e.syncHardwareUntilReady(ctx, w.task.ID, &attempt); serr != nil {
			return store.Tape{}, serr
		}
	}
}

func tapeHasWritableRoom(t store.Tape, compression, emptyFile bool) bool {
	space := t.CapacityBytes - t.UsedBytes - store.FragmentOverheadBytes
	return compression || space > 0 || emptyFile && space == 0
}

// fifoRewrites reserves a writable tape for recycling only if using its tail
// would strand the archive. Once a fragment lands on it, that tape cannot be
// recycled until the file is complete. Only the final block may be short.
func fifoRewrites(tapes []store.Tape, pinned []string, size, block int64) ([]string, error) {
	remaining := size
	consume := func(space int64) bool {
		if remaining <= space {
			return true
		}
		remaining -= space / block * block
		return false
	}
	for _, t := range tapes {
		if t.Status == store.TapeStatusWritable && consume(max(0, t.CapacityBytes-t.UsedBytes-store.FragmentOverheadBytes)) {
			return nil, nil
		}
	}
	for _, t := range tapes {
		if t.Status == store.TapeStatusBlank || (t.Status == store.TapeStatusFull && !slices.Contains(pinned, t.VolumeTag)) {
			if consume(max(0, t.CapacityBytes-store.FragmentOverheadBytes)) {
				return nil, nil
			}
		}
	}
	var recycle []string
	for _, t := range tapes {
		if t.Status != store.TapeStatusWritable || slices.Contains(pinned, t.VolumeTag) {
			continue
		}
		// Replace the whole blocks already counted at the tail with a fresh tape.
		payload := max(0, t.CapacityBytes-store.FragmentOverheadBytes)
		tail := max(0, payload-t.UsedBytes)
		recycle = append(recycle, t.VolumeTag)
		if consume(payload - tail/block*block) {
			return recycle, nil
		}
	}
	return nil, fmt.Errorf("%w: archive of %d bytes exceeds available FIFO capacity", ErrNoWritableTape, size)
}

// selectWritableTape tries writable tails in pool order, then blank tapes,
// then the oldest eligible FIFO candidate.
func (w *spanWriter) selectWritableTape(ctx context.Context, remaining int64, compression bool) (store.Tape, error) {
	e, pool := w.e, w.pool
	tapes, err := e.store.ListTapeSummaries(ctx, pool.ID)
	if err != nil {
		return store.Tape{}, err
	}
	tapes = slices.DeleteFunc(tapes, func(t store.Tape) bool {
		return !t.Available || !e.sched.hasCompatibleDrive(t.MediaType)
	})
	if w.lease == nil && pool.AutoEvictOldest {
		recycle, planErr := fifoRewrites(tapes, e.sched.pinnedTapes(), w.task.TotalBytes, int64(e.opts.BlockSize))
		if compression {
			w.retryFromBOT = len(recycle) > 0
		} else {
			if planErr != nil {
				return store.Tape{}, planErr
			}
			w.recycle = recycle
		}
	}
	for _, t := range tapes {
		if t.Status != store.TapeStatusWritable || slices.Contains(w.recycle, t.VolumeTag) {
			continue
		}
		if tapeHasWritableRoom(t, compression, remaining == 0) {
			return t, nil
		}
		// No room for another fragment: mark full so FIFO eviction can recycle it.
		if err := e.store.SetTapeStatus(ctx, t.VolumeTag, store.TapeStatusFull); err != nil {
			return store.Tape{}, err
		}
	}
	for _, t := range tapes {
		if t.Status == store.TapeStatusBlank {
			return t, nil
		}
	}
	if !pool.AutoEvictOldest {
		return store.Tape{}, fmt.Errorf("%w: %s", ErrNoWritableTape, pool.Name)
	}
	media, restrict := e.sched.compatibleMediaTypes()
	opts := store.EvictOptions{
		RestrictMedia:   restrict,
		CompatibleMedia: media,
		ProtectedTapes:  e.sched.pinnedTapes(),
		RecycleWritable: w.recycle,
		RemainingBytes:  remaining,
		BlockSize:       int64(e.opts.BlockSize),
	}
	t, err := e.store.PreviewEviction(ctx, pool.ID, opts)
	if err != nil {
		return store.Tape{}, fmt.Errorf("%w: %s: %w", ErrNoWritableTape, pool.Name, err)
	}
	opts.ExpectedVolumeTag = t.VolumeTag
	w.eviction = &opts
	t.NextFileNumber = 0 // Position at BOT before committing the eviction.
	return t, nil
}

// Recheck the candidate and the remaining capacity after waiting for a drive.
// OpenWrite can truncate the medium, so commit immediately before opening it.
func (w *spanWriter) reclaimTape(ctx context.Context) error {
	w.e.setStage(ctx, w.task.ID, "evicting_oldest")
	w.eviction.ProtectedTapes = w.e.sched.pinnedTapes()
	t, evicted, err := w.e.store.EvictOldestFilesUntilTapeEmpty(ctx, w.pool.ID, *w.eviction)
	if err != nil {
		return fmt.Errorf("%w: %s: eviction failed: %w", ErrNoWritableTape, w.pool.Name, err)
	}
	slog.Info("auto_evict_oldest reclaimed tape", "pool", w.pool.Name, "volume", t.VolumeTag, "evicted_files", len(evicted))
	return nil
}

// timeNow is the engine clock (UTC).
func timeNow() time.Time { return time.Now().UTC() }
