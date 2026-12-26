package engine

import (
	"bytes"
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
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ghoti-cat/octopus/internal/store"
	"github.com/ghoti-cat/octopus/internal/tape"
	"github.com/ghoti-cat/octopus/internal/testutil"
)

const (
	testBlock = 4096
	// testCap holds 16 blocks: two 28 KiB fragments (header + 7 blocks each).
	testCap   = 16 * testBlock
	smallFile = 7 * testBlock
)

type rig struct {
	t    *testing.T
	ctx  context.Context
	root string
	st   *store.Store
	lib  *tape.MockLibrary
	eng  *Engine
}

type rigConfig struct {
	tapes     []string
	drives    int
	root      string // reuse an existing mock library and staging root
	capacity  int64
	blockSize int
}

func newRig(t *testing.T, cfg rigConfig) *rig {
	t.Helper()
	ctx := t.Context()
	root := cfg.root
	if root == "" {
		root = t.TempDir()
	}
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "octopus.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	drives := make([]tape.MockDriveConfig, 0, cfg.drives)
	for i := range cfg.drives {
		drives = append(drives, tape.MockDriveConfig{ID: fmt.Sprintf("drive-%d", i), ChangerAddress: i})
	}
	lib, err := tape.NewMockLibrary(tape.MockConfig{
		RootDir: filepath.Join(root, "mock"), SlotCount: len(cfg.tapes) + 4, TapeCapacityBytes: cmp.Or(cfg.capacity, testCap),
		InitialTapes: cfg.tapes, Drives: drives,
	})
	if err != nil {
		t.Fatalf("mock library: %v", err)
	}
	eng, err := New(st, lib, lib.Drives(), Options{
		StagingDir: filepath.Join(root, "staging"), BlockSize: cmp.Or(cfg.blockSize, testBlock), RestoreRetention: time.Hour,
		ProgressInterval: time.Millisecond, PollInterval: 20 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("engine: %v", err)
	}
	if err := eng.Start(ctx); err != nil {
		t.Fatalf("start engine: %v", err)
	}
	t.Cleanup(eng.Close)
	return &rig{t: t, ctx: ctx, root: root, st: st, lib: lib, eng: eng}
}

func (r *rig) pool(name string, autoEvict bool, tags ...string) store.Pool {
	r.t.Helper()
	p, err := r.st.CreatePool(r.ctx, store.PoolInput{Name: name, AutoEvictOldest: autoEvict})
	if err != nil {
		r.t.Fatalf("create pool: %v", err)
	}
	if _, err := r.st.AssignTapesToPool(r.ctx, p.ID, tags); err != nil {
		r.t.Fatalf("assign tapes: %v", err)
	}
	return p
}

func testData(n int, seed uint64) []byte {
	return testutil.Payload(n, seed)
}

func (r *rig) wait(id, want string) store.Task {
	r.t.Helper()
	return testutil.WaitTask(r.t, id, want, func() (store.Task, string, string, error) {
		task, err := r.st.GetTask(r.ctx, id)
		return task, task.Status, task.ErrorMessage, err
	})
}

func (r *rig) archive(pool store.Pool, key string, data []byte) store.FileRecord {
	r.t.Helper()
	task, file, err := r.eng.SubmitArchive(r.ctx, pool.ID, key, "application/octet-stream", bytes.NewReader(data))
	if err != nil {
		r.t.Fatalf("submit archive: %v", err)
	}
	r.wait(task.ID, store.TaskStatusSucceeded)
	return r.file(file.ID)
}

func (r *rig) file(id string) store.FileRecord {
	r.t.Helper()
	f, err := r.st.GetFile(r.ctx, id)
	if err != nil {
		r.t.Fatalf("get file: %v", err)
	}
	return f
}

func (r *rig) tape(tag string) store.Tape {
	r.t.Helper()
	t, err := r.st.GetTape(r.ctx, tag)
	if err != nil {
		r.t.Fatalf("get tape: %v", err)
	}
	return t
}

func (r *rig) restore(f store.FileRecord, want []byte) {
	r.t.Helper()
	task, err := r.eng.SubmitRestore(r.ctx, f.PoolID, f.ID)
	if err != nil {
		r.t.Fatalf("submit restore: %v", err)
	}
	task = r.wait(task.ID, store.TaskStatusSucceeded)
	if !task.DownloadReady {
		r.t.Fatalf("restore task not download ready")
	}
	_, path, err := r.eng.DownloadPath(r.ctx, task.ID)
	if err != nil {
		r.t.Fatalf("download path: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		r.t.Fatalf("read restore: %v", err)
	}
	if !bytes.Equal(got, want) {
		r.t.Fatalf("restored %s: %d bytes differ from original %d bytes", f.ObjectKey, len(got), len(want))
	}
	sum := sha256.Sum256(got)
	if hex.EncodeToString(sum[:]) != f.SHA256 {
		r.t.Fatalf("restored SHA-256 mismatch")
	}
}

func (r *rig) softDelete(f store.FileRecord) {
	r.t.Helper()
	if err := r.st.SoftDeleteFile(r.ctx, f.PoolID, f.ID); err != nil {
		r.t.Fatalf("soft delete: %v", err)
	}
}

// unloadAll returns every loaded cartridge to a slot.
func (r *rig) unloadAll() {
	r.t.Helper()
	for _, d := range r.lib.Drives() {
		task, err := r.eng.SubmitUnloadDrive(r.ctx, d.ID(), 0)
		if errors.Is(err, tape.ErrDriveEmpty) {
			continue
		}
		if err != nil {
			r.t.Fatalf("unload %s: %v", d.ID(), err)
		}
		r.wait(task.ID, store.TaskStatusSucceeded)
	}
}

func (r *rig) tapeFiles(tag string) []string {
	r.t.Helper()
	entries, err := os.ReadDir(filepath.Join(r.root, "mock", "tapes", tag))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		r.t.Fatalf("read tape dir: %v", err)
	}
	var out []string
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			r.t.Fatalf("stat: %v", err)
		}
		out = append(out, fmt.Sprintf("%s:%d:%d", e.Name(), info.Size(), info.ModTime().UnixNano()))
	}
	return out
}

func (r *rig) poolSeq(poolID string) []string {
	r.t.Helper()
	tapes, err := r.st.ListPoolTapes(r.ctx, poolID)
	if err != nil {
		r.t.Fatalf("list pool tapes: %v", err)
	}
	out := make([]string, len(tapes))
	for i, t := range tapes {
		out[i] = t.VolumeTag
	}
	return out
}

func (r *rig) reorganize(poolID string, force bool) ReorganizePlan {
	r.t.Helper()
	task, plan, err := r.eng.SubmitReorganize(r.ctx, poolID, force)
	if err != nil {
		r.t.Fatalf("submit reorganize: %v", err)
	}
	r.wait(task.ID, store.TaskStatusSucceeded)
	return plan
}

func fragmentPlaces(f store.FileRecord) []string {
	out := make([]string, len(f.Fragments))
	for i, fr := range f.Fragments {
		out[i] = fmt.Sprintf("%d@%d:%s#%d", fr.FragmentIndex, fr.FragmentOffset, fr.VolumeTag, fr.TapeFileNumber)
	}
	return out
}

