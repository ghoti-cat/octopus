package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"

	"github.com/ghoti-cat/octopus/internal/store"
	"github.com/ghoti-cat/octopus/internal/tape"
)

const reorgManifestName = "manifest.json"

type reorgManifest struct {
	Version   int                  `json:"version"`
	TaskID    string               `json:"task_id"`
	PoolID    string               `json:"pool_id"`
	PoolName  string               `json:"pool_name"`
	VolumeTag string               `json:"volume_tag"`
	Fragments []reorgManifestEntry `json:"fragments"`
}

type reorgManifestEntry struct {
	Fragment store.FileFragment `json:"fragment"`
	File     store.FileRecord   `json:"file"`
	FileName string             `json:"file_name"`
}

// ErrNothingToReorganize is returned when a pool has no reclaimable space
// worth reorganizing.
var ErrNothingToReorganize = errors.New("engine: nothing to reorganize")

var (
	errNoDest  = errors.New("engine: no destination tape available")
	errAborted = errors.New("engine: stream aborted")
)

// SubmitReorganize plans and queues a reorganize_pool task.
func (e *Engine) SubmitReorganize(ctx context.Context, poolID string, force bool) (store.Task, ReorganizePlan, error) {
	plan, err := e.PlanReorganize(ctx, poolID, force)
	if err != nil {
		return store.Task{}, ReorganizePlan{}, err
	}
	if !plan.CanReorganize {
		return store.Task{}, plan, ErrNothingToReorganize
	}
	task, err := e.createTask(ctx, store.Task{
		Type: store.TaskTypeReorganizePool, PoolID: plan.PoolID, TotalBytes: plan.EstimatedBytesToMove,
		ReorgForce: force, Stage: stageQueued,
	})
	if err != nil {
		return store.Task{}, ReorganizePlan{}, err
	}
	return task, plan, nil
}

// reorg is the state of one running reorganize_pool task.
type reorg struct {
	e      *Engine
	task   store.Task
	pool   store.Pool
	w      *spanWriter
	dir    string
	active string
	// keepStaging preserves staged payloads after a failure while they are
	// the only copy (a source tape staged for in-place rewrite).
	keepStaging bool
}

func (e *Engine) ensureTapeUnpinned(tag string) error {
	if e.sched.isTapePinned(tag) {
		return fmt.Errorf("%w: tape %s is pinned by an active restore", store.ErrConflict, tag)
	}
	return nil
}

func (e *Engine) runReorganize(ctx context.Context, task store.Task, begin func(string) error) error {
	force := task.ReorgForce
	pool, err := e.store.GetPool(ctx, task.PoolID)
	if err != nil {
		return err
	}
	unlock, err := e.sched.lockPool(ctx, pool.ID, task.ID)
	if err != nil {
		return err
	}
	defer unlock()
	if err := begin(stagePlanning); err != nil {
		return err
	}
	infos, err := e.loadTapeInfos(ctx, pool.ID)
	if err != nil {
		return err
	}
	plan := planReorganize(pool, infos, force)
	if !plan.CanReorganize {
		e.setStage(ctx, task.ID, stageNothingToDo)
		return nil
	}
	r := &reorg{
		e: e, task: task, pool: pool,
		dir: filepath.Join(e.opts.StagingDir, reorgDir, task.ID),
	}
	r.w = &spanWriter{
		e: e, task: task, pool: pool, prog: e.newProgress(ctx, task.ID, plan.EstimatedBytesToMove),
		dests: &destQueue{e: e},
	}
	defer func() { e.unmount(r.w.lease) }()
	defer r.cleanup()
	if err := os.MkdirAll(r.dir, 0o750); err != nil {
		return fmt.Errorf("engine: create reorganize staging dir: %w", err)
	}

	e.setStage(ctx, task.ID, stageZeroIOReclaim)
	for _, tag := range plan.ZeroIOTapes {
		if err := e.ensureTapeUnpinned(tag); err != nil {
			return err
		}
		if err := e.store.ResetTapeBlankInCatalog(ctx, tag, true); err != nil {
			return fmt.Errorf("engine: reset %s to blank: %w", tag, err)
		}
	}
	for _, tag := range plan.destinations {
		r.w.dests.push(tag)
	}
	for i, tag := range plan.SourceTapes {
		stageFirst := i == 0 && len(plan.destinations) == 0
		if err := r.evacuate(ctx, tag, stageFirst); err != nil {
			return fmt.Errorf("engine: evacuate %s: %w", tag, err)
		}
	}
	r.w.prog.flush()
	return r.reorder(ctx)
}

