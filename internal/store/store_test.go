package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

var t0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

type frag struct {
	tag  string
	size int64
}

func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.Context(), filepath.Join(t.TempDir(), "catalog.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// must panics on error; a panic fails the running test with a stack trace.
func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func wantErr(t *testing.T, err, target error) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("err = %v, want %v", err, target)
	}
}

func syncSlots(t *testing.T, s *Store, tags ...string) {
	t.Helper()
	var d []DiscoveredTape
	for i, tag := range tags {
		d = append(d, DiscoveredTape{VolumeTag: tag, MediaType: "L6", CapacityBytes: 10_000, LocationType: LocationSlot, LocationAddress: i + 1})
	}
	check(t, s.SyncDiscoveredTapes(t.Context(), d))
}

// setupPool creates a pool and assigns the given (already synced) tapes.
func setupPool(t *testing.T, s *Store, name string, tags ...string) Pool {
	t.Helper()
	ctx := t.Context()
	p := must(s.CreatePool(ctx, PoolInput{Name: name, Compression: true}))
	if len(tags) > 0 {
		must(s.AssignTapesToPool(ctx, p.ID, tags))
	}
	return p
}

// archive stores a file whose fragments are written in order at each tape's
// next file number.
func archive(t *testing.T, s *Store, poolID, key string, created time.Time, frags ...frag) FileRecord {
	t.Helper()
	ctx := t.Context()
	var size int64
	for _, f := range frags {
		size += f.size
	}
	f := must(s.CreateFile(ctx, FileRecord{PoolID: poolID, ObjectKey: key, SizeBytes: size, CreatedAt: created}))
	check(t, s.SetFileStatus(ctx, f.ID, FileStatusArchiving))
	var off int64
	for i, fr := range frags {
		tape := must(s.GetTape(ctx, fr.tag))
		must(s.AddFragment(ctx, FileFragment{FileID: f.ID, FragmentIndex: i, VolumeTag: fr.tag,
			TapeFileNumber: tape.NextFileNumber, FragmentOffset: off, SizeBytes: fr.size}))
		off += fr.size
	}
	check(t, s.SetFileStatus(ctx, f.ID, FileStatusStored))
	return must(s.GetFile(ctx, f.ID))
}

func ids(files []FileRecord) []string {
	out := []string{}
	for _, f := range files {
		out = append(out, f.ID)
	}
	slices.Sort(out)
	return out
}

func sortedIDs(v ...string) []string {
	slices.Sort(v)
	return v
}

func TestOpenAppliesPragmas(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	var mode string
	var fk, timeout int
	check(t, s.db.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode))
	check(t, s.db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk))
	check(t, s.db.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&timeout))
	if mode != "wal" || fk != 1 || timeout != 5000 {
		t.Fatalf("journal_mode=%s foreign_keys=%d busy_timeout=%d", mode, fk, timeout)
	}
	// Force connection recycling; DSN _pragma parameters must persist on the new conn.
	s.db.SetConnMaxIdleTime(time.Nanosecond)
	time.Sleep(2 * time.Millisecond)
	check(t, s.db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk))
	check(t, s.db.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&timeout))
	if fk != 1 || timeout != 5000 {
		t.Fatalf("after recycle foreign_keys=%d busy_timeout=%d", fk, timeout)
	}
}

