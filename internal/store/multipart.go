package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Multipart upload part number bounds (matching S3).
const (
	MinMultipartPartNumber = 1
	MaxMultipartPartNumber = 10000
)

const multipartUploadSelect = `
SELECT u.id, u.pool_id, COALESCE(p.name, ''), u.object_key, u.content_type, u.metadata,
	COUNT(mp.part_number), COALESCE(SUM(mp.size_bytes), 0),
	u.created_at, u.updated_at, u.expires_at
FROM multipart_uploads u
LEFT JOIN pools p ON p.id = u.pool_id
LEFT JOIN multipart_upload_parts mp ON mp.upload_id = u.id`

func scanMultipartUpload(rows *sql.Rows) (MultipartUpload, error) {
	var u MultipartUpload
	var meta string
	var created, updated, expires int64
	if err := rows.Scan(&u.ID, &u.PoolID, &u.PoolName, &u.ObjectKey, &u.ContentType, &meta,
		&u.PartCount, &u.UploadedBytes, &created, &updated, &expires); err != nil {
		return MultipartUpload{}, err
	}
	u.Metadata = rawMetadata(meta)
	u.CreatedAt = fromNanos(created)
	u.UpdatedAt = fromNanos(updated)
	u.ExpiresAt = fromNanos(expires)
	return u, nil
}

func getMultipartUpload(ctx context.Context, q querier, id string) (MultipartUpload, error) {
	rows, err := queryAll(ctx, q, scanMultipartUpload,
		multipartUploadSelect+` WHERE u.id = ? GROUP BY u.id`, id)
	if err != nil {
		return MultipartUpload{}, err
	}
	if len(rows) == 0 {
		return MultipartUpload{}, fmt.Errorf("multipart upload %s: %w", id, ErrNotFound)
	}
	return rows[0], nil
}