func (r *reorg) cleanup() {
	if r.keepStaging {
		slog.Error("reorganize failed with staged payloads as the only copy; keeping staging dir", "dir", r.dir)
		return
	}
	if err := os.RemoveAll(r.dir); err != nil {
		slog.Warn("remove reorganize staging dir", "dir", r.dir, "error", err)
	}
}

// evacuate moves every live fragment off one source tape and returns the tape
// to the destination queue as blank. Fragments stream drive-to-drive while a
// second compatible drive and a destination are available; the remainder is
// staged on disk. With stageFirst (no destination at all) the source is
// staged and rewritten in place from BOT.
func (r *reorg) evacuate(ctx context.Context, tag string, stageFirst bool) error {
	e := r.e
	if err := e.ensureTapeUnpinned(tag); err != nil {
		return err
	}
	frags, err := e.store.ListLiveFragmentsOnTape(ctx, tag)
	if err != nil {
		return err
	}
	e.unmount(r.w.lease)
	r.w.lease = nil
	srcLease, err := e.mountVolume(ctx, r.task.ID, tag, nil)
	if err != nil {
		return err
	}
	defer func() { e.unmount(srcLease) }()

	remaining := frags
	if !stageFirst && len(remaining) > 0 && r.w.dests.has(ctx, remaining[0]) {
		remaining, err = r.moveDirect(ctx, srcLease, remaining)
		if err != nil {
			return err
		}
	}
	rewrite := false
	if len(remaining) > 0 {
		e.setStage(ctx, r.task.ID, stageStagingToDisk)
		paths, err := r.stage(ctx, srcLease, remaining)
		if err != nil {
			return err
		}
		e.unmount(srcLease)
		srcLease = nil
		if rewrite, err = r.writeFromStaging(ctx, tag, remaining, paths, stageFirst); err != nil {
			return err
		}
	}
	if rewrite {
		return nil
	}
	if err := e.ensureTapeUnpinned(tag); err != nil {
		return err
	}
	if _, err := e.store.PurgeDeadRecordsOnTape(ctx, tag); err != nil {
		return err
	}
	if err := e.store.ResetTapeBlankInCatalog(ctx, tag, false); err != nil {
		return err
	}
	r.w.dests.push(tag)
	return nil
}

// writeFromStaging writes staged fragments of source tape tag to the
// destination queue. When no destination remains (or stageFirst is set) the
// source itself is reset for an in-place rewrite from BOT; rewrite reports
// whether that happened.
func (r *reorg) writeFromStaging(ctx context.Context, tag string, frags []store.LiveFragment, paths []string, stageFirst bool) (rewrite bool, err error) {
	e := r.e
	curIdx := 0
	rewriteSrc := func(ctx context.Context) error {
		if rewrite {
			return errNoDest
		}
		if err := e.ensureTapeUnpinned(tag); err != nil {
			return err
		}
		if err := writeReorgManifest(r.dir, r.task.ID, r.pool, tag, frags[curIdx:], paths[curIdx:]); err != nil {
			return fmt.Errorf("engine: write reorganize manifest: %w", err)
		}
		rewrite = true
		r.keepStaging = true
		slog.Info("staging source tape for in-place rewrite", "task", r.task.ID, "volume", tag)
		if err := e.store.StageTapeForRewrite(ctx, tag); err != nil {
			return err
		}
		r.w.dests.push(tag)
		return nil
	}
	if stageFirst || !r.w.dests.has(ctx, frags[0]) {
		if err := rewriteSrc(ctx); err != nil {
			return rewrite, err
		}
	}
	e.setStage(ctx, r.task.ID, stageWritingFromStaging)
	for i, lf := range frags {
		curIdx = i
		wctx := ctx
		if rewrite {
			wctx = context.WithoutCancel(ctx) // the staged copy is the only copy
		}
		if err := r.writeStaged(wctx, lf, paths[i], rewriteSrc); err != nil {
			return rewrite, err
		}
	}
	r.keepStaging = false
	return rewrite, nil
}

