package engine

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/ghoti-cat/octopus/internal/store"
)

func TestMetadataPersistsThroughTapeScanAndReorganize(t *testing.T) {
	r := newRig(t, rigConfig{tapes: []string{"OCT001L6"}, drives: 1})
	p := r.pool("backup", false, "OCT001L6")

	meta := json.RawMessage(`{"vmid":913,"vmtype":"qemu","notes":"tape-header-check"}`)
	upload, err := r.eng.InitiateMultipartUpload(r.ctx, p.ID, "orca/vzdump-qemu-913.tar", "application/x-tar", meta)
	if err != nil {
		t.Fatalf("InitiateMultipartUpload: %v", err)
	}
	payload := []byte("backup-payload-bytes")
	part, err := r.eng.UploadMultipartPart(r.ctx, p.ID, upload.ID, 1, sha256Hex(payload), bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("UploadMultipartPart: %v", err)
	}
	task, file, err := r.eng.CompleteMultipartUpload(r.ctx, p.ID, upload.ID, []CompletePart{
		{PartNumber: 1, ETag: part.ETag},
	}, nil)
	if err != nil {
		t.Fatalf("CompleteMultipartUpload: %v", err)
	}
	r.wait(task.ID, store.TaskStatusSucceeded)

	// Open a fresh SQLite catalog against the same mock tape library and scan OCT001L6.
	freshStore, err := store.Open(r.ctx, filepath.Join(t.TempDir(), "fresh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = freshStore.Close() }()

	freshEng, err := New(freshStore, r.lib, r.lib.Drives(), Options{
		StagingDir:           filepath.Join(t.TempDir(), "staging"),
		BlockSize:            testBlock,
		DefaultCapacityBytes: 16 * testBlock,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := freshEng.Start(r.ctx); err != nil {
		t.Fatal(err)
	}
	defer freshEng.Close()

	scanTask, err := freshEng.SubmitScan(r.ctx, "OCT001L6")
	if err != nil {
		t.Fatalf("SubmitScan: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		cur, err := freshStore.GetTask(r.ctx, scanTask.ID)
		if err != nil {
			t.Fatal(err)
		}
		if cur.Status == store.TaskStatusSucceeded {
			break
		}
		if cur.Status == store.TaskStatusFailed || cur.Status == store.TaskStatusCancelled {
			t.Fatalf("scan task %s ended with status %s: %s", cur.ID, cur.Status, cur.ErrorMessage)
		}
		if time.Now().After(deadline) {
			t.Fatalf("scan task %s timed out in status %s", cur.ID, cur.Status)
		}
		time.Sleep(10 * time.Millisecond)
	}

	recovered, err := freshStore.GetFile(r.ctx, file.ID)
	if err != nil {
		t.Fatalf("GetFile after scan: %v", err)
	}
	if string(recovered.Metadata) != string(meta) {
		t.Fatalf("recovered metadata = %s, want %s", recovered.Metadata, meta)
	}
}
