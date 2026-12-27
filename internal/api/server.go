// Package api serves the Octopus /api/v1 REST API and the embedded web UI.
package api

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"strings"
	"syscall"
	"time"

	"github.com/ghoti-cat/octopus/internal/engine"
	"github.com/ghoti-cat/octopus/internal/store"
	"github.com/ghoti-cat/octopus/internal/tape"
)

// Options configures a Server.
type Options struct {
	Driver        string
	ChangerDevice string
	// TokenSecret signs download tokens; a random secret is used when empty.
	TokenSecret []byte
	// TokenTTL is the download token lifetime (default 5 minutes).
	TokenTTL time.Duration
}

// Server implements the HTTP API.
type Server struct {
	store  *store.Store
	engine *engine.Engine
	opts   Options
	tokens *tokenSigner
	mux    *http.ServeMux
}

// New builds the API server and its routes.
func New(st *store.Store, eng *engine.Engine, opts Options) *Server {
	secret := opts.TokenSecret
	if len(secret) == 0 {
		secret = make([]byte, 32)
		_, _ = rand.Read(secret)
	}
	if opts.TokenTTL <= 0 {
		opts.TokenTTL = 5 * time.Minute
	}
	s := &Server{
		store:  st,
		engine: eng,
		opts:   opts,
		tokens: &tokenSigner{secret: secret, ttl: opts.TokenTTL, now: time.Now},
		mux:    http.NewServeMux(),
	}
	s.routes()
	return s
}

// Handler returns the root HTTP handler.
func (s *Server) Handler() http.Handler { return s.mux }

// access is the minimum role a route requires.
type access int

const (
	accessKey   access = iota // any valid API key
	accessAdmin               // full_access keys only
)

type handlerFunc func(w http.ResponseWriter, r *http.Request, key store.APIKey) error

func (s *Server) routes() {
	m := s.mux
	m.HandleFunc("GET /api/v1/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	s.handle("GET /api/v1/auth/me", accessKey, s.handleMe)
	s.handle("GET /api/v1/overview", accessKey, s.handleOverview)

	s.handle("GET /api/v1/pools", accessKey, s.handleListPools)
	s.handle("POST /api/v1/pools", accessAdmin, s.handleCreatePool)
	s.handle("GET /api/v1/pools/{pool}", accessKey, s.handleGetPool)
	s.handle("PATCH /api/v1/pools/{pool}", accessAdmin, s.handleUpdatePool)
	s.handle("DELETE /api/v1/pools/{pool}", accessAdmin, s.handleDeletePool)
	s.handle("POST /api/v1/pools/{pool}/tapes", accessAdmin, s.handleAssignTapes)
	s.handle("GET /api/v1/pools/{pool}/tapes/{volumeTag}/removal-impact", accessAdmin, s.handleRemovalImpact)
	s.handle("DELETE /api/v1/pools/{pool}/tapes/{volumeTag}", accessAdmin, s.handleRemovePoolTape)
	s.handle("GET /api/v1/pools/{pool}/reorganize/plan", accessAdmin, s.handleReorganizePlan)
	s.handle("POST /api/v1/pools/{pool}/reorganize/plan", accessAdmin, s.handleReorganizePlan)
	s.handle("POST /api/v1/pools/{pool}/reorganize", accessAdmin, s.handleReorganize)

	s.handle("GET /api/v1/pools/{pool}/files", accessKey, s.handleListFiles)
	s.handle("POST /api/v1/pools/{pool}/files", accessKey, s.handleUpload)
	s.handle("POST /api/v1/pools/{pool}/files/batch-delete", accessKey, s.handleBatchDeleteFiles)
	s.handle("GET /api/v1/pools/{pool}/files/{fileId}", accessKey, s.handleGetFile)
	s.handle("PATCH /api/v1/pools/{pool}/files/{fileId}", accessKey, s.handleUpdateFileMetadata)
	s.handle("DELETE /api/v1/pools/{pool}/files/{fileId}", accessKey, s.handleDeleteFile)
	s.handle("POST /api/v1/pools/{pool}/files/{fileId}/restore", accessKey, s.handleRestore)
	s.handle("POST /api/v1/pools/{pool}/folders/delete", accessKey, s.handleDeleteFolder)

	s.handle("GET /api/v1/pools/{pool}/uploads", accessKey, s.handleListMultipartUploads)
	s.handle("POST /api/v1/pools/{pool}/uploads", accessKey, s.handleCreateMultipartUpload)
	s.handle("GET /api/v1/pools/{pool}/uploads/{uploadId}", accessKey, s.handleGetMultipartUpload)
	s.handle("PUT /api/v1/pools/{pool}/uploads/{uploadId}/parts/{partNumber}", accessKey, s.handleUploadMultipartPart)
	s.handle("POST /api/v1/pools/{pool}/uploads/{uploadId}/complete", accessKey, s.handleCompleteMultipartUpload)
	s.handle("DELETE /api/v1/pools/{pool}/uploads/{uploadId}", accessKey, s.handleAbortMultipartUpload)

	s.handle("GET /api/v1/tasks", accessKey, s.handleListTasks)
	s.handle("GET /api/v1/tasks/{taskId}", accessKey, s.handleGetTask)
	s.handle("POST /api/v1/tasks/{taskId}/cancel", accessKey, s.handleCancelTask)
	s.handle("POST /api/v1/tasks/{taskId}/download-token", accessKey, s.handleDownloadToken)
	m.HandleFunc("GET /api/v1/tasks/{taskId}/download", s.handleDownload)

	s.handle("GET /api/v1/hardware", accessAdmin, s.handleHardware)
	s.handle("POST /api/v1/hardware/sync", accessAdmin, s.handleHardwareSync)
	s.handle("POST /api/v1/hardware/drives/{driveId}/load", accessAdmin, s.handleLoad)
	s.handle("POST /api/v1/hardware/drives/{driveId}/unload", accessAdmin, s.handleUnload)

	s.handle("GET /api/v1/tapes/{volumeTag}/delete-impact", accessAdmin, s.handleDeleteImpact)
	s.handle("PATCH /api/v1/tapes/{volumeTag}", accessAdmin, s.handleUpdateTape)
	s.handle("DELETE /api/v1/tapes/{volumeTag}", accessAdmin, s.handleDeleteTape)
	s.handle("POST /api/v1/tapes/{volumeTag}/scan", accessAdmin, s.handleScanTape)

	s.handle("GET /api/v1/keys", accessAdmin, s.handleListKeys)
	s.handle("POST /api/v1/keys", accessAdmin, s.handleCreateKey)
	s.handle("DELETE /api/v1/keys/{keyId}", accessAdmin, s.handleDeleteKey)

	s.handle("GET /api/v1/logs", accessAdmin, s.handleListLogs)

	m.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "no such API route")
	})
	m.Handle("/", spaHandler())
}

