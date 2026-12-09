package api

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/ghoti-cat/octopus/internal/engine"
	"github.com/ghoti-cat/octopus/internal/store"
)

const maxListLimit = 1000

func (s *Server) handleListFiles(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	p, err := s.pool(r.Context(), r, key, false)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	limit, err := queryInt(r, "limit", 100)
	if err != nil {
		return err
	}
	offset, err := queryInt(r, "offset", 0)
	if err != nil {
		return err
	}
	res, err := s.store.ListPoolFiles(r.Context(), store.FileListParams{
		PoolID: p.ID, Prefix: q.Get("prefix"), Delimiter: q.Get("delimiter"), Query: q.Get("q"),
		IncludeDeleted: queryBool(r, "include_deleted"), Limit: min(max(limit, 1), maxListLimit), Offset: offset,
	})
	if err != nil {
		return err
	}
	if res.Folders == nil {
		res.Folders = []store.FolderEntry{}
	}
	if res.Files == nil {
		res.Files = []store.FileRecord{}
	}
	writeJSON(w, http.StatusOK, res)
	return nil
}

// handleUpload accepts a raw request body or a multipart/form-data "file"
// part (with an optional "key" field before or after the file part) and
// streams it to staging.
func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	p, err := s.pool(r.Context(), r, key, true)
	if err != nil {
		return err
	}
	objectKey := r.URL.Query().Get("key")
	contentType := r.URL.Query().Get("content_type")
	if strings.TrimSpace(objectKey) != "" {
		normKey, err := store.NormalizeObjectKey(objectKey)
		if err != nil {
			return err
		}
		if exists, err := s.store.HasActiveFile(r.Context(), p.ID, normKey); err != nil {
			return err
		} else if exists {
			return fmt.Errorf("%w: file %q already exists in pool %q; delete it before uploading again", store.ErrConflict, normKey, p.Name)
		}
	}
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var (
		task store.Task
		file store.FileRecord
	)
	if mediaType == "multipart/form-data" {
		staged, fieldKey, fileName, partCT, err := s.stageMultipartUpload(r)
		if err != nil {
			return err
		}
		defer staged.Discard()
		if objectKey == "" {
			objectKey = fieldKey
		}
		if objectKey == "" {
			objectKey = fileName
		}
		if contentType == "" {
			contentType = partCT
		}
		if strings.TrimSpace(objectKey) == "" {
			return badRequest("object key is required (?key=...)")
		}
		task, file, err = s.engine.CommitArchive(r.Context(), p.ID, objectKey, contentType, staged)
		if err != nil {
			return err
		}
	} else {
		if contentType == "" {
			contentType = r.Header.Get("Content-Type")
		}
		if strings.TrimSpace(objectKey) == "" {
			return badRequest("object key is required (?key=...)")
		}
		task, file, err = s.engine.SubmitArchive(r.Context(), p.ID, objectKey, contentType, r.Body)
		if err != nil {
			return err
		}
	}
	s.audit(r, key, "file.upload", "file", p.Name+"/"+file.ObjectKey, "enqueued", "")
	writeJSON(w, http.StatusAccepted, map[string]any{"task": task, "file": file})
	return nil
}

// stageMultipartUpload streams the "file" part to staging while reading all
// multipart fields so a "key" field placed after "file" is honored without
// buffering the upload in memory.
func (s *Server) stageMultipartUpload(r *http.Request) (staged *engine.StagedUpload, fieldKey, fileName, contentType string, err error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, "", "", "", badRequest("invalid multipart body: " + err.Error())
	}
	defer func() {
		if err != nil && staged != nil {
			staged.Discard()
			staged = nil
		}
	}()
	for {
		part, perr := mr.NextPart()
		if errors.Is(perr, io.EOF) {
			break
		}
		if perr != nil {
			return staged, "", "", "", badRequest("invalid multipart body: " + perr.Error())
		}
		switch part.FormName() {
		case "file":
			if staged != nil {
				_ = part.Close()
				return staged, "", "", "", badRequest("multipart body must contain only one file part")
			}
			fileName = part.FileName()
			contentType = part.Header.Get("Content-Type")
			staged, err = s.engine.StageUpload(r.Context(), part)
			_ = part.Close()
			if err != nil {
				return staged, "", "", "", err
			}
		case "key":
			b, rerr := io.ReadAll(io.LimitReader(part, 4096))
			_ = part.Close()
			if rerr != nil {
				return staged, "", "", "", badRequest("invalid key field")
			}
			fieldKey = strings.TrimSpace(string(b))
		default:
			_ = part.Close()
		}
	}
	if staged == nil {
		return nil, "", "", "", badRequest("multipart body has no file part")
	}
	return staged, fieldKey, fileName, contentType, nil
}

