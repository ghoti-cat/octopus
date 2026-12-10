package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"testing"

	"github.com/ghoti-cat/octopus/internal/store"
)

func TestMultipartUploadEndpoints(t *testing.T) {
	e := newEnv(t, "OCT001L6")
	e.createPool("backups", "OCT001L6")

	// Create a read-only key and a write-only key for pool permissions check.
	p, err := e.st.GetPool(e.ctx, "backups")
	if err != nil {
		t.Fatal(err)
	}
	_, roKey, err := e.st.CreateAPIKey(e.ctx, "ro", store.RolePoolScoped, []store.APIKeyPermission{
		{PoolID: p.ID, CanRead: true, CanWrite: false},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, woKey, err := e.st.CreateAPIKey(e.ctx, "wo", store.RolePoolScoped, []store.APIKeyPermission{
		{PoolID: p.ID, CanRead: false, CanWrite: true},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Read-only key is rejected with 403.
	if rep := e.call(roKey, http.MethodPost, "/api/v1/pools/backups/uploads", map[string]any{"object_key": "a.bin"}); rep.status != http.StatusForbidden {
		t.Fatalf("ro initiate status = %d, want 403", rep.status)
	}

	// Write-only key initiates multipart upload.
	rep := e.call(woKey, http.MethodPost, "/api/v1/pools/backups/uploads", map[string]any{
		"object_key":   "vm/disk.raw",
		"content_type": "application/octet-stream",
	})
	if rep.status != http.StatusCreated {
		t.Fatalf("initiate status = %d: %s", rep.status, rep.body)
	}
	var upload store.MultipartUpload
	rep.decode(t, &upload)
	if upload.ID == "" || upload.ObjectKey != "vm/disk.raw" {
		t.Fatalf("unexpected upload: %+v", upload)
	}

	// Upload two parts (part 2 first, then part 1 with X-Content-SHA256).
	part1 := bytes.Repeat([]byte("A"), 5000)
	part2 := bytes.Repeat([]byte("B"), 3000)
	sum1 := sha256.Sum256(part1)
	hex1 := hex.EncodeToString(sum1[:])

	// Bad part number rejected.
	if r := e.call(woKey, http.MethodPut, fmt.Sprintf("/api/v1/pools/backups/uploads/%s/parts/0", upload.ID), part1); r.status != http.StatusBadRequest {
		t.Fatalf("part 0 status = %d, want 400", r.status)
	}

	// Checksum mismatch rejected.
	if r := e.call(woKey, http.MethodPut, fmt.Sprintf("/api/v1/pools/backups/uploads/%s/parts/1", upload.ID), part1, "X-Content-SHA256", "deadbeef"); r.status != http.StatusBadRequest {
		t.Fatalf("bad sha status = %d, want 400", r.status)
	}

	r2 := e.call(woKey, http.MethodPut, fmt.Sprintf("/api/v1/pools/backups/uploads/%s/parts/2", upload.ID), part2)
	if r2.status != http.StatusOK {
		t.Fatalf("put part 2 status = %d: %s", r2.status, r2.body)
	}
	var mp2 store.MultipartPart
	r2.decode(t, &mp2)
	if r2.header.Get("ETag") != `"`+mp2.ETag+`"` {
		t.Fatalf("ETag header = %q, want %q", r2.header.Get("ETag"), `"`+mp2.ETag+`"`)
	}

	r1 := e.call(woKey, http.MethodPut, fmt.Sprintf("/api/v1/pools/backups/uploads/%s/parts/1", upload.ID), part1, "X-Content-SHA256", hex1)
	if r1.status != http.StatusOK {
		t.Fatalf("put part 1 status = %d: %s", r1.status, r1.body)
	}
	var mp1 store.MultipartPart
	r1.decode(t, &mp1)

	// List uploads & get upload parts (resume inspection).
	rList := e.call(woKey, http.MethodGet, "/api/v1/pools/backups/uploads", nil)
	if rList.status != http.StatusOK {
		t.Fatalf("list uploads status = %d", rList.status)
	}
	var listed struct {
		Uploads []store.MultipartUpload `json:"uploads"`
	}
	rList.decode(t, &listed)
	if len(listed.Uploads) != 1 || listed.Uploads[0].PartCount != 2 || listed.Uploads[0].UploadedBytes != 8000 {
		t.Fatalf("unexpected listed uploads: %+v", listed.Uploads)
	}

	rGet := e.call(woKey, http.MethodGet, "/api/v1/pools/backups/uploads/"+upload.ID, nil)
	if rGet.status != http.StatusOK {
		t.Fatalf("get upload status = %d", rGet.status)
	}
	var detail struct {
		Upload store.MultipartUpload `json:"upload"`
		Parts  []store.MultipartPart `json:"parts"`
	}
	rGet.decode(t, &detail)
	if len(detail.Parts) != 2 || detail.Parts[0].PartNumber != 1 || detail.Parts[1].PartNumber != 2 {
		t.Fatalf("unexpected upload detail: %+v", detail)
	}

	// Complete multipart upload.
	rComp := e.call(woKey, http.MethodPost, "/api/v1/pools/backups/uploads/"+upload.ID+"/complete", map[string]any{
		"parts": []map[string]any{
			{"part_number": 1, "etag": mp1.ETag},
			{"part_number": 2, "etag": mp2.ETag},
		},
	})
	if rComp.status != http.StatusAccepted {
		t.Fatalf("complete status = %d: %s", rComp.status, rComp.body)
	}
	var completed struct {
		Task store.Task       `json:"task"`
		File store.FileRecord `json:"file"`
	}
	rComp.decode(t, &completed)
	e.waitTask(completed.Task.ID, store.TaskStatusSucceeded)

	// Restore and verify downloaded bytes match part1 + part2.
	rRes := e.call(adminKey, http.MethodPost, fmt.Sprintf("/api/v1/pools/backups/files/%s/restore", completed.File.ID), nil)
	if rRes.status != http.StatusAccepted {
		t.Fatalf("restore status = %d: %s", rRes.status, rRes.body)
	}
	var resTask struct {
		Task store.Task `json:"task"`
	}
	rRes.decode(t, &resTask)
	rdone := e.waitTask(resTask.Task.ID, store.TaskStatusSucceeded)
	rDl := e.call(adminKey, http.MethodGet, fmt.Sprintf("/api/v1/tasks/%s/download", rdone.ID), nil)
	if rDl.status != http.StatusOK {
		t.Fatalf("download status = %d", rDl.status)
	}
	want := append(append([]byte(nil), part1...), part2...)
	if !bytes.Equal(rDl.body, want) {
		t.Fatalf("downloaded bytes mismatch (got %d, want %d)", len(rDl.body), len(want))
	}

	// Abort flow.
	rInit2 := e.call(adminKey, http.MethodPost, "/api/v1/pools/backups/uploads", map[string]any{"object_key": "abort.bin"})
	if rInit2.status != http.StatusCreated {
		t.Fatalf("init2 status = %d", rInit2.status)
	}
	var u2 store.MultipartUpload
	rInit2.decode(t, &u2)
	if rAb := e.call(adminKey, http.MethodDelete, "/api/v1/pools/backups/uploads/"+u2.ID, nil); rAb.status != http.StatusNoContent {
		t.Fatalf("abort status = %d, want 204", rAb.status)
	}
	if rGone := e.call(adminKey, http.MethodGet, "/api/v1/pools/backups/uploads/"+u2.ID, nil); rGone.status != http.StatusNotFound {
		t.Fatalf("get aborted status = %d, want 404", rGone.status)
	}
}
