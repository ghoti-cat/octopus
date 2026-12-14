package engine

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/ghoti-cat/octopus/internal/store"
	"github.com/ghoti-cat/octopus/internal/tape"
)

// Interrupt the first tape file after a precise number of accepted bytes.
// A normal mock cartridge only accepts or rejects complete blocks.
type boundaryDrive struct {
	tape.Drive
	limit               int
	failClose, failMark bool
	writes, marks       atomic.Int32
}

func (d *boundaryDrive) OpenWrite(ctx context.Context) (io.WriteCloser, error) {
	out, err := d.Drive.OpenWrite(ctx)
	if err != nil || d.writes.Add(1) != 1 {
		return out, err
	}
	return &boundaryWriter{out, d.limit, d.failClose}, nil
}

func (d *boundaryDrive) WriteEOF(ctx context.Context, n int) error {
	d.marks.Add(int32(n))
	if d.failMark {
		return syscall.EIO
	}
	return d.Drive.WriteEOF(ctx, n)
}

type boundaryWriter struct {
	io.WriteCloser
	left      int
	failClose bool
}

func (w *boundaryWriter) Write(p []byte) (int, error) {
	if w.left == 0 {
		return 0, syscall.ENOSPC
	}
	n, err := w.WriteCloser.Write(p[:min(len(p), w.left)])
	w.left -= n
	if err == nil && (n < len(p) || w.left == 0 && len(p) != tape.HeaderSize) {
		return n, syscall.ENOSPC
	}
	return n, err
}

func (w *boundaryWriter) Close() error {
	err := w.WriteCloser.Close()
	if w.failClose {
		return errors.Join(err, syscall.EIO)
	}
	return err
}

func TestArchiveTapeBoundary(t *testing.T) {
	const header = tape.HeaderSize
	const size = 2*tape.DefaultBlockSize + 123
	for _, tt := range []struct {
		name                       string
		accepted, marks, fragments int
		failClose, failMark        bool
	}{
		{"rejected header", 0, 1, 1, false, false},
		{"partial header", header - 1, 2, 1, false, false},
		{"complete header only", header, 2, 1, false, false},
		{"part of first payload block", header + 37, 2, 2, false, false},
		{"complete final payload block", header + size, 1, 1, false, false},
		{"close error at end of tape", header, 0, 0, true, false},
		{"filemark error after header", header, 1, 0, false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tags := []string{"OCT001L6", "OCT002L6"}
			r := newRig(t, rigConfig{tapes: tags, drives: 1, capacity: 2 << 20, blockSize: tape.DefaultBlockSize})
			p := r.pool("vm", false, tags...)
			kept := testData(tape.DefaultBlockSize, 3)
			old := r.archive(p, "old", kept)
			before := r.tape(tags[0])
			d := &boundaryDrive{Drive: r.lib.Drives()[0], limit: tt.accepted, failClose: tt.failClose, failMark: tt.failMark}
			prepareDispatcher(r, []tape.Drive{d})()
			data := testData(size, 7)
			task, file, err := r.eng.SubmitArchive(r.ctx, p.ID, "new", "", bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			want := store.TaskStatusSucceeded
			if tt.fragments == 0 {
				want = store.TaskStatusFailed
			}
			done := r.wait(task.ID, want)
			got := r.file(file.ID)
			if int(d.marks.Load()) != tt.marks || got.FragmentCount != tt.fragments {
				t.Errorf("filemarks=%d fragments=%v", d.marks.Load(), fragmentPlaces(got))
			}
			r.restore(r.file(old.ID), kept)
			if tt.fragments == 0 {
				if !strings.Contains(done.ErrorMessage, syscall.EIO.Error()) || d.writes.Load() != 1 || got.Available {
					t.Fatalf("unexpected result %s, writes=%d", done.ErrorMessage, d.writes.Load())
				}
				return
			}
			checkTape := func() {
				t.Helper()
				after := r.tape(tags[0])
				next := before.NextFileNumber
				if tt.accepted > 0 {
					next++
				}
				if after.Status != store.TapeStatusFull || after.NextFileNumber != next || after.UsedBytes != before.UsedBytes+int64(tt.accepted) || after.LiveBytes != before.LiveBytes+int64(max(0, tt.accepted-header)) {
					t.Errorf("unexpected tail after %d bytes: %+v", tt.accepted, after)
				}
			}
			checkTape()
			if tt.accepted <= header && !slices.Equal(fragmentPlaces(got), []string{"0@0:OCT002L6#0"}) {
				t.Fatalf("orphan counted as a fragment: %v", fragmentPlaces(got))
			}
			if tt.accepted == header+size && d.writes.Load() != 1 {
				t.Fatal("unnecessary extra write after final byte")
			}
			r.restore(got, data)
			scan, err := r.eng.SubmitScan(r.ctx, tags[0])
			if err != nil {
				t.Fatal(err)
			}
			r.wait(scan.ID, store.TaskStatusSucceeded)
			checkTape()
			r.restore(r.file(file.ID), data)
			r.restore(r.file(old.ID), kept)
		})
	}
}

