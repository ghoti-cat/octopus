package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ghoti-cat/octopus/internal/store"
	"github.com/ghoti-cat/octopus/internal/tape"
)

const multipartManifestName = "manifest.json"

// CompletePart identifies one part in a CompleteMultipartUpload request.
type CompletePart struct {
	PartNumber int    `json:"part_number"`
	ETag       string `json:"etag"`
}

type manifestPart struct {
	PartNumber int    `json:"part_number"`
	File       string `json:"file"`
	SizeBytes  int64  `json:"size_bytes"`
}

type multipartManifest struct {
	Parts []manifestPart `json:"parts"`
}

type uploadLock struct {
	mu   sync.RWMutex
	refs int
}

func (e *Engine) lockMultipart(uploadID string, exclusive bool) func() {
	e.multipartMu.Lock()
	ul := e.multipartLocks[uploadID]
	if ul == nil {
		ul = &uploadLock{}
		e.multipartLocks[uploadID] = ul
	}
	ul.refs++
	e.multipartMu.Unlock()

	if exclusive {
		ul.mu.Lock()
	} else {
		ul.mu.RLock()
	}
	return func() {
		if exclusive {
			ul.mu.Unlock()
		} else {
			ul.mu.RUnlock()
		}
		e.multipartMu.Lock()
		ul.refs--
		if ul.refs == 0 {
			delete(e.multipartLocks, uploadID)
		}
		e.multipartMu.Unlock()
	}
}

func (e *Engine) acquireMultipartUpload(ctx context.Context, poolID, uploadID string, exclusive bool) (store.Pool, store.MultipartUpload, func(), error) {
	pool, err := e.store.GetPool(ctx, poolID)
	if err != nil {
		return store.Pool{}, store.MultipartUpload{}, nil, err
	}
	unlock := e.lockMultipart(uploadID, exclusive)
	upload, err := e.store.GetMultipartUpload(ctx, uploadID)
	if err != nil {
		unlock()
		return store.Pool{}, store.MultipartUpload{}, nil, err
	}
	if upload.PoolID != pool.ID {
		unlock()
		return store.Pool{}, store.MultipartUpload{}, nil, fmt.Errorf("multipart upload %s: %w", uploadID, store.ErrNotFound)
	}
	return pool, upload, unlock, nil
}

func (e *Engine) multipartUploadDir(uploadID string) string {
	return filepath.Join(e.opts.StagingDir, multipartDir, uploadID)
}

func partFileName(partNumber int) string {
	return fmt.Sprintf("part-%05d.part", partNumber)
}

func normalizeETag(etag string) string {
	return strings.ToLower(strings.Trim(strings.TrimSpace(etag), "\""))
}

// InitiateMultipartUpload starts a new S3-style multipart upload session in poolID.
func (e *Engine) InitiateMultipartUpload(ctx context.Context, poolID, objectKey, contentType string, metadata json.RawMessage) (store.MultipartUpload, error) {
	if err := e.checkStagingSpace(0); err != nil {
		return store.MultipartUpload{}, err
	}
	// The first part creates the directory under the upload lock.
	return e.store.CreateMultipartUpload(ctx, poolID, objectKey, contentType, metadata, e.opts.MultipartRetention)
}

// ListMultipartUploads lists active multipart uploads for poolID.
func (e *Engine) ListMultipartUploads(ctx context.Context, poolID string) ([]store.MultipartUpload, error) {
	return e.store.ListMultipartUploads(ctx, poolID)
}

// GetMultipartUpload returns an active multipart upload and its uploaded parts.
func (e *Engine) GetMultipartUpload(ctx context.Context, poolID, uploadID string) (store.MultipartUpload, []store.MultipartPart, error) {
	_, upload, unlock, err := e.acquireMultipartUpload(ctx, poolID, uploadID, false)
	if err != nil {
		return store.MultipartUpload{}, nil, err
	}
	defer unlock()
	parts, err := e.store.ListMultipartParts(ctx, uploadID)
	if err != nil {
		return store.MultipartUpload{}, nil, err
	}
	return upload, parts, nil
}

