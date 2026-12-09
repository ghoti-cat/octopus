package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ghoti-cat/octopus/internal/engine"
	"github.com/ghoti-cat/octopus/internal/store"
	"github.com/ghoti-cat/octopus/internal/tape"
)

const (
	adminKey = "oct_test_admin_key"
	block    = 4096
	tapeCap  = 16 * block
)

type env struct {
	t    *testing.T
	ctx  context.Context
	root string
	st   *store.Store
	lib  *tape.MockLibrary
	eng  *engine.Engine
	srv  *httptest.Server
}

func newEnv(t *testing.T, tapes ...string) *env {
	t.Helper()
	ctx := t.Context()
	root := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(root, "octopus.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.EnsureBootstrapKey(ctx, adminKey); err != nil {
		t.Fatal(err)
	}
	lib, err := tape.NewMockLibrary(tape.MockConfig{
		RootDir: filepath.Join(root, "mock"), SlotCount: len(tapes) + 2, TapeCapacityBytes: tapeCap,
		InitialTapes: tapes, Drives: []tape.MockDriveConfig{{ID: "drive-0", ChangerAddress: 0}},
	})
	if err != nil {
		t.Fatal(err)
	}
	eng, err := engine.New(st, lib, lib.Drives(), engine.Options{
		StagingDir: filepath.Join(root, "staging"), BlockSize: block, RestoreRetention: time.Hour,
		ProgressInterval: time.Millisecond, PollInterval: 20 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Close)
	srv := httptest.NewServer(New(st, eng, Options{Driver: "mock", TokenSecret: []byte("secret")}).Handler())
	t.Cleanup(srv.Close)
	return &env{t: t, ctx: ctx, root: root, st: st, lib: lib, eng: eng, srv: srv}
}

type reply struct {
	status int
	body   []byte
	header http.Header
}

func (r reply) decode(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(r.body, v); err != nil {
		t.Fatalf("decode %s: %v", r.body, err)
	}
}

func (r reply) errorCode(t *testing.T) string {
	t.Helper()
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	r.decode(t, &e)
	return e.Error.Code
}

// call issues a request with an API key; body may be nil, []byte, or a value
// encoded as JSON.
func (e *env) call(key, method, path string, body any, hdr ...string) reply {
	e.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		rd = bytes.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			e.t.Fatal(err)
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(e.ctx, method, e.srv.URL+path, rd)
	if err != nil {
		e.t.Fatal(err)
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	return reply{status: resp.StatusCode, body: data, header: resp.Header}
}

func (e *env) expect(want int, key, method, path string, body any) reply {
	e.t.Helper()
	r := e.call(key, method, path, body)
	if r.status != want {
		e.t.Fatalf("%s %s = %d, want %d: %s", method, path, r.status, want, r.body)
	}
	return r
}

func (e *env) createPool(name string, tags ...string) store.Pool {
	e.t.Helper()
	var p store.Pool
	e.expect(http.StatusCreated, adminKey, "POST", "/api/v1/pools", map[string]any{"name": name}).decode(e.t, &p)
	if len(tags) > 0 {
		e.expect(http.StatusOK, adminKey, "POST", "/api/v1/pools/"+name+"/tapes", map[string]any{"volume_tags": tags})
	}
	return p
}

type submitted struct {
	Task store.Task       `json:"task"`
	File store.FileRecord `json:"file"`
}

func (e *env) waitTask(id, want string) store.Task {
	e.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		var task store.Task
		e.expect(http.StatusOK, adminKey, "GET", "/api/v1/tasks/"+id, nil).decode(e.t, &task)
		switch task.Status {
		case store.TaskStatusSucceeded, store.TaskStatusFailed, store.TaskStatusCancelled:
			if task.Status != want {
				e.t.Fatalf("task %s ended %s, want %s: %s", id, task.Status, want, task.ErrorMessage)
			}
			return task
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatalf("task %s did not finish", id)
	return store.Task{}
}

func (e *env) upload(key, pool, objectKey string, data []byte) store.FileRecord {
	e.t.Helper()
	var s submitted
	e.expect(http.StatusAccepted, key, "POST", "/api/v1/pools/"+pool+"/files?key="+objectKey+"&content_type=video/mp4", data).decode(e.t, &s)
	e.waitTask(s.Task.ID, store.TaskStatusSucceeded)
	return s.File
}

func payload(n int, seed byte) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*31) ^ seed
	}
	return b
}

