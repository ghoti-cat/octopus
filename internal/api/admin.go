package api

import (
	"net/http"

	"github.com/ghoti-cat/octopus/internal/store"
)

func (s *Server) handleDeleteImpact(w http.ResponseWriter, r *http.Request, _ store.APIKey) error {
	t, err := s.store.GetTape(r.Context(), r.PathValue("volumeTag"))
	if err != nil {
		return err
	}
	resp, err := s.impact(r, t.VolumeTag)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, resp)
	return nil
}

func (s *Server) handleUpdateTape(w http.ResponseWriter, r *http.Request, _ store.APIKey) error {
	var req struct {
		Status string `json:"status"`
	}
	if err := decodeJSON(r, &req); err != nil {
		return err
	}
	tag := r.PathValue("volumeTag")
	if err := s.store.SetTapeStatus(r.Context(), tag, req.Status); err != nil {
		return err
	}
	t, err := s.store.GetTape(r.Context(), tag)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, t)
	return nil
}

func (s *Server) handleDeleteTape(w http.ResponseWriter, r *http.Request, _ store.APIKey) error {
	t, err := s.store.GetTape(r.Context(), r.PathValue("volumeTag"))
	if err != nil {
		return err
	}
	if err := s.confirmImpact(r, t.VolumeTag); err != nil {
		return err
	}
	if _, err := s.store.DeleteTapeConfirmed(r.Context(), t.VolumeTag); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) handleScanTape(w http.ResponseWriter, r *http.Request, _ store.APIKey) error {
	task, err := s.engine.SubmitScan(r.Context(), r.PathValue("volumeTag"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"task": task})
	return nil
}

func (s *Server) handleListKeys(w http.ResponseWriter, r *http.Request, _ store.APIKey) error {
	keys, err := s.store.ListAPIKeys(r.Context())
	if err != nil {
		return err
	}
	if keys == nil {
		keys = []store.APIKey{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
	return nil
}

func (s *Server) handleCreateKey(w http.ResponseWriter, r *http.Request, _ store.APIKey) error {
	var req struct {
		Name        string                   `json:"name"`
		Role        string                   `json:"role"`
		Permissions []store.APIKeyPermission `json:"permissions"`
	}
	if err := decodeJSON(r, &req); err != nil {
		return err
	}
	key, raw, err := s.store.CreateAPIKey(r.Context(), req.Name, req.Role, req.Permissions)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, map[string]any{"key": key, "raw_key": raw})
	return nil
}

func (s *Server) handleDeleteKey(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	id := r.PathValue("keyId")
	if id == key.ID {
		return conflict("conflict", "cannot revoke the API key used for this request")
	}
	if err := s.store.DeleteAPIKey(r.Context(), id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
