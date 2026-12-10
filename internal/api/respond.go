package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/ghoti-cat/octopus/internal/engine"
	"github.com/ghoti-cat/octopus/internal/store"
)

// errorBody is the JSON envelope returned for every API error.
type errorBody struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code           string   `json:"code"`
	Message        string   `json:"message"`
	MissingVolumes []string `json:"missing_volumes,omitempty"`
}

// apiError is an error carrying an HTTP status and a stable machine code.
type apiError struct {
	status  int
	code    string
	message string
}

func (e *apiError) Error() string { return e.message }

func newError(status int, code, message string) *apiError {
	return &apiError{status: status, code: code, message: message}
}

func badRequest(message string) *apiError {
	return newError(http.StatusBadRequest, "bad_request", message)
}

func notFound(message string) *apiError {
	return newError(http.StatusNotFound, "not_found", message)
}

func forbidden(message string) *apiError {
	return newError(http.StatusForbidden, "forbidden", message)
}

func conflict(code, message string) *apiError {
	return newError(http.StatusConflict, code, message)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Debug("write json response", "error", err)
	}
}

func writeAcceptedTask(w http.ResponseWriter, task store.Task) {
	writeJSON(w, http.StatusAccepted, map[string]any{"task": task})
}

func writeDeletedCount(w http.ResponseWriter, n int) {
	writeJSON(w, http.StatusOK, map[string]int{"deleted_count": n})
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorBody{Error: errorDetail{Code: code, Message: message}})
}

// writeErr maps an error to the JSON error envelope.
func writeErr(w http.ResponseWriter, err error) {
	if ae, ok := errors.AsType[*apiError](err); ok {
		writeError(w, ae.status, ae.code, ae.message)
		return
	}
	if ue, ok := errors.AsType[*engine.UnavailableError](err); ok {
		writeJSON(w, http.StatusConflict, errorBody{Error: errorDetail{
			Code: "file_unavailable", Message: ue.Error(), MissingVolumes: ue.MissingVolumes,
		}})
		return
	}
	status, code := classify(err)
	if status == http.StatusInternalServerError {
		if errors.Is(err, context.Canceled) {
			slog.Debug("api request canceled", "error", err)
		} else {
			slog.Error("api request failed", "error", err)
		}
		writeError(w, status, code, "internal server error")
		return
	}
	writeError(w, status, code, err.Error())
}

const maxJSONBodyBytes = 1 << 20

// decodeJSON streams an optional JSON request body (up to 1 MiB) into v via
// http.MaxBytesReader. An empty body is accepted and leaves v untouched;
// unknown fields, oversized bodies, and trailing tokens are rejected.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) error {
	if r.Body == nil {
		return nil
	}
	body := http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return newError(http.StatusBadRequest, "invalid_json", "request body exceeds 1 MiB")
		}
		return badRequest("invalid JSON body: " + err.Error())
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return newError(http.StatusBadRequest, "invalid_json", "request body exceeds 1 MiB")
		}
		return badRequest("invalid JSON body: unexpected trailing data")
	}
	return nil
}

func queryInt(r *http.Request, name string, def int) (int, error) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0, badRequest("invalid integer query parameter " + name)
	}
	return n, nil
}

func queryBool(r *http.Request, name string) bool {
	b, err := strconv.ParseBool(r.URL.Query().Get(name))
	return err == nil && b
}