func (e *env) unloadAll() {
	e.t.Helper()
	r := e.call(adminKey, "POST", "/api/v1/hardware/drives/drive-0/unload", map[string]any{})
	if r.status == http.StatusConflict {
		return
	}
	if r.status != http.StatusAccepted {
		e.t.Fatalf("unload = %d: %s", r.status, r.body)
	}
	var s submitted
	r.decode(e.t, &s)
	e.waitTask(s.Task.ID, store.TaskStatusSucceeded)
}

func TestHealthAuthAndStaticFallback(t *testing.T) {
	e := newEnv(t, "OCT001L6")
	if r := e.call("", "GET", "/api/v1/healthz", nil); r.status != http.StatusOK || !strings.Contains(string(r.body), `"ok"`) {
		t.Fatalf("healthz = %d %s", r.status, r.body)
	}
	if r := e.call("", "GET", "/api/v1/pools", nil); r.status != http.StatusUnauthorized || r.errorCode(t) != "unauthorized" {
		t.Fatalf("missing key = %d %s", r.status, r.body)
	}
	if r := e.call("bogus", "GET", "/api/v1/pools", nil); r.status != http.StatusUnauthorized {
		t.Fatalf("bad key = %d", r.status)
	}
	if r := e.call("", "GET", "/api/v1/auth/me", nil, "X-API-Key", adminKey); r.status != http.StatusOK || !strings.Contains(string(r.body), store.RoleFullAccess) {
		t.Fatalf("X-API-Key me = %d %s", r.status, r.body)
	}
	if r := e.call(adminKey, "GET", "/api/v1/nope", nil); r.status != http.StatusNotFound || r.errorCode(t) != "not_found" {
		t.Fatalf("unknown api route = %d %s", r.status, r.body)
	}
	r := e.call("", "GET", "/pools/some/client/route", nil)
	if r.status != http.StatusOK || !strings.Contains(string(r.body), "<html") {
		t.Fatalf("spa fallback = %d", r.status)
	}
	var ov struct {
		Drives     []engine.DriveState `json:"drives"`
		TapeCounts tapeCounts          `json:"tape_counts"`
		Staging    engine.StagingUsage `json:"staging"`
	}
	e.expect(http.StatusOK, adminKey, "GET", "/api/v1/overview", nil).decode(t, &ov)
	if len(ov.Drives) != 1 || ov.TapeCounts.Usable != 1 || ov.Staging.Path == "" {
		t.Fatalf("overview = %+v", ov)
	}
}