func TestArchiveEmptyExactHeader(t *testing.T) {
	const tag = "OCT001L6"
	r := newRig(t, rigConfig{tapes: []string{tag}, drives: 1})
	p := r.pool("vm", true, tag)
	data := testData(testCap-2*tape.HeaderSize, 9)
	old := r.archive(p, "old", data)
	empty := r.archive(p, "empty", nil)
	if !slices.Equal(fragmentPlaces(empty), []string{"0@0:OCT001L6#1"}) {
		t.Fatalf("empty file unexpectedly recycled the tape: %v", fragmentPlaces(empty))
	}
	r.restore(empty, nil)
	r.restore(r.file(old.ID), data)
}

// Skip two tails between real payload fragments without consuming indices.
func TestArchiveConsecutiveShortTails(t *testing.T) {
	tags := []string{"OCT001L6", "OCT002L6", "OCT003L6", "OCT004L6"}
	r := newRig(t, rigConfig{tapes: tags, drives: 1})
	p := r.pool("span", false, tags...)
	old := testData(testCap-2*tape.HeaderSize-1, 11)
	var saved []store.FileRecord
	r.archive(p, "prefix", testData(smallFile, 77))
	if err := r.st.SetTapeStatus(r.ctx, tags[0], store.TapeStatusFull); err != nil {
		t.Fatal(err)
	}
	for _, tag := range tags[1:3] {
		saved = append(saved, r.archive(p, tag, old))
		if err := r.st.SetTapeStatus(r.ctx, tag, store.TapeStatusFull); err != nil {
			t.Fatal(err)
		}
	}
	for _, tag := range tags[:3] {
		if err := r.st.SetTapeStatus(r.ctx, tag, store.TapeStatusWritable); err != nil {
			t.Fatal(err)
		}
	}
	data := testData(9*testBlock+73, 1)
	got := r.archive(p, "new", data)
	if !slices.Equal(fragmentPlaces(got), []string{"0@0:OCT001L6#1", "1@28672:OCT004L6#0"}) {
		t.Fatalf("unexpected placements: %v", fragmentPlaces(got))
	}
	r.restore(got, data)
	r.unloadAll()
	r.eng.Close()
	fresh := newRig(t, rigConfig{tapes: tags, drives: 1, root: r.root})
	for _, i := range []int{1, 2, 3, 0} {
		tag := tags[i]
		task, err := fresh.eng.SubmitScan(fresh.ctx, tag)
		if err != nil {
			t.Fatal(err)
		}
		fresh.wait(task.ID, store.TaskStatusSucceeded)
		if i == 1 || i == 2 {
			if _, err := fresh.st.GetFile(fresh.ctx, got.ID); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("orphan header created a file: %v", err)
			}
		}
	}
	fresh.restore(fresh.file(got.ID), data)
	for _, f := range saved {
		fresh.restore(fresh.file(f.ID), old)
	}
}
