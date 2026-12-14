package engine

import (
	"bytes"
	"context"
	"os"
	"testing"

	"github.com/ghoti-cat/octopus/internal/store"
	"github.com/ghoti-cat/octopus/internal/tape"
)

type unreadableCountersDrive struct{ tape.Drive }

func (unreadableCountersDrive) WriteStats(context.Context) (tape.WriteStats, error) {
	return tape.WriteStats{}, os.ErrPermission
}

func TestArchiveCompressionWithPoolEdit(t *testing.T) {
	for _, tc := range []struct {
		name     string
		measured bool
	}{
		{"counters available", true},
		{"counters inaccessible", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const tag = "OCT001L6"
			r := newRig(t, rigConfig{tapes: []string{tag}, drives: 1})
			r.eng.Close()
			p, err := r.st.CreatePool(r.ctx, store.PoolInput{Name: "data", VolumeTags: []string{tag}, Compression: true})
			if err != nil {
				t.Fatal(err)
			}
			// Only a compressed write fits on this single cartridge.
			data := bytes.Repeat([]byte("{\"message\":\"compressible\"}\n"), 8192)
			task, file, err := r.eng.SubmitArchive(r.ctx, p.ID, "data.jsonl", "", bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := r.st.UpdatePool(r.ctx, p.ID, store.PoolUpdate{Compression: new(false)}); err != nil {
				t.Fatal(err)
			}
			drives := r.lib.Drives()
			if !tc.measured {
				drives[0] = unreadableCountersDrive{drives[0]}
			}
			r.eng, err = New(r.st, r.lib, drives, r.eng.opts)
			if err != nil {
				t.Fatal(err)
			}
			if err := r.eng.Start(r.ctx); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(r.eng.Close)
			r.wait(task.ID, store.TaskStatusSucceeded)
			got := r.file(file.ID)
			if !got.Compression || got.CompressionMeasured != tc.measured || got.FragmentCount != 1 ||
				got.Fragments[0].CompressionMeasured != tc.measured || (got.StoredSizeBytes < got.SizeBytes) != tc.measured {
				t.Fatalf("archived file = %+v", got)
			}
			r.restore(got, data)
		})
	}
}

func TestCompressionCounterDeltas(t *testing.T) {
	before := tape.WriteStats{Supported: true, LogPage: 0x0c, BytesFromHost: 200, BytesToMedium: 100}
	for _, tc := range []struct {
		name  string
		page  byte
		host  int64
		media int64
		want  int64
	}{
		{"savings", 0x0c, 400, 200, 50},
		{"no savings", 0x0c, 400, 300, 100},
		{"different pages", 0x1b, 400, 200, 0},
		{"stale host", 0x0c, 200, 200, 0},
		{"stale medium", 0x0c, 400, 100, 0},
		{"reset", 0x0c, 100, 50, 0},
	} {
		after := tape.WriteStats{Supported: true, LogPage: tc.page, BytesFromHost: tc.host, BytesToMedium: tc.media}
		if got := compressedPayloadBytes(before, after, 100); got != tc.want {
			t.Errorf("%s: got %d, want %d", tc.name, got, tc.want)
		}
	}
}
