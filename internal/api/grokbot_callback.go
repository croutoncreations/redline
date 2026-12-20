package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/croutoncreations/redline/internal/grokbot"
)

// grokBotCallback receives Growth Bot completion POSTs. Auth is the per-job
// callback_token only (not the Redline API token), so the path is reachable
// through a temporary public tunnel without sharing the owner credential.
func (s *Server) grokBotCallback(w http.ResponseWriter, r *http.Request) {
	if s.grokCallbacks == nil {
		writeJSON(w, http.StatusServiceUnavailable, problem{Error: "grok-bot callbacks are unavailable"})
		return
	}
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	scheme, token, ok := strings.Cut(auth, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || strings.TrimSpace(token) == "" {
		writeJSON(w, http.StatusUnauthorized, problem{Error: "Bearer callback token is required"})
		return
	}
	var payload grokbot.CallbackPayload
	if err := decodeJSON(r, &payload); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
		return
	}
	payload.JobID = strings.TrimSpace(payload.JobID)
	payload.Status = strings.TrimSpace(payload.Status)
	if payload.JobID == "" || !grokbot.ValidStatus(payload.Status) {
		writeJSON(w, http.StatusBadRequest, problem{Error: "job_id and status (completed|failed|blocked) are required"})
		return
	}
	err := s.grokCallbacks.Complete(payload.JobID, strings.TrimSpace(token), payload)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]any{"success": true})
	case errors.Is(err, grokbot.ErrCallbackAuth):
		writeJSON(w, http.StatusUnauthorized, problem{Error: "callback token rejected"})
	case errors.Is(err, grokbot.ErrUnknownCallback):
		writeJSON(w, http.StatusNotFound, problem{Error: "no pending grok-bot run for this job_id"})
	case errors.Is(err, grokbot.ErrCallbackDone):
		writeJSON(w, http.StatusConflict, problem{Error: "callback already delivered"})
	default:
		writeJSON(w, http.StatusInternalServerError, problem{Error: "callback delivery failed"})
	}
}

func publicGrokBotCallback(r *http.Request) bool {
	return r.Method == http.MethodPost && r.URL.Path == "/v1/external/grok-bot/callback"
}

// encodeCallbackStore turns an API object into the stored JSON string.
func encodeCallbackStore(value any) (string, error) {
	if value == nil {
		return "", nil
	}
	switch typed := value.(type) {
	case string:
		return typed, nil
	case json.RawMessage:
		raw := bytes.TrimSpace(typed)
		if len(raw) == 0 || string(raw) == "null" {
			return "", nil
		}
		if raw[0] == '"' {
			var text string
			if err := json.Unmarshal(raw, &text); err != nil {
				return "", err
			}
			return text, nil
		}
		return string(raw), nil
	case map[string]any:
		if len(typed) == 0 {
			return "{}", nil
		}
		encoded, err := json.Marshal(typed)
		if err != nil {
			return "", err
		}
		return string(encoded), nil
	default:
		encoded, err := json.Marshal(value)
		if err != nil {
			return "", err
		}
		return string(encoded), nil
	}
}
