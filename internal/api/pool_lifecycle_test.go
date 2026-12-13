package api

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/ghoti-cat/octopus/internal/store"
)

func TestExplicitBlankClearsDamageOnlyWithoutLiveFragments(t *testing.T) {
	const tag = "OCT001L6"
	e := newEnv(t, tag)
	e.createPool("vm", tag)
	patch := func(status string, code int) reply {
		t.Helper()
		return e.expect(code, adminKey, "PATCH", "/api/v1/tapes/"+tag, map[string]string{"status": status})
	}
	patch(store.TapeStatusDamaged, http.StatusOK)
	if err := e.st.ResetTapeBlankInCatalog(e.ctx, tag, false); err != nil {
		t.Fatal(err)
	}
	if tp, err := e.st.GetTape(e.ctx, tag); err != nil || tp.Status != store.TapeStatusDamaged || tp.Available {
		t.Fatalf("internal reset returned %+v, %v", tp, err)
	}
	var tp store.Tape
	patch(store.TapeStatusBlank, http.StatusOK).decode(t, &tp)
	if tp.Status != store.TapeStatusBlank || !tp.Available {
		t.Fatalf("explicit reset returned %+v", tp)
	}

	e.upload(adminKey, "vm", "active.bin", []byte("live data"))
	patch(store.TapeStatusDamaged, http.StatusOK)
	patch(store.TapeStatusBlank, http.StatusConflict)
	if tp, err := e.st.GetTape(e.ctx, tag); err != nil || tp.Status != store.TapeStatusDamaged || tp.LiveBytes == 0 {
		t.Fatalf("after rejected reset got %+v, %v", tp, err)
	}
}

func TestDeletePoolCleansOnlyItsMultipartUploadsAfterSuccess(t *testing.T) {
	e := newEnv(t, "OCT001L6")
	e.createPool("vm", "OCT001L6")
	e.createPool("other")
	f := e.upload(adminKey, "vm", "live.bin", []byte("live"))
	stage := func(pool, key string) string {
		t.Helper()
		base := "/api/v1/pools/" + pool + "/uploads"
		var u store.MultipartUpload
		e.expect(http.StatusCreated, adminKey, "POST", base, map[string]string{"object_key": key}).decode(t, &u)
		e.expect(http.StatusOK, adminKey, "PUT", base+"/"+u.ID+"/parts/1", []byte("part"))
		return u.ID
	}
	dir := func(id string) string { return filepath.Join(e.root, "staging", "multipart", id) }
	checkPart := func(id string) {
		t.Helper()
		if u, err := e.st.GetMultipartUpload(e.ctx, id); err != nil || u.PartCount != 1 {
			t.Fatalf("upload %s = %+v, %v", id, u, err)
		}
		if data, err := os.ReadFile(filepath.Join(dir(id), "part-00001.part")); err != nil || string(data) != "part" {
			t.Fatalf("part for %s = %q, %v", id, data, err)
		}
	}
	targets := []string{stage("vm", "a.bin"), stage("vm", "b.bin")}
	other := stage("other", "a.bin")
	e.expect(http.StatusConflict, adminKey, "DELETE", "/api/v1/pools/vm", nil)
	for _, id := range targets {
		checkPart(id)
	}
	e.expect(http.StatusNoContent, adminKey, "DELETE", "/api/v1/pools/vm/files/"+f.ID, nil)
	e.expect(http.StatusNoContent, adminKey, "DELETE", "/api/v1/pools/vm", nil)
	for _, id := range targets {
		if _, err := e.st.GetMultipartUpload(e.ctx, id); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("deleted upload %s error = %v", id, err)
		}
		if _, err := os.Stat(dir(id)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("stat of deleted upload %s = %v", id, err)
		}
	}
	checkPart(other)
}