func TestPoolLifecycle(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	syncSlots(t, s, "AAA001L6")
	p := setupPool(t, s, "vm-backups", "AAA001L6")
	_, err := s.CreatePool(ctx, PoolInput{Name: "vm-backups"})
	wantErr(t, err, ErrConflict)
	_, err = s.CreatePool(ctx, PoolInput{Name: "bad name/"})
	wantErr(t, err, ErrInvalid)

	byName := must(s.GetPool(ctx, "vm-backups"))
	if byName.ID != p.ID || byName.TapeCount != 1 || byName.TotalCapacityBytes != 10_000 || !byName.Compression {
		t.Fatalf("pool = %+v", byName)
	}
	desc, off := "nightly", false
	upd := must(s.UpdatePool(ctx, p.ID, PoolUpdate{Description: &desc, Compression: &off}))
	if upd.Description != "nightly" || upd.Compression {
		t.Fatalf("updated = %+v", upd)
	}
	if pools := must(s.ListPools(ctx)); len(pools) != 1 {
		t.Fatalf("pools = %d", len(pools))
	}
	_, err = s.GetPool(ctx, "missing")
	wantErr(t, err, ErrNotFound)

	f := archive(t, s, p.ID, "a.bin", t0, frag{"AAA001L6", 100})
	_, err = s.DeletePool(ctx, p.ID)
	wantErr(t, err, ErrConflict)
	check(t, s.SoftDeleteFile(ctx, p.ID, f.ID))

	// Active (queued/running) tasks for the pool also block deletion.
	queuedTask := must(s.CreateTask(ctx, Task{Type: TaskTypeReorganizePool, PoolID: p.ID}))
	_, err = s.DeletePool(ctx, p.ID)
	wantErr(t, err, ErrConflict)
	must(s.UpdateTask(ctx, queuedTask.ID, func(tk *Task) error {
		tk.Status = TaskStatusRunning
		return nil
	}))
	_, err = s.DeletePool(ctx, p.ID)
	wantErr(t, err, ErrConflict)
	must(s.UpdateTask(ctx, queuedTask.ID, func(tk *Task) error {
		tk.Status = TaskStatusCancelled
		return nil
	}))

	_, err = s.DeletePool(ctx, p.ID)
	check(t, err)
	var folderRows int
	check(t, s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM folder_stats WHERE pool_id = ?`, p.ID).Scan(&folderRows))
	if folderRows != 0 {
		t.Fatalf("folder_stats rows after DeletePool = %d, want 0", folderRows)
	}
	tape := must(s.GetTape(ctx, "AAA001L6"))
	if tape.PoolID != "" || tape.Status != TapeStatusBlank || tape.UsedBytes != 0 {
		t.Fatalf("tape after pool delete = %+v", tape)
	}
	_, err = s.GetFile(ctx, f.ID)
	wantErr(t, err, ErrNotFound)
}

func TestAssignTapesAppendAndReorder(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	syncSlots(t, s, "AAA001L6", "AAA002L6", "AAA003L6", "CLNU00L1", "", "BBB001L6")
	if all := must(s.ListTapes(ctx)); len(all) != 4 {
		t.Fatalf("cleaning/unlabeled tapes must not be cataloged, got %d", len(all))
	}
	p := setupPool(t, s, "cctv", "AAA002L6", "AAA001L6")
	tapes := must(s.AssignTapesToPool(ctx, p.ID, []string{"AAA003L6", "AAA001L6"}))
	got := []string{}
	for _, tp := range tapes {
		got = append(got, tp.VolumeTag)
	}
	if want := []string{"AAA002L6", "AAA001L6", "AAA003L6"}; !slices.Equal(got, want) || tapes[2].PoolSeq != 3 {
		t.Fatalf("order = %v (seq %d), want %v", got, tapes[2].PoolSeq, want)
	}

	other := setupPool(t, s, "other")
	tests := []struct {
		name string
		tags []string
		want error
	}{
		{"cleaning", []string{"CLNU00L1"}, ErrInvalid},
		{"unlabeled", []string{" "}, ErrInvalid},
		{"unknown", []string{"ZZZ999L6"}, ErrNotFound},
		{"foreign pool", []string{"AAA001L6"}, ErrConflict},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := s.AssignTapesToPool(ctx, other.ID, tt.tags)
			wantErr(t, err, tt.want)
		})
	}

	check(t, s.ReorderPoolTapes(ctx, p.ID, []string{"AAA003L6", "AAA002L6", "AAA001L6"}))
	tapes = must(s.ListPoolTapes(ctx, p.ID))
	if tapes[0].VolumeTag != "AAA003L6" || tapes[0].PoolSeq != 1 || tapes[2].PoolSeq != 3 {
		t.Fatalf("reordered = %+v", tapes)
	}
	wantErr(t, s.ReorderPoolTapes(ctx, p.ID, []string{"AAA003L6", "AAA002L6"}), ErrInvalid)
	wantErr(t, s.ReorderPoolTapes(ctx, p.ID, []string{"AAA003L6", "AAA003L6", "AAA001L6"}), ErrInvalid)
}

func TestSyncOfflineAndDamagedAvailability(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	syncSlots(t, s, "AAA001L6", "AAA002L6")
	p := setupPool(t, s, "vm", "AAA001L6", "AAA002L6")
	f := archive(t, s, p.ID, "vm-101.vma", t0, frag{"AAA001L6", 300}, frag{"AAA002L6", 200})
	if !f.Available || f.FragmentCount != 2 || !slices.Equal(f.VolumeTags, []string{"AAA001L6", "AAA002L6"}) {
		t.Fatalf("file = %+v", f)
	}

	syncSlots(t, s, "AAA001L6") // AAA002L6 removed from the library
	tape := must(s.GetTape(ctx, "AAA002L6"))
	if tape.Status != TapeStatusOffline || tape.StoredStatus != TapeStatusWritable || tape.Available ||
		tape.PoolID != p.ID || tape.PoolSeq != 2 || tape.UsedBytes != 200+FragmentOverheadBytes || tape.LiveBytes != 200 {
		t.Fatalf("offline tape = %+v", tape)
	}
	f = must(s.GetFile(ctx, f.ID))
	if f.Available || f.UnavailableReason != ReasonMissingTape || !slices.Equal(f.MissingVolumes, []string{"AAA002L6"}) {
		t.Fatalf("file with missing tape = %+v", f)
	}

	check(t, s.SyncDiscoveredTapes(ctx, []DiscoveredTape{
		{VolumeTag: "AAA001L6", LocationType: LocationSlot, LocationAddress: 1},
		{VolumeTag: "AAA002L6", LocationType: LocationDrive, LocationAddress: 0},
	}))
	if f = must(s.GetFile(ctx, f.ID)); !f.Available || len(f.MissingVolumes) != 0 {
		t.Fatalf("file after tape returned = %+v", f)
	}
	if tape = must(s.GetTape(ctx, "AAA002L6")); tape.LocationType != LocationDrive || tape.Status != TapeStatusWritable {
		t.Fatalf("returned tape = %+v", tape)
	}

	check(t, s.SetTapeStatus(ctx, "AAA001L6", TapeStatusDamaged))
	f = must(s.GetFile(ctx, f.ID))
	if f.Available || f.UnavailableReason != ReasonDamagedTape || !slices.Equal(f.MissingVolumes, []string{"AAA001L6"}) {
		t.Fatalf("file with damaged tape = %+v", f)
	}
	check(t, s.SetTapeStatus(ctx, "AAA001L6", TapeStatusFull))
	if f = must(s.GetFile(ctx, f.ID)); !f.Available {
		t.Fatalf("file after repair = %+v", f)
	}
	wantErr(t, s.SetTapeStatus(ctx, "AAA001L6", "lost"), ErrInvalid)
	wantErr(t, s.SetTapeStatus(ctx, "NOPE01L6", TapeStatusFull), ErrNotFound)
	wantErr(t, s.SetTapeStatus(ctx, "AAA001L6", TapeStatusBlank), ErrConflict)
}

func TestAddFragmentCounters(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	syncSlots(t, s, "AAA001L6", "BBB001L6")
	p := setupPool(t, s, "vm", "AAA001L6")
	f := must(s.CreateFile(ctx, FileRecord{PoolID: "vm", ObjectKey: "/x//y.bin", SizeBytes: 500}))
	if f.ObjectKey != "x/y.bin" || f.Status != FileStatusStaging || f.Available || f.UnavailableReason != ReasonNotStored {
		t.Fatalf("created = %+v", f)
	}
	check(t, s.SetFileStatus(ctx, f.ID, FileStatusArchiving))
	fr := must(s.AddFragment(ctx, FileFragment{FileID: f.ID, VolumeTag: "AAA001L6", TapeFileNumber: 0, SizeBytes: 500}))
	if fr.ID == 0 {
		t.Fatal("fragment id not assigned")
	}
	tape := must(s.GetTape(ctx, "AAA001L6"))
	if tape.UsedBytes != 500+FragmentOverheadBytes || tape.LiveBytes != 500 || tape.NextFileNumber != 1 || tape.Status != TapeStatusWritable {
		t.Fatalf("tape = %+v", tape)
	}
	_, err := s.AddFragment(ctx, FileFragment{FileID: f.ID, VolumeTag: "BBB001L6", FragmentOffset: 500})
	wantErr(t, err, ErrConflict)
	_, err = s.AddFragment(ctx, FileFragment{FileID: f.ID, VolumeTag: "AAA001L6", FragmentOffset: -1})
	wantErr(t, err, ErrInvalid)

	check(t, s.SetFileStatus(ctx, f.ID, FileStatusFailed))
	if tape = must(s.GetTape(ctx, "AAA001L6")); tape.LiveBytes != 0 || tape.DeadBytes != 500+FragmentOverheadBytes {
		t.Fatalf("tape after failure = %+v", tape)
	}
	wantErr(t, s.SetFileStatus(ctx, f.ID, FileStatusDeleted), ErrInvalid)
	wantErr(t, s.SetFileStatus(ctx, "missing", FileStatusFailed), ErrNotFound)
	if pool := must(s.GetPool(ctx, p.ID)); pool.FileCount != 0 || pool.DeadBytes != 500+FragmentOverheadBytes {
		t.Fatalf("pool = %+v", pool)
	}
}

func TestNormalizeObjectKey(t *testing.T) {
	tests := []struct {
		in, want string
		err      bool
	}{
		{"/pve//node1/vm.vma", "pve/node1/vm.vma", false},
		{"a", "a", false},
		{"", "", true},
		{"/", "", true},
		{"a/", "", true},
		{"a/../b", "", true},
		{"./a", "", true},
		{"a\x00b", "", true},
	}
	for _, tt := range tests {
		got, err := NormalizeObjectKey(tt.in)
		if (err != nil) != tt.err || got != tt.want {
			t.Errorf("NormalizeObjectKey(%q) = %q, %v", tt.in, got, err)
		}
	}
}

func TestListPoolFilesPseudoFolders(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	syncSlots(t, s, "AAA001L6")
	p := setupPool(t, s, "vm", "AAA001L6")
	for i, key := range []string{"/pve//node1/vm-101.vma", "pve/node1/vm-102.vma", "pve/node2/a.log", "pve/top.txt", "root.txt", "pve/old.txt"} {
		archive(t, s, p.ID, key, t0.Add(time.Duration(i)*time.Hour), frag{"AAA001L6", 10})
	}
	old := must(s.ListPoolFiles(ctx, FileListParams{PoolID: p.ID, Query: "old.txt"}))
	check(t, s.SoftDeleteFile(ctx, p.ID, old.Files[0].ID))

	tests := []struct {
		name    string
		params  FileListParams
		folders []string
		files   []string
		total   int
	}{
		{"root", FileListParams{Delimiter: "/"}, []string{"pve/"}, []string{"root.txt"}, 1},
		{"pve", FileListParams{Prefix: "/pve", Delimiter: "/"}, []string{"pve/node1/", "pve/node2/"}, []string{"pve/top.txt"}, 1},
		{"pve with deleted", FileListParams{Prefix: "pve/", Delimiter: "/", IncludeDeleted: true}, []string{"pve/node1/", "pve/node2/"}, []string{"pve/old.txt", "pve/top.txt"}, 2},
		{"query recursive", FileListParams{Query: "VM-", Delimiter: "/"}, nil, []string{"pve/node1/vm-101.vma", "pve/node1/vm-102.vma"}, 2},
		{"recursive prefix", FileListParams{Prefix: "pve/node1"}, nil, []string{"pve/node1/vm-101.vma", "pve/node1/vm-102.vma"}, 2},
		{"paged", FileListParams{Prefix: "pve", Limit: 1, Offset: 1}, nil, []string{"pve/node1/vm-102.vma"}, 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.params.PoolID = "vm"
			res := must(s.ListPoolFiles(ctx, tt.params))
			var folders, files []string
			for _, f := range res.Folders {
				folders = append(folders, f.Prefix)
			}
			for _, f := range res.Files {
				files = append(files, f.ObjectKey)
			}
			if !slices.Equal(folders, tt.folders) || !slices.Equal(files, tt.files) || res.Total != tt.total {
				t.Fatalf("folders=%v files=%v total=%d", folders, files, res.Total)
			}
		})
	}
	root := must(s.ListPoolFiles(ctx, FileListParams{PoolID: p.ID, Delimiter: "/"}))
	if f := root.Folders[0]; f.Name != "pve" || f.FileCount != 4 || f.TotalBytes != 40 {
		t.Fatalf("folder entry = %+v", f)
	}
	_, err := s.ListPoolFiles(ctx, FileListParams{PoolID: p.ID, Delimiter: "|"})
	wantErr(t, err, ErrInvalid)
	_, err = s.ListPoolFiles(ctx, FileListParams{PoolID: p.ID, Prefix: "../etc"})
	wantErr(t, err, ErrInvalid)
}

func TestSoftDeleteKeepsTapeCounters(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	syncSlots(t, s, "AAA001L6")
	p := setupPool(t, s, "vm", "AAA001L6")
	a := archive(t, s, p.ID, "dir/a", t0, frag{"AAA001L6", 100})
	archive(t, s, p.ID, "dir/sub/b", t0, frag{"AAA001L6", 50})
	c := archive(t, s, p.ID, "c", t0, frag{"AAA001L6", 25})
	before := must(s.GetTape(ctx, "AAA001L6"))

	check(t, s.SoftDeleteFile(ctx, p.ID, a.ID))
	check(t, s.SoftDeleteFile(ctx, p.ID, a.ID)) // idempotent
	a = must(s.GetFile(ctx, a.ID))
	if a.Status != FileStatusDeleted || a.DeletedAt == nil || a.Available {
		t.Fatalf("deleted file = %+v", a)
	}
	n := must(s.SoftDeletePrefix(ctx, "vm", "/dir/"))
	if n != 1 {
		t.Fatalf("prefix deleted %d", n)
	}
	after := must(s.GetTape(ctx, "AAA001L6"))
	if after.LiveBytes != 25 || after.UsedBytes != before.UsedBytes || after.NextFileNumber != before.NextFileNumber {
		t.Fatalf("before=%+v after=%+v", before, after)
	}
	_, err := s.SoftDeletePrefix(ctx, p.ID, "/")
	wantErr(t, err, ErrInvalid)

	other := setupPool(t, s, "other")
	wantErr(t, s.SoftDeleteFile(ctx, other.ID, c.ID), ErrNotFound)
	staging := must(s.CreateFile(ctx, FileRecord{PoolID: p.ID, ObjectKey: "up.bin"}))
	wantErr(t, s.SoftDeleteFile(ctx, p.ID, staging.ID), ErrConflict)
}

func TestDuplicateActiveObjectKeyRejectedUntilDeleted(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	syncSlots(t, s, "AAA001L6")
	p := setupPool(t, s, "vm", "AAA001L6")
	first := archive(t, s, p.ID, "same.bin", t0, frag{"AAA001L6", 10})
	if ok := must(s.HasActiveFile(ctx, p.ID, "/same.bin")); !ok {
		t.Fatal("expected HasActiveFile to be true for stored file")
	}
	// Duplicate active key must fail with ErrConflict (not supersede).
	_, err := s.CreateFile(ctx, FileRecord{PoolID: p.ID, ObjectKey: "same.bin", SizeBytes: 20})
	wantErr(t, err, ErrConflict)
	if f := must(s.GetFile(ctx, first.ID)); f.Status != FileStatusStored {
		t.Fatalf("first status = %s, want stored", f.Status)
	}
	// Explicit soft-delete allows re-uploading the same key cleanly.
	check(t, s.SoftDeleteFile(ctx, p.ID, first.ID))
	if ok := must(s.HasActiveFile(ctx, p.ID, "same.bin")); ok {
		t.Fatal("expected HasActiveFile to be false after soft delete")
	}
	second := archive(t, s, p.ID, "same.bin", t0.Add(time.Hour), frag{"AAA001L6", 20})
	if second.Status != FileStatusStored || must(s.GetTape(ctx, "AAA001L6")).LiveBytes != 20 {
		t.Fatalf("second = %+v", second)
	}
	// Failed files also do not block re-upload, while staging files DO block.
	failed := must(s.CreateFile(ctx, FileRecord{PoolID: p.ID, ObjectKey: "retry.bin", SizeBytes: 15}))
	_, err = s.CreateFile(ctx, FileRecord{PoolID: p.ID, ObjectKey: "retry.bin", SizeBytes: 15})
	wantErr(t, err, ErrConflict)
	check(t, s.SetFileStatus(ctx, failed.ID, FileStatusFailed))
	retried := must(s.CreateFile(ctx, FileRecord{PoolID: p.ID, ObjectKey: "retry.bin", SizeBytes: 15}))
	if retried.Status != FileStatusStaging {
		t.Fatalf("retried = %+v", retried)
	}
}

func TestSoftDeleteBatch(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	syncSlots(t, s, "AAA001L6")
	p := setupPool(t, s, "vm", "AAA001L6")
	other := setupPool(t, s, "other")

	a := archive(t, s, p.ID, "dir/a.bin", t0, frag{"AAA001L6", 100})
	b := archive(t, s, p.ID, "dir/sub/b.bin", t0, frag{"AAA001L6", 50})
	c := archive(t, s, p.ID, "top.bin", t0, frag{"AAA001L6", 25})
	keep := archive(t, s, p.ID, "keep.bin", t0, frag{"AAA001L6", 10})
	staging := must(s.CreateFile(ctx, FileRecord{PoolID: p.ID, ObjectKey: "inflight.bin", SizeBytes: 5}))

	// Empty / invalid requests fail with ErrInvalid.
	_, err := s.SoftDeleteBatch(ctx, p.ID, nil, nil)
	wantErr(t, err, ErrInvalid)
	_, err = s.SoftDeleteBatch(ctx, p.ID, nil, []string{"/"})
	wantErr(t, err, ErrInvalid)
	_, err = s.SoftDeleteBatch(ctx, p.ID, []string{""}, nil)
	wantErr(t, err, ErrInvalid)

	// In-flight staging file rejects the entire batch atomically (no partial delete).
	_, err = s.SoftDeleteBatch(ctx, p.ID, []string{c.ID, staging.ID}, []string{"dir/"})
	wantErr(t, err, ErrConflict)
	if got := must(s.GetFile(ctx, c.ID)); got.Status != FileStatusStored {
		t.Fatalf("failed batch should roll back, c status = %s", got.Status)
	}

	// Foreign pool / missing file ID fails with ErrNotFound.
	_, err = s.SoftDeleteBatch(ctx, other.ID, []string{c.ID}, nil)
	wantErr(t, err, ErrNotFound)
	_, err = s.SoftDeleteBatch(ctx, p.ID, []string{"no-such-file"}, nil)
	wantErr(t, err, ErrNotFound)

	// Mixed explicit IDs + prefix with overlap (a is in both fileIDs and dir/) counts each file once.
	n := must(s.SoftDeleteBatch(ctx, p.ID, []string{a.ID, c.ID, c.ID}, []string{"/dir/", "dir"}))
	if n != 3 {
		t.Fatalf("deleted_count = %d, want 3", n)
	}
	for _, id := range []string{a.ID, b.ID, c.ID} {
		if got := must(s.GetFile(ctx, id)); got.Status != FileStatusDeleted {
			t.Fatalf("file %s status = %s, want deleted", id, got.Status)
		}
	}
	if got := must(s.GetFile(ctx, keep.ID)); got.Status != FileStatusStored {
		t.Fatalf("keep status = %s, want stored", got.Status)
	}
	if tp := must(s.GetTape(ctx, "AAA001L6")); tp.LiveBytes != 10 {
		t.Fatalf("live_bytes after batch delete = %d, want 10", tp.LiveBytes)
	}
}

func TestTapeImpactRemovalAndDeletion(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	syncSlots(t, s, "AAA001L6", "AAA002L6")
	p := setupPool(t, s, "vm", "AAA001L6", "AAA002L6")
	spanned := archive(t, s, p.ID, "spanned", t0, frag{"AAA001L6", 100}, frag{"AAA002L6", 60})
	onlyA := archive(t, s, p.ID, "only-a", t0, frag{"AAA001L6", 10})
	onlyB := archive(t, s, p.ID, "only-b", t0, frag{"AAA002L6", 30})
	deadA := archive(t, s, p.ID, "dead-a", t0, frag{"AAA001L6", 5})
	check(t, s.SoftDeleteFile(ctx, p.ID, deadA.ID))
	usedB := must(s.GetTape(ctx, "AAA002L6")).UsedBytes

	impact := must(s.PreviewTapeImpact(ctx, "AAA001L6"))
	if got, want := ids(impact), sortedIDs(spanned.ID, onlyA.ID); !slices.Equal(got, want) {
		t.Fatalf("impact = %v, want %v", got, want)
	}
	_, err := s.PreviewTapeImpact(ctx, "NOPE01L6")
	wantErr(t, err, ErrNotFound)
	other := setupPool(t, s, "other")
	_, err = s.RemoveTapeFromPoolConfirmed(ctx, other.ID, "AAA001L6")
	wantErr(t, err, ErrNotFound)

	removed := must(s.RemoveTapeFromPoolConfirmed(ctx, p.ID, "AAA001L6"))
	if !slices.Equal(ids(removed), ids(impact)) {
		t.Fatalf("removed = %v", ids(removed))
	}
	for _, id := range []string{spanned.ID, onlyA.ID, deadA.ID} {
		_, err := s.GetFile(ctx, id)
		wantErr(t, err, ErrNotFound)
	}
	b := must(s.GetTape(ctx, "AAA002L6"))
	if b.LiveBytes != 30 || b.UsedBytes != usedB || b.NextFileNumber != 2 {
		t.Fatalf("sibling tape = %+v", b)
	}
	a := must(s.GetTape(ctx, "AAA001L6"))
	if a.PoolID != "" || a.PoolSeq != 0 || a.Status != TapeStatusBlank || a.UsedBytes != 0 {
		t.Fatalf("removed tape = %+v", a)
	}

	deleted := must(s.DeleteTapeConfirmed(ctx, "AAA002L6"))
	if !slices.Equal(ids(deleted), []string{onlyB.ID}) {
		t.Fatalf("deleted = %v", ids(deleted))
	}
	_, err = s.GetTape(ctx, "AAA002L6")
	wantErr(t, err, ErrNotFound)
	_, err = s.DeleteTapeConfirmed(ctx, "AAA002L6")
	wantErr(t, err, ErrNotFound)
}

func TestEvictOldestFilesUntilTapeEmpty(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	syncSlots(t, s, "AAA001L6", "AAA002L6", "AAA003L6")
	p := setupPool(t, s, "cctv", "AAA001L6", "AAA002L6", "AAA003L6")

	_, _, err := s.EvictOldestFilesUntilTapeEmpty(ctx, p.ID)
	wantErr(t, err, ErrNoEvictableTape)

	f1 := archive(t, s, p.ID, "cam/1", t0, frag{"AAA001L6", 100})
	f2 := archive(t, s, p.ID, "cam/2", t0.Add(time.Hour), frag{"AAA001L6", 100}, frag{"AAA002L6", 50})
	f3 := archive(t, s, p.ID, "cam/3", t0.Add(2*time.Hour), frag{"AAA002L6", 100})
	check(t, s.SetTapeStatus(ctx, "AAA001L6", TapeStatusFull))
	check(t, s.SetTapeStatus(ctx, "AAA002L6", TapeStatusFull))

	tape, evicted, err := s.EvictOldestFilesUntilTapeEmpty(ctx, p.ID)
	check(t, err)
	if tape.VolumeTag != "AAA001L6" || tape.Status != TapeStatusBlank || tape.UsedBytes != 0 || tape.NextFileNumber != 0 || tape.PoolSeq != 4 {
		t.Fatalf("reset tape = %+v", tape)
	}
	if got := ids(evicted); !slices.Equal(got, sortedIDs(f1.ID, f2.ID)) || evicted[0].Status != FileStatusEvicted {
		t.Fatalf("evicted = %v", got)
	}
	_, err = s.GetFile(ctx, f1.ID) // purged: its only fragment was on the reset tape
	wantErr(t, err, ErrNotFound)
	if f := must(s.GetFile(ctx, f2.ID)); f.Status != FileStatusEvicted || !slices.Equal(f.VolumeTags, []string{"AAA002L6"}) {
		t.Fatalf("spanned evicted file = %+v", f)
	}
	if f := must(s.GetFile(ctx, f3.ID)); f.Status != FileStatusStored {
		t.Fatalf("f3 = %+v", f)
	}
	if b := must(s.GetTape(ctx, "AAA002L6")); b.LiveBytes != 100 {
		t.Fatalf("sibling live = %d", b.LiveBytes)
	}
}

func TestEvictSkipsTapesWithInFlightArchives(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	syncSlots(t, s, "AAA001L6")
	p := setupPool(t, s, "cctv", "AAA001L6")
	old := archive(t, s, p.ID, "old", t0, frag{"AAA001L6", 10})
	f := must(s.CreateFile(ctx, FileRecord{PoolID: p.ID, ObjectKey: "inflight", SizeBytes: 20}))
	check(t, s.SetFileStatus(ctx, f.ID, FileStatusArchiving))
	must(s.AddFragment(ctx, FileFragment{FileID: f.ID, VolumeTag: "AAA001L6", TapeFileNumber: 1, SizeBytes: 20}))
	check(t, s.SetTapeStatus(ctx, "AAA001L6", TapeStatusFull))
	_, _, err := s.EvictOldestFilesUntilTapeEmpty(ctx, p.ID)
	wantErr(t, err, ErrNoEvictableTape)
	if got := must(s.GetFile(ctx, old.ID)); got.Status != FileStatusStored {
		t.Fatalf("failed eviction must roll back, status = %s", got.Status)
	}
}

func TestResetBlankAndPurgeDeadRecords(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	syncSlots(t, s, "AAA001L6", "AAA002L6")
	p := setupPool(t, s, "vm", "AAA001L6", "AAA002L6")
	f := archive(t, s, p.ID, "span", t0, frag{"AAA001L6", 10}, frag{"AAA002L6", 10})
	wantErr(t, s.ResetTapeBlankInCatalog(ctx, "AAA001L6", true), ErrConflict)
	check(t, s.SoftDeleteFile(ctx, p.ID, f.ID))

	if n := must(s.PurgeDeadRecordsOnTape(ctx, "AAA001L6")); n != 1 {
		t.Fatalf("purged %d", n)
	}
	if got := must(s.GetFile(ctx, f.ID)); got.FragmentCount != 1 {
		t.Fatalf("file after purge = %+v", got)
	}
	if a := must(s.GetTape(ctx, "AAA001L6")); a.UsedBytes != 10+FragmentOverheadBytes {
		t.Fatalf("purge must not touch counters: %+v", a)
	}
	check(t, s.ResetTapeBlankInCatalog(ctx, "AAA002L6", true))
	_, err := s.GetFile(ctx, f.ID)
	wantErr(t, err, ErrNotFound)
	b := must(s.GetTape(ctx, "AAA002L6"))
	if b.Status != TapeStatusBlank || b.UsedBytes != 0 || b.PoolSeq != 3 {
		t.Fatalf("reset tape = %+v", b)
	}
	check(t, s.SetTapeStatus(ctx, "AAA001L6", TapeStatusBlank))
	if a := must(s.GetTape(ctx, "AAA001L6")); a.Status != TapeStatusBlank || a.PoolSeq != 1 {
		t.Fatalf("blank via status = %+v", a)
	}
	_, err = s.PurgeDeadRecordsOnTape(ctx, "NOPE01L6")
	wantErr(t, err, ErrNotFound)
}

func TestRelocateFragmentAndStageForRewrite(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	syncSlots(t, s, "AAA001L6", "AAA002L6", "AAA003L6")
	p := setupPool(t, s, "vm", "AAA001L6", "AAA002L6", "AAA003L6")
	f := archive(t, s, p.ID, "big", t0, frag{"AAA001L6", 100}, frag{"AAA002L6", 50})
	other := archive(t, s, p.ID, "other", t0, frag{"AAA002L6", 7})
	usedA := must(s.GetTape(ctx, "AAA001L6")).UsedBytes

	live := must(s.ListLiveFragmentsOnTape(ctx, "AAA002L6"))
	if len(live) != 2 || live[0].File.ID != f.ID || live[1].File.ID != other.ID || live[0].Fragment.TapeFileNumber != 0 {
		t.Fatalf("live fragments = %+v", live)
	}

	fragA := f.Fragments[0].ID
	wantErr(t, s.RelocateFragment(ctx, fragA, []FragmentPlacement{{VolumeTag: "AAA003L6", SizeBytes: 99}}), ErrInvalid)
	wantErr(t, s.RelocateFragment(ctx, fragA, nil), ErrInvalid)
	wantErr(t, s.RelocateFragment(ctx, 9999, []FragmentPlacement{{VolumeTag: "AAA003L6", SizeBytes: 100}}), ErrNotFound)
	check(t, s.RelocateFragment(ctx, fragA, []FragmentPlacement{
		{VolumeTag: "AAA003L6", TapeFileNumber: 0, SizeBytes: 60},
		{VolumeTag: "AAA002L6", TapeFileNumber: 2, SizeBytes: 40},
	}))
	f = must(s.GetFile(ctx, f.ID))
	type placed struct {
		tag       string
		off, size int64
		idx, tfn  int
	}
	var got []placed
	for _, fr := range f.Fragments {
		got = append(got, placed{fr.VolumeTag, fr.FragmentOffset, fr.SizeBytes, fr.FragmentIndex, fr.TapeFileNumber})
	}
	want := []placed{{"AAA003L6", 0, 60, 0, 0}, {"AAA002L6", 60, 40, 0, 2}, {"AAA002L6", 100, 50, 1, 0}}
	if !slices.Equal(got, want) || !f.Available {
		t.Fatalf("fragments = %+v (available %v)", got, f.Available)
	}
	a := must(s.GetTape(ctx, "AAA001L6"))
	b := must(s.GetTape(ctx, "AAA002L6"))
	c := must(s.GetTape(ctx, "AAA003L6"))
	if a.LiveBytes != 0 || a.UsedBytes != usedA || b.LiveBytes != 97 || b.NextFileNumber != 3 || c.LiveBytes != 60 || c.Status != TapeStatusWritable {
		t.Fatalf("a=%+v b=%+v c=%+v", a, b, c)
	}

	check(t, s.StageTapeForRewrite(ctx, "AAA002L6"))
	b = must(s.GetTape(ctx, "AAA002L6"))
	if b.Status != TapeStatusBlank || b.UsedBytes != 0 || b.NextFileNumber != 0 || b.LiveBytes != 97 {
		t.Fatalf("staged tape = %+v", b)
	}
	for i, lf := range must(s.ListLiveFragmentsOnTape(ctx, "AAA002L6")) {
		check(t, s.RelocateFragment(ctx, lf.Fragment.ID, []FragmentPlacement{{VolumeTag: "AAA002L6", TapeFileNumber: i, SizeBytes: lf.Fragment.SizeBytes}}))
	}
	b = must(s.GetTape(ctx, "AAA002L6"))
	if b.LiveBytes != 97 || b.NextFileNumber != 3 || b.UsedBytes != 97+3*FragmentOverheadBytes || b.Status != TapeStatusWritable {
		t.Fatalf("rewritten tape = %+v", b)
	}
	wantErr(t, s.StageTapeForRewrite(ctx, "NOPE01L6"), ErrNotFound)
}

func TestUpsertScannedFragmentRebuildsCatalog(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	syncSlots(t, s, "AAA001L6", "AAA002L6")
	base := ScannedFragment{PoolName: "vm-backups", FileID: "f-1", ObjectKey: "pve/vm-101.vma", ContentType: "application/zstd",
		TotalFileSize: 150, FileSHA256: "abc", Compression: true, CreatedAt: t0}
	first := base
	first.VolumeTag, first.TapeFileNumber, first.SizeBytes = "AAA001L6", 0, 100
	check(t, s.UpsertScannedFragment(ctx, first))
	check(t, s.UpsertScannedFragment(ctx, first)) // idempotent
	check(t, s.FinishTapeScan(ctx, "AAA001L6", 1, 100+FragmentOverheadBytes))

	pool := must(s.GetPool(ctx, "vm-backups"))
	if !pool.Compression || pool.TapeCount != 1 {
		t.Fatalf("pool = %+v", pool)
	}
	f := must(s.GetFile(ctx, "f-1"))
	if f.Status != FileStatusStored || f.Available || f.UnavailableReason != ReasonMissingFragments || !f.CreatedAt.Equal(t0) {
		t.Fatalf("partial file = %+v", f)
	}
	tape := must(s.GetTape(ctx, "AAA001L6"))
	if tape.PoolSeq != 1 || tape.Status != TapeStatusWritable || tape.LiveBytes != 100 || tape.NextFileNumber != 1 {
		t.Fatalf("scanned tape = %+v", tape)
	}

	second := base
	second.VolumeTag, second.FragmentIndex, second.FragmentOffset, second.SizeBytes = "AAA002L6", 1, 100, 50
	check(t, s.UpsertScannedFragment(ctx, second))
	check(t, s.FinishTapeScan(ctx, "AAA002L6", 0, 0))
	if f = must(s.GetFile(ctx, "f-1")); !f.Available || f.FragmentCount != 2 {
		t.Fatalf("complete file = %+v", f)
	}
	if tp := must(s.GetTape(ctx, "AAA002L6")); tp.PoolSeq != 2 || tp.Status != TapeStatusBlank {
		t.Fatalf("second tape = %+v", tp)
	}

	setupPool(t, s, "other")
	foreign := base
	foreign.PoolName, foreign.VolumeTag, foreign.SizeBytes = "other", "AAA001L6", 10
	err := s.UpsertScannedFragment(ctx, foreign)
	wantErr(t, err, ErrConflict)
	if !strings.Contains(err.Error(), `"vm-backups"`) {
		t.Fatalf("foreign scan err = %q, want pool name \"vm-backups\"", err)
	}
	wantErr(t, s.UpsertScannedFragment(ctx, ScannedFragment{VolumeTag: "CLN001L1", FileID: "x"}), ErrInvalid)
	wantErr(t, s.FinishTapeScan(ctx, "NOPE01L6", 0, 0), ErrNotFound)
}

func TestPoolTapeOldestLiveAndLiveFragments(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	syncSlots(t, s, "AAA001L6", "AAA002L6", "AAA003L6")
	p := setupPool(t, s, "vm", "AAA001L6", "AAA002L6", "AAA003L6")

	oldestA := t0.Add(time.Hour)
	newerA := t0.Add(3 * time.Hour)
	oldestB := t0.Add(2 * time.Hour)

	deletedOld := archive(t, s, p.ID, "deleted.bin", t0, frag{"AAA001L6", 50})
	check(t, s.SoftDeleteFile(ctx, p.ID, deletedOld.ID))
	archive(t, s, p.ID, "first.bin", oldestA, frag{"AAA001L6", 100})
	archive(t, s, p.ID, "spanned.bin", newerA, frag{"AAA001L6", 80}, frag{"AAA002L6", 60})
	archive(t, s, p.ID, "second.bin", oldestB, frag{"AAA002L6", 40})

	tapes := must(s.ListPoolTapes(ctx, p.ID))
	if tapes[0].LiveFragments != 2 || tapes[1].LiveFragments != 2 || tapes[2].LiveFragments != 0 {
		t.Fatalf("LiveFragments = [%d, %d, %d], want [2, 2, 0]",
			tapes[0].LiveFragments, tapes[1].LiveFragments, tapes[2].LiveFragments)
	}
	oldest := must(s.PoolTapeOldestLive(ctx, p.ID))
	if len(oldest) != 2 || !oldest["AAA001L6"].Equal(oldestA) || !oldest["AAA002L6"].Equal(oldestB) {
		t.Fatalf("PoolTapeOldestLive = %v", oldest)
	}
}

func TestListQueuedTasksRestorePositions(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	syncSlots(t, s, "AAA001L6", "AAA002L6")
	p := setupPool(t, s, "vm", "AAA001L6", "AAA002L6")
	archive(t, s, p.ID, "first", t0, frag{"AAA001L6", 10})
	f := archive(t, s, p.ID, "next", t0, frag{"AAA001L6", 100})
	s.now = func() time.Time { return t0 }
	restore := must(s.CreateTask(ctx, Task{Type: TaskTypeRestore, PoolID: p.ID, FileID: f.ID}))
	s.now = func() time.Time { return t0.Add(time.Second) }
	missing := must(s.CreateTask(ctx, Task{Type: TaskTypeRestore, PoolID: p.ID, FileID: "missing"}))
	write := must(s.CreateTask(ctx, Task{Type: TaskTypeArchive, PoolID: p.ID, FileID: f.ID}))
	want := []QueuedTask{
		{Task: restore, RestoreVolumeTag: "AAA001L6", RestoreFileNumber: 1},
		{Task: missing}, {Task: write},
	}
	if write.ID < missing.ID {
		want[1], want[2] = want[2], want[1]
	}
	if got := must(s.ListQueuedTasks(ctx)); !slices.Equal(got, want) {
		t.Fatalf("queued tasks = %+v, want %+v", got, want)
	}

	check(t, s.RelocateFragment(ctx, f.Fragments[0].ID, []FragmentPlacement{
		{VolumeTag: "AAA002L6", TapeFileNumber: 0, SizeBytes: 60},
		{VolumeTag: "AAA001L6", TapeFileNumber: 2, SizeBytes: 40},
	}))
	want[0] = QueuedTask{Task: restore, RestoreVolumeTag: "AAA002L6"}
	if got := must(s.ListQueuedTasks(ctx)); !slices.Equal(got, want) {
		t.Fatalf("queued tasks after split = %+v, want %+v", got, want)
	}
}

func TestListArchiveTapes(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	syncSlots(t, s, "AAA001L6", "AAA002L6", "AAA003L6", "AAA004L6", "AAA005L6", "AAA006L6", "BBB001L6", "FREE01L6")
	p := setupPool(t, s, "vm", "AAA003L6", "AAA002L6", "AAA001L6", "AAA004L6", "AAA005L6", "AAA006L6")
	other := must(s.CreatePool(ctx, PoolInput{Name: "other", VolumeTags: []string{"BBB001L6"}}))
	archive(t, s, p.ID, "first", t0, frag{"AAA001L6", 100})
	check(t, s.SetTapeStatus(ctx, "AAA004L6", TapeStatusDamaged))
	check(t, s.SetTapeStatus(ctx, "AAA005L6", TapeStatusFull))
	syncSlots(t, s, "AAA001L6", "AAA002L6", "AAA003L6", "AAA004L6", "AAA005L6", "BBB001L6", "FREE01L6")

	got := must(s.ListArchiveTapes(ctx))
	var tags []string
	for _, tp := range got {
		tags = append(tags, tp.VolumeTag)
	}
	if want := []string{"AAA001L6", "AAA003L6", "BBB001L6", "AAA002L6"}; !slices.Equal(tags, want) {
		t.Fatalf("archive candidates = %v, want %v", tags, want)
	}
	if a := got[0]; a.PoolID != p.ID || !a.Compression || a.Status != TapeStatusWritable ||
		a.MediaType != "L6" || a.CapacityBytes != 10_000 || a.UsedBytes != 100+FragmentOverheadBytes {
		t.Fatalf("writable candidate = %+v", a)
	}
	if b := got[2]; b.PoolID != other.ID || b.Compression || b.Status != TapeStatusBlank {
		t.Fatalf("blank candidate = %+v", b)
	}
}

func TestTasks(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	p := setupPool(t, s, "vm")
	_, err := s.CreateTask(ctx, Task{Type: "copy"})
	wantErr(t, err, ErrInvalid)

	archiveTask := must(s.CreateTask(ctx, Task{Type: TaskTypeArchive, PoolID: p.ID, ObjectKey: "a", TotalBytes: 10}))
	if archiveTask.Status != TaskStatusQueued || archiveTask.PoolName != "vm" || archiveTask.ID == "" {
		t.Fatalf("task = %+v", archiveTask)
	}
	running := must(s.UpdateTask(ctx, archiveTask.ID, func(t *Task) error {
		t.Status, t.Stage, t.ProgressBytes = TaskStatusRunning, "writing", 5
		return nil
	}))
	if running.StartedAt == nil || running.FinishedAt != nil || running.ProgressBytes != 5 {
		t.Fatalf("running = %+v", running)
	}

	restore := must(s.CreateTask(ctx, Task{Type: TaskTypeRestore, PoolID: "vm"}))
	expires := time.Now().Add(time.Hour)
	done := must(s.UpdateTask(ctx, restore.ID, func(t *Task) error {
		t.Status, t.StagingPath, t.DownloadExpiresAt = TaskStatusSucceeded, "/tmp/r.bin", &expires
		return nil
	}))
	if !done.DownloadReady || done.FinishedAt == nil {
		t.Fatalf("restore = %+v", done)
	}
	_, err = s.UpdateTask(ctx, restore.ID, func(t *Task) error { t.Status = "weird"; return nil })
	wantErr(t, err, ErrInvalid)
	_, err = s.UpdateTask(ctx, "missing", func(*Task) error { return nil })
	wantErr(t, err, ErrNotFound)

	if got := must(s.ListTasks(ctx, TaskFilter{Type: TaskTypeRestore})); len(got) != 1 || got[0].ID != restore.ID {
		t.Fatalf("filtered = %+v", got)
	}
	if got := must(s.ListTasks(ctx, TaskFilter{PoolID: p.ID, Limit: 1})); len(got) != 1 {
		t.Fatalf("limited = %d", len(got))
	}
	if n := must(s.FailInterruptedTasks(ctx)); n != 1 {
		t.Fatalf("interrupted = %d", n)
	}
	if got := must(s.GetTask(ctx, archiveTask.ID)); got.Status != TaskStatusFailed || got.ErrorMessage == "" {
		t.Fatalf("interrupted task = %+v", got)
	}
	if exp := must(s.ListExpiredDownloads(ctx, expires.Add(time.Second))); len(exp) != 1 || exp[0].StagingPath != "/tmp/r.bin" {
		t.Fatalf("expired = %+v", exp)
	}
	if exp := must(s.ListExpiredDownloads(ctx, time.Now())); len(exp) != 0 {
		t.Fatalf("not yet expired = %+v", exp)
	}
}

func TestAPIKeys(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	genStore := newStore(t)
	gen := must(genStore.EnsureBootstrapKey(ctx, ""))
	if len(gen) < 20 {
		t.Fatalf("generated key %q", gen)
	}
	if again := must(genStore.EnsureBootstrapKey(ctx, "")); again != "" {
		t.Fatalf("second bootstrap generated %q", again)
	}
	genAdmin := must(genStore.AuthenticateAPIKey(ctx, gen))
	if genAdmin.Name != "superadmin" || genAdmin.Role != RoleFullAccess {
		t.Fatalf("generated admin = %+v", genAdmin)
	}

	for range 2 { // registering a configured key is idempotent
		if g := must(s.EnsureBootstrapKey(ctx, "oct_dev_admin_key")); g != "" {
			t.Fatalf("configured bootstrap returned %q", g)
		}
	}
	admin := must(s.AuthenticateAPIKey(ctx, "oct_dev_admin_key"))
	if admin.Name != "superadmin" || admin.Role != RoleFullAccess || admin.LastUsedAt == nil || !admin.CanWrite("any") {
		t.Fatalf("admin = %+v", admin)
	}
	// Adding a second configured bootstrap key gets a unique name instead of colliding.
	if g := must(s.EnsureBootstrapKey(ctx, "oct_dev_admin_key_2")); g != "" {
		t.Fatalf("second configured bootstrap returned %q", g)
	}
	admin2 := must(s.AuthenticateAPIKey(ctx, "oct_dev_admin_key_2"))
	if admin2.Name != "superadmin-2" {
		t.Fatalf("second admin = %+v", admin2)
	}

	vm := setupPool(t, s, "vm")
	cctv := setupPool(t, s, "cctv")
	key, raw := must2(s.CreateAPIKey(ctx, "reader", RolePoolScoped, []APIKeyPermission{
		{PoolID: "vm", CanRead: true, CanWrite: true},
		{PoolID: cctv.ID, CanRead: true},
	}))
	if key.KeyPrefix != raw[:keyPrefixLen] || len(key.Permissions) != 2 {
		t.Fatalf("key = %+v", key)
	}
	authed := must(s.AuthenticateAPIKey(ctx, raw))
	if !authed.CanRead(vm.ID) || !authed.CanWrite(vm.ID) || !authed.CanRead(cctv.ID) || authed.CanWrite(cctv.ID) || authed.CanRead("nope") {
		t.Fatalf("permissions = %+v", authed.Permissions)
	}
	tests := []struct {
		name, keyName, role string
		perms               []APIKeyPermission
		want                error
	}{
		{"bad role", "x", "root", nil, ErrInvalid},
		{"no name", " ", RoleFullAccess, nil, ErrInvalid},
		{"scoped without perms", "x", RolePoolScoped, nil, ErrInvalid},
		{"empty perm flags", "x", RolePoolScoped, []APIKeyPermission{{PoolID: vm.ID}}, ErrInvalid},
		{"duplicate name exact", "reader", RoleFullAccess, nil, ErrConflict},
		{"duplicate name case", "ReAdEr", RoleFullAccess, nil, ErrConflict},
		{"unknown pool", "x", RolePoolScoped, []APIKeyPermission{{PoolID: "nope", CanRead: true}}, ErrNotFound},
	}
	for _, tt := range tests {
		_, _, err := s.CreateAPIKey(ctx, tt.keyName, tt.role, tt.perms)
		if !errors.Is(err, tt.want) {
			t.Errorf("%s: err = %v", tt.name, err)
		}
	}
	_, err := s.AuthenticateAPIKey(ctx, "oct_wrong")
	wantErr(t, err, ErrNotFound)
	_, err = s.AuthenticateAPIKey(ctx, "")
	wantErr(t, err, ErrNotFound)

	keys := must(s.ListAPIKeys(ctx))
	if len(keys) != 3 {
		t.Fatalf("keys = %d", len(keys))
	}
	check(t, s.DeleteAPIKey(ctx, key.ID))
	_, err = s.GetAPIKey(ctx, key.ID)
	wantErr(t, err, ErrNotFound)
	check(t, s.DeleteAPIKey(ctx, admin2.ID))
	wantErr(t, s.DeleteAPIKey(ctx, admin.ID), ErrConflict)
	wantErr(t, s.DeleteAPIKey(ctx, "missing"), ErrNotFound)
}

func TestCreatePoolWithTapesAndOperationLogs(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	syncSlots(t, s, "OCT001L6", "OCT002L6")

	// Atomic rollback if any tape in the initial set is unknown.
	if _, err := s.CreatePool(ctx, PoolInput{Name: "bad", VolumeTags: []string{"OCT001L6", "NOPE01L6"}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("create pool with missing tape = %v, want ErrNotFound", err)
	}
	if _, err := s.GetPool(ctx, "bad"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("failed create should roll back pool, got %v", err)
	}

	p := must(s.CreatePool(ctx, PoolInput{Name: "backups", VolumeTags: []string{"OCT001L6", "OCT002L6"}}))
	if p.TapeCount != 2 {
		t.Fatalf("pool tape_count = %d, want 2", p.TapeCount)
	}

	check(t, s.RecordLog(ctx, OperationLog{
		ActorID: "k1", ActorName: "superadmin", Action: "pool.create",
		TargetType: "pool", TargetID: "backups", Status: "succeeded", Detail: "tapes=OCT001L6,OCT002L6",
	}))
	check(t, s.RecordLog(ctx, OperationLog{
		ActorName: "system", Action: "task.load_tape",
		TargetType: "task", TargetID: "OCT001L6", Status: "failed", Detail: "drive error",
	}))
	all := must(s.ListLogs(ctx, LogFilter{}))
	if len(all) != 2 || all[0].Action != "task.load_tape" || all[1].ActorName != "superadmin" {
		t.Fatalf("logs = %+v", all)
	}
	filtered := must(s.ListLogs(ctx, LogFilter{Status: "failed", Query: "OCT001L6"}))
	if len(filtered) != 1 || filtered[0].Action != "task.load_tape" {
		t.Fatalf("filtered logs = %+v", filtered)
	}

	// Verify live fragment header overhead is excluded from DeadBytes on both tape and pool.
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	archive(t, s, p.ID, "a.bin", t0, frag{"OCT001L6", 1000})
	fMid := archive(t, s, p.ID, "b.bin", t0.Add(time.Minute), frag{"OCT001L6", 2000})
	archive(t, s, p.ID, "c.bin", t0.Add(2*time.Minute), frag{"OCT001L6", 3000})
	if tpLive := must(s.GetTape(ctx, "OCT001L6")); tpLive.DeadBytes != 0 {
		t.Fatalf("live-only tape dead_bytes = %d, want 0", tpLive.DeadBytes)
	}
	if poolLive := must(s.GetPool(ctx, p.ID)); poolLive.DeadBytes != 0 {
		t.Fatalf("live-only pool dead_bytes = %d, want 0", poolLive.DeadBytes)
	}

	// Verify Tape.Segments reflects physical write order (live -> reclaimable -> live).
	check(t, s.SoftDeleteFile(ctx, p.ID, fMid.ID))

	tp := must(s.GetTape(ctx, "OCT001L6"))
	if tp.DeadBytes != 2000+FragmentOverheadBytes {
		t.Fatalf("after delete tape dead_bytes = %d, want %d", tp.DeadBytes, 2000+FragmentOverheadBytes)
	}
	wantSegs := []TapeSegment{
		{Kind: "live", Bytes: 1000 + FragmentOverheadBytes},
		{Kind: "reclaimable", Bytes: 2000 + FragmentOverheadBytes},
		{Kind: "live", Bytes: 3000 + FragmentOverheadBytes},
	}
	if !slices.Equal(tp.Segments, wantSegs) {
		t.Fatalf("segments = %+v, want %+v", tp.Segments, wantSegs)
	}

	// Verify log pruning removes expired entries while keeping recent ones.
	old := t0.Add(-400 * 24 * time.Hour)
	check(t, s.RecordLog(ctx, OperationLog{
		ActorName: "superadmin", Action: "hardware.sync", Status: "succeeded", CreatedAt: old,
	}))
	pruned := must(s.PruneOldLogs(ctx, t0.Add(-365*24*time.Hour)))
	if pruned != 1 {
		t.Fatalf("pruned logs = %d, want 1", pruned)
	}

	// Verify compressed fragment sizes update physical LiveBytes while preserving LogicalLiveBytes.
	fComp := must(s.CreateFile(ctx, FileRecord{
		PoolID: p.ID, ObjectKey: "compressed.log", SizeBytes: 10000, Compression: true,
	}))
	check(t, s.SetFileStatus(ctx, fComp.ID, FileStatusArchiving))
	must(s.AddFragment(ctx, FileFragment{
		FileID: fComp.ID, FragmentIndex: 0, VolumeTag: "OCT002L6",
		TapeFileNumber: 0, FragmentOffset: 0, SizeBytes: 10000, CompressedSizeBytes: 4000,
	}))
	check(t, s.MarkFileStored(ctx, fComp.ID))
	gotFile := must(s.GetFile(ctx, fComp.ID))
	if gotFile.SizeBytes != 10000 || gotFile.StoredSizeBytes != 4000 {
		t.Fatalf("compressed file sizes = (%d, %d), want (10000, 4000)", gotFile.SizeBytes, gotFile.StoredSizeBytes)
	}
	tp2 := must(s.GetTape(ctx, "OCT002L6"))
	if tp2.LiveBytes != 4000 || tp2.LogicalLiveBytes != 10000 || tp2.DeadBytes != 0 {
		t.Fatalf("compressed tape = %+v", tp2)
	}
}

func TestAuthenticateAPIKeyLastUsedThrottle(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	now := t0
	s.now = func() time.Time { return now }

	must(s.EnsureBootstrapKey(ctx, "oct_throttle_key"))

	// First authentication must populate LastUsedAt immediately and persist it.
	first := must(s.AuthenticateAPIKey(ctx, "oct_throttle_key"))
	if first.LastUsedAt == nil || !first.LastUsedAt.Equal(t0) {
		t.Fatalf("first LastUsedAt = %v, want %v", first.LastUsedAt, t0)
	}
	stored := must(s.GetAPIKey(ctx, first.ID))
	if stored.LastUsedAt == nil || !stored.LastUsedAt.Equal(t0) {
		t.Fatalf("stored first LastUsedAt = %v, want %v", stored.LastUsedAt, t0)
	}

	// Repeat within 1 minute must be throttled (no DB update).
	now = t0.Add(30 * time.Second)
	second := must(s.AuthenticateAPIKey(ctx, "oct_throttle_key"))
	if second.LastUsedAt == nil || !second.LastUsedAt.Equal(t0) {
		t.Fatalf("throttled LastUsedAt = %v, want %v", second.LastUsedAt, t0)
	}
	stored = must(s.GetAPIKey(ctx, first.ID))
	if stored.LastUsedAt == nil || !stored.LastUsedAt.Equal(t0) {
		t.Fatalf("stored throttled LastUsedAt = %v, want %v", stored.LastUsedAt, t0)
	}

	// Once >= 1 minute passes, last_used_at updates again.
	now = t0.Add(time.Minute)
	third := must(s.AuthenticateAPIKey(ctx, "oct_throttle_key"))
	if third.LastUsedAt == nil || !third.LastUsedAt.Equal(now) {
		t.Fatalf("refreshed LastUsedAt = %v, want %v", third.LastUsedAt, now)
	}
	stored = must(s.GetAPIKey(ctx, first.ID))
	if stored.LastUsedAt == nil || !stored.LastUsedAt.Equal(now) {
		t.Fatalf("stored refreshed LastUsedAt = %v, want %v", stored.LastUsedAt, now)
	}
}

func TestConcurrentCanceledContextsDoNotPoisonDB(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	must(s.EnsureBootstrapKey(ctx, "oct_stress_key"))
	p := setupPool(t, s, "stress")

	// Pre-canceled contexts must fail fast with context.Canceled.
	canceled, cancelNow := context.WithCancel(ctx)
	cancelNow()
	if _, err := s.AuthenticateAPIKey(canceled, "oct_stress_key"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled AuthenticateAPIKey err = %v, want context.Canceled", err)
	}
	if err := s.withTx(canceled, func(context.Context, *sql.Tx) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled withTx err = %v, want context.Canceled", err)
	}

	const workers = 8
	const iters = 40
	errCh := make(chan error, workers*iters)
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for i := range iters {
				reqCtx, cancel := context.WithCancel(ctx)
				go func(delay time.Duration) {
					if delay > 0 {
						time.Sleep(delay)
					}
					cancel()
				}(time.Duration((workerID+i)%5) * 50 * time.Microsecond)

				var err error
				if (workerID+i)%2 == 0 {
					_, err = s.AuthenticateAPIKey(reqCtx, "oct_stress_key")
				} else {
					err = s.withTx(reqCtx, func(txCtx context.Context, tx *sql.Tx) error {
						_, execErr := tx.ExecContext(txCtx, `UPDATE pools SET updated_at = ? WHERE id = ?`, s.now().UnixNano(), p.ID)
						return execErr
					})
				}
				cancel()
				if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
					errCh <- err
				}
			}
		}(w)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("unexpected DB error under concurrent cancellation: %v", err)
	}

	// Verify the single SQLite connection remains healthy after the storm.
	if _, err := s.AuthenticateAPIKey(ctx, "oct_stress_key"); err != nil {
		t.Fatalf("post-storm AuthenticateAPIKey: %v", err)
	}
	if _, err := s.CreatePool(ctx, PoolInput{Name: "after-storm"}); err != nil {
		t.Fatalf("post-storm CreatePool: %v", err)
	}
}

func TestAuditStoreHardening(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	syncSlots(t, s, "AAA001L6", "AAA002L5", "AAA003L6")
	p := setupPool(t, s, "vm", "AAA001L6", "AAA002L5", "AAA003L6")

	// 1. FailOrphanedFiles fails staging/archiving files without a queued archive task
	// while keeping staging files that DO have a queued archive task.
	orphan := must(s.CreateFile(ctx, FileRecord{PoolID: p.ID, ObjectKey: "orphan.bin", SizeBytes: 50}))
	check(t, s.SetFileStatus(ctx, orphan.ID, FileStatusArchiving))
	must(s.AddFragment(ctx, FileFragment{FileID: orphan.ID, VolumeTag: "AAA001L6", TapeFileNumber: 0, SizeBytes: 50}))
	queuedFile := must(s.CreateFile(ctx, FileRecord{PoolID: p.ID, ObjectKey: "queued.bin", SizeBytes: 25}))
	must(s.CreateTask(ctx, Task{Type: TaskTypeArchive, PoolID: p.ID, FileID: queuedFile.ID, ObjectKey: "queued.bin"}))

	if n := must(s.FailOrphanedFiles(ctx)); n != 1 {
		t.Fatalf("FailOrphanedFiles = %d, want 1", n)
	}
	if got := must(s.GetFile(ctx, orphan.ID)); got.Status != FileStatusFailed {
		t.Fatalf("orphan status = %s, want failed", got.Status)
	}
	if got := must(s.GetFile(ctx, queuedFile.ID)); got.Status != FileStatusStaging {
		t.Fatalf("queued file status = %s, want staging", got.Status)
	}
	if tp := must(s.GetTape(ctx, "AAA001L6")); tp.LiveBytes != 0 {
		t.Fatalf("orphan tape live_bytes = %d, want 0", tp.LiveBytes)
	}

	// 2. UpsertScannedFragment ignores 0-byte orphan fragments for non-empty files;
	// FinishTapeScan resets compressed_size_bytes so clean compressed tapes have 0 DeadBytes.
	check(t, s.UpsertScannedFragment(ctx, ScannedFragment{
		PoolName: "vm", VolumeTag: "AAA003L6", TapeFileNumber: 0,
		FileID: "scan-zero", ObjectKey: "zero.bin", TotalFileSize: 100, SizeBytes: 0,
	}))
	if _, err := s.GetFile(ctx, "scan-zero"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("0-byte orphan fragment should be ignored, err=%v", err)
	}
	compFile := must(s.CreateFile(ctx, FileRecord{PoolID: p.ID, ObjectKey: "comp.bin", SizeBytes: 1000, Compression: true}))
	check(t, s.SetFileStatus(ctx, compFile.ID, FileStatusArchiving))
	must(s.AddFragment(ctx, FileFragment{FileID: compFile.ID, VolumeTag: "AAA003L6", TapeFileNumber: 0, SizeBytes: 1000, CompressedSizeBytes: 400}))
	check(t, s.MarkFileStored(ctx, compFile.ID))
	check(t, s.FinishTapeScan(ctx, "AAA003L6", 1, 1000+FragmentOverheadBytes))
	if got := must(s.GetFile(ctx, compFile.ID)); got.CompressionMeasured || got.Fragments[0].CompressionMeasured || got.StoredSizeBytes != 1000 {
		t.Fatalf("compression after scan = %+v", got)
	}
	if tp := must(s.GetTape(ctx, "AAA003L6")); tp.DeadBytes != 0 || tp.LiveBytes != 1000 {
		t.Fatalf("compressed tape after scan = live:%d dead:%d, want live:1000 dead:0", tp.LiveBytes, tp.DeadBytes)
	}

	// 3. RelocateFragment succeeds if file became soft-deleted mid-copy.
	delFile := archive(t, s, p.ID, "del-mid-reorg.bin", t0, frag{"AAA001L6", 120})
	delFragID := delFile.Fragments[0].ID
	check(t, s.SoftDeleteFile(ctx, p.ID, delFile.ID))
	destBefore := must(s.GetTape(ctx, "AAA002L5"))
	check(t, s.RelocateFragment(ctx, delFragID, []FragmentPlacement{{VolumeTag: "AAA002L5", TapeFileNumber: 0, SizeBytes: 120}}))
	destAfter := must(s.GetTape(ctx, "AAA002L5"))
	if destAfter.UsedBytes != destBefore.UsedBytes+120+FragmentOverheadBytes || destAfter.NextFileNumber != 1 || destAfter.LiveBytes != 0 {
		t.Fatalf("dest after dead relocate = %+v", destAfter)
	}

	// 4. EvictOldestFilesUntilTapeEmpty respects RestrictMedia and ProtectedTapes.
	s2 := newStore(t)
	check(t, s2.SyncDiscoveredTapes(ctx, []DiscoveredTape{
		{VolumeTag: "T001L6", MediaType: "L6", CapacityBytes: 10_000, LocationType: LocationSlot, LocationAddress: 1},
		{VolumeTag: "T002L5", MediaType: "L5", CapacityBytes: 10_000, LocationType: LocationSlot, LocationAddress: 2},
	}))
	p2 := setupPool(t, s2, "mixed", "T001L6", "T002L5")
	archive(t, s2, p2.ID, "f1", t0, frag{"T001L6", 100})
	archive(t, s2, p2.ID, "f2", t0.Add(time.Hour), frag{"T002L5", 100})
	check(t, s2.SetTapeStatus(ctx, "T001L6", TapeStatusFull))
	check(t, s2.SetTapeStatus(ctx, "T002L5", TapeStatusFull))
	_, _, err := s2.EvictOldestFilesUntilTapeEmpty(ctx, p2.ID, EvictOptions{
		RestrictMedia: true, CompatibleMedia: []string{"L5"}, ProtectedTapes: []string{"T002L5"},
	})
	wantErr(t, err, ErrNoEvictableTape)
	recycled, evicted, err := s2.EvictOldestFilesUntilTapeEmpty(ctx, p2.ID, EvictOptions{
		RestrictMedia: true, CompatibleMedia: []string{"L5"},
	})
	check(t, err)
	if recycled.VolumeTag != "T002L5" || len(evicted) != 2 {
		t.Fatalf("recycled=%s evicted=%d", recycled.VolumeTag, len(evicted))
	}

	// 5. ListLogs escapes LIKE wildcards and matches legacy queued under enqueued.
	check(t, s.RecordLog(ctx, OperationLog{Action: "file.upload", TargetID: "100%_exact", Status: "enqueued", Detail: "a"}))
	check(t, s.RecordLog(ctx, OperationLog{Action: "file.upload", TargetID: "100XYZexact", Status: "queued", Detail: "b"}))
	if got := must(s.ListLogs(ctx, LogFilter{Query: "100%_"})); len(got) != 1 || got[0].TargetID != "100%_exact" {
		t.Fatalf("LIKE escape logs = %+v", got)
	}
	if got := must(s.ListLogs(ctx, LogFilter{Status: "enqueued"})); len(got) != 2 {
		t.Fatalf("enqueued status filter = %+v, want 2 (enqueued + queued)", got)
	}

	// 6. ListQueuedTasks FIFO + ListTasks PoolIDs + PruneOldTasks.
	other := setupPool(t, s, "other")
	oldNow := t0
	s.now = func() time.Time { return oldNow }
	oldTask := must(s.CreateTask(ctx, Task{Type: TaskTypeArchive, PoolID: other.ID}))
	must(s.UpdateTask(ctx, oldTask.ID, func(tk *Task) error { tk.Status = TaskStatusSucceeded; return nil }))
	s.now = func() time.Time { return time.Now().UTC() }
	if pruned := must(s.PruneOldTasks(ctx, t0.Add(time.Hour))); pruned != 1 {
		t.Fatalf("PruneOldTasks = %d, want 1", pruned)
	}
	queued := must(s.ListQueuedTasks(ctx))
	if len(queued) != 1 || queued[0].FileID != queuedFile.ID {
		t.Fatalf("ListQueuedTasks = %+v", queued)
	}
	if got := must(s.ListTasks(ctx, TaskFilter{PoolIDs: []string{p.ID}})); len(got) != 1 || got[0].PoolID != p.ID {
		t.Fatalf("ListTasks PoolIDs = %+v", got)
	}
}

func must2[A, B any](a A, b B, err error) (A, B) {
	if err != nil {
		panic(err)
	}
	return a, b
}