// UploadMultipartPart streams one part of a multipart upload to staging,
// verifies expectedSHA256 when non-empty, and records the part metadata.
// Multiple parts of the same upload may be uploaded concurrently.
func (e *Engine) UploadMultipartPart(ctx context.Context, poolID, uploadID string, partNumber int, expectedSHA256 string, body io.Reader) (store.MultipartPart, error) {
	if partNumber < store.MinMultipartPartNumber || partNumber > store.MaxMultipartPartNumber {
		return store.MultipartPart{}, fmt.Errorf("%w: part_number must be between %d and %d",
			store.ErrInvalid, store.MinMultipartPartNumber, store.MaxMultipartPartNumber)
	}
	expected := normalizeETag(expectedSHA256)
	_, _, unlock, err := e.acquireMultipartUpload(ctx, poolID, uploadID, false)
	if err != nil {
		return store.MultipartPart{}, err
	}
	defer unlock()

	dir := e.multipartUploadDir(uploadID)
	tmpPath, size, etag, err := e.stageStreamToTemp(ctx, dir, fmt.Sprintf("part-%05d-*.tmp", partNumber), body, false)
	if err != nil {
		return store.MultipartPart{}, fmt.Errorf("engine: stage multipart part %d: %w", partNumber, err)
	}
	defer func() {
		if tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
	}()
	if expected != "" && etag != expected {
		return store.MultipartPart{}, fmt.Errorf("%w: part %d sha256 mismatch: expected %s, got %s",
			store.ErrInvalid, partNumber, expected, etag)
	}
	finalPath := filepath.Join(dir, partFileName(partNumber))
	if err := os.Rename(tmpPath, finalPath); err != nil {
		return store.MultipartPart{}, fmt.Errorf("engine: commit multipart part %d: %w", partNumber, err)
	}
	tmpPath = ""

	part, err := e.store.UpsertMultipartPart(ctx, uploadID, partNumber, size, etag, e.opts.MultipartRetention)
	if err != nil {
		_ = os.Remove(finalPath)
		return store.MultipartPart{}, err
	}
	return part, nil
}

// CompleteMultipartUpload validates the submitted part list and ETags, freezes
// the staged parts directory into staging/uploads without copying data,
// registers the file, and queues an archive task. When metadata is non-empty it
// replaces the metadata recorded at InitiateMultipartUpload time.
func (e *Engine) CompleteMultipartUpload(ctx context.Context, poolID, uploadID string, parts []CompletePart, metadata json.RawMessage) (store.Task, store.FileRecord, error) {
	if len(parts) == 0 {
		return store.Task{}, store.FileRecord{}, fmt.Errorf("%w: parts list must not be empty", store.ErrInvalid)
	}
	pool, upload, unlock, err := e.acquireMultipartUpload(ctx, poolID, uploadID, true)
	if err != nil {
		return store.Task{}, store.FileRecord{}, err
	}
	defer unlock()

	fileMeta := upload.Metadata
	if len(metadata) > 0 {
		fileMeta, err = store.NormalizeMetadata(metadata)
		if err != nil {
			return store.Task{}, store.FileRecord{}, err
		}
	}

	storedList, err := e.store.ListMultipartParts(ctx, uploadID)
	if err != nil {
		return store.Task{}, store.FileRecord{}, err
	}
	dir := e.multipartUploadDir(uploadID)
	manifest, keepFiles, totalSize, err := validateCompleteParts(dir, parts, storedList)
	if err != nil {
		return store.Task{}, store.FileRecord{}, err
	}
	if err := writeMultipartManifest(dir, manifest); err != nil {
		return store.Task{}, store.FileRecord{}, err
	}
	task, file, err := e.enqueueStagedArchive(ctx, store.FileRecord{
		PoolID: pool.ID, ObjectKey: upload.ObjectKey, SizeBytes: totalSize,
		ContentType: upload.ContentType, Metadata: fileMeta, Compression: pool.Compression,
	}, dir, ".parts", func(dest string) {
		removeUnreferencedPartFiles(dest, keepFiles)
	})
	if err != nil {
		return store.Task{}, store.FileRecord{}, err
	}
	if err := e.store.DeleteMultipartUpload(context.WithoutCancel(ctx), uploadID); err != nil {
		slog.Warn("delete completed multipart upload record", "upload", uploadID, "error", err)
	}
	return task, file, nil
}

