package api

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"time"

	"github.com/ghoti-cat/octopus/internal/store"
)

// canSeeTask reports whether key may read a task; tasks without a pool
// (scan_tape) are visible to full_access keys only. Write-only keys may view
// tasks belonging to pools they can write.
func canSeeTask(key store.APIKey, t store.Task) bool {
	if key.Role == store.RoleFullAccess {
		return true
	}
	return t.PoolID != "" && (key.CanRead(t.PoolID) || key.CanWrite(t.PoolID))
}

// canControlTask reports whether key may cancel a task.
func canControlTask(key store.APIKey, t store.Task) bool {
	if key.Role == store.RoleFullAccess {
		return true
	}
	if t.Type == store.TaskTypeRestore {
		return key.CanRead(t.PoolID)
	}
	return t.Type == store.TaskTypeArchive && key.CanWrite(t.PoolID)
}

func (s *Server) visibleTasks(r *http.Request, key store.APIKey, f store.TaskFilter) ([]store.Task, error) {
	if key.Role != store.RoleFullAccess && f.PoolID == "" {
		allowed := make([]string, 0, len(key.Permissions))
		for _, p := range key.Permissions {
			if p.CanRead || p.CanWrite {
				allowed = append(allowed, p.PoolID)
			}
		}
		if len(allowed) == 0 {
			return []store.Task{}, nil
		}
		f.PoolIDs = allowed
	}
	return s.store.ListTasks(r.Context(), f)
}

func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	q := r.URL.Query()
	limit, err := queryInt(r, "limit", 200)
	if err != nil {
		return err
	}
	f := store.TaskFilter{Type: q.Get("type"), Status: q.Get("status"), Limit: limit}
	if pool := q.Get("pool"); pool != "" {
		p, err := s.store.GetPool(r.Context(), pool)
		if err != nil {
			return err
		}
		if !key.CanRead(p.ID) && !key.CanWrite(p.ID) {
			return notFound("pool not found")
		}
		f.PoolID = p.ID
	}
	tasks, err := s.visibleTasks(r, key, f)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": tasks})
	return nil
}

func (s *Server) task(r *http.Request, key store.APIKey) (store.Task, error) {
	t, err := s.store.GetTask(r.Context(), r.PathValue("taskId"))
	if err != nil {
		return store.Task{}, err
	}
	if !canSeeTask(key, t) {
		return store.Task{}, notFound("task not found")
	}
	return t, nil
}

func (s *Server) handleGetTask(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	t, err := s.task(r, key)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, t)
	return nil
}

func (s *Server) handleCancelTask(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	t, err := s.task(r, key)
	if err != nil {
		return err
	}
	if !canControlTask(key, t) {
		return forbidden("API key may not cancel this task")
	}
	t, err = s.engine.Cancel(r.Context(), t.ID)
	if err != nil {
		return err
	}
	s.audit(r, key, "task.cancel", "task", t.ID, "succeeded", "type="+t.Type)
	writeJSON(w, http.StatusOK, t)
	return nil
}

func (s *Server) handleDownloadToken(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	t, err := s.task(r, key)
	if err != nil {
		return err
	}
	if !key.CanRead(t.PoolID) {
		return forbidden("API key lacks read permission on pool")
	}
	if !t.DownloadReady {
		return conflict("download_not_ready", "task has no restored file ready for download")
	}
	token, expires := s.tokens.Issue(t.ID, t.DownloadExpiresAt)
	writeJSON(w, http.StatusOK, map[string]any{
		"token":      token,
		"url":        "/api/v1/tasks/" + url.PathEscape(t.ID) + "/download?token=" + url.QueryEscape(token),
		"expires_at": expires.UTC().Format(time.RFC3339),
	})
	return nil
}

// handleDownload streams a restored file with Range support. It accepts an
// API key header or a short-lived signed ?token=.
func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	taskID := r.PathValue("taskId")
	if token := r.URL.Query().Get("token"); token != "" {
		if !s.tokens.Verify(taskID, token) {
			writeError(w, http.StatusUnauthorized, "invalid_token", "download token is invalid or expired")
			return
		}
	} else {
		key, err := s.authenticate(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		t, err := s.task(r, key)
		if err != nil {
			writeErr(w, err)
			return
		}
		if !key.CanRead(t.PoolID) {
			writeErr(w, forbidden("API key lacks read permission on pool"))
			return
		}
	}
	if err := s.serveDownload(w, r, taskID); err != nil {
		writeErr(w, err)
	}
}

func (s *Server) serveDownload(w http.ResponseWriter, r *http.Request, taskID string) error {
	t, filePath, err := s.engine.DownloadPath(r.Context(), taskID)
	if err != nil {
		return err
	}
	f, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	name := path.Base(t.ObjectKey)
	contentType := "application/octet-stream"
	if rec, err := s.store.GetFile(r.Context(), t.FileID); err == nil && rec.ContentType != "" {
		contentType = rec.ContentType
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q; filename*=UTF-8''%s", asciiName(name), url.PathEscape(name)))
	http.ServeContent(w, r, name, info.ModTime(), f)
	return nil
}

// asciiName replaces non-printable-ASCII bytes for the legacy filename param.
func asciiName(name string) string {
	b := []byte(name)
	for i, c := range b {
		if c < 0x20 || c > 0x7e || c == '"' || c == '\\' {
			b[i] = '_'
		}
	}
	return string(b)
}