// handle registers an authenticated route.
func (s *Server) handle(pattern string, level access, h handlerFunc) {
	s.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		key, err := s.authenticate(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		if level == accessAdmin && key.Role != store.RoleFullAccess {
			writeErr(w, forbidden("this operation requires a full_access API key"))
			return
		}
		if err := h(w, r, key); err != nil {
			writeErr(w, err)
		}
	})
}

// rawKey extracts the API key from Authorization: Bearer or X-API-Key.
func rawKey(r *http.Request) string {
	if v := r.Header.Get("X-API-Key"); v != "" {
		return strings.TrimSpace(v)
	}
	auth := r.Header.Get("Authorization")
	if scheme, token, ok := strings.Cut(auth, " "); ok && strings.EqualFold(scheme, "Bearer") {
		return strings.TrimSpace(token)
	}
	return ""
}

func (s *Server) authenticate(r *http.Request) (store.APIKey, error) {
	raw := rawKey(r)
	if raw == "" {
		return store.APIKey{}, newError(http.StatusUnauthorized, "unauthorized", "missing API key")
	}
	key, err := s.store.AuthenticateAPIKey(r.Context(), raw)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrInvalid) {
			return store.APIKey{}, newError(http.StatusUnauthorized, "unauthorized", "invalid API key")
		}
		return store.APIKey{}, err
	}
	if key.Permissions == nil {
		key.Permissions = []store.APIKeyPermission{}
	}
	return key, nil
}

// pool resolves the {pool} path value and checks read or write access.
// Write-only keys (can_read=false, can_write=true) are allowed on write
// operations while still hidden from read endpoints.
func (s *Server) pool(ctx context.Context, r *http.Request, key store.APIKey, write bool) (store.Pool, error) {
	p, err := s.store.GetPool(ctx, r.PathValue("pool"))
	if err != nil {
		return store.Pool{}, err
	}
	if write {
		if key.CanWrite(p.ID) {
			return p, nil
		}
		if key.CanRead(p.ID) {
			return store.Pool{}, forbidden("API key lacks write permission on pool " + p.Name)
		}
		return store.Pool{}, notFound("pool not found")
	}
	if !key.CanRead(p.ID) {
		return store.Pool{}, notFound("pool not found")
	}
	return p, nil
}

// classify maps domain errors to HTTP status codes and error codes.
func classify(err error) (int, string) {
	table := []struct {
		target error
		status int
		code   string
	}{
		{store.ErrNotFound, http.StatusNotFound, "not_found"},
		{engine.ErrDriveNotFound, http.StatusNotFound, "not_found"},
		{store.ErrInvalid, http.StatusBadRequest, "invalid_argument"},
		{tape.ErrInvalidAddress, http.StatusBadRequest, "invalid_address"},
		{tape.ErrUnsupportedMedia, http.StatusBadRequest, "unsupported_media"},
		{tape.ErrIncompatibleMedia, http.StatusBadRequest, "incompatible_media"},
		{engine.ErrNothingToReorganize, http.StatusConflict, "nothing_to_reorganize"},
		{engine.ErrNoCompatibleDrive, http.StatusConflict, "no_compatible_drive"},
		{engine.ErrDriveBusy, http.StatusConflict, "drive_busy"},
		{engine.ErrTaskFinished, http.StatusConflict, "task_finished"},
		{engine.ErrTapeNotInLibrary, http.StatusConflict, "tape_offline"},
		{tape.ErrSlotEmpty, http.StatusConflict, "slot_empty"},
		{tape.ErrSlotFull, http.StatusConflict, "slot_full"},
		{tape.ErrDriveEmpty, http.StatusConflict, "drive_empty"},
		{tape.ErrDriveFull, http.StatusConflict, "drive_full"},
		{tape.ErrDeviceBusy, http.StatusServiceUnavailable, "hardware_busy"},
		{syscall.EBUSY, http.StatusServiceUnavailable, "hardware_busy"},
		{syscall.EAGAIN, http.StatusServiceUnavailable, "hardware_busy"},
		{engine.ErrInsufficientStagingSpace, http.StatusInsufficientStorage, "insufficient_storage"},
		{store.ErrConflict, http.StatusConflict, "conflict"},
	}
	for _, e := range table {
		if errors.Is(err, e.target) {
			return e.status, e.code
		}
	}
	return http.StatusInternalServerError, "internal_error"
}