func TestScopedAPIKeys(t *testing.T) {
	e := newEnv(t, "OCT001L6", "OCT002L6")
	a := e.createPool("alpha", "OCT001L6")
	e.createPool("beta", "OCT002L6")

	var created struct {
		Key    store.APIKey `json:"key"`
		RawKey string       `json:"raw_key"`
	}
	e.expect(http.StatusCreated, adminKey, "POST", "/api/v1/keys", map[string]any{
		"name": "reader", "role": store.RolePoolScoped,
		"permissions": []map[string]any{{"pool_id": a.ID, "can_read": true, "can_write": false}},
	}).decode(t, &created)
	reader := created.RawKey
	e.expect(http.StatusCreated, adminKey, "POST", "/api/v1/keys", map[string]any{
		"name": "writer", "role": store.RolePoolScoped,
		"permissions": []map[string]any{{"pool_id": "alpha", "can_read": true, "can_write": true}},
	}).decode(t, &created)
	writer := created.RawKey

	var me store.APIKey
	e.expect(http.StatusOK, reader, "GET", "/api/v1/auth/me", nil).decode(t, &me)
	if me.Role != store.RolePoolScoped || len(me.Permissions) != 1 || me.Permissions[0].PoolName != "alpha" {
		t.Fatalf("me = %+v", me)
	}
	var pools struct {
		Pools []store.Pool `json:"pools"`
	}
	e.expect(http.StatusOK, reader, "GET", "/api/v1/pools", nil).decode(t, &pools)
	if len(pools.Pools) != 1 || pools.Pools[0].Name != "alpha" {
		t.Fatalf("scoped pools = %+v", pools.Pools)
	}
	e.expect(http.StatusNotFound, reader, "GET", "/api/v1/pools/beta/files", nil)
	e.expect(http.StatusNotFound, reader, "GET", "/api/v1/tasks?pool=beta", nil)
	e.expect(http.StatusForbidden, reader, "POST", "/api/v1/pools/alpha/files?key=x", []byte("data"))
	e.expect(http.StatusForbidden, reader, "GET", "/api/v1/hardware", nil)
	e.expect(http.StatusForbidden, writer, "POST", "/api/v1/pools", map[string]any{"name": "gamma"})
	e.expect(http.StatusForbidden, writer, "GET", "/api/v1/keys", nil)

	f := e.upload(writer, "alpha", "cam/1.mp4", payload(1000, 1))
	e.expect(http.StatusOK, reader, "GET", "/api/v1/pools/alpha/files/"+f.ID, nil)
	e.expect(http.StatusForbidden, reader, "DELETE", "/api/v1/pools/alpha/files/"+f.ID, nil)
	var tasks struct {
		Tasks []store.Task `json:"tasks"`
	}
	e.expect(http.StatusOK, reader, "GET", "/api/v1/tasks?pool=alpha&type=archive", nil).decode(t, &tasks)
	if len(tasks.Tasks) != 1 {
		t.Fatalf("scoped tasks = %d", len(tasks.Tasks))
	}
	e.expect(http.StatusNoContent, writer, "DELETE", "/api/v1/pools/alpha/files/"+f.ID, nil)
	e.expect(http.StatusConflict, adminKey, "DELETE", "/api/v1/keys/"+mustAdminID(t, e), nil)
	e.expect(http.StatusNoContent, adminKey, "DELETE", "/api/v1/keys/"+me.ID, nil)
	e.expect(http.StatusUnauthorized, reader, "GET", "/api/v1/auth/me", nil)
}

func mustAdminID(t *testing.T, e *env) string {
	t.Helper()
	var me store.APIKey
	e.expect(http.StatusOK, adminKey, "GET", "/api/v1/auth/me", nil).decode(t, &me)
	return me.ID
}

func TestPoolSeqAppendAndConfirmedTapeRemoval(t *testing.T) {
	e := newEnv(t, "OCT001L6", "OCT002L6", "OCT003L6", "CLNU00L1")
	e.createPool("vm", "OCT002L6")
	e.expect(http.StatusOK, adminKey, "POST", "/api/v1/pools/vm/tapes", map[string]any{"volume_tags": []string{"OCT001L6"}})
	r := e.call(adminKey, "POST", "/api/v1/pools/vm/tapes", map[string]any{"volume_tags": []string{"CLNU00L1"}})
	if r.status < 400 || r.status >= 500 {
		t.Fatalf("assign cleaning cartridge = %d %s", r.status, r.body)
	}
	var detail struct {
		Pool  store.Pool   `json:"pool"`
		Tapes []store.Tape `json:"tapes"`
	}
	e.expect(http.StatusOK, adminKey, "GET", "/api/v1/pools/vm", nil).decode(t, &detail)
	if len(detail.Tapes) != 2 || detail.Tapes[0].VolumeTag != "OCT002L6" || detail.Tapes[1].VolumeTag != "OCT001L6" {
		t.Fatalf("pool tapes = %+v", detail.Tapes)
	}

	spanned := e.upload(adminKey, "vm", "pve/big.vma", payload(20*block, 2))
	e.upload(adminKey, "vm", "pve/small.vma", payload(block, 3))

	var impact impactResponse
	e.expect(http.StatusOK, adminKey, "GET", "/api/v1/pools/vm/tapes/OCT002L6/removal-impact", nil).decode(t, &impact)
	if !impact.RequiresConfirm || len(impact.AffectedFiles) != 1 || impact.AffectedFiles[0].ID != spanned.ID {
		t.Fatalf("impact = %+v", impact)
	}
	if r := e.call(adminKey, "DELETE", "/api/v1/pools/vm/tapes/OCT002L6", nil); r.status != http.StatusConflict || r.errorCode(t) != "confirmation_required" {
		t.Fatalf("unconfirmed removal = %d %s", r.status, r.body)
	}
	e.expect(http.StatusNoContent, adminKey, "DELETE", "/api/v1/pools/vm/tapes/OCT002L6?confirm=true", nil)
	e.expect(http.StatusNotFound, adminKey, "GET", "/api/v1/pools/vm/files/"+spanned.ID, nil)
	e.expect(http.StatusOK, adminKey, "GET", "/api/v1/pools/vm", nil).decode(t, &detail)
	if len(detail.Tapes) != 1 || detail.Tapes[0].VolumeTag != "OCT001L6" {
		t.Fatalf("pool tapes after removal = %+v", detail.Tapes)
	}
	e.expect(http.StatusNotFound, adminKey, "GET", "/api/v1/pools/vm/tapes/OCT003L6/removal-impact", nil)
}

