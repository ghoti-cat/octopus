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
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/ghoti-cat/octopus/internal/engine"
	"github.com/ghoti-cat/octopus/internal/store"
	"github.com/ghoti-cat/octopus/internal/tape"
	"github.com/ghoti-cat/octopus/internal/testutil"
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
	return testutil.WaitTask(e.t, id, want, func() (store.Task, string, string, error) {
		var task store.Task
		e.expect(http.StatusOK, adminKey, "GET", "/api/v1/tasks/"+id, nil).decode(e.t, &task)
		return task, task.Status, task.ErrorMessage, nil
	})
}

func (e *env) upload(key, pool, objectKey string, data []byte) store.FileRecord {
	e.t.Helper()
	var s submitted
	e.expect(http.StatusAccepted, key, "POST", "/api/v1/pools/"+pool+"/files?key="+objectKey+"&content_type=video/mp4", data).decode(e.t, &s)
	e.waitTask(s.Task.ID, store.TaskStatusSucceeded)
	return s.File
}

func payload(n int, seed byte) []byte {
	return testutil.Payload(n, uint64(seed))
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

func TestOverviewCountsAllVisibleActiveTasks(t *testing.T) {
	e := newEnv(t, "OCT001L6", "OCT002L6")
	a := e.createPool("alpha", "OCT001L6")
	b := e.createPool("beta", "OCT002L6")
	_, writer, err := e.st.CreateAPIKey(e.ctx, "writer", store.RolePoolScoped, []store.APIKeyPermission{{PoolID: a.ID, CanWrite: true}})
	if err != nil {
		t.Fatal(err)
	}
	e.eng.BeginDrain() // Keep the queue stable across both overview requests.
	queue := func(task store.Task, status string) {
		t.Helper()
		created, err := e.st.CreateTask(e.ctx, task)
		if err != nil {
			t.Fatal(err)
		}
		if status != store.TaskStatusQueued {
			if _, err := e.st.UpdateTask(e.ctx, created.ID, func(t *store.Task) error {
				t.Status = status
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	archive := store.Task{Type: store.TaskTypeArchive, PoolID: a.ID}
	for range 11 {
		queue(archive, store.TaskStatusQueued)
	}
	queue(archive, store.TaskStatusRunning)
	queue(archive, store.TaskStatusSucceeded)
	queue(store.Task{Type: store.TaskTypeRestore, PoolID: b.ID}, store.TaskStatusQueued)
	queue(store.Task{Type: store.TaskTypeSyncHardware}, store.TaskStatusQueued)
	for _, tc := range []struct {
		key  string
		want int
	}{{adminKey, 14}, {writer, 12}} {
		var ov overviewResponse
		e.expect(http.StatusOK, tc.key, "GET", "/api/v1/overview", nil).decode(t, &ov)
		if ov.ActiveTaskCount != tc.want || len(ov.RecentTasks) != 10 {
			t.Fatalf("got %d active and %d recent tasks, want %d and 10", ov.ActiveTaskCount, len(ov.RecentTasks), tc.want)
		}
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
		!strings.Contains(r.header.Get("Content-Disposition"), "vm-100.vma") ||
		r.header.Get("Cache-Control") != "private, no-store" ||
		r.header.Get("Referrer-Policy") != "no-referrer" {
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

	// Each accepted drive action produces one audit entry, newest first.
	var logResp struct {
		Logs []store.OperationLog `json:"logs"`
	}
	e.expect(http.StatusOK, adminKey, "GET", "/api/v1/logs", nil).decode(t, &logResp)
	wantActions := []string{"hardware.unload", "hardware.load", "hardware.load"}
	if len(logResp.Logs) != len(wantActions) {
		t.Fatalf("expected one log per drive action, got %+v", logResp.Logs)
	}
	for i, l := range logResp.Logs {
		if l.Action != wantActions[i] || l.TargetID != "drive-0" || l.Status != "enqueued" {
			t.Fatalf("log %d = %+v, want %s enqueued for drive-0", i, l, wantActions[i])
		}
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
	e.expect(http.StatusBadRequest, adminKey, "POST", "/api/v1/pools", []byte(`{"name":"x","unknown_field":true}`))
	e.expect(http.StatusBadRequest, adminKey, "POST", "/api/v1/pools", bytes.Repeat([]byte(" "), (1<<20)+2))
	e.expect(http.StatusNotFound, adminKey, "GET", "/api/v1/tasks/does-not-exist", nil)
	e.expect(http.StatusNoContent, adminKey, "DELETE", "/api/v1/pools/vm", nil)
}

func TestTokenSigner(t *testing.T) {
	now := time.Unix(1_000, 0)
	s := &tokenSigner{secret: []byte("k"), ttl: time.Minute, now: func() time.Time { return now }}
	tok, exp := s.Issue("task-1", nil)
	if !exp.Equal(now.Add(time.Minute)) {
		t.Fatalf("exp = %v", exp)
	}
	if !s.Verify("task-1", tok) || s.Verify("task-2", tok) || s.Verify("task-1", tok+"x") || s.Verify("task-1", "garbage") {
		t.Fatal("token verification mismatch")
	}
	// Clamped expiry cannot exceed maxExpires.
	short := now.Add(15 * time.Second)
	clampedTok, clampedExp := s.Issue("task-1", &short)
	if !clampedExp.Equal(short) {
		t.Fatalf("clamped exp = %v, want %v", clampedExp, short)
	}
	now = now.Add(20 * time.Second)
	if s.Verify("task-1", clampedTok) {
		t.Fatal("clamped token accepted after download expiry")
	}
	now = now.Add(2 * time.Minute)
	if s.Verify("task-1", tok) {
		t.Fatal("expired token accepted")
	}
}

func TestOverviewScopingWriteOnlyKeysAndTrailingMultipartKey(t *testing.T) {
	e := newEnv(t, "OCT001L6", "OCT002L6", "OCT003L6", "OCT004L6", "CLNU00L1", "")
	alpha := e.createPool("alpha", "OCT001L6")
	beta := e.createPool("beta", "OCT002L6")
	// Remove OCT004L6 so it becomes offline (and must be excluded from Total).
	if err := e.lib.RemoveCartridge("OCT004L6"); err != nil {
		t.Fatal(err)
	}
	var syncSub submitted
	e.expect(http.StatusAccepted, adminKey, "POST", "/api/v1/hardware/sync", nil).decode(t, &syncSub)
	e.waitTask(syncSub.Task.ID, store.TaskStatusSucceeded)

	// Full-access overview counts:
	// Online data: OCT001L6 (assigned), OCT002L6 (assigned), OCT003L6 (idle) => Usable=3, Assigned=2, Idle=1
	// Online unsupported: CLNU00L1, "" => Unsupported=2
	// Total online in library = 3 + 2 = 5 (OCT004L6 is Offline=1, excluded from Total).
	var adminOv overviewResponse
	e.expect(http.StatusOK, adminKey, "GET", "/api/v1/overview", nil).decode(t, &adminOv)
	wantAdmin := tapeCounts{Total: 5, Usable: 3, Assigned: 2, Idle: 1, Unsupported: 2, Offline: 1}
	if adminOv.TapeCounts != wantAdmin || len(adminOv.Drives) != 1 || adminOv.Staging.Path == "" {
		t.Fatalf("admin overview = counts:%+v drives:%d path:%q", adminOv.TapeCounts, len(adminOv.Drives), adminOv.Staging.Path)
	}

	// Create pool-scoped reader for alpha and write-only key for alpha.
	var created struct {
		Key    store.APIKey `json:"key"`
		RawKey string       `json:"raw_key"`
	}
	e.expect(http.StatusCreated, adminKey, "POST", "/api/v1/keys", map[string]any{
		"name": "alpha-reader", "role": store.RolePoolScoped,
		"permissions": []map[string]any{{"pool_id": alpha.ID, "can_read": true, "can_write": false}},
	}).decode(t, &created)
	readerKey := created.RawKey
	e.expect(http.StatusCreated, adminKey, "POST", "/api/v1/keys", map[string]any{
		"name": "alpha-writer-only", "role": store.RolePoolScoped,
		"permissions": []map[string]any{{"pool_id": alpha.ID, "can_read": false, "can_write": true}},
	}).decode(t, &created)
	writeOnlyKey := created.RawKey
	// Duplicate key name (case-insensitive) must return 409 Conflict.
	e.expect(http.StatusConflict, adminKey, "POST", "/api/v1/keys", map[string]any{
		"name": "ALPHA-READER", "role": store.RoleFullAccess,
	})

	// Scoped overview must redact Drives, Staging.Path, Idle, and Unsupported.
	var scopedOv overviewResponse
	e.expect(http.StatusOK, readerKey, "GET", "/api/v1/overview", nil).decode(t, &scopedOv)
	wantScoped := tapeCounts{Total: 1, Usable: 1, Assigned: 1, Idle: 0, Unsupported: 0, Offline: 0}
	if scopedOv.TapeCounts != wantScoped || len(scopedOv.Drives) != 0 || scopedOv.Staging.Path != "" || scopedOv.Staging.TotalBytes <= 0 {
		t.Fatalf("scoped overview = %+v", scopedOv)
	}

	// Write-only key can upload with multipart where "key" follows "file", and view its task.
	var mp bytes.Buffer
	w := multipart.NewWriter(&mp)
	fw, _ := w.CreateFormFile("file", "ignored.bin")
	_, _ = fw.Write(payload(256, 7))
	_ = w.WriteField("key", "ingest/trailing-key.bin")
	_ = w.Close()
	r := e.call(writeOnlyKey, "POST", "/api/v1/pools/alpha/files", mp.Bytes(), "Content-Type", w.FormDataContentType())
	if r.status != http.StatusAccepted {
		t.Fatalf("write-only trailing-key multipart upload = %d %s", r.status, r.body)
	}
	var upSub submitted
	r.decode(t, &upSub)
	if upSub.File.ObjectKey != "ingest/trailing-key.bin" {
		t.Fatalf("object key = %q, want ingest/trailing-key.bin", upSub.File.ObjectKey)
	}
	e.waitTask(upSub.Task.ID, store.TaskStatusSucceeded)
	e.expect(http.StatusOK, writeOnlyKey, "GET", "/api/v1/tasks/"+upSub.Task.ID, nil)
	e.expect(http.StatusNotFound, writeOnlyKey, "GET", "/api/v1/pools/alpha/files", nil)

	// Restore the file as reader; write-only key must be forbidden from downloading it.
	var restSub submitted
	e.expect(http.StatusAccepted, readerKey, "POST", "/api/v1/pools/alpha/files/"+upSub.File.ID+"/restore", nil).decode(t, &restSub)
	e.waitTask(restSub.Task.ID, store.TaskStatusSucceeded)
	e.expect(http.StatusForbidden, writeOnlyKey, "POST", "/api/v1/tasks/"+restSub.Task.ID+"/download-token", nil)
	e.expect(http.StatusForbidden, writeOnlyKey, "GET", "/api/v1/tasks/"+restSub.Task.ID+"/download", nil)

	// Create >205 tasks in beta so a non-SQL 200-row limit would hide alpha's tasks.
	for i := range 205 {
		tk, err := e.st.CreateTask(e.ctx, store.Task{Type: store.TaskTypeRestore, PoolID: beta.ID, ObjectKey: fmt.Sprintf("b/%d", i)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.st.UpdateTask(e.ctx, tk.ID, func(t *store.Task) error { t.Status = store.TaskStatusSucceeded; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	var alphaTasks struct {
		Tasks []store.Task `json:"tasks"`
	}
	e.expect(http.StatusOK, readerKey, "GET", "/api/v1/tasks", nil).decode(t, &alphaTasks)
	if len(alphaTasks.Tasks) < 2 {
		t.Fatalf("scoped SQL task filtering returned %d tasks after 205 beta tasks, want >=2", len(alphaTasks.Tasks))
	}

	// Sanitized 500 response must never leak internal error details.
	rec := httptest.NewRecorder()
	writeErr(rec, fmt.Errorf("sql: secret /var/lib/octopus/private.db failure"))
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "private.db") {
		t.Fatalf("500 response leaked details: %d %s", rec.Code, rec.Body.String())
	}
}

func TestDuplicateUploadConflictAndBatchDeleteAPI(t *testing.T) {
	e := newEnv(t, "OCT001L6", "OCT002L6")
	p := e.createPool("alpha", "OCT001L6")
	e.createPool("beta", "OCT002L6")

	var created struct {
		Key    store.APIKey `json:"key"`
		RawKey string       `json:"raw_key"`
	}
	e.expect(http.StatusCreated, adminKey, "POST", "/api/v1/keys", map[string]any{
		"name": "ro", "role": store.RolePoolScoped,
		"permissions": []map[string]any{{"pool_id": p.ID, "can_read": true, "can_write": false}},
	}).decode(t, &created)
	roKey := created.RawKey
	e.expect(http.StatusCreated, adminKey, "POST", "/api/v1/keys", map[string]any{
		"name": "rw", "role": store.RolePoolScoped,
		"permissions": []map[string]any{{"pool_id": p.ID, "can_read": true, "can_write": true}},
	}).decode(t, &created)
	rwKey := created.RawKey

	f1 := e.upload(rwKey, "alpha", "dir/a.bin", payload(200, 1))
	f2 := e.upload(rwKey, "alpha", "dir/sub/b.bin", payload(200, 2))
	f3 := e.upload(rwKey, "alpha", "top.bin", payload(200, 3))
	fKeep := e.upload(rwKey, "alpha", "keep.bin", payload(200, 4))

	// Duplicate raw upload and multipart uploads (both ?key= and form key) fail with 409 Conflict.
	e.expect(http.StatusConflict, rwKey, "POST", "/api/v1/pools/alpha/files?key=top.bin", payload(50, 9))
	var mp bytes.Buffer
	w := multipart.NewWriter(&mp)
	fw, _ := w.CreateFormFile("file", "top.bin")
	_, _ = fw.Write(payload(50, 9))
	_ = w.WriteField("key", "top.bin")
	_ = w.Close()
	if r := e.call(rwKey, "POST", "/api/v1/pools/alpha/files", mp.Bytes(), "Content-Type", w.FormDataContentType()); r.status != http.StatusConflict {
		t.Fatalf("duplicate multipart upload = %d %s, want 409", r.status, r.body)
	}
	if r := e.call(rwKey, "POST", "/api/v1/pools/alpha/files?key=top.bin", mp.Bytes(), "Content-Type", w.FormDataContentType()); r.status != http.StatusConflict {
		t.Fatalf("duplicate query-key multipart upload = %d %s, want 409", r.status, r.body)
	}

	// Authorization checks on batch-delete.
	e.expect(http.StatusForbidden, roKey, "POST", "/api/v1/pools/alpha/files/batch-delete", map[string]any{"file_ids": []string{f3.ID}})
	e.expect(http.StatusNotFound, rwKey, "POST", "/api/v1/pools/beta/files/batch-delete", map[string]any{"prefixes": []string{"dir/"}})
	e.expect(http.StatusBadRequest, rwKey, "POST", "/api/v1/pools/alpha/files/batch-delete", map[string]any{})

	// Staging file inside explicit file_ids rejects the entire batch with 409.
	staging, err := e.st.CreateFile(e.ctx, store.FileRecord{PoolID: p.ID, ObjectKey: "inflight.bin", SizeBytes: 10})
	if err != nil {
		t.Fatal(err)
	}
	e.expect(http.StatusConflict, rwKey, "POST", "/api/v1/pools/alpha/files/batch-delete", map[string]any{
		"file_ids": []string{f3.ID, staging.ID},
		"prefixes": []string{"dir/"},
	})
	if err := e.st.SetFileStatus(e.ctx, staging.ID, store.FileStatusFailed); err != nil {
		t.Fatal(err)
	}

	// Batch delete mixed explicit files + folder with overlap (f1 in both file_ids and dir/) counts 3.
	var delResp struct {
		DeletedCount int `json:"deleted_count"`
	}
	e.expect(http.StatusOK, rwKey, "POST", "/api/v1/pools/alpha/files/batch-delete", map[string]any{
		"file_ids": []string{f1.ID, f3.ID},
		"prefixes": []string{"dir/"},
	}).decode(t, &delResp)
	if delResp.DeletedCount != 3 {
		t.Fatalf("deleted_count = %d, want 3", delResp.DeletedCount)
	}
	for _, id := range []string{f1.ID, f2.ID, f3.ID} {
		var rec store.FileRecord
		e.expect(http.StatusOK, rwKey, "GET", "/api/v1/pools/alpha/files/"+id, nil).decode(t, &rec)
		if rec.Status != store.FileStatusDeleted {
			t.Fatalf("file %s status = %s, want deleted", id, rec.Status)
		}
	}
	var kept store.FileRecord
	e.expect(http.StatusOK, rwKey, "GET", "/api/v1/pools/alpha/files/"+fKeep.ID, nil).decode(t, &kept)
	if kept.Status != store.FileStatusStored {
		t.Fatalf("kept file status = %s, want stored", kept.Status)
	}

	// After batch delete removed top.bin, re-uploading top.bin succeeds.
	reup := e.upload(rwKey, "alpha", "top.bin", payload(64, 5))
	if reup.ID == f3.ID {
		t.Fatalf("re-uploaded file reused old id %s", f3.ID)
	}

	// Verify audit log entry for file.batch_delete.
	var logResp struct {
		Logs []store.OperationLog `json:"logs"`
	}
	e.expect(http.StatusOK, adminKey, "GET", "/api/v1/logs?action=file.batch_delete", nil).decode(t, &logResp)
	if len(logResp.Logs) != 1 || logResp.Logs[0].Status != "succeeded" || logResp.Logs[0].Detail != "deleted=3" || logResp.Logs[0].TargetID != "alpha" {
		t.Fatalf("batch_delete audit log = %+v", logResp.Logs)
	}
}

type stubBusyChanger struct {
	tape.Changer
	err atomic.Pointer[error]
}

func (c *stubBusyChanger) Status(ctx context.Context) (*tape.ChangerStatus, error) {
	if p := c.err.Load(); p != nil && *p != nil {
		return nil, *p
	}
	return c.Changer.Status(ctx)
}

func TestHardwareBusyReturns503AndUnifiedInvalidArgumentCodes(t *testing.T) {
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
		RootDir: filepath.Join(root, "mock"), SlotCount: 2, TapeCapacityBytes: tapeCap,
		InitialTapes: []string{"OCT001L6"}, Drives: []tape.MockDriveConfig{{ID: "drive-0", ChangerAddress: 0}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ch := &stubBusyChanger{Changer: lib}
	initErr := tape.ErrDeviceBusy
	ch.err.Store(&initErr)
	eng, err := engine.New(st, ch, lib.Drives(), engine.Options{
		StagingDir:            filepath.Join(root, "staging"),
		BlockSize:             block,
		StartupSyncRetryDelay: time.Millisecond,
		PollInterval:          50 * time.Millisecond,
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
	e := &env{t: t, ctx: ctx, root: root, st: st, lib: lib, eng: eng, srv: srv}

	for _, busyErr := range []error{tape.ErrDeviceBusy, syscall.EBUSY, syscall.EAGAIN} {
		cur := busyErr
		ch.err.Store(&cur)
		if r := e.call(adminKey, http.MethodGet, "/api/v1/hardware", nil); r.status != http.StatusServiceUnavailable || r.errorCode(t) != "hardware_busy" {
			t.Fatalf("GET /hardware (%v) = %d %s, want 503 hardware_busy", busyErr, r.status, r.body)
		}
		if r := e.call(adminKey, http.MethodPost, "/api/v1/hardware/drives/drive-0/load", map[string]int{"slot": 1}); r.status != http.StatusServiceUnavailable || r.errorCode(t) != "hardware_busy" {
			t.Fatalf("POST /load (%v) = %d %s, want 503 hardware_busy", busyErr, r.status, r.body)
		}
		if r := e.call(adminKey, http.MethodPost, "/api/v1/hardware/drives/drive-0/unload", map[string]any{}); r.status != http.StatusServiceUnavailable || r.errorCode(t) != "hardware_busy" {
			t.Fatalf("POST /unload (%v) = %d %s, want 503 hardware_busy", busyErr, r.status, r.body)
		}
	}

	// Verify decodeJSON failures use unified "invalid_argument" (never colliding with frontend "invalid_json").
	for _, body := range [][]byte{
		[]byte(`{"name":"x","unknown":1}`),
		bytes.Repeat([]byte(" "), (1<<20)+2),
	} {
		r := e.call(adminKey, http.MethodPost, "/api/v1/pools", body)
		if r.status != http.StatusBadRequest || r.errorCode(t) != "invalid_argument" {
			t.Fatalf("POST /pools bad JSON = %d %s, want 400 invalid_argument", r.status, r.body)
		}
	}
}