// CreateMultipartUpload validates the target pool and object key and records a
// new multipart upload session expiring after ttl.
func (s *Store) CreateMultipartUpload(ctx context.Context, poolID, objectKey, contentType string, metadata json.RawMessage, ttl time.Duration) (MultipartUpload, error) {
	if ttl <= 0 {
		return MultipartUpload{}, fmt.Errorf("%w: multipart upload ttl must be positive", ErrInvalid)
	}
	meta, err := NormalizeMetadata(metadata)
	if err != nil {
		return MultipartUpload{}, err
	}
	var out MultipartUpload
	err = s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		pool, err := lookupPool(ctx, tx, poolID)
		if err != nil {
			return err
		}
		key, err := NormalizeObjectKey(objectKey)
		if err != nil {
			return err
		}
		ct := cmp.Or(contentType, "application/octet-stream")
		if err := validateMetadataFit(pool.Name, key, ct, meta); err != nil {
			return err
		}
		if exists, err := hasActiveFile(ctx, tx, pool.ID, key); err != nil {
			return err
		} else if exists {
			return activeFileConflictErr(key, pool.Name)
		}
		now := s.now()
		id := uuid.NewString()
		_, err = tx.ExecContext(ctx,
			`INSERT INTO multipart_uploads (id, pool_id, object_key, content_type, metadata, created_at, updated_at, expires_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			id, pool.ID, key, ct, string(meta), now.UnixNano(), now.UnixNano(), now.Add(ttl).UnixNano())
		if err != nil {
			return fmt.Errorf("create multipart upload: %w", err)
		}
		out, err = getMultipartUpload(ctx, tx, id)
		return err
	})
	return out, err
}

// GetMultipartUpload returns an active multipart upload by ID.
func (s *Store) GetMultipartUpload(ctx context.Context, id string) (MultipartUpload, error) {
	return getMultipartUpload(ctx, s.db, id)
}

// ListMultipartUploads returns all active multipart uploads for poolID (id or name).
func (s *Store) ListMultipartUploads(ctx context.Context, poolID string) ([]MultipartUpload, error) {
	pool, err := lookupPool(ctx, s.db, poolID)
	if err != nil {
		return nil, err
	}
	return queryAll(ctx, s.db, scanMultipartUpload,
		multipartUploadSelect+` WHERE u.pool_id = ? GROUP BY u.id ORDER BY u.created_at DESC, u.id DESC`, pool.ID)
}

// ListAllMultipartUploadIDs returns every active multipart upload ID.
func (s *Store) ListAllMultipartUploadIDs(ctx context.Context) ([]string, error) {
	return queryStrings(ctx, s.db, `SELECT id FROM multipart_uploads`)
}

// UpsertMultipartPart records or replaces an uploaded part and extends the
// upload's expiration by ttl.
func (s *Store) UpsertMultipartPart(ctx context.Context, uploadID string, partNumber int, sizeBytes int64, etag string, ttl time.Duration) (MultipartPart, error) {
	if partNumber < MinMultipartPartNumber || partNumber > MaxMultipartPartNumber {
		return MultipartPart{}, fmt.Errorf("%w: part_number must be between %d and %d", ErrInvalid, MinMultipartPartNumber, MaxMultipartPartNumber)
	}
	if sizeBytes < 0 {
		return MultipartPart{}, fmt.Errorf("%w: part size_bytes must be non-negative", ErrInvalid)
	}
	if etag == "" {
		return MultipartPart{}, fmt.Errorf("%w: part etag is required", ErrInvalid)
	}
	var out MultipartPart
	err := s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := s.now()
		res, err := tx.ExecContext(ctx,
			`UPDATE multipart_uploads SET updated_at = ?, expires_at = ? WHERE id = ?`,
			now.UnixNano(), now.Add(ttl).UnixNano(), uploadID)
		if err != nil {
			return fmt.Errorf("touch multipart upload: %w", err)
		}
		if err := requireRow(res, "multipart upload "+uploadID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO multipart_upload_parts (upload_id, part_number, size_bytes, etag, uploaded_at)
			 VALUES (?, ?, ?, ?, ?)
			 ON CONFLICT(upload_id, part_number) DO UPDATE SET
			   size_bytes = excluded.size_bytes,
			   etag = excluded.etag,
			   uploaded_at = excluded.uploaded_at`,
			uploadID, partNumber, sizeBytes, etag, now.UnixNano()); err != nil {
			return fmt.Errorf("upsert multipart part: %w", err)
		}
		out = MultipartPart{
			PartNumber: partNumber,
			SizeBytes:  sizeBytes,
			ETag:       etag,
			UploadedAt: now,
		}
		return nil
	})
	return out, err
}

// ListMultipartParts returns all uploaded parts for uploadID ordered by part_number.
func (s *Store) ListMultipartParts(ctx context.Context, uploadID string) ([]MultipartPart, error) {
	if _, err := getMultipartUpload(ctx, s.db, uploadID); err != nil {
		return nil, err
	}
	return queryAll(ctx, s.db, func(rows *sql.Rows) (MultipartPart, error) {
		var p MultipartPart
		var uploaded int64
		if err := rows.Scan(&p.PartNumber, &p.SizeBytes, &p.ETag, &uploaded); err != nil {
			return MultipartPart{}, err
		}
		p.UploadedAt = fromNanos(uploaded)
		return p, nil
	}, `SELECT part_number, size_bytes, etag, uploaded_at FROM multipart_upload_parts WHERE upload_id = ? ORDER BY part_number ASC`, uploadID)
}

// DeleteMultipartUpload removes a multipart upload session and all its parts.
func (s *Store) DeleteMultipartUpload(ctx context.Context, id string) error {
	return s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM multipart_uploads WHERE id = ?`, id)
		if err != nil {
			return fmt.Errorf("delete multipart upload: %w", err)
		}
		return requireRow(res, "multipart upload "+id)
	})
}

// ListExpiredMultipartUploads returns multipart uploads whose expires_at <= now.
func (s *Store) ListExpiredMultipartUploads(ctx context.Context, now time.Time) ([]MultipartUpload, error) {
	return queryAll(ctx, s.db, scanMultipartUpload,
		multipartUploadSelect+` WHERE u.expires_at <= ? GROUP BY u.id ORDER BY u.expires_at ASC`, now.UnixNano())
}
