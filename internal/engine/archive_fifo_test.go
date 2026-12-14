package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/ghoti-cat/octopus/internal/store"
	"github.com/ghoti-cat/octopus/internal/tape"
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
	p := r.compressedFIFO(tags...)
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

func (r *rig) compressedFIFO(tags ...string) store.Pool {
	r.t.Helper()
	p, err := r.st.CreatePool(r.ctx, store.PoolInput{
		Name: "backup", AutoEvictOldest: true, VolumeTags: tags, Compression: true,
	})
	if err != nil {
		r.t.Fatal(err)
	}
	return p
}

func TestArchiveFIFONearCapacity(t *testing.T) {
	// Use real upload sizes and default blocks. Two small cartridges make
	// the tail and destructive FIFO boundary reachable without a TB of data.
	tags := []string{"OCT001L6", "OCT002L6"}
	r := newRig(t, rigConfig{tapes: tags, drives: 1, capacity: 32 << 20, blockSize: tape.DefaultBlockSize})
	p := r.compressedFIFO(tags...)
	random := rand.NewChaCha8([32]byte{1})
	upload := func(key string, body io.Reader, want string) store.FileRecord {
		t.Helper()
		task, file, err := r.eng.SubmitArchive(r.ctx, p.ID, key, "", body)
		if err != nil {
			t.Fatal(err)
		}
		r.wait(task.ID, want)
		return r.file(file.ID)
	}
	old := upload("video", io.LimitReader(random, 45_448_422), store.TaskStatusSucceeded)
	if old.FragmentCount != 2 || r.tape(tags[0]).Status != store.TapeStatusFull {
		t.Fatal("expected a full first tape and a writable second tape")
	}
	// One random block followed by three highly compressible blocks.
	const mixedSize = 44_307_561
	chunk := make([]byte, 4*tape.DefaultBlockSize)
	if _, err := io.ReadFull(random, chunk[:tape.DefaultBlockSize]); err != nil {
		t.Fatal(err)
	}
	var chunks []io.Reader
	for remaining := mixedSize; remaining > 0; remaining -= len(chunk) {
		chunks = append(chunks, bytes.NewReader(chunk))
	}
	recent := upload("mixed", io.LimitReader(io.MultiReader(chunks...), mixedSize), store.TaskStatusSucceeded)
	if recent.FragmentCount != 1 || recent.Fragments[0].VolumeTag != tags[1] || !recent.CompressionMeasured {
		t.Fatalf("expected compressed archive on the tail: %+v", recent)
	}
	failed := upload("oversized", io.LimitReader(random, 96<<20), store.TaskStatusFailed)
	if failed.FragmentCount != 1 || failed.Fragments[0].VolumeTag != tags[1] || failed.Available {
		t.Fatalf("only the non-destructive tail should have been used: %+v", failed)
	}
	for _, f := range []store.FileRecord{old, recent} {
		// Restore verifies the full SHA-256, including the first tape.
		task, err := r.eng.SubmitRestore(r.ctx, p.ID, f.ID)
		if err != nil {
			t.Fatal(err)
		}
		r.wait(task.ID, store.TaskStatusSucceeded)
	}
}

func TestArchiveFIFOCountsOnlyUnwrittenBytes(t *testing.T) {
	tags := []string{"OCT001L6", "OCT002L6"}
	r := newRig(t, rigConfig{tapes: tags, drives: 1})
	p := r.compressedFIFO(tags...)
	r.archive(p, "old", testData(15*testBlock, 1))
	recentData := testData(10*testBlock, 2)
	recent := r.archive(p, "recent", recentData)
	// The whole file exceeds native pool capacity. After the compressible
	// prefix lands on the second tape, the suffix fits on the first.
	data := append(make([]byte, 25*testBlock), testData(12*testBlock, 3)...)
	next := r.archive(p, "new", data)
	if !slices.Equal(next.VolumeTags, []string{tags[1], tags[0]}) {
		t.Fatalf("placements = %v", fragmentPlaces(next))
	}
	r.restore(next, data)
	r.restore(r.file(recent.ID), recentData)
}

func TestArchiveFIFORetrySurvivesRescan(t *testing.T) {
	tags := []string{"OCT001L6", "OCT002L6"}
	r := newRig(t, rigConfig{tapes: tags, drives: 1})
	p := r.compressedFIFO(tags...)
	r.archive(p, "old", testData(12*testBlock, 1))
	if err := r.st.SetTapeStatus(r.ctx, tags[0], store.TapeStatusFull); err != nil {
		t.Fatal(err)
	}
	kept := testData(12*testBlock, 2)
	recent := r.archive(p, "recent", kept)
	if err := r.st.SetTapeStatus(r.ctx, tags[0], store.TapeStatusWritable); err != nil {
		t.Fatal(err)
	}
	// Both tails fill before a single retry succeeds from BOT on tape one.
	data := testData(10*testBlock, 3)
	next := r.archive(p, "new", data)
	if len(r.tapeFiles(tags[1])) != 2 || !slices.Equal(fragmentPlaces(next), []string{"0@0:OCT001L6#0"}) {
		t.Fatalf("expected a discarded tail, got %v", fragmentPlaces(next))
	}
	task, err := r.eng.SubmitScan(r.ctx, tags[1])
	if err != nil {
		t.Fatal(err)
	}
	r.wait(task.ID, store.TaskStatusSucceeded)
	r.restore(r.file(next.ID), data)
	r.restore(r.file(recent.ID), kept)
	r.unloadAll()
	r.eng.Close()

	// A fresh catalog can encounter the abandoned tail before the retry.
	fresh := newRig(t, rigConfig{tapes: tags, drives: 1, root: r.root})
	for _, tag := range []string{tags[1], tags[0]} {
		task, err := fresh.eng.SubmitScan(fresh.ctx, tag)
		if err != nil {
			t.Fatal(err)
		}
		fresh.wait(task.ID, store.TaskStatusSucceeded)
	}
	fresh.restore(fresh.file(next.ID), data)
	fresh.restore(fresh.file(recent.ID), kept)
}

type compressionFailureDrive struct{ tape.Drive }

func (compressionFailureDrive) SetCompression(context.Context, bool) error {
	return errors.New("injected compression mode failure")
}

func TestArchiveFIFOPreservesFilesOnDriveSetupFailure(t *testing.T) {
	const tag = "OCT001L6"
	r := newRig(t, rigConfig{tapes: []string{tag}, drives: 1})
	p := r.compressedFIFO(tag)
	data := testData(10*testBlock, 1)
	old := r.archive(p, "old", data)
	if err := r.st.SetTapeStatus(r.ctx, tag, store.TapeStatusFull); err != nil {
		t.Fatal(err)
	}
	task, _, err := r.eng.SubmitArchive(r.ctx, p.ID, "invalid", strings.Repeat("a", tape.HeaderSize), bytes.NewBufferString("data"))
	if err != nil {
		t.Fatal(err)
	}
	r.wait(task.ID, store.TaskStatusFailed)
	r.restore(r.file(old.ID), data)
	start := prepareDispatcher(r, []tape.Drive{compressionFailureDrive{r.lib.Drives()[0]}})
	task = queueArchive(r, p, "new")
	start()
	r.wait(task.ID, store.TaskStatusFailed)
	r.restore(r.file(old.ID), data)
}
