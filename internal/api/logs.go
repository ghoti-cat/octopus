package api

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/ghoti-cat/octopus/internal/store"
)

func (s *Server) audit(r *http.Request, key store.APIKey, action, targetType, targetID, status, detail string) {
	if status == "" {
		status = "succeeded"
	}
	err := s.store.RecordLog(context.WithoutCancel(r.Context()), store.OperationLog{
		ActorID:    key.ID,
		ActorName:  key.Name,
		Action:     action,
		TargetType: targetType,
		TargetID:   targetID,
		Status:     status,
		Detail:     detail,
	})
	if err != nil {
		slog.Warn("record operation log", "action", action, "error", err)
	}
}

func (s *Server) handleListLogs(w http.ResponseWriter, r *http.Request, _ store.APIKey) error {
	limit, err := queryInt(r, "limit", 200)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	logs, err := s.store.ListLogs(r.Context(), store.LogFilter{
		Action: q.Get("action"),
		Status: q.Get("status"),
		Query:  q.Get("q"),
		Limit:  limit,
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": logs})
	return nil
}
