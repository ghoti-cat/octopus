package api

import (
	"fmt"
	"log/slog"
	"net/http"

	"github.com/ghoti-cat/octopus/internal/engine"
	"github.com/ghoti-cat/octopus/internal/store"
	"github.com/ghoti-cat/octopus/internal/tape"
)

func (s *Server) handleMe(w http.ResponseWriter, _ *http.Request, key store.APIKey) error {
	writeJSON(w, http.StatusOK, key)
	return nil
}

type tapeCounts struct {
	Total       int `json:"total"`
	Usable      int `json:"usable"`
	Unsupported int `json:"unsupported"`
	Offline     int `json:"offline"`
}

type overviewResponse struct {
	Pools       []store.Pool        `json:"pools"`
	Drives      []engine.DriveState `json:"drives"`
	RecentTasks []store.Task        `json:"recent_tasks"`
	Staging     engine.StagingUsage `json:"staging"`
	TapeCounts  tapeCounts          `json:"tape_counts"`
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	ctx := r.Context()
	pools, err := s.readablePools(r, key)
	if err != nil {
		return err
	}
	tasks, err := s.visibleTasks(r, key, store.TaskFilter{Limit: 10})
	if err != nil {
		return err
	}
	tapes, err := s.store.ListTapes(ctx)
	if err != nil {
		return err
	}
	resp := overviewResponse{Pools: pools, RecentTasks: tasks, Staging: s.engine.StagingUsage(), Drives: []engine.DriveState{}}
	for _, t := range tapes {
		resp.TapeCounts.Total++
		switch {
		case t.Available:
			resp.TapeCounts.Usable++
		case t.LocationType == store.LocationOffline:
			resp.TapeCounts.Offline++
		}
	}
	if hw, err := s.engine.Hardware(ctx); err != nil {
		slog.Warn("overview hardware status", "error", err)
	} else {
		resp.Drives = hw.Drives
		unsupported := countUnsupported(hw.Changer)
		resp.TapeCounts.Unsupported = unsupported
		resp.TapeCounts.Total += unsupported
	}
	writeJSON(w, http.StatusOK, resp)
	return nil
}

func countUnsupported(st *tape.ChangerStatus) int {
	n := 0
	for _, sl := range st.Slots {
		if sl.Full && sl.Unsupported {
			n++
		}
	}
	for _, d := range st.Drives {
		if d.Full && d.Unsupported {
			n++
		}
	}
	return n
}

type hardwareResponse struct {
	Driver        string              `json:"driver"`
	ChangerDevice string              `json:"changer_device"`
	Drives        []engine.DriveState `json:"drives"`
	Slots         []tape.SlotStatus   `json:"slots"`
	Tapes         []store.Tape        `json:"tapes"`
}

func (s *Server) writeHardware(w http.ResponseWriter, r *http.Request, hw *engine.HardwareSnapshot) error {
	tapes, err := s.store.ListTapes(r.Context())
	if err != nil {
		return err
	}
	resp := hardwareResponse{
		Driver: s.opts.Driver, ChangerDevice: s.opts.ChangerDevice,
		Drives: hw.Drives, Slots: hw.Changer.Slots, Tapes: tapes,
	}
	if resp.ChangerDevice == "" {
		resp.ChangerDevice = hw.Changer.Device
	}
	if resp.Slots == nil {
		resp.Slots = []tape.SlotStatus{}
	}
	if resp.Tapes == nil {
		resp.Tapes = []store.Tape{}
	}
	writeJSON(w, http.StatusOK, resp)
	return nil
}

func (s *Server) handleHardware(w http.ResponseWriter, r *http.Request, _ store.APIKey) error {
	hw, err := s.engine.Hardware(r.Context())
	if err != nil {
		return err
	}
	return s.writeHardware(w, r, hw)
}

func (s *Server) handleHardwareSync(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	task, err := s.engine.SubmitSyncHardware(r.Context())
	if err != nil {
		return err
	}
	target := s.opts.ChangerDevice
	if target == "" {
		target = "hardware"
	}
	s.audit(r, key, "hardware.sync", "hardware", target, "task="+task.ID)
	writeJSON(w, http.StatusAccepted, map[string]any{"task": task})
	return nil
}

type slotRequest struct {
	Slot int `json:"slot"`
}

func (s *Server) handleLoad(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	var req slotRequest
	if err := decodeJSON(r, &req); err != nil {
		return err
	}
	if req.Slot <= 0 {
		return badRequest("slot is required")
	}
	driveID := r.PathValue("driveId")
	task, err := s.engine.SubmitLoadDrive(r.Context(), driveID, req.Slot)
	if err != nil {
		return err
	}
	s.audit(r, key, "hardware.load", "drive", driveID,
		fmt.Sprintf("slot=%d tape=%s task=%s", req.Slot, task.VolumeTag, task.ID))
	writeJSON(w, http.StatusAccepted, map[string]any{"task": task})
	return nil
}

func (s *Server) handleUnload(w http.ResponseWriter, r *http.Request, key store.APIKey) error {
	var req slotRequest
	if err := decodeJSON(r, &req); err != nil {
		return err
	}
	driveID := r.PathValue("driveId")
	task, err := s.engine.SubmitUnloadDrive(r.Context(), driveID, req.Slot)
	if err != nil {
		return err
	}
	detail := "task=" + task.ID
	if task.VolumeTag != "" {
		detail = fmt.Sprintf("tape=%s %s", task.VolumeTag, detail)
	}
	s.audit(r, key, "hardware.unload", "drive", driveID, detail)
	writeJSON(w, http.StatusAccepted, map[string]any{"task": task})
	return nil
}
