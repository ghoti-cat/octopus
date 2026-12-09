package api

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"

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
// part (optionally preceded by a "key" field) and streams it to staging.
func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	p, err := s.pool(r.Context(), r, key, true)
	if err != nil {
		return err
	}
	objectKey := r.URL.Query().Get("key")
	contentType := r.URL.Query().Get("content_type")
	body := io.Reader(r.Body)
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType == "multipart/form-data" {
		part, fieldKey, err := multipartFile(r)
		if err != nil {
			return err
		}
		defer func() { _ = part.Close() }()
		if objectKey == "" {
			objectKey = fieldKey
		}
		if objectKey == "" {
			objectKey = part.FileName()
		}
		if contentType == "" {
			contentType = part.Header.Get("Content-Type")
		}
		body = part
	} else if contentType == "" {
		contentType = r.Header.Get("Content-Type")
	}
	if strings.TrimSpace(objectKey) == "" {
		return badRequest("object key is required (?key=...)")
	}
	task, file, err := s.engine.SubmitArchive(r.Context(), p.ID, objectKey, contentType, body)
	if err != nil {
		return err
	}
	s.audit(r, key, "file.upload", "file", p.Name+"/"+file.ObjectKey, "queued", "task="+task.ID)
	writeJSON(w, http.StatusAccepted, map[string]any{"task": task, "file": file})
	return nil
}

// multipartFile advances to the "file" part, collecting a preceding "key"
// form field.
func multipartFile(r *http.Request) (*multipart.Part, string, error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, "", badRequest("invalid multipart body: " + err.Error())
	}
	var key string
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return nil, "", badRequest("multipart body has no file part")
		}
		if err != nil {
			return nil, "", badRequest("invalid multipart body: " + err.Error())
		}
		switch part.FormName() {
		case "file":
			return part, key, nil
		case "key":
			b, err := io.ReadAll(io.LimitReader(part, 4096))
			if err != nil {
				return nil, "", badRequest("invalid key field")
			}
			key = strings.TrimSpace(string(b))
		}
		_ = part.Close()
	}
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
	s.audit(r, key, "file.restore", "file", p.Name+"/"+f.ObjectKey, "queued", "task="+task.ID)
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