func validateCompleteParts(dir string, parts []CompletePart, storedList []store.MultipartPart) (multipartManifest, map[string]bool, int64, error) {
	storedByNum := make(map[int]store.MultipartPart, len(storedList))
	for _, sp := range storedList {
		storedByNum[sp.PartNumber] = sp
	}
	var (
		manifest  multipartManifest
		keepFiles = map[string]bool{multipartManifestName: true}
		totalSize int64
		prevNum   int
	)
	for _, req := range parts {
		if req.PartNumber < store.MinMultipartPartNumber || req.PartNumber > store.MaxMultipartPartNumber {
			return multipartManifest{}, nil, 0, fmt.Errorf("%w: invalid part_number %d", store.ErrInvalid, req.PartNumber)
		}
		if req.PartNumber <= prevNum {
			return multipartManifest{}, nil, 0, fmt.Errorf("%w: parts must be in strictly ascending part_number order", store.ErrInvalid)
		}
		prevNum = req.PartNumber
		sp, ok := storedByNum[req.PartNumber]
		if !ok {
			return multipartManifest{}, nil, 0, fmt.Errorf("%w: part %d has not been uploaded", store.ErrInvalid, req.PartNumber)
		}
		if normalizeETag(req.ETag) != sp.ETag {
			return multipartManifest{}, nil, 0, fmt.Errorf("%w: part %d etag mismatch", store.ErrInvalid, req.PartNumber)
		}
		name := partFileName(req.PartNumber)
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			return multipartManifest{}, nil, 0, fmt.Errorf("engine: stat multipart part %d: %w", req.PartNumber, err)
		}
		if info.Size() != sp.SizeBytes {
			return multipartManifest{}, nil, 0, fmt.Errorf("engine: part %d size mismatch on disk (%d != %d)", req.PartNumber, info.Size(), sp.SizeBytes)
		}
		manifest.Parts = append(manifest.Parts, manifestPart{
			PartNumber: req.PartNumber,
			File:       name,
			SizeBytes:  sp.SizeBytes,
		})
		keepFiles[name] = true
		totalSize += sp.SizeBytes
	}
	return manifest, keepFiles, totalSize, nil
}

func writeMultipartManifest(dir string, m multipartManifest) error {
	if err := tape.WriteJSONFile(filepath.Join(dir, multipartManifestName), m, 0o640); err != nil {
		return fmt.Errorf("engine: write multipart manifest: %w", err)
	}
	return nil
}

func removeUnreferencedPartFiles(dir string, keep map[string]bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if keep[entry.Name()] {
			continue
		}
		_ = os.RemoveAll(filepath.Join(dir, entry.Name()))
	}
}

// AbortMultipartUpload cancels an active multipart upload and deletes all staged parts.
func (e *Engine) AbortMultipartUpload(ctx context.Context, poolID, uploadID string) error {
	_, _, unlock, err := e.acquireMultipartUpload(ctx, poolID, uploadID, true)
	if err != nil {
		return err
	}
	defer unlock()
	if err := e.store.DeleteMultipartUpload(ctx, uploadID); err != nil {
		return err
	}
	e.removeMultipartDir(uploadID)
	return nil
}

// DeletePool removes the pool and any unfinished multipart uploads.
func (e *Engine) DeletePool(ctx context.Context, poolID string) error {
	uploads, err := e.store.DeletePool(ctx, poolID)
	if err != nil {
		return err
	}
	// Wait for in-flight part writers only after releasing the database transaction.
	for _, id := range uploads {
		unlock := e.lockMultipart(id, true)
		e.removeMultipartDir(id)
		unlock()
	}
	return nil
}

func (e *Engine) removeMultipartDir(uploadID string) {
	if err := os.RemoveAll(e.multipartUploadDir(uploadID)); err != nil {
		slog.Warn("remove multipart upload directory", "upload", uploadID, "error", err)
	}
}

