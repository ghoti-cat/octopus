package api

import (
	"cmp"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/ghoti-cat/octopus/internal/engine"
	"github.com/ghoti-cat/octopus/internal/store"
)

func (s *Server) handleListMultipartUploads(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	p, err := s.pool(r.Context(), r, key, true)
	if err != nil {
		return err
	}
	uploads, err := s.engine.ListMultipartUploads(r.Context(), p.ID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"uploads": uploads})
	return nil
}

func (s *Server) handleCreateMultipartUpload(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	p, err := s.pool(r.Context(), r, key, true)
	if err != nil {
		return err
	}
	var req struct {
		ObjectKey   string          `json:"object_key"`
		Key         string          `json:"key"`
		ContentType string          `json:"content_type"`
		Metadata    json.RawMessage `json:"metadata"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}
	objectKey := strings.TrimSpace(cmp.Or(req.ObjectKey, req.Key))
	if objectKey == "" {
		return badRequest("object_key is required")
	}
	upload, err := s.engine.InitiateMultipartUpload(r.Context(), p.ID, objectKey, strings.TrimSpace(req.ContentType), req.Metadata)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, upload)
	return nil
}

func (s *Server) handleGetMultipartUpload(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	p, err := s.pool(r.Context(), r, key, true)
	if err != nil {
		return err
	}
	upload, parts, err := s.engine.GetMultipartUpload(r.Context(), p.ID, r.PathValue("uploadId"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"upload": upload, "parts": parts})
	return nil
}

func (s *Server) handleUploadMultipartPart(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	p, err := s.pool(r.Context(), r, key, true)
	if err != nil {
		return err
	}
	partNumber, err := strconv.Atoi(r.PathValue("partNumber"))
	if err != nil || partNumber < store.MinMultipartPartNumber || partNumber > store.MaxMultipartPartNumber {
		return badRequest("partNumber must be an integer between 1 and 10000")
	}
	expectedSHA := r.Header.Get("X-Content-SHA256")
	part, err := s.engine.UploadMultipartPart(r.Context(), p.ID, r.PathValue("uploadId"), partNumber, expectedSHA, r.Body)
	if err != nil {
		return err
	}
	w.Header().Set("ETag", `"`+part.ETag+`"`)
	writeJSON(w, http.StatusOK, part)
	return nil
}

func (s *Server) handleCompleteMultipartUpload(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	p, err := s.pool(r.Context(), r, key, true)
	if err != nil {
		return err
	}
	var req struct {
		Parts    []engine.CompletePart `json:"parts"`
		Metadata json.RawMessage       `json:"metadata"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		return err
	}
	task, file, err := s.engine.CompleteMultipartUpload(r.Context(), p.ID, r.PathValue("uploadId"), req.Parts, req.Metadata)
	if err != nil {
		return err
	}
	s.audit(r, key, "file.upload", "file", p.Name+"/"+file.ObjectKey, "enqueued", "multipart")
	writeJSON(w, http.StatusAccepted, map[string]any{"task": task, "file": file})
	return nil
}

func (s *Server) handleAbortMultipartUpload(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	p, err := s.pool(r.Context(), r, key, true)
	if err != nil {
		return err
	}
	uploadID := r.PathValue("uploadId")
	if err := s.engine.AbortMultipartUpload(r.Context(), p.ID, uploadID); err != nil {
		return err
	}
	s.audit(r, key, "upload.abort", "upload", p.Name+"/"+uploadID, "succeeded", "")
	w.WriteHeader(http.StatusNoContent)
	return nil
}