func TestPseudoFoldersSoftDeleteAndMultipartUpload(t *testing.T) {
	e := newEnv(t, "OCT001L6", "OCT002L6")
	e.createPool("vm", "OCT001L6", "OCT002L6")
	e.upload(adminKey, "vm", "pve/node1/a.vma", payload(100, 1))
	b := e.upload(adminKey, "vm", "pve/b.vma", payload(200, 2))

	var mp bytes.Buffer
	w := multipart.NewWriter(&mp)
	_ = w.WriteField("key", "pve/node2/c.vma")
	fw, _ := w.CreateFormFile("file", "c.vma")
	_, _ = fw.Write(payload(300, 3))
	_ = w.Close()
	r := e.call(adminKey, "POST", "/api/v1/pools/vm/files", mp.Bytes(), "Content-Type", w.FormDataContentType())
	if r.status != http.StatusAccepted {
		t.Fatalf("multipart upload = %d %s", r.status, r.body)
	}
	var s submitted
	r.decode(t, &s)
	e.waitTask(s.Task.ID, store.TaskStatusSucceeded)

	var list store.FileListResult
	e.expect(http.StatusOK, adminKey, "GET", "/api/v1/pools/vm/files?prefix=pve/&delimiter=/", nil).decode(t, &list)
	var folders []string
	for _, f := range list.Folders {
		folders = append(folders, f.Prefix)
	}
	if !slices.Equal(folders, []string{"pve/node1/", "pve/node2/"}) || len(list.Files) != 1 || list.Files[0].ID != b.ID {
		t.Fatalf("listing = folders %v files %+v", folders, list.Files)
	}

	e.unloadAll()
	before := tapeDir(t, e, "OCT001L6")
	e.expect(http.StatusNoContent, adminKey, "DELETE", "/api/v1/pools/vm/files/"+b.ID, nil)
	var del struct {
		DeletedCount int `json:"deleted_count"`
	}
	e.expect(http.StatusOK, adminKey, "POST", "/api/v1/pools/vm/folders/delete", map[string]any{"prefix": "pve/node1"}).decode(t, &del)
	if del.DeletedCount != 1 {
		t.Fatalf("deleted_count = %d", del.DeletedCount)
	}
	if after := tapeDir(t, e, "OCT001L6"); !slices.Equal(before, after) {
		t.Fatalf("soft delete touched tape: %v -> %v", before, after)
	}
	e.expect(http.StatusOK, adminKey, "GET", "/api/v1/pools/vm/files?prefix=pve/&delimiter=/", nil).decode(t, &list)
	if len(list.Folders) != 1 || len(list.Files) != 0 {
		t.Fatalf("listing after delete = %+v", list)
	}
	e.expect(http.StatusOK, adminKey, "GET", "/api/v1/pools/vm/files?q=b.vma&include_deleted=true", nil).decode(t, &list)
	if len(list.Files) != 1 || list.Files[0].Status != store.FileStatusDeleted {
		t.Fatalf("include_deleted listing = %+v", list.Files)
	}
	e.expect(http.StatusBadRequest, adminKey, "POST", "/api/v1/pools/vm/folders/delete", map[string]any{"prefix": "/"})

	var plan engine.ReorganizePlan
	e.expect(http.StatusOK, adminKey, "GET", "/api/v1/pools/vm/reorganize/plan", nil).decode(t, &plan)
	if plan.PoolName != "vm" || plan.ProposedPoolSeq == nil {
		t.Fatalf("plan = %+v", plan)
	}
}