func (e *Engine) cleanupMultipartUploads(ctx context.Context) {
	now := time.Now().UTC()
	expired, err := e.store.ListExpiredMultipartUploads(ctx, now)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("list expired multipart uploads", "error", err)
		}
		return
	}
	for _, u := range expired {
		unlock := e.lockMultipart(u.ID, true)
		// Re-check expiration under the exclusive lock in case a part upload just refreshed it.
		cur, err := e.store.GetMultipartUpload(ctx, u.ID)
		if err != nil || cur.ExpiresAt.After(time.Now().UTC()) {
			unlock()
			continue
		}
		if err := e.store.DeleteMultipartUpload(ctx, u.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			slog.Warn("delete expired multipart upload", "upload", u.ID, "error", err)
			unlock()
			continue
		}
		if err := os.RemoveAll(e.multipartUploadDir(u.ID)); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Warn("remove expired multipart dir", "upload", u.ID, "error", err)
		} else {
			slog.Info("cleaned up expired multipart upload", "upload", u.ID, "pool", u.PoolName, "key", u.ObjectKey)
		}
		unlock()
	}
}

// multipartSource returns a payloadSource that streams parts listed in
// manifest.json inside dir, opening at most one part file descriptor at a time.
func multipartSource(dir string) (payloadSource, error) {
	data, err := os.ReadFile(filepath.Join(dir, multipartManifestName))
	if err != nil {
		return nil, fmt.Errorf("engine: read multipart manifest: %w", err)
	}
	var m multipartManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("engine: decode multipart manifest: %w", err)
	}
	return func(_ context.Context, skip int64) (io.Reader, func(bool) error, error) {
		idx := 0
		remSkip := skip
		for idx < len(m.Parts) && remSkip >= m.Parts[idx].SizeBytes {
			remSkip -= m.Parts[idx].SizeBytes
			idx++
		}
		mr := &multipartReader{
			dir:    dir,
			parts:  m.Parts,
			index:  idx,
			offset: remSkip,
		}
		return mr, func(bool) error { return mr.Close() }, nil
	}, nil
}

type multipartReader struct {
	dir     string
	parts   []manifestPart
	index   int
	offset  int64
	cur     *os.File
	curLeft int64
}

func (r *multipartReader) openNextPart() error {
	for r.index < len(r.parts) {
		part := r.parts[r.index]
		if part.SizeBytes == 0 {
			r.index++
			r.offset = 0
			continue
		}
		f, err := os.Open(filepath.Join(r.dir, part.File))
		if err != nil {
			return fmt.Errorf("engine: open multipart part %d: %w", part.PartNumber, err)
		}
		if r.offset > 0 {
			if _, err := f.Seek(r.offset, io.SeekStart); err != nil {
				_ = f.Close()
				return fmt.Errorf("engine: seek multipart part %d: %w", part.PartNumber, err)
			}
		}
		r.cur = f
		r.curLeft = part.SizeBytes - r.offset
		r.offset = 0
		return nil
	}
	return io.EOF
}

func (r *multipartReader) Read(p []byte) (int, error) {
	for {
		if r.cur == nil {
			if err := r.openNextPart(); err != nil {
				return 0, err
			}
		}
		if r.curLeft <= 0 {
			if err := r.closeCur(); err != nil {
				return 0, err
			}
			r.index++
			continue
		}
		if int64(len(p)) > r.curLeft {
			p = p[:r.curLeft]
		}
		n, err := r.cur.Read(p)
		r.curLeft -= int64(n)
		if !errors.Is(err, io.EOF) {
			return n, err
		}
		if r.curLeft > 0 {
			_ = r.closeCur()
			return n, io.ErrUnexpectedEOF
		}
		if cerr := r.closeCur(); cerr != nil {
			return n, cerr
		}
		r.index++
		if n > 0 {
			return n, nil
		}
	}
}

func (r *multipartReader) closeCur() error {
	if r.cur == nil {
		return nil
	}
	err := r.cur.Close()
	r.cur = nil
	r.curLeft = 0
	return err
}

func (r *multipartReader) Close() error {
	return r.closeCur()
}