func TestArchiveSpansTapesOnENOSPCAndRestoreVerifies(t *testing.T) {
	r := newRig(t, rigConfig{tapes: []string{"OCT001L6", "OCT002L6"}, drives: 1})
	p := r.pool("vm", false, "OCT001L6", "OCT002L6")
	data := testData(25*testBlock+123, 1)
	f := r.archive(p, "/pve/vm-101.vma", data)

	if f.Status != store.FileStatusStored || f.ObjectKey != "pve/vm-101.vma" {
		t.Fatalf("file = %s %q", f.Status, f.ObjectKey)
	}
	want := []string{"0@0:OCT001L6#0", fmt.Sprintf("1@%d:OCT002L6#0", 15*testBlock)}
	if got := fragmentPlaces(f); !slices.Equal(got, want) {
		t.Fatalf("fragments = %v, want %v", got, want)
	}
	if st := r.tape("OCT001L6").Status; st != store.TapeStatusFull {
		t.Fatalf("first tape status = %s, want full", st)
	}
	if st := r.tape("OCT002L6").Status; st != store.TapeStatusWritable {
		t.Fatalf("second tape status = %s, want writable", st)
	}
	r.restore(f, data)
	if entries, _ := os.ReadDir(filepath.Join(r.root, "staging", uploadsDir)); len(entries) != 0 {
		t.Fatalf("staged upload not removed: %d entries", len(entries))
	}
}

func TestArchiveFailsWithoutWritableTape(t *testing.T) {
	r := newRig(t, rigConfig{tapes: []string{"OCT001L6"}, drives: 1})
	p := r.pool("vm", false, "OCT001L6")
	r.archive(p, "a", testData(smallFile, 1))
	r.archive(p, "b", testData(smallFile, 2))
	task, file, err := r.eng.SubmitArchive(r.ctx, p.ID, "c", "", bytes.NewReader(testData(smallFile, 3)))
	if err != nil {
		t.Fatal(err)
	}
	task = r.wait(task.ID, store.TaskStatusFailed)
	if f := r.file(file.ID); f.Status != store.FileStatusFailed {
		t.Fatalf("file status = %s, want failed (%s)", f.Status, task.ErrorMessage)
	}
}

func TestScanTapeRebuildsCatalogOnFreshDatabase(t *testing.T) {
	tags := []string{"OCT001L6", "OCT002L6"}
	r := newRig(t, rigConfig{tapes: tags, drives: 1})
	p := r.pool("vm-backups", false, tags...)
	big := testData(20*testBlock, 7)
	small := testData(3*testBlock+5, 8)
	fBig := r.archive(p, "pve/big.bin", big)
	old := r.archive(p, "pve/small.bin", []byte("previous"))
	r.softDelete(old)
	fSmall := r.archive(p, "pve/small.bin", small)
	r.unloadAll()
	r.eng.Close()

	fresh := newRig(t, rigConfig{tapes: tags, drives: 1, root: r.root})
	for _, tag := range tags {
		task, err := fresh.eng.SubmitScan(fresh.ctx, tag)
		if err != nil {
			t.Fatalf("submit scan: %v", err)
		}
		fresh.wait(task.ID, store.TaskStatusSucceeded)
	}
	pool, err := fresh.st.GetPool(fresh.ctx, "vm-backups")
	if err != nil {
		t.Fatalf("pool not rebuilt: %v", err)
	}
	if pool.FileCount != 2 || fresh.file(old.ID).Status != store.FileStatusDeleted {
		t.Fatalf("expected only the latest version of each object, pool = %+v", pool)
	}
	if got := fresh.poolSeq(pool.ID); !slices.Equal(got, tags) {
		t.Fatalf("pool tapes = %v", got)
	}
	for _, c := range []struct {
		orig store.FileRecord
		data []byte
	}{{fBig, big}, {fSmall, small}} {
		f := fresh.file(c.orig.ID)
		if f.Status != store.FileStatusStored || f.SHA256 != c.orig.SHA256 || f.ObjectKey != c.orig.ObjectKey {
			t.Fatalf("rebuilt file = %+v", f)
		}
		if got, want := fragmentPlaces(f), fragmentPlaces(c.orig); !slices.Equal(got, want) {
			t.Fatalf("rebuilt fragments = %v, want %v", got, want)
		}
		fresh.restore(f, c.data)
	}
	t2 := fresh.tape("OCT002L6")
	if want := r.tape("OCT002L6"); t2.NextFileNumber != want.NextFileNumber || t2.UsedBytes != want.UsedBytes {
		t.Fatalf("rebuilt tape counters next=%d used=%d, want next=%d used=%d", t2.NextFileNumber, t2.UsedBytes, want.NextFileNumber, want.UsedBytes)
	}
	fresh.archive(pool, "pve/next.bin", []byte("next"))
	fresh.restore(fresh.file(fSmall.ID), small)
}

func TestUnlabeledAndCleaningCartridgesRejected(t *testing.T) {
	r := newRig(t, rigConfig{tapes: []string{"OCT001L6", "", "CLNU00L1"}, drives: 1})
	tapes, err := r.st.ListTapes(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tapes) != 1 || tapes[0].VolumeTag != "OCT001L6" {
		t.Fatalf("catalog tapes = %+v, want only OCT001L6", tapes)
	}
	p := r.pool("vm", false, "OCT001L6")
	if _, err := r.st.AssignTapesToPool(r.ctx, p.ID, []string{"CLNU00L1"}); err == nil {
		t.Fatal("cleaning cartridge assigned to pool")
	}
	hw, err := r.eng.Hardware(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	reasons := map[int]string{}
	for _, s := range hw.Changer.Slots {
		if s.Unsupported {
			reasons[s.Address] = s.Reason
		}
	}
	if reasons[2] != tape.ReasonUnlabeled || reasons[3] != tape.ReasonCleaning {
		t.Fatalf("unsupported slots = %v", reasons)
	}
	for _, slot := range []int{2, 3} {
		if _, err := r.eng.SubmitLoadDrive(r.ctx, "drive-0", slot); !errors.Is(err, tape.ErrUnsupportedMedia) {
			t.Fatalf("load slot %d: err = %v, want ErrUnsupportedMedia", slot, err)
		}
	}
	loadTask, err := r.eng.SubmitLoadDrive(r.ctx, "drive-0", 1)
	if err != nil {
		t.Fatalf("submit load data cartridge: %v", err)
	}
	r.wait(loadTask.ID, store.TaskStatusSucceeded)
	if _, err := r.eng.SubmitLoadDrive(r.ctx, "missing", 1); !errors.Is(err, ErrDriveNotFound) {
		t.Fatalf("unknown drive err = %v", err)
	}
}

func TestAutoEvictOldestReusesWholeTapeFromBOT(t *testing.T) {
	r := newRig(t, rigConfig{tapes: []string{"OCT001L6", "OCT002L6"}, drives: 1})
	p := r.pool("cctv", true, "OCT001L6", "OCT002L6")
	var files []store.FileRecord
	var datas [][]byte
	for i := range 5 {
		d := testData(smallFile, uint64(10+i))
		datas = append(datas, d)
		files = append(files, r.archive(p, fmt.Sprintf("cam/%d.mp4", i), d))
		time.Sleep(5 * time.Millisecond) // distinct created_at for FIFO order
	}
	// The two oldest files were evicted; their records are purged together
	// with the reset tape's catalog state.
	for i := range 2 {
		if _, err := r.st.GetFile(r.ctx, files[i].ID); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("evicted file %d still in catalog: %v", i, err)
		}
	}
	for i := 2; i < 5; i++ {
		if got := r.file(files[i].ID).Status; got != store.FileStatusStored {
			t.Fatalf("file %d status = %s, want stored", i, got)
		}
	}
	if got := fragmentPlaces(r.file(files[4].ID)); !slices.Equal(got, []string{"0@0:OCT001L6#0"}) {
		t.Fatalf("newest file fragments = %v, want BOT of OCT001L6", got)
	}
	if got := r.poolSeq(p.ID); !slices.Equal(got, []string{"OCT002L6", "OCT001L6"}) {
		t.Fatalf("pool_seq = %v, want recycled tape at tail", got)
	}
	if n := len(r.tapeFiles("OCT001L6")); n != 1 {
		t.Fatalf("recycled tape has %d tape files, want 1 (BOT overwrite)", n)
	}
	r.restore(r.file(files[2].ID), datas[2])
	r.restore(r.file(files[4].ID), datas[4])
}