func tapeDir(t *testing.T, e *env, tag string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(e.root, "mock", "tapes", tag))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, en := range entries {
		info, _ := en.Info()
		out = append(out, fmt.Sprintf("%s:%d:%d", en.Name(), info.Size(), info.ModTime().UnixNano()))
	}
	return out
}

func TestRestoreDownloadAndMissingTape(t *testing.T) {
	e := newEnv(t, "OCT001L6", "OCT002L6")
	e.createPool("vm", "OCT001L6", "OCT002L6")
	data := payload(20*block, 9)
	f := e.upload(adminKey, "vm", "pve/vm-100.vma", data)

	e.unloadAll()
	if err := e.lib.RemoveCartridge("OCT002L6"); err != nil {
		t.Fatal(err)
	}
	var sync1 submitted
	e.expect(http.StatusAccepted, adminKey, "POST", "/api/v1/hardware/sync", nil).decode(t, &sync1)
	e.waitTask(sync1.Task.ID, store.TaskStatusSucceeded)
	var rec store.FileRecord
	e.expect(http.StatusOK, adminKey, "GET", "/api/v1/pools/vm/files/"+f.ID, nil).decode(t, &rec)
	if rec.Available || !slices.Equal(rec.MissingVolumes, []string{"OCT002L6"}) || len(rec.Fragments) != 2 {
		t.Fatalf("file with missing tape = %+v", rec)
	}
	r := e.call(adminKey, "POST", "/api/v1/pools/vm/files/"+f.ID+"/restore", nil)
	var body struct {
		Error errorDetail `json:"error"`
	}
	r.decode(t, &body)
	if r.status != http.StatusConflict || body.Error.Code != "file_unavailable" || !slices.Equal(body.Error.MissingVolumes, []string{"OCT002L6"}) {
		t.Fatalf("restore unavailable = %d %s", r.status, r.body)
	}
	if err := e.lib.InsertCartridge(2, "OCT002L6"); err != nil {
		t.Fatal(err)
	}
	var sync2 submitted
	e.expect(http.StatusAccepted, adminKey, "POST", "/api/v1/hardware/sync", nil).decode(t, &sync2)
	e.waitTask(sync2.Task.ID, store.TaskStatusSucceeded)

	var s submitted
	e.expect(http.StatusAccepted, adminKey, "POST", "/api/v1/pools/vm/files/"+f.ID+"/restore", nil).decode(t, &s)
	e.waitTask(s.Task.ID, store.TaskStatusSucceeded)

	var tok struct {
		Token string `json:"token"`
		URL   string `json:"url"`
	}
	e.expect(http.StatusOK, adminKey, "POST", "/api/v1/tasks/"+s.Task.ID+"/download-token", nil).decode(t, &tok)
	r = e.call("", "GET", tok.URL, nil)
	if r.status != http.StatusOK || !bytes.Equal(r.body, data) || r.header.Get("Content-Type") != "video/mp4" ||
		!strings.Contains(r.header.Get("Content-Disposition"), "vm-100.vma") {
		t.Fatalf("token download = %d (%d bytes) %v", r.status, len(r.body), r.header)
	}
	r = e.call(adminKey, "GET", "/api/v1/tasks/"+s.Task.ID+"/download", nil, "Range", "bytes=10-19")
	if r.status != http.StatusPartialContent || !bytes.Equal(r.body, data[10:20]) {
		t.Fatalf("range download = %d %q", r.status, r.body)
	}
	if r := e.call("", "GET", "/api/v1/tasks/"+s.Task.ID+"/download?token=1.bad", nil); r.status != http.StatusUnauthorized {
		t.Fatalf("bad token = %d", r.status)
	}
	if r := e.call("", "GET", "/api/v1/tasks/"+s.Task.ID+"/download", nil); r.status != http.StatusUnauthorized {
		t.Fatalf("anonymous download = %d", r.status)
	}
}

