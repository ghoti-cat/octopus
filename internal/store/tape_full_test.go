package store

import (
	"slices"
	"testing"
)

func TestMarkTapeFull(t *testing.T) {
	const tag = "AAA001L6"
	for _, tt := range []struct {
		name     string
		orphan   int64
		nextFile int
	}{
		{"committed fragment or rejected header", 0, 1},
		{"partial header", 1234, 2},
		{"header only", FragmentOverheadBytes, 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newStore(t)
			ctx := t.Context()
			syncSlots(t, s, tag)
			p := setupPool(t, s, "vm", tag)
			file := archive(t, s, p.ID, "data", t0, frag{tag, 100})
			check(t, s.MarkTapeFull(ctx, tag, tt.orphan))
			got := must(s.GetTape(ctx, tag))
			const live = FragmentOverheadBytes + 100
			want := []TapeSegment{{Kind: "live", Bytes: live}}
			if tt.orphan > 0 {
				want = append(want, TapeSegment{Kind: "reclaimable", Bytes: tt.orphan})
			}
			if got.Status != TapeStatusFull || got.NextFileNumber != tt.nextFile || got.UsedBytes != live+tt.orphan ||
				got.LiveBytes != 100 || got.LogicalLiveBytes != 100 || got.DeadBytes != tt.orphan || !slices.Equal(got.Segments, want) {
				t.Fatalf("full tape = %+v", got)
			}
			if frags := must(s.ListLiveFragmentsOnTape(ctx, tag)); len(frags) != 1 || frags[0].File.ID != file.ID {
				t.Fatalf("live fragments = %+v", frags)
			}
		})
	}
}

func TestMarkTapeFullGuards(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	const tag = "AAA001L6"
	syncSlots(t, s, tag)
	wantErr(t, s.MarkTapeFull(ctx, "MISSING", 0), ErrNotFound)
	wantErr(t, s.MarkTapeFull(ctx, tag, -1), ErrInvalid)
	wantErr(t, s.MarkTapeFull(ctx, tag, FragmentOverheadBytes+1), ErrInvalid)
	if got := must(s.GetTape(ctx, tag)); got.Status != TapeStatusBlank || got.UsedBytes != 0 || got.NextFileNumber != 0 {
		t.Fatalf("invalid header changed tape: %+v", got)
	}
	check(t, s.SetTapeStatus(ctx, tag, TapeStatusDamaged))
	check(t, s.MarkTapeFull(ctx, tag, FragmentOverheadBytes))
	if got := must(s.GetTape(ctx, tag)); got.Status != TapeStatusDamaged || got.Available ||
		got.DeadBytes != FragmentOverheadBytes || got.LiveBytes != 0 || got.NextFileNumber != 1 {
		t.Fatalf("damaged tape = %+v", got)
	}
}
