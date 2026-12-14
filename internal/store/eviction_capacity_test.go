package store

import (
	"testing"
	"time"

	"github.com/ghoti-cat/octopus/internal/tape"
)

const (
	fifoL5    = "OLD001L5"
	fifoL6    = "NEW001L6"
	fifoBlock = tape.DefaultBlockSize
)

func mixedEvictionPool(t *testing.T) (*Store, Pool) {
	t.Helper()
	s := newStore(t)
	ctx := t.Context()
	check(t, s.SyncDiscoveredTapes(ctx, []DiscoveredTape{
		{VolumeTag: fifoL5, MediaType: "L5", CapacityBytes: 1_500_000_000_000, LocationType: LocationSlot, LocationAddress: 1},
		{VolumeTag: fifoL6, MediaType: "L6", CapacityBytes: 2_500_000_000_000, LocationType: LocationSlot, LocationAddress: 2},
	}))
	// Pool order differs from the order in which FIFO can reclaim the tapes.
	p := setupPool(t, s, "vm", fifoL6, fifoL5)
	archive(t, s, p.ID, "older", t0, frag{fifoL5, 1_499_999_900_000})
	archive(t, s, p.ID, "recent", t0.Add(time.Hour), frag{fifoL6, 2_499_999_900_000})
	check(t, s.SetTapeStatus(ctx, fifoL5, TapeStatusFull))
	check(t, s.SetTapeStatus(ctx, fifoL6, TapeStatusFull))
	return s, p
}

func TestEvictionCapacityFollowsFIFOOrder(t *testing.T) {
	s, p := mixedEvictionPool(t)
	ctx := t.Context()
	// A 4 KiB header per cartridge and whole 512 KiB blocks on L5 leave
	// 3,999,999,498,240 payload bytes. Reversing the order would overstate it.
	opts := EvictOptions{RemainingBytes: 3_999_999_498_241, BlockSize: fifoBlock}
	_, err := s.PreviewEviction(ctx, p.ID, opts)
	wantErr(t, err, ErrNoEvictableTape)
	_, _, err = s.EvictOldestFilesUntilTapeEmpty(ctx, p.ID, opts)
	wantErr(t, err, ErrNoEvictableTape)

	opts.RemainingBytes--
	first := must(s.PreviewEviction(ctx, p.Name, opts))
	if first.VolumeTag != fifoL5 || first.Status != TapeStatusFull || first.PoolSeq != 2 ||
		first.MediaType != "L5" || first.NextFileNumber != 1 || first.LiveBytes != 1_499_999_900_000 {
		t.Fatalf("preview = %+v", first)
	}
	if got := must(s.GetPool(ctx, p.ID)); got.FileCount != 2 || got.DeadBytes != 0 {
		t.Fatalf("preview or rejected eviction changed pool = %+v", got)
	}
	opts.ExpectedVolumeTag = first.VolumeTag
	reset, evicted, err := s.EvictOldestFilesUntilTapeEmpty(ctx, p.ID, opts)
	check(t, err)
	if reset.VolumeTag != fifoL5 || reset.Status != TapeStatusBlank || len(evicted) != 1 || evicted[0].ObjectKey != "older" {
		t.Fatalf("reset = %+v, evicted = %+v", reset, evicted)
	}
}

func TestEvictionCapacityRecheckedAtCommit(t *testing.T) {
	for _, tt := range []struct {
		name     string
		inFlight string
		protect  string
		wantErr  error
	}{
		{name: "restore pins second tape", protect: fifoL6, wantErr: ErrNoEvictableTape},
		{name: "staging on second tape", inFlight: FileStatusStaging, wantErr: ErrNoEvictableTape},
		{name: "archiving on second tape", inFlight: FileStatusArchiving, wantErr: ErrNoEvictableTape},
		{name: "first candidate changed", protect: fifoL5, wantErr: ErrConflict},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, p := mixedEvictionPool(t)
			ctx := t.Context()
			opts := EvictOptions{RemainingBytes: 2_000_000_000_000, BlockSize: fifoBlock}
			first := must(s.PreviewEviction(ctx, p.ID, opts))
			opts.ExpectedVolumeTag = first.VolumeTag
			if tt.inFlight != "" {
				file := must(s.CreateFile(ctx, FileRecord{PoolID: p.ID, ObjectKey: "incoming", SizeBytes: 4096}))
				check(t, s.SetFileStatus(ctx, file.ID, tt.inFlight))
				must(s.AddFragment(ctx, FileFragment{FileID: file.ID, VolumeTag: fifoL6, TapeFileNumber: 1, SizeBytes: 4096}))
			}
			if tt.protect != "" {
				opts.ProtectedTapes = []string{tt.protect}
			}
			_, evicted, err := s.EvictOldestFilesUntilTapeEmpty(ctx, p.ID, opts)
			wantErr(t, err, tt.wantErr)
			if len(evicted) != 0 || !must(s.HasActiveFile(ctx, p.ID, "older")) || !must(s.HasActiveFile(ctx, p.ID, "recent")) {
				t.Fatalf("failed guard evicted stored files: %+v", evicted)
			}
		})
	}
}

func TestEvictionCapacityAllowsDeadTapeOnly(t *testing.T) {
	s, p := mixedEvictionPool(t)
	ctx := t.Context()
	files := must(s.ListPoolFiles(ctx, FileListParams{PoolID: p.ID, Query: "recent"}))
	check(t, s.SoftDeleteFile(ctx, p.ID, files.Files[0].ID))
	opts := EvictOptions{RemainingBytes: 5_000_000_000_000, BlockSize: fifoBlock}
	first := must(s.PreviewEviction(ctx, p.ID, opts))
	opts.ExpectedVolumeTag = first.VolumeTag
	reset, evicted, err := s.EvictOldestFilesUntilTapeEmpty(ctx, p.ID, opts)
	check(t, err)
	if reset.VolumeTag != fifoL6 || reset.Status != TapeStatusBlank || len(evicted) != 0 {
		t.Fatalf("reset = %+v, evicted = %+v", reset, evicted)
	}
	opts.ExpectedVolumeTag = ""
	_, _, err = s.EvictOldestFilesUntilTapeEmpty(ctx, p.ID, opts)
	wantErr(t, err, ErrNoEvictableTape)
	if !must(s.HasActiveFile(ctx, p.ID, "older")) {
		t.Fatal("oversized archive evicted live data")
	}
}
