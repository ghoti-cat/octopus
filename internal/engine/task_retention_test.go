package engine

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/ghoti-cat/octopus/internal/store"
)

func TestArchiveTaskRetention(t *testing.T) {
	r := newRig(t, rigConfig{tapes: []string{"OCT001L6"}, drives: 1})
	pool := r.pool("backup", false, "OCT001L6")
	upload := queueArchive(r, pool, "backup.bin")
	done := r.wait(upload.ID, store.TaskStatusSucceeded)
	if _, err := os.Stat(upload.StagingPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("staged upload %q should be gone, stat error = %v", upload.StagingPath, err)
	}
	if done.StagingPath != "" {
		t.Errorf("completed archive still references %q", done.StagingPath)
	}
	n, err := r.st.PruneOldTasks(r.ctx, done.FinishedAt.Add(time.Nanosecond))
	if err != nil || n != 1 {
		t.Fatalf("pruned %d archive tasks, want 1, err = %v", n, err)
	}
	if _, err := r.st.GetTask(r.ctx, done.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("get pruned task: %v", err)
	}
	r.restore(r.file(upload.FileID), []byte(upload.ObjectKey))
}

func TestCancelArchiveRemovesStagedUpload(t *testing.T) {
	r := newRig(t, rigConfig{tapes: []string{"OCT001L6"}, drives: 1})
	pool := r.pool("backup", false, "OCT001L6")
	r.eng.BeginDrain()
	upload := queueArchive(r, pool, "queued.bin")
	done, err := r.eng.Cancel(r.ctx, upload.ID)
	if err != nil || done.Status != store.TaskStatusCancelled || done.StagingPath != "" {
		t.Fatalf("cancel queued archive = %+v, err = %v", done, err)
	}
	if _, err := os.Stat(upload.StagingPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("staged upload %q should be gone, stat error = %v", upload.StagingPath, err)
	}
}
