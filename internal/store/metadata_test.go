package store

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ghoti-cat/octopus/internal/tape"
)

func TestNormalizeMetadata(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		want    string
		wantErr bool
	}{
		{name: "empty", in: "", want: ""},
		{name: "null", in: " null ", want: ""},
		{name: "empty object", in: " { } ", want: ""},
		{name: "compact object", in: " { \"vmid\" : 913 , \"type\" : \"qemu\" } ", want: `{"vmid":913,"type":"qemu"}`},
		{name: "array rejected", in: `[1,2,3]`, wantErr: true},
		{name: "string rejected", in: `"hello"`, wantErr: true},
		{name: "invalid json", in: `{bad`, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeMetadata(json.RawMessage(tc.in))
			if tc.wantErr {
				if !errors.Is(err, ErrInvalid) {
					t.Fatalf("err = %v, want ErrInvalid", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if string(got) != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFileMetadataStoreAndScanRecovery(t *testing.T) {
	ctx := t.Context()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	if err := st.SyncDiscoveredTapes(ctx, []DiscoveredTape{
		{VolumeTag: "OCT001L6", MediaType: "L6", CapacityBytes: 1024 * 1024, LocationType: LocationSlot, LocationAddress: 1},
	}); err != nil {
		t.Fatal(err)
	}
	pool, err := st.CreatePool(ctx, PoolInput{Name: "backup", VolumeTags: []string{"OCT001L6"}})
	if err != nil {
		t.Fatal(err)
	}

	// Oversized metadata rejected on CreateFile.
	tooBig := json.RawMessage(`{"x":"` + strings.Repeat("a", tape.MaxHeaderJSON) + `"}`)
	if _, err := st.CreateFile(ctx, FileRecord{
		PoolID: pool.ID, ObjectKey: "orca/big.tar", ContentType: "application/x-tar", Metadata: tooBig,
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("oversized CreateFile err = %v, want ErrInvalid", err)
	}

	// Valid metadata stored and returned.
	f, err := st.CreateFile(ctx, FileRecord{
		PoolID: pool.ID, ObjectKey: "orca/vm.tar", ContentType: "application/x-tar",
		Metadata: json.RawMessage(` { "vmid": 913, "protected": false } `),
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(f.Metadata) != `{"vmid":913,"protected":false}` {
		t.Fatalf("created metadata = %s", f.Metadata)
	}

	// UpdateFileMetadata updates active file and clears on {}.
	updated, err := st.UpdateFileMetadata(ctx, pool.ID, f.ID, json.RawMessage(`{"vmid":913,"protected":true,"notes":"kept"}`))
	if err != nil {
		t.Fatal(err)
	}
	if string(updated.Metadata) != `{"vmid":913,"protected":true,"notes":"kept"}` {
		t.Fatalf("updated metadata = %s", updated.Metadata)
	}

	if err := st.MarkFileStored(ctx, f.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.SoftDeleteFile(ctx, pool.ID, f.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateFileMetadata(ctx, pool.ID, f.ID, json.RawMessage(`{"a":1}`)); !errors.Is(err, ErrConflict) {
		t.Fatalf("update deleted file err = %v, want ErrConflict", err)
	}

	// Multipart upload stores and validates metadata.
	mu, err := st.CreateMultipartUpload(ctx, pool.ID, "orca/mp.tar", "application/x-tar",
		json.RawMessage(`{"vmid":914}`), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if string(mu.Metadata) != `{"vmid":914}` {
		t.Fatalf("multipart metadata = %s", mu.Metadata)
	}

	// UpsertScannedFragment restores metadata on fresh catalog entry and does not clobber existing DB metadata.
	sf := ScannedFragment{
		PoolName: "backup", VolumeTag: "OCT001L6", TapeFileNumber: 0,
		FileID: "scanned-file-1", ObjectKey: "orca/scanned.tar", ContentType: "application/x-tar",
		Metadata:      json.RawMessage(`{"vmid":915,"notes":"from-tape"}`),
		TotalFileSize: 10, FileSHA256: "abc", FragmentIndex: 0, FragmentOffset: 0, SizeBytes: 10, FragmentSHA256: "abc",
	}
	if err := st.UpsertScannedFragment(ctx, sf); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetFile(ctx, "scanned-file-1")
	if err != nil {
		t.Fatal(err)
	}
	if string(got.Metadata) != `{"vmid":915,"notes":"from-tape"}` {
		t.Fatalf("scanned metadata = %s", got.Metadata)
	}
	// Updating metadata in SQLite must survive a rescan of the same tape.
	if _, err := st.UpdateFileMetadata(ctx, pool.ID, "scanned-file-1", json.RawMessage(`{"vmid":915,"notes":"updated"}`)); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertScannedFragment(ctx, sf); err != nil {
		t.Fatal(err)
	}
	got, err = st.GetFile(ctx, "scanned-file-1")
	if err != nil {
		t.Fatal(err)
	}
	if string(got.Metadata) != `{"vmid":915,"notes":"updated"}` {
		t.Fatalf("rescan clobbered metadata: %s", got.Metadata)
	}
}