func writeReorgManifest(dir, taskID string, pool store.Pool, volumeTag string, frags []store.LiveFragment, paths []string) error {
	m := reorgManifest{
		Version:   1,
		TaskID:    taskID,
		PoolID:    pool.ID,
		PoolName:  pool.Name,
		VolumeTag: volumeTag,
		Fragments: make([]reorgManifestEntry, 0, len(frags)),
	}
	for i, lf := range frags {
		m.Fragments = append(m.Fragments, reorgManifestEntry{
			Fragment: lf.Fragment,
			File:     lf.File,
			FileName: filepath.Base(paths[i]),
		})
	}
	return tape.WriteJSONFile(filepath.Join(dir, reorgManifestName), m, 0o640)
}

// recoverReorganize inspects staging/reorganize on startup, removing abandoned
// pre-rewrite staging dirs and replaying any incomplete StageTapeForRewrite
// manifest back onto tape.
func (e *Engine) recoverReorganize(ctx context.Context) {
	base := filepath.Join(e.opts.StagingDir, reorgDir)
	entries, err := os.ReadDir(base)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		subDir := filepath.Join(base, entry.Name())
		manifestPath := filepath.Join(subDir, reorgManifestName)
		data, err := os.ReadFile(manifestPath)
		if errors.Is(err, os.ErrNotExist) {
			// Crash occurred before StageTapeForRewrite; source tape is intact.
			if rerr := os.RemoveAll(subDir); rerr != nil {
				slog.Warn("remove abandoned reorganize staging dir", "dir", subDir, "error", rerr)
			}
			continue
		}
		if err != nil {
			slog.Error("read reorganize recovery manifest", "path", manifestPath, "error", err)
			continue
		}
		var m reorgManifest
		if err := json.Unmarshal(data, &m); err != nil {
			slog.Error("parse reorganize recovery manifest", "path", manifestPath, "error", err)
			continue
		}
		if err := e.replayReorganizeManifest(ctx, subDir, m); err != nil {
			slog.Error("reorganize recovery failed; keeping staging dir for next restart", "dir", subDir, "volume", m.VolumeTag, "error", err)
			continue
		}
		if err := os.RemoveAll(subDir); err != nil {
			slog.Warn("remove recovered reorganize staging dir", "dir", subDir, "error", err)
		} else {
			slog.Info("recovered interrupted in-place reorganization", "task", m.TaskID, "volume", m.VolumeTag)
		}
	}
}

func (e *Engine) replayReorganizeManifest(ctx context.Context, dir string, m reorgManifest) error {
	pool, err := e.store.GetPool(ctx, m.PoolID)
	if err != nil {
		return err
	}
	tapes, err := e.store.ListTapeSummaries(ctx, pool.ID)
	if err != nil {
		return err
	}
	dests := &destQueue{e: e}
	dests.push(m.VolumeTag)
	for _, t := range tapes {
		if t.VolumeTag != m.VolumeTag && t.Available && (t.Status == store.TapeStatusWritable || t.Status == store.TapeStatusBlank) {
			dests.push(t.VolumeTag)
		}
	}
	// Leave Task.ID empty so startup replay does not mutate the historical failed task row.
	r := &reorg{
		e:    e,
		task: store.Task{PoolID: pool.ID, PoolName: pool.Name},
		pool: pool,
		dir:  dir,
		w:    &spanWriter{e: e, pool: pool, dests: dests},
	}
	defer func() { e.unmount(r.w.lease) }()
	for _, item := range m.Fragments {
		path := filepath.Join(dir, item.FileName)
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			continue // already relocated before crash
		} else if err != nil {
			return err
		}
		lf := store.LiveFragment{Fragment: item.Fragment, File: item.File}
		if err := r.writeStaged(ctx, lf, path, nil); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				// Fragment row was already relocated or removed; discard stale staged payload.
				_ = os.Remove(path)
				continue
			}
			return err
		}
	}
	return r.reorder(ctx)
}

