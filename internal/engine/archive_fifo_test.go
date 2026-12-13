package engine

import (
	"bytes"
	"fmt"
	"slices"
	"testing"

	"github.com/ghoti-cat/octopus/internal/store"
)

func TestArchiveFIFORecyclesBeforeWritingPartialTail(t *testing.T) {
	for _, tt := range []struct {
		name             string
		tags             []string
		oldSize, newSize int
		compression      bool
	}{
		{"one tape", []string{"OCT001L6"}, smallFile, 9 * testBlock, false},
		{"two spanned snapshots", []string{"OCT001L6", "OCT002L6"}, 25 * testBlock, 25 * testBlock, false},
		{"incompressible backup", []string{"OCT001L6"}, 10 * testBlock, 10 * testBlock, true},
		{"incompressible snapshots", []string{"OCT001L6", "OCT002L6"}, 25 * testBlock, 25 * testBlock, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t, rigConfig{tapes: tt.tags, drives: 1})
			p, err := r.st.CreatePool(r.ctx, store.PoolInput{
				Name: "backup", AutoEvictOldest: true, VolumeTags: tt.tags, Compression: tt.compression,
			})
			if err != nil {
				t.Fatal(err)
			}
			r.archive(p, "old", testData(tt.oldSize, 1))
			data := testData(tt.newSize, 2)
			next := r.archive(p, "new", data)
			r.restore(next, data)
			if active, err := r.st.HasActiveFile(r.ctx, p.ID, "old"); err != nil || active {
				t.Fatalf("old backup active = %t, err = %v", active, err)
			}
		})
	}
}

func TestArchiveFIFOUsesCompressionBeforeEviction(t *testing.T) {
	tags := []string{"OCT001L6"}
	r := newRig(t, rigConfig{tapes: tags, drives: 1})
	p, err := r.st.CreatePool(r.ctx, store.PoolInput{
		Name: "backup", AutoEvictOldest: true, VolumeTags: tags, Compression: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	data := testData(10*testBlock, 1)
	old := r.archive(p, "old", data)
	for _, size := range []int{10 * testBlock, 2 * testCap} {
		payload := make([]byte, size)
		next := r.archive(p, fmt.Sprintf("sparse-%d", size), payload)
		r.restore(next, payload)
	}
	r.restore(r.file(old.ID), data)
}

func TestArchiveFIFORejectsOversizedFileWithoutEviction(t *testing.T) {
	tags := []string{"OCT001L6", "OCT002L6"}
	r := newRig(t, rigConfig{tapes: tags, drives: 1})
	p := r.pool("backup", true, tags...)
	data := testData(25*testBlock, 1)
	old := r.archive(p, "old", data)
	// One byte beyond the usable capacity after both fragment headers.
	size := 2*(testCap-int(store.FragmentOverheadBytes)) + 1
	task, _, err := r.eng.SubmitArchive(r.ctx, p.ID, "oversized", "", bytes.NewReader(testData(size, 2)))
	if err != nil {
		t.Fatal(err)
	}
	r.wait(task.ID, store.TaskStatusFailed)
	r.restore(r.file(old.ID), data)
}

func TestArchiveFIFOUsesTailAndRecyclesOnlyOldestTape(t *testing.T) {
	tags := []string{"OCT001L6", "OCT002L6"}
	r := newRig(t, rigConfig{tapes: tags, drives: 1})
	p := r.pool("backup", true, tags...)
	r.archive(p, "oldest", testData(15*testBlock, 1))
	kept := testData(smallFile, 2)
	recent := r.archive(p, "recent", kept)
	data := testData(9*testBlock, 3)
	next := r.archive(p, "new", data)
	if got := fragmentPlaces(next); !slices.Equal(got, []string{"0@0:OCT002L6#1", "1@28672:OCT001L6#0"}) {
		t.Fatalf("expected writable tail then recycled tape, got %v", got)
	}
	r.restore(r.file(recent.ID), kept)
	r.restore(next, data)
}
