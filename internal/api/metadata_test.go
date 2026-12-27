package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ghoti-cat/octopus/internal/store"
)

func TestFileMetadataEndpoints(t *testing.T) {
	e := newEnv(t, "OCT001L6")
	e.createPool("backup", "OCT001L6")

	p, err := e.st.GetPool(e.ctx, "backup")
	if err != nil {
		t.Fatal(err)
	}
	_, roKey, err := e.st.CreateAPIKey(e.ctx, "ro-meta", store.RolePoolScoped, []store.APIKeyPermission{
		{PoolID: p.ID, CanRead: true, CanWrite: false},
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Raw stream upload with X-Octopus-Metadata header.
	rep := e.call(adminKey, http.MethodPost, "/api/v1/pools/backup/files?key=orca/raw.tar&content_type=application/x-tar",
		[]byte("raw-payload"), "X-Octopus-Metadata", `{"vmid":900,"vmtype":"qemu"}`)
	if rep.status != http.StatusAccepted {
		t.Fatalf("raw upload status = %d: %s", rep.status, rep.body)
	}
	var upResp struct {
		Task store.Task       `json:"task"`
		File store.FileRecord `json:"file"`
	}
	rep.decode(t, &upResp)
	if string(upResp.File.Metadata) != `{"vmid":900,"vmtype":"qemu"}` {
		t.Fatalf("raw upload metadata = %s", upResp.File.Metadata)
	}
	e.waitTask(upResp.Task.ID, store.TaskStatusSucceeded)

	// 2. PATCH metadata (read-only key rejected, write key succeeds).
	patchPath := fmt.Sprintf("/api/v1/pools/backup/files/%s", upResp.File.ID)
	if r := e.call(roKey, http.MethodPatch, patchPath, map[string]any{"metadata": map[string]any{"notes": "no"}}); r.status != http.StatusForbidden {
		t.Fatalf("ro PATCH status = %d, want 403", r.status)
	}
	pr := e.call(adminKey, http.MethodPatch, patchPath, map[string]any{
		"metadata": map[string]any{"vmid": 900, "notes": "important", "protected": true},
	})
	if pr.status != http.StatusOK {
		t.Fatalf("PATCH status = %d: %s", pr.status, pr.body)
	}
	var patched store.FileRecord
	pr.decode(t, &patched)
	var metaMap map[string]any
	if err := json.Unmarshal(patched.Metadata, &metaMap); err != nil {
		t.Fatalf("decode patched metadata: %v", err)
	}
	if metaMap["notes"] != "important" || metaMap["protected"] != true {
		t.Fatalf("unexpected patched metadata: %s", patched.Metadata)
	}

	// 3. multipart/form-data upload with metadata field.
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("file", "form.tar")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write([]byte("form-payload")); err != nil {
		t.Fatal(err)
	}
	if err := mw.WriteField("key", "orca/form.tar"); err != nil {
		t.Fatal(err)
	}
	if err := mw.WriteField("metadata", `{"vmid":901,"vmtype":"lxc"}`); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/pools/backup/files", &body)
	req.Header.Set("Authorization", "Bearer "+adminKey)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	e.srv.Config.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("form upload status = %d: %s", rec.Code, rec.Body.String())
	}
	var formResp struct {
		Task store.Task       `json:"task"`
		File store.FileRecord `json:"file"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &formResp); err != nil {
		t.Fatal(err)
	}
	if string(formResp.File.Metadata) != `{"vmid":901,"vmtype":"lxc"}` {
		t.Fatalf("form upload metadata = %s", formResp.File.Metadata)
	}
	e.waitTask(formResp.Task.ID, store.TaskStatusSucceeded)

	// 4. S3-style multipart upload with initial metadata overridden on complete.
	ir := e.call(adminKey, http.MethodPost, "/api/v1/pools/backup/uploads", map[string]any{
		"object_key":   "orca/mp.tar",
		"content_type": "application/x-tar",
		"metadata":     map[string]any{"vmid": 902, "stage": "init"},
	})
	if ir.status != http.StatusCreated {
		t.Fatalf("multipart initiate status = %d: %s", ir.status, ir.body)
	}
	var upload store.MultipartUpload
	ir.decode(t, &upload)
	if string(upload.Metadata) != `{"stage":"init","vmid":902}` {
		t.Fatalf("initiate metadata = %s", upload.Metadata)
	}
	p1r := e.call(adminKey, http.MethodPut, fmt.Sprintf("/api/v1/pools/backup/uploads/%s/parts/1", upload.ID), []byte("part-1-data"))
	if p1r.status != http.StatusOK {
		t.Fatalf("put part status = %d: %s", p1r.status, p1r.body)
	}
	var part store.MultipartPart
	p1r.decode(t, &part)

	cr := e.call(adminKey, http.MethodPost, fmt.Sprintf("/api/v1/pools/backup/uploads/%s/complete", upload.ID), map[string]any{
		"parts":    []map[string]any{{"part_number": 1, "etag": part.ETag}},
		"metadata": map[string]any{"vmid": 902, "stage": "complete"},
	})
	if cr.status != http.StatusAccepted {
		t.Fatalf("complete status = %d: %s", cr.status, cr.body)
	}
	var compResp struct {
		Task store.Task       `json:"task"`
		File store.FileRecord `json:"file"`
	}
	cr.decode(t, &compResp)
	if string(compResp.File.Metadata) != `{"stage":"complete","vmid":902}` {
		t.Fatalf("complete metadata = %s", compResp.File.Metadata)
	}
	e.waitTask(compResp.Task.ID, store.TaskStatusSucceeded)

	// 5. List files returns metadata on every entry.
	lr := e.call(adminKey, http.MethodGet, "/api/v1/pools/backup/files?prefix=orca/", nil)
	if lr.status != http.StatusOK {
		t.Fatalf("list files status = %d: %s", lr.status, lr.body)
	}
	var list store.FileListResult
	lr.decode(t, &list)
	if len(list.Files) != 3 {
		t.Fatalf("listed %d files, want 3", len(list.Files))
	}
	for _, f := range list.Files {
		if len(f.Metadata) == 0 {
			t.Fatalf("file %s missing metadata in list response", f.ObjectKey)
		}
	}
}