// poolFile resolves {pool} and {fileId}, requiring the file to be in the pool.
func (s *Server) poolFile(r *http.Request, key store.APIKey, write bool) (store.Pool, store.FileRecord, error) {
	p, err := s.pool(r.Context(), r, key, write)
	if err != nil {
		return store.Pool{}, store.FileRecord{}, err
	}
	f, err := s.store.GetFile(r.Context(), r.PathValue("fileId"))
	if err != nil {
		return store.Pool{}, store.FileRecord{}, err
	}
	if f.PoolID != p.ID {
		return store.Pool{}, store.FileRecord{}, notFound("file not found in pool " + p.Name)
	}
	return p, f, nil
}

func (s *Server) handleGetFile(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	_, f, err := s.poolFile(r, key, false)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, f)
	return nil
}

func (s *Server) handleDeleteFile(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	p, f, err := s.poolFile(r, key, true)
	if err != nil {
		return err
	}
	if err := s.store.SoftDeleteFile(r.Context(), p.ID, f.ID); err != nil {
		return err
	}
	s.audit(r, key, "file.delete", "file", p.Name+"/"+f.ObjectKey, "succeeded", "")
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) handleRestore(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	p, f, err := s.poolFile(r, key, false)
	if err != nil {
		return err
	}
	task, err := s.engine.SubmitRestore(r.Context(), p.ID, f.ID)
	if err != nil {
		return err
	}
	s.audit(r, key, "file.restore", "file", p.Name+"/"+f.ObjectKey, "enqueued", "")
	writeJSON(w, http.StatusAccepted, map[string]any{"task": task})
	return nil
}

func (s *Server) handleDeleteFolder(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	p, err := s.pool(r.Context(), r, key, true)
	if err != nil {
		return err
	}
	var req struct {
		Prefix string `json:"prefix"`
	}
	if err := decodeJSON(r, &req); err != nil {
		return err
	}
	if strings.Trim(req.Prefix, "/ ") == "" {
		return badRequest("prefix is required")
	}
	n, err := s.store.SoftDeletePrefix(r.Context(), p.ID, req.Prefix)
	if err != nil {
		return err
	}
	s.audit(r, key, "folder.delete", "folder", p.Name+"/"+req.Prefix, "succeeded", fmt.Sprintf("deleted=%d", n))
	writeJSON(w, http.StatusOK, map[string]int{"deleted_count": n})
	return nil
}

func (s *Server) handleBatchDeleteFiles(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	p, err := s.pool(r.Context(), r, key, true)
	if err != nil {
		return err
	}
	var req struct {
		FileIDs  []string `json:"file_ids"`
		Prefixes []string `json:"prefixes"`
	}
	if err := decodeJSON(r, &req); err != nil {
		return err
	}
	if len(req.FileIDs) == 0 && len(req.Prefixes) == 0 {
		return badRequest("file_ids or prefixes is required")
	}
	n, err := s.store.SoftDeleteBatch(r.Context(), p.ID, req.FileIDs, req.Prefixes)
	if err != nil {
		return err
	}
	s.audit(r, key, "file.batch_delete", "pool", p.Name, "succeeded", fmt.Sprintf("deleted=%d", n))
	writeJSON(w, http.StatusOK, map[string]int{"deleted_count": n})
	return nil
}
