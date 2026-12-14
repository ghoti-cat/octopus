package store

import (
	"path/filepath"
	"testing"
)

func TestCompressionMeasurements(t *testing.T) {
	const tag = "AAA001L6"
	type piece struct{ offset, size, compressed int64 }
	for _, tt := range []struct {
		name     string
		size     int64
		pieces   []piece
		stored   int64
		measured bool
	}{
		{"no fragments", 100, nil, 100, false},
		{"empty file", 0, []piece{{0, 0, 0}}, 0, false},
		{"unknown", 100, []piece{{0, 100, 0}}, 100, false},
		{"one to one", 100, []piece{{0, 100, 100}}, 100, true},
		{"mixed", 100, []piece{{0, 60, 30}, {60, 40, 0}}, 70, false},
		{"fully measured", 100, []piece{{0, 60, 30}, {60, 40, 40}}, 70, true},
		{"missing tail", 100, []piece{{0, 60, 30}}, 30, false},
		{"gap", 100, []piece{{0, 50, 30}, {60, 40, 20}}, 50, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newStore(t)
			ctx := t.Context()
			syncSlots(t, s, tag)
			p := setupPool(t, s, "vm", tag)
			f := must(s.CreateFile(ctx, FileRecord{PoolID: p.ID, ObjectKey: "data", SizeBytes: tt.size, Compression: true}))
			check(t, s.SetFileStatus(ctx, f.ID, FileStatusArchiving))
			for i, part := range tt.pieces {
				must(s.AddFragment(ctx, FileFragment{FileID: f.ID, VolumeTag: tag, FragmentIndex: i, TapeFileNumber: i,
					FragmentOffset: part.offset, SizeBytes: part.size, CompressedSizeBytes: part.compressed}))
			}
			got := must(s.GetFile(ctx, f.ID))
			if got.StoredSizeBytes != tt.stored || got.CompressionMeasured != tt.measured || len(got.Fragments) != len(tt.pieces) {
				t.Fatalf("file = %+v", got)
			}
			for i, part := range tt.pieces {
				wantSize := part.compressed
				if wantSize == 0 {
					wantSize = part.size
				}
				fragment := got.Fragments[i]
				if fragment.CompressedSizeBytes != wantSize || fragment.CompressionMeasured != (part.compressed > 0) {
					t.Fatalf("fragment %d = %+v", i, fragment)
				}
			}
		})
	}
}

func TestCompressionMeasurementsSurviveReopenAndRelocation(t *testing.T) {
	const tag = "AAA001L6"
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "catalog.db")
	s := must(Open(ctx, path))
	syncSlots(t, s, tag)
	p := setupPool(t, s, "vm", tag)
	f := must(s.CreateFile(ctx, FileRecord{PoolID: p.ID, ObjectKey: "data", SizeBytes: 100, Compression: true}))
	check(t, s.SetFileStatus(ctx, f.ID, FileStatusArchiving))
	must(s.AddFragment(ctx, FileFragment{FileID: f.ID, VolumeTag: tag, SizeBytes: 60, CompressedSizeBytes: 30}))
	must(s.AddFragment(ctx, FileFragment{FileID: f.ID, VolumeTag: tag, FragmentIndex: 1, TapeFileNumber: 1,
		FragmentOffset: 60, SizeBytes: 40}))
	check(t, s.MarkFileStored(ctx, f.ID))
	check(t, s.Close())

	s = must(Open(ctx, path))
	got := must(s.GetFile(ctx, f.ID))
	if got.CompressionMeasured || !got.Fragments[0].CompressionMeasured || got.Fragments[1].CompressionMeasured ||
		got.StoredSizeBytes != 70 || got.Fragments[1].CompressedSizeBytes != 40 {
		t.Fatalf("partial measurements = %+v", got)
	}
	tp := must(s.GetTape(ctx, tag))
	if tp.UsedBytes != 70+2*FragmentOverheadBytes || tp.LiveBytes != 70 || tp.LogicalLiveBytes != 100 || tp.DeadBytes != 0 {
		t.Fatalf("tape with partial measurements = %+v", tp)
	}

	// A new 1:1 measurement must survive subsequent opens.
	check(t, s.RelocateFragment(ctx, got.Fragments[1].ID, []FragmentPlacement{
		{VolumeTag: tag, TapeFileNumber: 2, SizeBytes: 40, CompressedSizeBytes: 40},
	}))
	check(t, s.Close())
	s = must(Open(ctx, path))
	defer func() { _ = s.Close() }()
	if got = must(s.GetFile(ctx, f.ID)); !got.CompressionMeasured || got.StoredSizeBytes != 70 {
		t.Fatalf("new measurements = %+v", got)
	}
}
