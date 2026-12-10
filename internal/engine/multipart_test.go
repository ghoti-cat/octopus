package engine

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/ghoti-cat/octopus/internal/store"
)

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestMultipartUploadArchiveSpanningAndRestore(t *testing.T) {
	// Two small tapes so the multipart-uploaded file spans across both tapes.
	r := newRig(t, rigConfig{tapes: []string{"OCT001L6", "OCT002L6"}, drives: 1})
	p := r.pool("vm-backups", false, "OCT001L6", "OCT002L6")

	upload, err := r.eng.InitiateMultipartUpload(r.ctx, p.ID, "pve/big-vm.vma", "application/octet-stream")
	if err != nil {
		t.Fatalf("InitiateMultipartUpload: %v", err)
	}

	// Build 3 parts totalling 20 blocks (> 1 tape capacity of 16 blocks, forcing multi-tape spanning).
	part1Data := makePartBytes(7*testBlock+123, 11)
	part2Data := makePartBytes(6*testBlock+77, 22)
	part3Data := makePartBytes(7*testBlock-200, 33)
	extraPartData := makePartBytes(1024, 99) // uploaded but omitted from complete list

	// Upload parts concurrently and out-of-order.
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		parts = map[int]store.MultipartPart{}
		errs  []error
	)
	uploadOne := func(num int, data []byte, expectedSHA string) {
		defer wg.Done()
		mp, uerr := r.eng.UploadMultipartPart(r.ctx, p.ID, upload.ID, num, expectedSHA, bytes.NewReader(data))
		mu.Lock()
		defer mu.Unlock()
		if uerr != nil {
			errs = append(errs, uerr)
			return
		}
		parts[num] = mp
	}
	wg.Add(4)
	go uploadOne(3, part3Data, sha256Hex(part3Data))
	go uploadOne(1, part1Data, "")
	go uploadOne(2, part2Data, sha256Hex(part2Data))
	go uploadOne(4, extraPartData, "")
	wg.Wait()
	if len(errs) > 0 {
		t.Fatalf("concurrent part upload errors: %v", errs)
	}

	// Overwrite part 1 with revised bytes to verify atomic replacement.
	part1Data = makePartBytes(7*testBlock+123, 17)
	p1, err := r.eng.UploadMultipartPart(r.ctx, p.ID, upload.ID, 1, sha256Hex(part1Data), bytes.NewReader(part1Data))
	if err != nil {
		t.Fatalf("overwrite part 1: %v", err)
	}
	parts[1] = p1

	// Complete with parts 1, 2, 3 (omitting part 4).
	task, file, err := r.eng.CompleteMultipartUpload(r.ctx, p.ID, upload.ID, []CompletePart{
		{PartNumber: 1, ETag: `"` + parts[1].ETag + `"`},
		{PartNumber: 2, ETag: parts[2].ETag},
		{PartNumber: 3, ETag: parts[3].ETag},
	})
	if err != nil {
		t.Fatalf("CompleteMultipartUpload: %v", err)
	}
	if _, err := os.Stat(r.eng.multipartUploadDir(upload.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("multipart dir should be moved out of staging/multipart, stat err = %v", err)
	}

	r.wait(task.ID, store.TaskStatusSucceeded)

	// Verify file record has full SHA-256 and spanned both tapes.
	fullData := slicesConcat(part1Data, part2Data, part3Data)
	gotFile, err := r.st.GetFile(r.ctx, file.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotFile.Status != store.FileStatusStored {
		t.Fatalf("file status = %s, want stored", gotFile.Status)
	}
	if gotFile.SHA256 != sha256Hex(fullData) {
		t.Fatalf("file sha256 = %s, want %s", gotFile.SHA256, sha256Hex(fullData))
	}
	if gotFile.FragmentCount < 2 {
		t.Fatalf("expected multi-tape spanning, got %d fragments", gotFile.FragmentCount)
	}

	// Restore and verify byte-for-byte integrity.
	rt, err := r.eng.SubmitRestore(r.ctx, p.ID, file.ID)
	if err != nil {
		t.Fatal(err)
	}
	rdone := r.wait(rt.ID, store.TaskStatusSucceeded)
	restored, err := os.ReadFile(rdone.StagingPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(restored, fullData) {
		t.Fatalf("restored bytes mismatch (got %d, want %d)", len(restored), len(fullData))
	}
}

func TestMultipartUploadValidationAbortAndExpiry(t *testing.T) {
	r := newRig(t, rigConfig{tapes: []string{"OCT001L6"}, drives: 1})
	p := r.pool("backups", false, "OCT001L6")

	upload, err := r.eng.InitiateMultipartUpload(r.ctx, p.ID, "a.bin", "")
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("hello multipart")
	// Checksum mismatch rejected.
	if _, err := r.eng.UploadMultipartPart(r.ctx, p.ID, upload.ID, 1, "0000", bytes.NewReader(data)); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("checksum mismatch err = %v, want ErrInvalid", err)
	}
	part, err := r.eng.UploadMultipartPart(r.ctx, p.ID, upload.ID, 1, sha256Hex(data), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}

	// Validation errors on complete.
	if _, _, err := r.eng.CompleteMultipartUpload(r.ctx, p.ID, upload.ID, nil); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("empty parts err = %v", err)
	}
	if _, _, err := r.eng.CompleteMultipartUpload(r.ctx, p.ID, upload.ID, []CompletePart{
		{PartNumber: 1, ETag: "wrong"},
	}); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("wrong etag err = %v", err)
	}
	if _, _, err := r.eng.CompleteMultipartUpload(r.ctx, p.ID, upload.ID, []CompletePart{
		{PartNumber: 1, ETag: part.ETag},
		{PartNumber: 1, ETag: part.ETag},
	}); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("duplicate part err = %v", err)
	}

	// Abort deletes DB record and directory.
	dir := r.eng.multipartUploadDir(upload.ID)
	if err := r.eng.AbortMultipartUpload(r.ctx, p.ID, upload.ID); err != nil {
		t.Fatalf("AbortMultipartUpload: %v", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("aborted dir still exists: %v", err)
	}

	// Expired upload cleanup.
	r.eng.opts.MultipartRetention = time.Nanosecond
	exp, err := r.eng.InitiateMultipartUpload(r.ctx, p.ID, "expired.bin", "")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	r.eng.cleanupMultipartUploads(r.ctx)
	if _, err := r.st.GetMultipartUpload(r.ctx, exp.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expired upload still present: %v", err)
	}
	if _, err := os.Stat(r.eng.multipartUploadDir(exp.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expired dir still exists: %v", err)
	}
}

func makePartBytes(n int, seed byte) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*31+int(seed)*17) ^ seed
	}
	return b
}

func slicesConcat(chunks ...[]byte) []byte {
	var total int
	for _, c := range chunks {
		total += len(c)
	}
	out := make([]byte, 0, total)
	for _, c := range chunks {
		out = append(out, c...)
	}
	return out
}
