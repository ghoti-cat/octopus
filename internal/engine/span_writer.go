package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"

	"github.com/ghoti-cat/octopus/internal/store"
	"github.com/ghoti-cat/octopus/internal/tape"
)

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
	if err := w.e.retryDriveOp(ctx, w.task.ID, func() error {
		if t.NextFileNumber == 0 {
			return d.Rewind(ctx)
		}
		return d.SeekFile(ctx, t.NextFileNumber)
	}); err != nil {
		return tape.WriteStats{}, fmt.Errorf("engine: position %s at file %d: %w", t.VolumeTag, t.NextFileNumber, err)
	}
	if err := w.e.retryDriveOp(ctx, w.task.ID, func() error {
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
	w.e.setStage(ctx, w.task.ID, stageWriting)
	var out io.WriteCloser
	if err := w.e.retryDriveOp(ctx, w.task.ID, func() error {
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
	w.e.setStage(ctx, w.task.ID, stageEvictingOldest)
	w.eviction.ProtectedTapes = w.e.sched.pinnedTapes()
	t, evicted, err := w.e.store.EvictOldestFilesUntilTapeEmpty(ctx, w.pool.ID, *w.eviction)
	if err != nil {
		return fmt.Errorf("%w: %s: eviction failed: %w", ErrNoWritableTape, w.pool.Name, err)
	}
	slog.Info("auto_evict_oldest reclaimed tape", "pool", w.pool.Name, "volume", t.VolumeTag, "evicted_files", len(evicted))
	return nil
}
