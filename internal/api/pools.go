package api

import (
	"net/http"
	"strings"

	"github.com/ghoti-cat/octopus/internal/store"
)

func (s *Server) readablePools(r *http.Request, key store.APIKey) ([]store.Pool, error) {
	pools, err := s.store.ListPools(r.Context())
	if err != nil {
		return nil, err
	}
	out := make([]store.Pool, 0, len(pools))
	for _, p := range pools {
		if key.CanRead(p.ID) {
			out = append(out, p)
		}
	}
	return out, nil
}

func (s *Server) handleListPools(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	pools, err := s.readablePools(r, key)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"pools": pools})
	return nil
}

func (s *Server) handleCreatePool(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	var in store.PoolInput
	if err := decodeJSON(r, &in); err != nil {
		return err
	}
	p, err := s.store.CreatePool(r.Context(), in)
	if err != nil {
		return err
	}
	detail := ""
	if len(in.VolumeTags) > 0 {
		detail = "tapes=" + strings.Join(in.VolumeTags, ",")
	}
	s.audit(r, key, "pool.create", "pool", p.Name, "succeeded", detail)
	writeJSON(w, http.StatusCreated, p)
	return nil
}

func (s *Server) handleGetPool(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	p, err := s.pool(r.Context(), r, key, false)
	if err != nil {
		return err
	}
	tapes, err := s.store.ListPoolTapes(r.Context(), p.ID)
	if err != nil {
		return err
	}
	if tapes == nil {
		tapes = []store.Tape{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"pool": p, "tapes": tapes})
	return nil
}

func (s *Server) handleUpdatePool(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	p, err := s.pool(r.Context(), r, key, true)
	if err != nil {
		return err
	}
	var upd store.PoolUpdate
	if err := decodeJSON(r, &upd); err != nil {
		return err
	}
	p, err = s.store.UpdatePool(r.Context(), p.ID, upd)
	if err != nil {
		return err
	}
	s.audit(r, key, "pool.update", "pool", p.Name, "succeeded", "")
	writeJSON(w, http.StatusOK, p)
	return nil
}

func (s *Server) handleDeletePool(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	p, err := s.pool(r.Context(), r, key, true)
	if err != nil {
		return err
	}
	if err := s.store.DeletePool(r.Context(), p.ID); err != nil {
		return err
	}
	s.audit(r, key, "pool.delete", "pool", p.Name, "succeeded", "")
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) handleAssignTapes(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	p, err := s.pool(r.Context(), r, key, true)
	if err != nil {
		return err
	}
	var req struct {
		VolumeTags []string `json:"volume_tags"`
	}
	if err := decodeJSON(r, &req); err != nil {
		return err
	}
	if len(req.VolumeTags) == 0 {
		return badRequest("volume_tags is required")
	}
	tapes, err := s.store.AssignTapesToPool(r.Context(), p.ID, req.VolumeTags)
	if err != nil {
		return err
	}
	s.audit(r, key, "pool.add_tapes", "pool", p.Name, "succeeded", strings.Join(req.VolumeTags, ","))
	writeJSON(w, http.StatusOK, map[string]any{"tapes": tapes})
	return nil
}

type impactResponse struct {
	VolumeTag       string             `json:"volume_tag"`
	AffectedFiles   []store.FileRecord `json:"affected_files"`
	RequiresConfirm bool               `json:"requires_confirm"`
}

func (s *Server) impact(r *http.Request, tag string) (impactResponse, error) {
	files, err := s.store.PreviewTapeImpact(r.Context(), tag)
	if err != nil {
		return impactResponse{}, err
	}
	if files == nil {
		files = []store.FileRecord{}
	}
	return impactResponse{VolumeTag: tag, AffectedFiles: files, RequiresConfirm: len(files) > 0}, nil
}

// poolTape resolves {pool} and {volumeTag}, requiring the tape to be a member.
func (s *Server) poolTape(r *http.Request, key store.APIKey) (store.Pool, store.Tape, error) {
	p, err := s.pool(r.Context(), r, key, true)
	if err != nil {
		return store.Pool{}, store.Tape{}, err
	}
	t, err := s.store.GetTape(r.Context(), r.PathValue("volumeTag"))
	if err != nil {
		return store.Pool{}, store.Tape{}, err
	}
	if t.PoolID != p.ID {
		return store.Pool{}, store.Tape{}, notFound("tape " + t.VolumeTag + " is not in pool " + p.Name)
	}
	return p, t, nil
}

func (s *Server) handleRemovalImpact(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	_, t, err := s.poolTape(r, key)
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

// confirmImpact rejects destructive tape operations that would delete files
// unless confirm=true is given.
func (s *Server) confirmImpact(r *http.Request, tag string) error {
	resp, err := s.impact(r, tag)
	if err != nil {
		return err
	}
	if resp.RequiresConfirm && !queryBool(r, "confirm") {
		return conflict("confirmation_required", "removing this tape permanently deletes affected files; repeat with confirm=true")
	}
	return nil
}

func (s *Server) handleRemovePoolTape(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	p, t, err := s.poolTape(r, key)
	if err != nil {
		return err
	}
	if err := s.confirmImpact(r, t.VolumeTag); err != nil {
		return err
	}
	if _, err := s.store.RemoveTapeFromPoolConfirmed(r.Context(), p.ID, t.VolumeTag); err != nil {
		return err
	}
	s.audit(r, key, "pool.remove_tape", "tape", t.VolumeTag, "succeeded", "pool="+p.Name)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// forceParam reads force from the query string or an optional JSON body.
func forceParam(r *http.Request) (bool, error) {
	var body struct {
		Force bool `json:"force"`
	}
	if r.Method != http.MethodGet {
		if err := decodeJSON(r, &body); err != nil {
			return false, err
		}
	}
	return body.Force || queryBool(r, "force"), nil
}

func (s *Server) handleReorganizePlan(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	p, err := s.pool(r.Context(), r, key, false)
	if err != nil {
		return err
	}
	force, err := forceParam(r)
	if err != nil {
		return err
	}
	plan, err := s.engine.PlanReorganize(r.Context(), p.ID, force)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, plan)
	return nil
}

func (s *Server) handleReorganize(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	p, err := s.pool(r.Context(), r, key, true)
	if err != nil {
		return err
	}
	force, err := forceParam(r)
	if err != nil {
		return err
	}
	task, plan, err := s.engine.SubmitReorganize(r.Context(), p.ID, force)
	if err != nil {
		return err
	}
	s.audit(r, key, "pool.reorganize", "pool", p.Name, "queued", "task="+task.ID)
	writeJSON(w, http.StatusAccepted, map[string]any{"task": task, "plan": plan})
	return nil
}