func TestHardwareTapesAndReorganizeEndpoints(t *testing.T) {
	e := newEnv(t, "OCT001L6", "OCT002L6", "", "CLNU00L1")
	var hw hardwareResponse
	e.expect(http.StatusOK, adminKey, "GET", "/api/v1/hardware", nil).decode(t, &hw)
	if hw.Driver != "mock" || len(hw.Slots) != 6 || len(hw.Tapes) != 2 || len(hw.Drives) != 1 {
		t.Fatalf("hardware = %+v", hw)
	}
	if !hw.Slots[2].Unsupported || hw.Slots[2].Reason != tape.ReasonUnlabeled || hw.Slots[3].Reason != tape.ReasonCleaning {
		t.Fatalf("unsupported slots = %+v", hw.Slots)
	}
	if r := e.call(adminKey, "POST", "/api/v1/hardware/drives/drive-0/load", map[string]int{"slot": 4}); r.status != http.StatusBadRequest || r.errorCode(t) != "unsupported_media" {
		t.Fatalf("load cleaning = %d %s", r.status, r.body)
	}
	var loadSub submitted
	e.expect(http.StatusAccepted, adminKey, "POST", "/api/v1/hardware/drives/drive-0/load", map[string]int{"slot": 1}).decode(t, &loadSub)
	e.waitTask(loadSub.Task.ID, store.TaskStatusSucceeded)
	e.expect(http.StatusOK, adminKey, "GET", "/api/v1/hardware", nil).decode(t, &hw)
	if !hw.Drives[0].Loaded || hw.Drives[0].VolumeTag != "OCT001L6" {
		t.Fatalf("after load drives = %+v", hw.Drives)
	}
	// Loading another slot into a loaded drive automatically swaps cartridges asynchronously.
	var swapSub submitted
	e.expect(http.StatusAccepted, adminKey, "POST", "/api/v1/hardware/drives/drive-0/load", map[string]int{"slot": 2}).decode(t, &swapSub)
	e.waitTask(swapSub.Task.ID, store.TaskStatusSucceeded)
	e.expect(http.StatusOK, adminKey, "GET", "/api/v1/hardware", nil).decode(t, &hw)
	if !hw.Drives[0].Loaded || hw.Drives[0].VolumeTag != "OCT002L6" {
		t.Fatalf("after swap drives = %+v", hw.Drives)
	}
	var unloadSub submitted
	e.expect(http.StatusAccepted, adminKey, "POST", "/api/v1/hardware/drives/drive-0/unload", map[string]any{}).decode(t, &unloadSub)
	e.waitTask(unloadSub.Task.ID, store.TaskStatusSucceeded)

	// Operation logs should record both user actions and async task completions.
	var logResp struct {
		Logs []store.OperationLog `json:"logs"`
	}
	e.expect(http.StatusOK, adminKey, "GET", "/api/v1/logs", nil).decode(t, &logResp)
	if len(logResp.Logs) < 3 {
		t.Fatalf("expected operation logs, got %+v", logResp.Logs)
	}

	e.createPool("vm", "OCT001L6", "OCT002L6")
	f := e.upload(adminKey, "vm", "a.bin", payload(block, 1))
	e.expect(http.StatusNoContent, adminKey, "DELETE", "/api/v1/pools/vm/files/"+f.ID, nil)

	var plan engine.ReorganizePlan
	e.expect(http.StatusOK, adminKey, "POST", "/api/v1/pools/vm/reorganize/plan", map[string]bool{"force": true}).decode(t, &plan)
	if !plan.CanReorganize || plan.Strategy != engine.StrategyZeroIO || !slices.Equal(plan.ZeroIOTapes, []string{"OCT001L6"}) {
		t.Fatalf("plan = %+v", plan)
	}
	var started struct {
		Task store.Task            `json:"task"`
		Plan engine.ReorganizePlan `json:"plan"`
	}
	e.expect(http.StatusAccepted, adminKey, "POST", "/api/v1/pools/vm/reorganize", map[string]any{}).decode(t, &started)
	e.waitTask(started.Task.ID, store.TaskStatusSucceeded)
	if r := e.call(adminKey, "POST", "/api/v1/pools/vm/reorganize", nil); r.status != http.StatusConflict || r.errorCode(t) != "nothing_to_reorganize" {
		t.Fatalf("second reorganize = %d %s", r.status, r.body)
	}

	var tp store.Tape
	e.expect(http.StatusOK, adminKey, "PATCH", "/api/v1/tapes/OCT002L6", map[string]string{"status": store.TapeStatusDamaged}).decode(t, &tp)
	if tp.Status != store.TapeStatusDamaged || tp.Available {
		t.Fatalf("damaged tape = %+v", tp)
	}
	var started2 submitted
	e.expect(http.StatusAccepted, adminKey, "POST", "/api/v1/tapes/OCT001L6/scan", nil).decode(t, &started2)
	e.waitTask(started2.Task.ID, store.TaskStatusSucceeded)
	var impact impactResponse
	e.expect(http.StatusOK, adminKey, "GET", "/api/v1/tapes/OCT002L6/delete-impact", nil).decode(t, &impact)
	if impact.RequiresConfirm {
		t.Fatalf("impact = %+v", impact)
	}
	e.expect(http.StatusNoContent, adminKey, "DELETE", "/api/v1/tapes/OCT002L6", nil)
	e.expect(http.StatusNotFound, adminKey, "GET", "/api/v1/tapes/OCT002L6/delete-impact", nil)
}

