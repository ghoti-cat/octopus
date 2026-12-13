package store

import (
	"testing"
	"time"
)

func TestPruneArchiveHistoryPreservesUploadsAndDownloads(t *testing.T) {
	ctx := t.Context()
	s := newStore(t)
	s.now = func() time.Time { return t0 }
	queued := must(s.CreateTask(ctx, Task{Type: TaskTypeArchive, StagingPath: "queued.bin"}))
	running := must(s.CreateTask(ctx, Task{Type: TaskTypeArchive, StagingPath: "running.bin"}))
	must(s.UpdateTask(ctx, running.ID, func(task *Task) error {
		task.Status = TaskStatusRunning
		return nil
	}))
	expiry := t0.Add(time.Hour)
	download := must(s.CreateTask(ctx, Task{Type: TaskTypeRestore}))
	must(s.UpdateTask(ctx, download.ID, func(task *Task) error {
		task.Status, task.StagingPath, task.DownloadExpiresAt = TaskStatusSucceeded, "download.bin", &expiry
		return nil
	}))
	for _, status := range []string{TaskStatusSucceeded, TaskStatusFailed, TaskStatusCancelled} {
		archive := must(s.CreateTask(ctx, Task{Type: TaskTypeArchive, StagingPath: "upload.parts"}))
		done := must(s.UpdateTask(ctx, archive.ID, func(task *Task) error {
			task.Status = status
			return nil
		}))
		if done.StagingPath != "" {
			t.Fatalf("%s archive retains %q", status, done.StagingPath)
		}
		// Simulate a terminal row written by an older release.
		must(s.db.ExecContext(ctx, "UPDATE tasks SET staging_path = ? WHERE id = ?", archive.StagingPath, archive.ID))
	}
	if n := must(s.PruneOldTasks(ctx, t0)); n != 0 {
		t.Fatalf("pruned %d tasks at exact cutoff", n)
	}
	if n := must(s.PruneOldTasks(ctx, t0.Add(time.Nanosecond))); n != 3 {
		t.Fatalf("pruned %d tasks, want 3 legacy archives", n)
	}
	for _, task := range []Task{queued, running} {
		if got := must(s.GetTask(ctx, task.ID)); got.StagingPath != task.StagingPath {
			t.Fatalf("lost upload path for %s task", got.Status)
		}
	}
	if got := must(s.GetTask(ctx, download.ID)); !got.DownloadReady {
		t.Fatalf("lost staged restore: %+v", got)
	}
	must(s.FailInterruptedTasks(ctx))
	if got := must(s.GetTask(ctx, running.ID)); got.Status != TaskStatusFailed || got.StagingPath != "" {
		t.Fatalf("interrupted archive = %+v", got)
	}
}