// moveDirect streams fragments from the source drive straight into a
// destination tape in another drive. It stops (returning the fragments not
// moved) when no second drive or destination is available.
func (r *reorg) moveDirect(ctx context.Context, srcLease *lease, frags []store.LiveFragment) ([]store.LiveFragment, error) {
	r.w.noWait = true
	defer func() { r.w.noWait = false }()
	for len(frags) > 0 {
		r.e.setStage(ctx, r.task.ID, stageStreamingDriveToDrive)
		err := r.relocate(ctx, frags[0], r.directSource(srcLease, frags[0]), nil)
		if errors.Is(err, errBusy) || errors.Is(err, errNoDest) || isHardwareBusy(err) {
			slog.Info("drive-to-drive streaming unavailable, falling back to staging", "task", r.task.ID, "reason", err)
			return frags, nil
		}
		if err != nil {
			return nil, err
		}
		r.e.relocated.direct.Add(1)
		frags = frags[1:]
	}
	return nil, nil
}

// directSource reads a fragment payload from the source drive through a pipe,
// discarding the first skip bytes, and verifies it against the catalog.
func (r *reorg) directSource(srcLease *lease, lf store.LiveFragment) payloadSource {
	return func(ctx context.Context, skip int64) (io.Reader, func(bool) error, error) {
		d := srcLease.drive
		if err := r.e.retryDriveOp(ctx, r.task.ID, func() error {
			return d.SeekFile(ctx, lf.Fragment.TapeFileNumber)
		}); err != nil {
			return nil, nil, fmt.Errorf("engine: seek %s file %d: %w", lf.Fragment.VolumeTag, lf.Fragment.TapeFileNumber, err)
		}
		var rc io.ReadCloser
		if err := r.e.retryDriveOp(ctx, r.task.ID, func() error {
			var oerr error
			rc, oerr = d.OpenRead(ctx)
			return oerr
		}); err != nil {
			return nil, nil, fmt.Errorf("engine: open %s for read: %w", lf.Fragment.VolumeTag, err)
		}
		pr, pw := io.Pipe()
		errc := make(chan error, 1)
		go func() {
			hdr, n, sum, err := tape.ReadFragment(ctx, rc, &skipWriter{skip: skip, w: pw}, r.e.opts.BlockSize, nil)
			if err == nil {
				err = verifyFragment(lf.File, lf.Fragment, hdr, n, sum)
			}
			_ = rc.Close()
			pw.CloseWithError(err)
			errc <- err
		}()
		finish := func(complete bool) error {
			_ = pr.CloseWithError(errAborted)
			err := <-errc
			if complete {
				return err
			}
			return nil
		}
		return pr, finish, nil
	}
}

// stage copies verified fragment payloads from the source tape to disk while
// enforcing the staging free-space reserve.
func (r *reorg) stage(ctx context.Context, srcLease *lease, frags []store.LiveFragment) ([]string, error) {
	var totalBytes int64
	for _, lf := range frags {
		totalBytes += lf.Fragment.SizeBytes
	}
	if err := r.e.checkStagingSpace(totalBytes); err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(frags))
	for _, lf := range frags {
		path := filepath.Join(r.dir, fmt.Sprintf("fragment-%d.bin", lf.Fragment.ID))
		if err := r.stageOne(ctx, srcLease, lf, path); err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	return paths, nil
}

func (r *reorg) stageOne(ctx context.Context, srcLease *lease, lf store.LiveFragment, path string) (err error) {
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("engine: create staged fragment: %w", err)
	}
	defer func() {
		if cerr := f.Close(); err == nil && cerr != nil {
			err = cerr
		}
		if err != nil {
			_ = os.Remove(path)
		}
	}()
	dst := &spaceGuardWriter{e: r.e, w: f}
	if err := r.e.readFragment(ctx, r.task.ID, srcLease.drive, lf.File, lf.Fragment, dst, nil); err != nil {
		return err
	}
	return f.Sync()
}