func TestTaskCancelAndDownloadNotReady(t *testing.T) {
	e := newEnv(t, "OCT001L6")
	e.createPool("vm")
	var s submitted
	e.expect(http.StatusAccepted, adminKey, "POST", "/api/v1/pools/vm/files?key=a.bin", payload(10, 1)).decode(t, &s)
	task := e.waitTask(s.Task.ID, store.TaskStatusFailed) // pool has no tapes
	if task.ErrorMessage == "" {
		t.Fatal("expected error message")
	}
	if r := e.call(adminKey, "POST", "/api/v1/tasks/"+s.Task.ID+"/cancel", nil); r.status != http.StatusConflict || r.errorCode(t) != "task_finished" {
		t.Fatalf("cancel finished = %d %s", r.status, r.body)
	}
	if r := e.call(adminKey, "POST", "/api/v1/tasks/"+s.Task.ID+"/download-token", nil); r.status != http.StatusConflict {
		t.Fatalf("download-token not ready = %d", r.status)
	}
	e.expect(http.StatusBadRequest, adminKey, "POST", "/api/v1/pools/vm/files", []byte("x"))
	e.expect(http.StatusBadRequest, adminKey, "POST", "/api/v1/pools", []byte(`{"name":"x"}{"extra":1}`))
	e.expect(http.StatusBadRequest, adminKey, "POST", "/api/v1/pools", bytes.Repeat([]byte(" "), (1<<20)+2))
	e.expect(http.StatusNotFound, adminKey, "GET", "/api/v1/tasks/does-not-exist", nil)
	e.expect(http.StatusNoContent, adminKey, "DELETE", "/api/v1/pools/vm", nil)
}

func TestTokenSigner(t *testing.T) {
	now := time.Unix(1_000, 0)
	s := &tokenSigner{secret: []byte("k"), ttl: time.Minute, now: func() time.Time { return now }}
	tok, _ := s.Issue("task-1")
	if !s.Verify("task-1", tok) || s.Verify("task-2", tok) || s.Verify("task-1", tok+"x") || s.Verify("task-1", "garbage") {
		t.Fatal("token verification mismatch")
	}
	now = now.Add(2 * time.Minute)
	if s.Verify("task-1", tok) {
		t.Fatal("expired token accepted")
	}
}