func TestSoftDeleteAndZeroIOBlankResetLeaveTapeUntouched(t *testing.T) {
	r := newRig(t, rigConfig{tapes: []string{"OCT001L6", "OCT002L6"}, drives: 1})
	p := r.pool("vm", false, "OCT001L6", "OCT002L6")
	f1 := r.archive(p, "a.bin", testData(smallFile, 1))
	r.unloadAll()
	before := r.tapeFiles("OCT001L6")
	r.softDelete(f1)
	if got := r.tapeFiles("OCT001L6"); !slices.Equal(got, before) {
		t.Fatalf("soft delete touched tape: %v -> %v", before, got)
	}
	if tp := r.tape("OCT001L6"); tp.LiveBytes != 0 || tp.UsedBytes == 0 || tp.NextFileNumber != 1 {
		t.Fatalf("after soft delete tape = %+v", tp)
	}

	plan := r.reorganize(p.ID, false)
	if plan.Strategy != StrategyZeroIO || !slices.Equal(plan.ZeroIOTapes, []string{"OCT001L6"}) {
		t.Fatalf("plan = %+v", plan)
	}
	tp := r.tape("OCT001L6")
	if tp.Status != store.TapeStatusBlank || tp.UsedBytes != 0 || tp.NextFileNumber != 0 {
		t.Fatalf("after reset tape = %+v", tp)
	}
	if got := r.tapeFiles("OCT001L6"); !slices.Equal(got, before) {
		t.Fatalf("zero-I/O reset touched tape: %v -> %v", before, got)
	}
	hw, err := r.eng.Hardware(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if hw.Drives[0].Loaded {
		t.Fatalf("zero-I/O reset mounted a tape: %+v", hw.Drives[0])
	}
	if got := r.poolSeq(p.ID); !slices.Equal(got, []string{"OCT002L6", "OCT001L6"}) {
		t.Fatalf("pool_seq = %v", got)
	}
	// The next write to the blank tape rewinds to BOT and overwrites residue.
	if err := r.st.SetTapeStatus(r.ctx, "OCT002L6", store.TapeStatusFull); err != nil {
		t.Fatal(err)
	}
	data := testData(3*testBlock, 2)
	f2 := r.archive(p, "b.bin", data)
	if got := fragmentPlaces(f2); !slices.Equal(got, []string{"0@0:OCT001L6#0"}) {
		t.Fatalf("fragments = %v", got)
	}
	if n := len(r.tapeFiles("OCT001L6")); n != 1 {
		t.Fatalf("tape files = %d, want 1", n)
	}
	r.restore(f2, data)
}

// fragmentedPool fills two tapes with two files each and soft-deletes the
// first file on each, leaving 50% dead space per tape.
func fragmentedPool(r *rig, tags ...string) (store.Pool, []store.FileRecord, [][]byte) {
	p := r.pool("vm", false, tags...)
	var files []store.FileRecord
	var datas [][]byte
	for i := range 4 {
		d := testData(smallFile, uint64(100+i))
		datas = append(datas, d)
		files = append(files, r.archive(p, fmt.Sprintf("f%d", i), d))
		time.Sleep(5 * time.Millisecond)
	}
	r.softDelete(files[0])
	r.softDelete(files[2])
	return p, files, datas
}

func TestReorganizeTwoDrivesStreamsDriveToDrive(t *testing.T) {
	r := newRig(t, rigConfig{tapes: []string{"OCT001L6", "OCT002L6", "OCT003L6"}, drives: 2})
	p, files, datas := fragmentedPool(r, "OCT001L6", "OCT002L6", "OCT003L6")

	plan, err := r.eng.PlanReorganize(r.ctx, p.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Strategy != StrategyPackToBlank || !slices.Equal(plan.SourceTapes, []string{"OCT001L6", "OCT002L6"}) ||
		!slices.Equal(plan.TargetTapes, []string{"OCT003L6"}) || plan.BlankTapesFreed != 1 ||
		!slices.Equal(plan.ProposedPoolSeq, []string{"OCT003L6", "OCT001L6", "OCT002L6"}) {
		t.Fatalf("plan = %+v", plan)
	}
	r.reorganize(p.ID, false)
	if d, s := r.eng.relocated.direct.Load(), r.eng.relocated.staged.Load(); d != 2 || s != 0 {
		t.Fatalf("relocated direct=%d staged=%d, want 2/0", d, s)
	}
	if got := r.poolSeq(p.ID); !slices.Equal(got, []string{"OCT003L6", "OCT001L6", "OCT002L6"}) {
		t.Fatalf("pool_seq = %v", got)
	}
	for _, tag := range []string{"OCT001L6", "OCT002L6"} {
		if tp := r.tape(tag); tp.Status != store.TapeStatusBlank || tp.UsedBytes != 0 {
			t.Fatalf("evacuated %s = %+v", tag, tp)
		}
		if len(r.tapeFiles(tag)) == 0 {
			t.Fatalf("evacuated %s was physically erased", tag)
		}
	}
	if tp := r.tape("OCT003L6"); tp.Status != store.TapeStatusWritable && tp.Status != store.TapeStatusFull {
		t.Fatalf("target = %+v", tp)
	}
	for _, i := range []int{1, 3} {
		f := r.file(files[i].ID)
		if f.Fragments[0].VolumeTag != "OCT003L6" {
			t.Fatalf("file %d not relocated: %v", i, fragmentPlaces(f))
		}
		r.restore(f, datas[i])
	}
	if _, err := r.st.GetFile(r.ctx, files[0].ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("dead record not purged: %v", err)
	}
}

func TestReorganizeOneDriveFallsBackToStaging(t *testing.T) {
	r := newRig(t, rigConfig{tapes: []string{"OCT001L6", "OCT002L6", "OCT003L6"}, drives: 1})
	p, files, datas := fragmentedPool(r, "OCT001L6", "OCT002L6", "OCT003L6")
	r.reorganize(p.ID, true)
	if d, s := r.eng.relocated.direct.Load(), r.eng.relocated.staged.Load(); d != 0 || s != 2 {
		t.Fatalf("relocated direct=%d staged=%d, want 0/2", d, s)
	}
	if got := r.poolSeq(p.ID); !slices.Equal(got, []string{"OCT003L6", "OCT001L6", "OCT002L6"}) {
		t.Fatalf("pool_seq = %v", got)
	}
	r.restore(r.file(files[1].ID), datas[1])
	r.restore(r.file(files[3].ID), datas[3])
	if entries, _ := os.ReadDir(filepath.Join(r.root, "staging", reorgDir)); len(entries) != 0 {
		t.Fatalf("reorganize staging not cleaned: %d entries", len(entries))
	}
}

func TestReorganizeStagesMinSourceWhenNoDestination(t *testing.T) {
	r := newRig(t, rigConfig{tapes: []string{"OCT001L6", "OCT002L6"}, drives: 1})
	p, files, datas := fragmentedPool(r, "OCT001L6", "OCT002L6")
	plan := r.reorganize(p.ID, false)
	if plan.Strategy != StrategyStageMinSource || !slices.Equal(plan.TargetTapes, []string{"OCT001L6"}) {
		t.Fatalf("plan = %+v", plan)
	}
	f1, f3 := r.file(files[1].ID), r.file(files[3].ID)
	if got := append(fragmentPlaces(f1), fragmentPlaces(f3)...); !slices.Equal(got, []string{"0@0:OCT001L6#0", "0@0:OCT001L6#1"}) {
		t.Fatalf("fragments = %v", got)
	}
	if tp := r.tape("OCT002L6"); tp.Status != store.TapeStatusBlank {
		t.Fatalf("OCT002L6 = %+v", tp)
	}
	if got := r.poolSeq(p.ID); !slices.Equal(got, []string{"OCT001L6", "OCT002L6"}) {
		t.Fatalf("pool_seq = %v", got)
	}
	r.restore(f1, datas[1])
	r.restore(f3, datas[3])
}

func TestReorganizeRelocatesSpannedFragmentOnly(t *testing.T) {
	r := newRig(t, rigConfig{tapes: []string{"OCT001L6", "OCT002L6", "OCT003L6"}, drives: 2})
	p := r.pool("vm", false, "OCT001L6", "OCT002L6", "OCT003L6")
	f0 := r.archive(p, "old.bin", testData(smallFile, 1))
	spanData := testData(12*testBlock, 2)
	span := r.archive(p, "span.bin", spanData)
	tailData := testData(smallFile, 3)
	tail := r.archive(p, "tail.bin", tailData)
	if got := fragmentPlaces(span); !slices.Equal(got, []string{"0@0:OCT001L6#1", "1@28672:OCT002L6#0"}) {
		t.Fatalf("span fragments = %v", got)
	}
	r.softDelete(f0)

	plan := r.reorganize(p.ID, false)
	if plan.Strategy != StrategyAppendToWritable || !slices.Equal(plan.SourceTapes, []string{"OCT001L6"}) {
		t.Fatalf("plan = %+v", plan)
	}
	got := r.file(span.ID)
	// Fragment 0 is split across the clean writable tail of OCT002L6 and the
	// blank OCT003L6; fragment 1 on the untouched tape is never rewritten.
	want := []string{"0@0:OCT002L6#2", "0@4096:OCT003L6#0", "1@28672:OCT002L6#0"}
	if p := fragmentPlaces(got); !slices.Equal(p, want) {
		t.Fatalf("span fragments = %v, want %v", p, want)
	}
	r.restore(got, spanData)
	r.restore(r.file(tail.ID), tailData)
	if got := r.poolSeq(p.ID); !slices.Equal(got, []string{"OCT002L6", "OCT003L6", "OCT001L6"}) {
		t.Fatalf("pool_seq = %v", got)
	}
}

func TestPlanSkipsTapesBelowBenefitThresholdUnlessForced(t *testing.T) {
	mk := func(tag string, seq int, live, used int64, frags int, status string) *tapeInfo {
		return &tapeInfo{
			t:      store.Tape{VolumeTag: tag, PoolSeq: seq, LiveBytes: live, UsedBytes: used, CapacityBytes: 1000_000, Status: status, Available: true},
			usable: true, liveFrags: frags, reclaimable: max(0, used-live-int64(frags)*store.FragmentOverheadBytes),
			oldest: time.Unix(int64(seq), 0),
		}
	}
	infos := []*tapeInfo{
		mk("A", 1, 900_000, 950_000, 1, store.TapeStatusFull),     // ~46 KB dead: below 20%
		mk("B", 2, 500_000, 600_000, 1, store.TapeStatusWritable), // ~96 KB dead: below 20%
		mk("C", 3, 0, 0, 0, store.TapeStatusBlank),
	}
	plan := planReorganize(store.Pool{ID: "p", Name: "p"}, infos, false)
	if plan.CanReorganize || len(plan.SourceTapes) != 0 {
		t.Fatalf("plan = %+v, want nothing to do", plan)
	}
	forced := planReorganize(store.Pool{ID: "p", Name: "p"}, infos, true)
	if !forced.CanReorganize || !slices.Equal(forced.SourceTapes, []string{"B", "A"}) {
		t.Fatalf("forced plan = %+v", forced)
	}
}

func TestRestoreRejectsUnavailableFileAndRecovers(t *testing.T) {
	r := newRig(t, rigConfig{tapes: []string{"OCT001L6", "OCT002L6"}, drives: 1})
	p := r.pool("vm", false, "OCT001L6", "OCT002L6")
	data := testData(20*testBlock, 5)
	f := r.archive(p, "span.bin", data)
	r.unloadAll()
	if err := r.lib.RemoveCartridge("OCT002L6"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.eng.SyncHardware(r.ctx); err != nil {
		t.Fatal(err)
	}
	_, err := r.eng.SubmitRestore(r.ctx, p.ID, f.ID)
	ue, ok := errors.AsType[*UnavailableError](err)
	if !ok || !slices.Equal(ue.MissingVolumes, []string{"OCT002L6"}) {
		t.Fatalf("restore err = %v, want UnavailableError for OCT002L6", err)
	}
	if err := r.lib.InsertCartridge(2, "OCT002L6"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.eng.SyncHardware(r.ctx); err != nil {
		t.Fatal(err)
	}
	r.restore(r.file(f.ID), data)
}

func TestCancelQueuedArchive(t *testing.T) {
	r := newRig(t, rigConfig{tapes: []string{"OCT001L6"}, drives: 1})
	p := r.pool("vm", false, "OCT001L6")
	unlock, err := r.eng.sched.lockPool(r.ctx, p.ID, "test")
	if err != nil {
		t.Fatal(err)
	}
	task, file, err := r.eng.SubmitArchive(r.ctx, p.ID, "a", "", bytes.NewReader(testData(100, 1)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.eng.Cancel(r.ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	unlock()
	r.wait(task.ID, store.TaskStatusCancelled)
	if f := r.file(file.ID); f.Status != store.FileStatusFailed {
		t.Fatalf("file status = %s", f.Status)
	}
	if _, err := r.eng.Cancel(r.ctx, task.ID); !errors.Is(err, ErrTaskFinished) {
		t.Fatalf("second cancel err = %v", err)
	}
}

func TestSkipWriter(t *testing.T) {
	var buf bytes.Buffer
	w := &skipWriter{skip: 5, w: &buf}
	for _, s := range []string{"abc", "defgh", "ij"} {
		if n, err := w.Write([]byte(s)); err != nil || n != len(s) {
			t.Fatalf("write %q = %d, %v", s, n, err)
		}
	}
	if buf.String() != "fghij" {
		t.Fatalf("got %q", buf.String())
	}
}

func TestSchedulerExcludesDriveAbsentFromChangerAndValidatesUnloadSlot(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(root, "octopus.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	lib, err := tape.NewMockLibrary(tape.MockConfig{
		RootDir: filepath.Join(root, "mock"), SlotCount: 4, TapeCapacityBytes: testCap,
		InitialTapes: []string{"OCT001L5", "OCT002L5"},
		Drives:       []tape.MockDriveConfig{{ID: "drive-0", ChangerAddress: 0, SupportedMedia: []string{"L6", "L5"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ghost, err := tape.NewLinuxDrive(tape.LinuxDriveConfig{
		ID: "drive-standalone", ChangerAddress: 99, Device: "/dev/nst99", SupportedMedia: []string{"L5"},
	})
	if err != nil {
		t.Fatal(err)
	}
	drives := append(lib.Drives(), ghost)
	eng, err := New(st, lib, drives, Options{
		StagingDir: filepath.Join(root, "staging"), BlockSize: testBlock, PollInterval: 20 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Close)

	rg := &rig{t: t, ctx: ctx, root: root, st: st, lib: lib, eng: eng}
	p := rg.pool("hw-pool", false, "OCT001L5", "OCT002L5")
	// Archive onto both tapes: even when drive-0 holds OCT001L5 and ghost
	// appears "empty", scheduling must stay on drive-0 and never touch ghost.
	d1 := testData(smallFile, 1)
	d2 := testData(12*testBlock, 2)
	f1 := rg.archive(p, "a.bin", d1)
	f2 := rg.archive(p, "b.bin", d2)
	rg.restore(f1, d1)
	rg.restore(f2, d2)

	// Unloading into an occupied or invalid slot must fail cleanly.
	if _, err := eng.SubmitUnloadDrive(ctx, "drive-0", 1); !errors.Is(err, tape.ErrSlotFull) {
		t.Fatalf("unload into occupied slot = %v, want ErrSlotFull", err)
	}
	if _, err := eng.SubmitUnloadDrive(ctx, "drive-0", 99); !errors.Is(err, tape.ErrInvalidAddress) {
		t.Fatalf("unload into invalid slot = %v, want ErrInvalidAddress", err)
	}
}

func TestGracefulClosePreservesQueuedArchiveAndResumes(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	dbPath := filepath.Join(root, "octopus.db")
	st, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	lib, err := tape.NewMockLibrary(tape.MockConfig{
		RootDir: filepath.Join(root, "mock"), SlotCount: 4, TapeCapacityBytes: testCap,
		InitialTapes: []string{"OCT001L6"}, Drives: []tape.MockDriveConfig{{ID: "drive-0", ChangerAddress: 0}},
	})
	if err != nil {
		t.Fatal(err)
	}
	eng1, err := New(st, lib, lib.Drives(), Options{
		StagingDir: filepath.Join(root, "staging"), BlockSize: testBlock, PollInterval: 20 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng1.Start(ctx); err != nil {
		t.Fatal(err)
	}
	p, err := st.CreatePool(ctx, store.PoolInput{Name: "vm", VolumeTags: []string{"OCT001L6"}})
	if err != nil {
		t.Fatal(err)
	}
	// Hold pool lock so submitted archive waits before starting I/O.
	unlock, err := eng1.sched.lockPool(ctx, p.ID, "blocker")
	if err != nil {
		t.Fatal(err)
	}
	data := testData(2*testBlock, 42)
	task, file, err := eng1.SubmitArchive(ctx, p.ID, "keep.bin", "", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	// Graceful Close while waiting must leave task queued and staged .bin intact.
	eng1.Close()
	unlock()

	gotTask, err := st.GetTask(ctx, task.ID)
	if err != nil || gotTask.Status != store.TaskStatusQueued {
		t.Fatalf("task after graceful close = %+v, err=%v (want queued)", gotTask, err)
	}
	if _, err := os.Stat(gotTask.StagingPath); err != nil {
		t.Fatalf("staged upload deleted on graceful close: %v", err)
	}
	// Also drop an orphaned file into staging/uploads to verify startup sweep removes only unreferenced files.
	orphanPath := filepath.Join(root, "staging", uploadsDir, "orphan.part")
	if err := os.WriteFile(orphanPath, []byte("junk"), 0o600); err != nil {
		t.Fatal(err)
	}

	eng2, err := New(st, lib, lib.Drives(), Options{
		StagingDir: filepath.Join(root, "staging"), BlockSize: testBlock, PollInterval: 20 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng2.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng2.Close)
	if _, err := os.Stat(orphanPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("orphan staging file not swept: %v", err)
	}
	rg := &rig{t: t, ctx: ctx, root: root, st: st, lib: lib, eng: eng2}
	rg.wait(task.ID, store.TaskStatusSucceeded)
	rg.restore(rg.file(file.ID), data)
}

func TestScanTapeSkipsTruncatedHeaderWithoutOffByOne(t *testing.T) {
	r := newRig(t, rigConfig{tapes: []string{"OCT001L6"}, drives: 1})
	p := r.pool("vm", false, "OCT001L6")
	d0 := testData(2*testBlock, 1)
	d2 := testData(2*testBlock, 3)
	f0 := r.archive(p, "a.bin", d0)
	f1 := r.archive(p, "corrupt.bin", testData(testBlock, 2))
	f2 := r.archive(p, "c.bin", d2)
	_ = f1
	r.unloadAll()
	// Corrupt file #1 into a truncated (<4096 B) block.
	if err := os.WriteFile(filepath.Join(r.root, "mock", "tapes", "OCT001L6", "file_000001.bin"), []byte("short"), 0o640); err != nil {
		t.Fatal(err)
	}
	r.eng.Close()

	fresh := newRig(t, rigConfig{tapes: []string{"OCT001L6"}, drives: 1, root: r.root})
	scanTask, err := fresh.eng.SubmitScan(fresh.ctx, "OCT001L6")
	if err != nil {
		t.Fatal(err)
	}
	fresh.wait(scanTask.ID, store.TaskStatusSucceeded)
	// File #2 must be cataloged at tape_file_number 2 (not shifted off-by-one) and restore cleanly.
	got0 := fresh.file(f0.ID)
	got2 := fresh.file(f2.ID)
	if got2.Fragments[0].TapeFileNumber != 2 {
		t.Fatalf("file #2 tape_file_number = %d, want 2", got2.Fragments[0].TapeFileNumber)
	}
	fresh.restore(got0, d0)
	fresh.restore(got2, d2)
}

func TestBlankTapeZeroByteENOSPCAbortsInsteadOfEvictionLoop(t *testing.T) {
	const tag = "OCT001L6"
	for _, tt := range []struct {
		name           string
		capacity       int64
		compressedFIFO bool
		wantHeader     int64
	}{
		{"rejected header", 1, true, 0},
		{"accepted header only", tape.HeaderSize, false, tape.HeaderSize},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t, rigConfig{tapes: []string{tag}, drives: 1, capacity: tt.capacity})
			p, err := r.st.CreatePool(r.ctx, store.PoolInput{
				Name: "loop", AutoEvictOldest: tt.compressedFIFO, Compression: tt.compressedFIFO, VolumeTags: []string{tag},
			})
			if err != nil {
				t.Fatal(err)
			}
			task, file, err := r.eng.SubmitArchive(r.ctx, p.ID, "x.bin", "", bytes.NewReader(testData(100, 1)))
			if err != nil {
				t.Fatal(err)
			}
			failed := r.wait(task.ID, store.TaskStatusFailed)
			if !strings.Contains(failed.ErrorMessage, "blank tape "+tag+" hit ENOSPC") || r.file(file.ID).FragmentCount != 0 {
				t.Fatalf("expected blank tape write failure, got %s", failed.ErrorMessage)
			}
			if got := r.tape(tag); got.Status != store.TapeStatusFull || got.UsedBytes != tt.wantHeader || got.LiveBytes != 0 {
				t.Fatalf("unexpected blank tape counters: %+v", got)
			}
			// Wait for RecordLog after the worker sets the terminal status.
			r.eng.Close()
			logs, err := r.st.ListLogs(r.ctx, store.LogFilter{Status: store.TaskStatusFailed})
			if err != nil || len(logs) == 0 || logs[0].Action != "task.archive" {
				t.Fatalf("expected system failure log, got %+v, err=%v", logs, err)
			}
		})
	}
}

func TestReorganizeCrashRecoveryReplaysManifest(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	dbPath := filepath.Join(root, "octopus.db")
	st, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	lib, err := tape.NewMockLibrary(tape.MockConfig{
		RootDir: filepath.Join(root, "mock"), SlotCount: 4, TapeCapacityBytes: testCap,
		InitialTapes: []string{"OCT001L6"}, Drives: []tape.MockDriveConfig{{ID: "drive-0", ChangerAddress: 0}},
	})
	if err != nil {
		t.Fatal(err)
	}
	eng1, err := New(st, lib, lib.Drives(), Options{
		StagingDir: filepath.Join(root, "staging"), BlockSize: testBlock, PollInterval: 20 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng1.Start(ctx); err != nil {
		t.Fatal(err)
	}
	rg1 := &rig{t: t, ctx: ctx, root: root, st: st, lib: lib, eng: eng1}
	p := rg1.pool("vm", false, "OCT001L6")
	d1 := testData(3*testBlock, 11)
	f1 := rg1.archive(p, "keep.bin", d1)
	live, err := st.ListLiveFragmentsOnTape(ctx, "OCT001L6")
	if err != nil || len(live) != 1 {
		t.Fatalf("live = %+v, err=%v", live, err)
	}
	// Simulate a running reorganize_pool task crashing right after writing manifest + StageTapeForRewrite.
	crashedTask, err := st.CreateTask(ctx, store.Task{
		Type: store.TaskTypeReorganizePool, PoolID: p.ID, Stage: stageWritingFromStaging,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateTask(ctx, crashedTask.ID, func(tk *store.Task) error {
		tk.Status = store.TaskStatusRunning
		tk.Stage = stageWritingFromStaging
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	taskDir := filepath.Join(root, "staging", reorgDir, crashedTask.ID)
	if err := os.MkdirAll(taskDir, 0o750); err != nil {
		t.Fatal(err)
	}
	fragPath := filepath.Join(taskDir, fmt.Sprintf("fragment-%d.bin", live[0].Fragment.ID))
	if err := os.WriteFile(fragPath, d1, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeReorgManifest(taskDir, crashedTask.ID, p, "OCT001L6", live, []string{fragPath}); err != nil {
		t.Fatal(err)
	}
	if err := st.StageTapeForRewrite(ctx, "OCT001L6"); err != nil {
		t.Fatal(err)
	}
	eng1.Close()

	// Starting a new Engine must fail the interrupted task without mutating its stage,
	// replay the manifest back to OCT001L6, and clean up taskDir.
	eng2, err := New(st, lib, lib.Drives(), Options{
		StagingDir: filepath.Join(root, "staging"), BlockSize: testBlock, PollInterval: 20 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng2.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng2.Close)
	if _, err := os.Stat(taskDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("recovered reorganize dir still exists: %v", err)
	}
	gotTask, err := st.GetTask(ctx, crashedTask.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotTask.Status != store.TaskStatusFailed || gotTask.Stage != stageWritingFromStaging {
		t.Fatalf("historical crashed task = status %q stage %q, want failed/%s", gotTask.Status, gotTask.Stage, stageWritingFromStaging)
	}
	rg2 := &rig{t: t, ctx: ctx, root: root, st: st, lib: lib, eng: eng2}
	rg2.restore(rg2.file(f1.ID), d1)
}

type countingChanger struct {
	tape.Changer
	statusCalls atomic.Int64
}

func (c *countingChanger) Status(ctx context.Context) (*tape.ChangerStatus, error) {
	c.statusCalls.Add(1)
	return c.Changer.Status(ctx)
}

func TestHardwareUsesCachedSnapshotAndTapeGuardsAndClamping(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(root, "octopus.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	lib, err := tape.NewMockLibrary(tape.MockConfig{
		RootDir: filepath.Join(root, "mock"), SlotCount: 2, TapeCapacityBytes: testCap,
		InitialTapes: []string{"OCT001L6"}, Drives: []tape.MockDriveConfig{{ID: "drive-0", ChangerAddress: 0}},
	})
	if err != nil {
		t.Fatal(err)
	}
	cc := &countingChanger{Changer: lib}
	eng, err := New(st, cc, lib.Drives(), Options{StagingDir: filepath.Join(root, "staging"), BlockSize: testBlock})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Close)

	callsAfterStart := cc.statusCalls.Load()
	for range 5 {
		if _, err := eng.Hardware(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if got := cc.statusCalls.Load(); got != callsAfterStart {
		t.Fatalf("Hardware() triggered %d extra physical Status calls, want 0", got-callsAfterStart)
	}

	// Tape mutation guards reject mutations while tape is pinned.
	unpin := eng.sched.pinTapes("restore-1", []string{"OCT001L6"})
	if err := eng.SetTapeStatus(ctx, "OCT001L6", store.TapeStatusDamaged); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("SetTapeStatus while pinned = %v, want ErrConflict", err)
	}
	if _, err := eng.DeleteTapeConfirmed(ctx, "OCT001L6"); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("DeleteTapeConfirmed while pinned = %v, want ErrConflict", err)
	}
	unpin()
	if err := eng.SetTapeStatus(ctx, "OCT001L6", store.TapeStatusDamaged); err != nil {
		t.Fatalf("SetTapeStatus after unpin = %v", err)
	}

	// Staging free-space reserve rejects upload when free < reserve.
	eng.diskSpaceFn = func(string) (int64, int64, error) {
		return 10 << 20, 100 << 30, nil // 10 MiB free on 100 GiB disk (< 256 MiB reserve)
	}
	if _, err := eng.StageUpload(ctx, bytes.NewReader([]byte("hello"))); !errors.Is(err, ErrInsufficientStagingSpace) {
		t.Fatalf("StageUpload low space = %v, want ErrInsufficientStagingSpace", err)
	}

	// compressedPayloadBytes clamps hardware dataset padding <= payloadBytes.
	gotComp := compressedPayloadBytes(
		tape.WriteStats{Supported: true, BytesFromHost: 100, BytesToMedium: 100},
		tape.WriteStats{Supported: true, BytesFromHost: 200, BytesToMedium: 5_000_000},
		100,
	)
	if gotComp != 100 {
		t.Fatalf("compressedPayloadBytes = %d, want clamped 100", gotComp)
	}

	// orderPoolSeq uses StoredStatus so an empty offline tape sorts to the end, not pool_seq=1.
	order := orderPoolSeq([]seqState{
		{tag: "OFFLINE_EMPTY", seq: 1, status: store.TapeStatusBlank, hasData: false},
		{tag: "DATA_OLD", seq: 2, status: store.TapeStatusFull, hasData: true, oldest: time.Unix(100, 0)},
		{tag: "DATA_NEW", seq: 3, status: store.TapeStatusFull, hasData: true, oldest: time.Unix(200, 0)},
	}, "")
	if want := []string{"DATA_OLD", "DATA_NEW", "OFFLINE_EMPTY"}; !slices.Equal(order, want) {
		t.Fatalf("orderPoolSeq = %v, want %v", order, want)
	}
}

type failIfReadReader struct{ readCalled bool }

func (r *failIfReadReader) Read([]byte) (int, error) {
	r.readCalled = true
	return 0, errors.New("should not read upload body on duplicate key")
}

func TestSubmitArchiveFastFailsDuplicateKeyBeforeStaging(t *testing.T) {
	r := newRig(t, rigConfig{tapes: []string{"OCT001L6"}, drives: 1})
	p := r.pool("vm", false, "OCT001L6")
	first := r.archive(p, "dup/file.bin", testData(testBlock, 1))

	probe := &failIfReadReader{}
	if _, _, err := r.eng.SubmitArchive(r.ctx, p.ID, "/dup//file.bin", "", probe); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("duplicate SubmitArchive err = %v, want ErrConflict", err)
	}
	if probe.readCalled {
		t.Fatal("SubmitArchive read upload body before rejecting duplicate active key")
	}
	if entries, _ := os.ReadDir(filepath.Join(r.root, "staging", uploadsDir)); len(entries) != 0 {
		t.Fatalf("unexpected staged files after duplicate rejection: %d", len(entries))
	}

	// After explicit soft-delete, re-uploading the same key succeeds.
	r.softDelete(first)
	second := r.archive(p, "dup/file.bin", testData(testBlock, 2))
	if second.ID == first.ID || second.Status != store.FileStatusStored {
		t.Fatalf("re-uploaded file = %+v", second)
	}
}

// blockingWriteDrive wraps a tape.Drive and pauses the first payload write
// (after the 4096-byte header) until release is closed or ctx is canceled.
type blockingWriteDrive struct {
	tape.Drive
	once    sync.Once
	entered chan struct{}
	release chan struct{}
}

func (d *blockingWriteDrive) OpenWrite(ctx context.Context) (io.WriteCloser, error) {
	w, err := d.Drive.OpenWrite(ctx)
	if err != nil {
		return nil, err
	}
	return &blockingWriter{WriteCloser: w, ctx: ctx, d: d}, nil
}

type blockingWriter struct {
	io.WriteCloser
	ctx    context.Context
	d      *blockingWriteDrive
	writes int
}

func (w *blockingWriter) Write(p []byte) (int, error) {
	w.writes++
	if w.writes == 2 { // first payload block after header
		w.d.once.Do(func() { close(w.d.entered) })
		select {
		case <-w.d.release:
		case <-w.ctx.Done():
			return 0, w.ctx.Err()
		}
	}
	return w.WriteCloser.Write(p)
}

func TestBeginDrainLetsActiveTaskFinishAndBlocksQueued(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(root, "octopus.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	lib, err := tape.NewMockLibrary(tape.MockConfig{
		RootDir: filepath.Join(root, "mock"), SlotCount: 4, TapeCapacityBytes: testCap,
		InitialTapes: []string{"OCT001L6"}, Drives: []tape.MockDriveConfig{{ID: "drive-0", ChangerAddress: 0}},
	})
	if err != nil {
		t.Fatal(err)
	}
	bd := &blockingWriteDrive{
		Drive:   lib.Drives()[0],
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	eng, err := New(st, lib, []tape.Drive{bd}, Options{
		StagingDir:           filepath.Join(root, "staging"),
		BlockSize:            testBlock,
		PollInterval:         20 * time.Millisecond,
		ShutdownDrainTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	p, err := st.CreatePool(ctx, store.PoolInput{Name: "vm", VolumeTags: []string{"OCT001L6"}})
	if err != nil {
		t.Fatal(err)
	}
	t1, f1, err := eng.SubmitArchive(ctx, p.ID, "first.bin", "", bytes.NewReader(testData(2*testBlock, 1)))
	if err != nil {
		t.Fatal(err)
	}
	<-bd.entered

	// BeginDrain stops dispatching new queued tasks while t1 stays active.
	eng.BeginDrain()
	t2, _, err := eng.SubmitArchive(ctx, p.ID, "second.bin", "", bytes.NewReader(testData(testBlock, 2)))
	if err != nil {
		t.Fatal(err)
	}
	closed := make(chan struct{})
	go func() {
		eng.Close()
		close(closed)
	}()
	time.Sleep(50 * time.Millisecond)
	select {
	case <-closed:
		t.Fatal("Close returned before active task finished draining")
	default:
	}
	close(bd.release)
	<-closed

	got1, err := st.GetTask(ctx, t1.ID)
	if err != nil || got1.Status != store.TaskStatusSucceeded {
		t.Fatalf("active task after drain = %+v, err=%v (want succeeded)", got1, err)
	}
	gotFile1, err := st.GetFile(ctx, f1.ID)
	if err != nil || gotFile1.Status != store.FileStatusStored {
		t.Fatalf("active file after drain = %+v, err=%v (want stored)", gotFile1, err)
	}
	got2, err := st.GetTask(ctx, t2.ID)
	if err != nil || got2.Status != store.TaskStatusQueued {
		t.Fatalf("queued task during drain = %+v, err=%v (want queued)", got2, err)
	}
	if _, err := os.Stat(got2.StagingPath); err != nil {
		t.Fatalf("queued upload staging file missing: %v", err)
	}
}

func TestForceShutdownRequeuesUncommittedArchiveAndResumes(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(root, "octopus.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	lib, err := tape.NewMockLibrary(tape.MockConfig{
		RootDir: filepath.Join(root, "mock"), SlotCount: 4, TapeCapacityBytes: testCap,
		InitialTapes: []string{"OCT001L6"}, Drives: []tape.MockDriveConfig{{ID: "drive-0", ChangerAddress: 0}},
	})
	if err != nil {
		t.Fatal(err)
	}
	bd := &blockingWriteDrive{
		Drive:   lib.Drives()[0],
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	eng1, err := New(st, lib, []tape.Drive{bd}, Options{
		StagingDir:           filepath.Join(root, "staging"),
		BlockSize:            testBlock,
		PollInterval:         20 * time.Millisecond,
		ShutdownDrainTimeout: 0, // force immediate task cancel
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng1.Start(ctx); err != nil {
		t.Fatal(err)
	}
	p, err := st.CreatePool(ctx, store.PoolInput{Name: "vm", VolumeTags: []string{"OCT001L6"}})
	if err != nil {
		t.Fatal(err)
	}
	payload := testData(2*testBlock, 77)
	task, file, err := eng1.SubmitArchive(ctx, p.ID, "requeue.bin", "", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	// Wait until archive is actively writing fragment 0 (running + archiving, 0 committed fragments).
	<-bd.entered
	eng1.Close()

	gotTask, err := st.GetTask(ctx, task.ID)
	if err != nil || gotTask.Status != store.TaskStatusQueued || gotTask.Stage != "queued" || gotTask.StartedAt != nil || gotTask.ProgressBytes != 0 {
		t.Fatalf("task after forced shutdown = %+v, err=%v (want requeued)", gotTask, err)
	}
	gotFile, err := st.GetFile(ctx, file.ID)
	if err != nil || gotFile.Status != store.FileStatusStaging {
		t.Fatalf("file after forced shutdown = %+v, err=%v (want staging)", gotFile, err)
	}
	if _, err := os.Stat(gotTask.StagingPath); err != nil {
		t.Fatalf("staged .bin deleted on uncommitted forced shutdown: %v", err)
	}

	// Restarting a fresh Engine on the same DB + staging resumes and completes the upload cleanly.
	eng2, err := New(st, lib, lib.Drives(), Options{
		StagingDir:   filepath.Join(root, "staging"),
		BlockSize:    testBlock,
		PollInterval: 20 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng2.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng2.Close)
	rg := &rig{t: t, ctx: ctx, root: root, st: st, lib: lib, eng: eng2}
	rg.wait(task.ID, store.TaskStatusSucceeded)
	rg.restore(rg.file(file.ID), payload)
}

type flakyStatusChanger struct {
	tape.Changer
	failUntil int64
	calls     atomic.Int64
}

func (c *flakyStatusChanger) Status(ctx context.Context) (*tape.ChangerStatus, error) {
	if c.calls.Add(1) <= c.failUntil {
		return nil, errors.New("scsi: unit attention / not ready")
	}
	return c.Changer.Status(ctx)
}

func TestStartupSyncHardwareRetriesTransientErrors(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(root, "octopus.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	lib, err := tape.NewMockLibrary(tape.MockConfig{
		RootDir: filepath.Join(root, "mock"), SlotCount: 2, TapeCapacityBytes: testCap,
		InitialTapes: []string{"OCT001L6"}, Drives: []tape.MockDriveConfig{{ID: "drive-0", ChangerAddress: 0}},
	})
	if err != nil {
		t.Fatal(err)
	}
	flaky := &flakyStatusChanger{Changer: lib, failUntil: 2}
	eng, err := New(st, flaky, lib.Drives(), Options{
		StagingDir:            filepath.Join(root, "staging"),
		BlockSize:             testBlock,
		StartupSyncRetryDelay: 5 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Close)

	if got := flaky.calls.Load(); got != 3 {
		t.Fatalf("startup Status calls = %d, want 3", got)
	}
	if _, err := st.GetTape(ctx, "OCT001L6"); err != nil {
		t.Fatalf("expected OCT001L6 synced after retry, got %v", err)
	}
}

type slowMoveChanger struct {
	tape.Changer
	once    sync.Once
	entered chan struct{}
	release chan struct{}
	ctxErr  atomic.Value
}

func (c *slowMoveChanger) Load(ctx context.Context, slot, driveAddr int) error {
	c.once.Do(func() { close(c.entered) })
	<-c.release
	if err := ctx.Err(); err != nil {
		c.ctxErr.Store(err)
	}
	return c.Changer.Load(ctx, slot, driveAddr)
}

func TestRoboticMoveCompletesAfterCallerCancel(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(root, "octopus.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	lib, err := tape.NewMockLibrary(tape.MockConfig{
		RootDir: filepath.Join(root, "mock"), SlotCount: 2, TapeCapacityBytes: testCap,
		InitialTapes: []string{"OCT001L6"}, Drives: []tape.MockDriveConfig{{ID: "drive-0", ChangerAddress: 0}},
	})
	if err != nil {
		t.Fatal(err)
	}
	slow := &slowMoveChanger{
		Changer: lib,
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	eng, err := New(st, slow, lib.Drives(), Options{
		StagingDir:   filepath.Join(root, "staging"),
		BlockSize:    testBlock,
		PollInterval: 20 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Close)

	task, err := eng.SubmitLoadDrive(ctx, "drive-0", 1)
	if err != nil {
		t.Fatal(err)
	}
	// Wait until robotic Load has started, then cancel the task mid-move.
	<-slow.entered
	if _, err := eng.Cancel(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	close(slow.release)

	rg := &rig{t: t, ctx: ctx, root: root, st: st, lib: lib, eng: eng}
	rg.wait(task.ID, store.TaskStatusSucceeded)
	if v := slow.ctxErr.Load(); v != nil {
		t.Fatalf("changer.Load saw canceled ctx: %v", v)
	}
	tp, err := st.GetTape(ctx, "OCT001L6")
	if err != nil || tp.LocationType != store.LocationDrive {
		t.Fatalf("tape after atomic move = %+v, err=%v (want drive)", tp, err)
	}
}

type blockingReadDrive struct {
	tape.Drive
	once    sync.Once
	entered chan struct{}
	release chan struct{}
}

func (d *blockingReadDrive) OpenRead(ctx context.Context) (io.ReadCloser, error) {
	rc, err := d.Drive.OpenRead(ctx)
	if err != nil {
		return nil, err
	}
	d.once.Do(func() {
		close(d.entered)
		select {
		case <-d.release:
		case <-ctx.Done():
		}
	})
	return rc, nil
}

func TestRestorePinsTapesAgainstConcurrentReorganize(t *testing.T) {
	tags := []string{"OCT001L6", "OCT002L6", "OCT003L6"}
	r := newRig(t, rigConfig{tapes: tags, drives: 2})
	p := r.pool("vm", false, tags...)

	// Create dead space on OCT001L6 and OCT002L6 around a multi-tape spanned file,
	// plus dead-only data on OCT003L6 so OCT003L6 remains zero-I/O reclaimable.
	dead1 := r.archive(p, "dead1.bin", testData(smallFile, 1))
	spanBytes := testData(14*testBlock, 2)
	spanned := r.archive(p, "spanned.bin", spanBytes)
	dead2 := r.archive(p, "dead2.bin", testData(smallFile, 3))
	if err := r.st.SetTapeStatus(r.ctx, "OCT002L6", store.TapeStatusFull); err != nil {
		t.Fatal(err)
	}
	dead3 := r.archive(p, "dead3.bin", testData(smallFile, 4))
	r.softDelete(dead1)
	r.softDelete(dead2)
	r.softDelete(dead3)
	r.unloadAll()

	// Wrap drive-0 so the restore pauses while reading fragment 0 from OCT001L6,
	// leaving OCT002L6 unmounted in its slot and protected solely by pinTapes.
	drives := r.lib.Drives()
	gate := &blockingReadDrive{Drive: drives[0], entered: make(chan struct{}), release: make(chan struct{})}
	drives[0] = gate
	prepareDispatcher(r, drives)()

	restoreTask, err := r.eng.SubmitRestore(r.ctx, p.ID, spanned.ID)
	if err != nil {
		t.Fatal(err)
	}
	<-gate.entered

	// While spanned's restore is active, PlanReorganize must exclude pinned OCT001L6 and OCT002L6.
	plan, err := r.eng.PlanReorganize(r.ctx, p.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.SourceTapes) != 0 || !slices.Equal(plan.ZeroIOTapes, []string{"OCT003L6"}) {
		t.Fatalf("plan while restore active = %+v, want no pinned source tapes", plan)
	}

	// Execute reorganize concurrently on the 2-drive library while restore is still paused on OCT001L6.
	reorgTask, _, err := r.eng.SubmitReorganize(r.ctx, p.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	r.wait(reorgTask.ID, store.TaskStatusSucceeded)

	// Unblock restore so it mounts OCT002L6 and verifies the entire multi-tape payload.
	close(gate.release)
	doneRestore := r.wait(restoreTask.ID, store.TaskStatusSucceeded)
	gotBytes, err := os.ReadFile(doneRestore.StagingPath)
	if err != nil || !bytes.Equal(gotBytes, spanBytes) {
		t.Fatalf("restored spanned bytes mismatch: err=%v len=%d", err, len(gotBytes))
	}
}

func TestReorganizeEnforcesStagingSpaceReserve(t *testing.T) {
	r := newRig(t, rigConfig{tapes: []string{"OCT001L6", "OCT002L6"}, drives: 1})
	p, files, datas := fragmentedPool(r, "OCT001L6", "OCT002L6")

	r.eng.diskSpaceFn = func(string) (int64, int64, error) {
		return 10 << 20, 100 << 30, nil // below 256 MiB reserve
	}
	task, _, err := r.eng.SubmitReorganize(r.ctx, p.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	failed := r.wait(task.ID, store.TaskStatusFailed)
	if !strings.Contains(failed.ErrorMessage, ErrInsufficientStagingSpace.Error()) {
		t.Fatalf("expected insufficient staging space error, got %q", failed.ErrorMessage)
	}
	r.eng.diskSpaceFn = nil
	r.restore(r.file(files[1].ID), datas[1])
	r.restore(r.file(files[3].ID), datas[3])
}

func TestEnqueueStagedArchiveCanceledContextRollsBackFileStatus(t *testing.T) {
	r := newRig(t, rigConfig{tapes: []string{"OCT001L6"}, drives: 1})
	p := r.pool("vm", false, "OCT001L6")
	staged, err := r.eng.StageUpload(r.ctx, bytes.NewReader([]byte("attempt-1")))
	if err != nil {
		t.Fatal(err)
	}
	defer staged.Discard()

	ctx, cancel := context.WithCancel(r.ctx)
	defer cancel()
	var movedDest string
	_, _, err = r.eng.enqueueStagedArchive(ctx, store.FileRecord{
		PoolID: p.ID, ObjectKey: "retry/key.bin", SizeBytes: staged.sizeBytes, SHA256: staged.sha256,
	}, staged.path, ".bin", func(dest string) {
		staged.path = ""
		movedDest = dest
		cancel() // simulate caller canceling HTTP context right before CreateTask
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("enqueueStagedArchive err = %v, want context.Canceled", err)
	}
	createdID := strings.TrimSuffix(filepath.Base(movedDest), ".bin")
	if got := r.file(createdID); got.Status != store.FileStatusFailed {
		t.Fatalf("rolled-back file status = %s, want failed", got.Status)
	}
	if _, statErr := os.Stat(movedDest); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("rolled-back staged file still exists: %v", statErr)
	}
	// Subsequent upload to the same object key must not be blocked by an orphaned staging row.
	want := []byte("attempt-2")
	stored := r.archive(p, "retry/key.bin", want)
	r.restore(stored, want)
}
