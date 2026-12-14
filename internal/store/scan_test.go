package store

import (
	"testing"
	"time"
)

func TestScanReusedObjectKey(t *testing.T) {
	const a, b = "AAA001L6", "BBB001L6"
	older := ScannedFragment{PoolName: "vm", ObjectKey: "pve/data", FileID: "z", CreatedAt: t0,
		VolumeTag: a, SizeBytes: 100, TotalFileSize: 100}
	newer := ScannedFragment{PoolName: "vm", ObjectKey: "pve/data", FileID: "a", CreatedAt: t0.Add(time.Nanosecond),
		VolumeTag: b, SizeBytes: 200, TotalFileSize: 200}
	later := newer
	later.CreatedAt, later.VolumeTag, later.TapeFileNumber = t0, a, 1
	for _, tt := range []struct {
		name          string
		first, second ScannedFragment
	}{
		{"old tape first", older, newer},
		{"new tape first", newer, older},
		{"later file breaks tie", older, later},
		{"earlier file cannot replace later", later, older},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newStore(t)
			ctx := t.Context()
			syncSlots(t, s, a, b)
			for _, sf := range []ScannedFragment{tt.first, tt.second, tt.second, tt.first} {
				check(t, s.UpsertScannedFragment(ctx, sf))
			}
			winner := must(s.GetFile(ctx, newer.FileID))
			if !winner.Available || winner.Status != FileStatusStored || winner.FragmentCount != 1 {
				t.Fatalf("new version = %+v", winner)
			}
			if old := must(s.GetFile(ctx, older.FileID)); old.Status != FileStatusDeleted || old.DeletedAt == nil || old.Available {
				t.Fatalf("old version = %+v", old)
			}
			if p := must(s.GetPool(ctx, "vm")); p.FileCount != 1 || p.LiveBytes != newer.SizeBytes {
				t.Fatalf("recovered pool = %+v", p)
			}
			check(t, s.SoftDeleteFile(ctx, winner.PoolID, winner.ID))
			check(t, s.UpsertScannedFragment(ctx, tt.first))
			check(t, s.UpsertScannedFragment(ctx, tt.second))
			if p := must(s.GetPool(ctx, "vm")); p.FileCount != 0 || p.LiveBytes != 0 {
				t.Fatalf("rescan revived deleted records: %+v", p)
			}
		})
	}
}

func TestScanSupersedesSpannedFile(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	const a, b, c = "AAA001L6", "AAA002L6", "AAA003L6"
	syncSlots(t, s, a, b, c)
	p := setupPool(t, s, "vm", a, b)
	f := must(s.CreateFile(ctx, FileRecord{PoolID: p.ID, ObjectKey: "data", CreatedAt: t0, SizeBytes: 100}))
	check(t, s.SetFileStatus(ctx, f.ID, FileStatusArchiving))
	must(s.AddFragment(ctx, FileFragment{FileID: f.ID, VolumeTag: a, SizeBytes: 60, CompressedSizeBytes: 30}))
	must(s.AddFragment(ctx, FileFragment{FileID: f.ID, VolumeTag: b, SizeBytes: 40, FragmentOffset: 60, FragmentIndex: 1}))
	check(t, s.MarkFileStored(ctx, f.ID))
	archive(t, s, p.ID, "other", t0, frag{b, 25})

	sf := ScannedFragment{PoolName: p.Name, FileID: "new", ObjectKey: f.ObjectKey, VolumeTag: c,
		CreatedAt: t0.Add(time.Hour), SizeBytes: 50, TotalFileSize: 50}
	check(t, s.UpsertScannedFragment(ctx, sf))
	check(t, s.FinishTapeScan(ctx, c, 1, FragmentOverheadBytes+50))
	for _, tt := range []struct {
		tag        string
		live, dead int64
	}{
		{a, 0, 30 + FragmentOverheadBytes},
		{b, 25, 40 + FragmentOverheadBytes},
		{c, 50, 0},
	} {
		tp := must(s.GetTape(ctx, tt.tag))
		if tp.LiveBytes != tt.live || tp.LogicalLiveBytes != tt.live || tp.DeadBytes != tt.dead {
			t.Fatalf("tape %s after replacement = %+v", tt.tag, tp)
		}
	}
}

func TestScanKeepsInFlightArchive(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	const tag = "AAA001L6"
	syncSlots(t, s, tag)
	p := setupPool(t, s, "vm", tag)
	f := must(s.CreateFile(ctx, FileRecord{PoolID: p.ID, ObjectKey: "data", CreatedAt: t0}))
	check(t, s.UpsertScannedFragment(ctx, ScannedFragment{PoolName: p.Name, FileID: "scan", ObjectKey: f.ObjectKey, VolumeTag: tag,
		CreatedAt: t0.Add(time.Hour), SizeBytes: 50, TotalFileSize: 50}))
	if got := must(s.GetFile(ctx, f.ID)); got.Status != FileStatusStaging {
		t.Fatalf("staging file changed: %+v", got)
	}
	if got := must(s.GetFile(ctx, "scan")); got.Status != FileStatusDeleted {
		t.Fatalf("scan claimed a reserved key: %+v", got)
	}
}

