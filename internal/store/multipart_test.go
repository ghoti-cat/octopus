package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestMultipartUploadLifecycle(t *testing.T) {
	ctx := t.Context()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	pool, err := st.CreatePool(ctx, PoolInput{Name: "backups"})
	if err != nil {
		t.Fatal(err)
	}

	u, err := st.CreateMultipartUpload(ctx, pool.ID, "/vm/disk.img", "application/octet-stream", nil, 24*time.Hour)
	if err != nil {
		t.Fatalf("CreateMultipartUpload: %v", err)
	}
	if u.ObjectKey != "vm/disk.img" || u.PartCount != 0 || u.UploadedBytes != 0 {
		t.Fatalf("unexpected upload: %+v", u)
	}

	// Upload parts out of order and overwrite part 1.
	if _, err := st.UpsertMultipartPart(ctx, u.ID, 2, 200, "etag2", 24*time.Hour); err != nil {
		t.Fatalf("upsert part 2: %v", err)
	}
	if _, err := st.UpsertMultipartPart(ctx, u.ID, 1, 100, "etag1-old", 24*time.Hour); err != nil {
		t.Fatalf("upsert part 1 old: %v", err)
	}
	if _, err := st.UpsertMultipartPart(ctx, u.ID, 1, 150, "etag1-new", 24*time.Hour); err != nil {
		t.Fatalf("upsert part 1 new: %v", err)
	}

	// Invalid part numbers rejected.
	if _, err := st.UpsertMultipartPart(ctx, u.ID, 0, 10, "e", time.Hour); !errors.Is(err, ErrInvalid) {
		t.Fatalf("part 0 err = %v, want ErrInvalid", err)
	}
	if _, err := st.UpsertMultipartPart(ctx, u.ID, MaxMultipartPartNumber+1, 10, "e", time.Hour); !errors.Is(err, ErrInvalid) {
		t.Fatalf("part 10001 err = %v, want ErrInvalid", err)
	}

	got, err := st.GetMultipartUpload(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.PartCount != 2 || got.UploadedBytes != 350 {
		t.Fatalf("upload aggregates = count:%d bytes:%d, want 2 / 350", got.PartCount, got.UploadedBytes)
	}

	parts, err := st.ListMultipartParts(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) != 2 || parts[0].PartNumber != 1 || parts[0].ETag != "etag1-new" || parts[1].PartNumber != 2 {
		t.Fatalf("unexpected parts: %+v", parts)
	}

	list, err := st.ListMultipartUploads(ctx, pool.ID)
	if err != nil || len(list) != 1 || list[0].ID != u.ID {
		t.Fatalf("ListMultipartUploads = %+v, err=%v", list, err)
	}

	expired, err := st.ListExpiredMultipartUploads(ctx, time.Now().UTC().Add(48*time.Hour))
	if err != nil || len(expired) != 1 {
		t.Fatalf("ListExpiredMultipartUploads = %+v, err=%v", expired, err)
	}

	if err := st.DeleteMultipartUpload(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetMultipartUpload(ctx, u.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete err = %v, want ErrNotFound", err)
	}
}