func (r *reorg) writeStaged(ctx context.Context, lf store.LiveFragment, path string, onNoDest func(context.Context) error) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("engine: open staged fragment: %w", err)
	}
	defer func() { _ = f.Close() }()
	if err := r.relocate(ctx, lf, fileSource(f, 0, lf.Fragment.SizeBytes), onNoDest); err != nil {
		return err
	}
	r.e.relocated.staged.Add(1)
	if err := os.Remove(path); err != nil {
		slog.Warn("remove staged fragment", "path", path, "error", err)
	}
	return nil
}

// relocate writes one live fragment (splitting it across destination tapes
// on ENOSPC) with fresh headers and atomically repoints its catalog row.
func (r *reorg) relocate(ctx context.Context, lf store.LiveFragment, src payloadSource, onNoDest func(context.Context) error) error {
	hdr := fragmentHeader(r.pool.Name, lf.File)
	hdr.FragmentIndex, hdr.FragmentOffset = lf.Fragment.FragmentIndex, lf.Fragment.FragmentOffset
	var placements []store.FragmentPlacement
	var done int64
	for {
		shifted := func(ctx context.Context, skip int64) (io.Reader, func(bool) error, error) { return src(ctx, done+skip) }
		h := hdr
		h.FragmentOffset += done
		n, err := r.w.write(ctx, shifted, h, lf.Fragment.SizeBytes-done, func(p store.FragmentPlacement, _ int64, _ int) error {
			placements = append(placements, p)
			return nil
		})
		done += n
		if err == nil {
			break
		}
		if errors.Is(err, errNoDest) && onNoDest != nil {
			if nerr := onNoDest(ctx); nerr == nil {
				continue
			}
		}
		return err
	}
	if err := r.e.store.RelocateFragment(ctx, lf.Fragment.ID, placements); err != nil {
		return err
	}
	if len(placements) > 0 {
		r.active = placements[len(placements)-1].VolumeTag
	}
	return nil
}

// reorder applies the optimal pool_seq: data tapes by oldest live file, the
// active writable tape, other writable tapes, then blank tapes.
func (r *reorg) reorder(ctx context.Context) error {
	r.e.setStage(ctx, r.task.ID, stageReorderingPool)
	infos, err := r.e.loadTapeInfos(ctx, r.pool.ID)
	if err != nil {
		return err
	}
	states := make([]seqState, 0, len(infos))
	for _, ti := range infos {
		states = append(states, seqState{
			tag: ti.t.VolumeTag, seq: ti.t.PoolSeq, status: tapeStoredStatus(ti.t), hasData: ti.hasData(), oldest: ti.oldest,
		})
	}
	return r.e.store.ReorderPoolTapes(ctx, r.pool.ID, orderPoolSeq(states, r.active))
}

// destQueue is the ordered list of reorganize destination tapes.
type destQueue struct {
	e    *Engine
	tags []string
}

// current keeps skipped destinations for later fragments with different compression settings.
func (q *destQueue) current(ctx context.Context, compression, emptyFile bool) (store.Tape, error) {
	for _, tag := range q.tags {
		t, err := q.e.store.GetTapeSummary(ctx, tag)
		if err != nil {
			return store.Tape{}, err
		}
		writable := t.Status == store.TapeStatusBlank ||
			(t.Status == store.TapeStatusWritable && tapeHasWritableRoom(t, compression, emptyFile))
		if t.Available && !q.e.sched.isTapePinned(tag) && writable {
			return t, nil
		}
	}
	return store.Tape{}, errNoDest
}

func (q *destQueue) has(ctx context.Context, lf store.LiveFragment) bool {
	_, err := q.current(ctx, lf.File.Compression, lf.Fragment.SizeBytes == 0)
	return err == nil
}

func (q *destQueue) drop(tag string) {
	q.tags = slices.DeleteFunc(q.tags, func(t string) bool { return t == tag })
}

func (q *destQueue) push(tag string) {
	q.tags = appendUnique(q.tags, tag)
}

// skipWriter discards the first skip bytes written to it.
type skipWriter struct {
	skip int64
	w    io.Writer
}

func (s *skipWriter) Write(p []byte) (int, error) {
	n := len(p)
	if s.skip > 0 {
		k := min(int64(len(p)), s.skip)
		s.skip -= k
		p = p[k:]
	}
	if len(p) > 0 {
		if _, err := s.w.Write(p); err != nil {
			return 0, err
		}
	}
	return n, nil
}