func TestScanReplacesLegacyEmptyPlacement(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	const a, b = "AAA001L6", "AAA002L6"
	syncSlots(t, s, a, b)
	p := setupPool(t, s, "vm", a, b)
	f := must(s.CreateFile(ctx, FileRecord{PoolID: p.ID, ObjectKey: "data", SizeBytes: 10}))
	must(s.AddFragment(ctx, FileFragment{FileID: f.ID, VolumeTag: a}))
	check(t, s.MarkFileStored(ctx, f.ID))
	sf := ScannedFragment{PoolName: p.Name, FileID: f.ID, ObjectKey: f.ObjectKey, VolumeTag: b, SizeBytes: 10, TotalFileSize: 10}
	check(t, s.UpsertScannedFragment(ctx, sf))
	check(t, s.UpsertScannedFragment(ctx, sf))
	if tp := must(s.GetTape(ctx, a)); tp.DeadBytes != FragmentOverheadBytes {
		t.Fatalf("legacy placement is still live: %+v", tp)
	}
	if tp := must(s.GetTape(ctx, b)); tp.LiveBytes != 10 || tp.LogicalLiveBytes != 10 {
		t.Fatalf("replacement placement = %+v", tp)
	}
}

func TestScanSpannedRetryInAnyOrder(t *testing.T) {
	// A and B hold a 3 TiB retry. C contains an abandoned trial write.
	const tib = 1 << 40
	tags := []string{"AAA001L6", "AAA002L6", "AAA003L6"}
	for _, trial := range []struct {
		name   string
		index  int
		offset int64
		atBOT  bool
	}{
		{"crosses the final split", 2, 3 * tib / 2, false},
		{"same start as retry", 0, 0, false},
		{"shorter copy at start of tape", 0, 0, true},
	} {
		pieces := []ScannedFragment{
			{FragmentIndex: 0, SizeBytes: 2 * tib},
			{FragmentIndex: 1, FragmentOffset: 2 * tib, SizeBytes: tib},
			{FragmentIndex: trial.index, FragmentOffset: trial.offset, SizeBytes: tib, TapeFileNumber: 1},
		}
		if trial.atBOT {
			pieces[0].TapeFileNumber, pieces[2].TapeFileNumber = 1, 0
		}
		var tapes []DiscoveredTape
		for i, tag := range tags {
			sf := &pieces[i]
			sf.VolumeTag, sf.PoolName, sf.FileID, sf.ObjectKey = tag, "vm", "backup", "backup.bin"
			sf.TotalFileSize, sf.FileSHA256, sf.Compression = 3*tib, "digest", true
			tapes = append(tapes, DiscoveredTape{VolumeTag: tag, MediaType: "L6",
				CapacityBytes: 2_500_000_000_000, LocationType: LocationSlot, LocationAddress: i + 1})
		}
		for _, order := range []string{"ABC", "ACB", "BAC", "BCA", "CAB", "CBA"} {
			t.Run(trial.name+"/"+order, func(t *testing.T) {
				s := newStore(t)
				ctx := t.Context()
				check(t, s.SyncDiscoveredTapes(ctx, tapes))
				for _, letter := range order {
					sf := pieces[letter-'A']
					check(t, s.UpsertScannedFragment(ctx, sf))
					check(t, s.FinishTapeScan(ctx, sf.VolumeTag, sf.TapeFileNumber+1, sf.SizeBytes+FragmentOverheadBytes))
				}
				got := must(s.GetFile(ctx, pieces[0].FileID))
				if !got.Available || got.FragmentCount != 2 || got.Fragments[0].VolumeTag != tags[0] || got.Fragments[1].VolumeTag != tags[1] {
					t.Fatalf("restored file = %+v", got)
				}
				used := pieces[2].SizeBytes + FragmentOverheadBytes
				if tp := must(s.GetTape(ctx, tags[2])); tp.UsedBytes != used || tp.DeadBytes != used || tp.LiveBytes != 0 || tp.LogicalLiveBytes != 0 {
					t.Fatalf("trial tape = %+v", tp)
				}
			})
		}
	}
}

func TestScanPreservesCompletePlacements(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	const a, b, c = "AAA001L6", "AAA002L6", "AAA003L6"
	syncSlots(t, s, a, b, c)
	first := ScannedFragment{PoolName: "vm", FileID: "file", ObjectKey: "backup", VolumeTag: a,
		SizeBytes: 60, TotalFileSize: 100, FileSHA256: "digest", TapeFileNumber: 1}
	last := first
	last.VolumeTag, last.FragmentOffset, last.SizeBytes, last.FragmentIndex = b, 60, 40, 1
	check(t, s.UpsertScannedFragment(ctx, first))
	check(t, s.UpsertScannedFragment(ctx, last))
	trial := first
	trial.VolumeTag, trial.TapeFileNumber, trial.SizeBytes = c, 0, 80
	check(t, s.UpsertScannedFragment(ctx, trial))
	trial.FileSHA256 = "different"
	wantErr(t, s.UpsertScannedFragment(ctx, trial), ErrConflict)
	if got := must(s.GetFile(ctx, first.FileID)); !got.Available || got.FragmentCount != 2 || got.Fragments[0].VolumeTag != a {
		t.Fatalf("complete placements = %+v", got)
	}
}
