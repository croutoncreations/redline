package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/grokbot"
)

const (
	grokBotCallbackBodyTimeout = 10 * time.Second
	grokBotCallbackMaxInFlight = 16
	// One connection may hold every callback slot but one, so another
	// connection's callback can still be admitted.
	grokBotCallbackMaxPerConnection = grokBotCallbackMaxInFlight - 1
)

// grokBotCallback receives Growth Bot completion POSTs. Auth is the per-job
// callback_token only (not the Redline API token), so the path is reachable
// through a temporary public tunnel without sharing the owner credential.
func (s *Server) grokBotCallback(w http.ResponseWriter, r *http.Request) {
	if s.grokCallbacks == nil {
		writeJSON(w, http.StatusServiceUnavailable, problem{Error: "grok-bot callbacks are unavailable"})
		return
	}
	// The production server bounds only header reads. This path is reachable
	// from a public tunnel, so bound the body read before anything else.
	if err := s.setGrokCallbackReadDeadline(w); err != nil {
		writeJSON(w, http.StatusInternalServerError, problem{Error: "callback read deadline unavailable"})
		return
	}
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	scheme, token, ok := strings.Cut(auth, " ")
	token = strings.TrimSpace(token)
	// Authenticate from the headers before reserving a callback slot. An
	// unknown token must not occupy the pool, and its unfinished body is not
	// drained: the connection is closed so the server does not wait for it.
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" {
		closeUnadmittedCallback(w)
		writeJSON(w, http.StatusUnauthorized, problem{Error: "Bearer callback token is required"})
		return
	}
	if !s.grokCallbacks.AcceptsToken(token) {
		closeUnadmittedCallback(w)
		writeJSON(w, http.StatusUnauthorized, problem{Error: "callback token rejected"})
		return
	}
	connectionID, ok := s.grokCallbacks.ConnectionForToken(token)
	if !ok {
		closeUnadmittedCallback(w)
		writeJSON(w, http.StatusUnauthorized, problem{Error: "callback token rejected"})
		return
	}
	// One pending token may hold only one body read. A webhook that received
	// the token can stall that read, and a second replay is refused before it
	// takes another slot in the shared pool.
	if !s.acquireGrokCallbackToken(token) {
		closeUnadmittedCallback(w)
		writeJSON(w, http.StatusServiceUnavailable, problem{Error: "callback token already in flight"})
		return
	}
	defer s.releaseGrokCallbackToken(token)
	// One connection cannot occupy the last shared slot. Distinct pending
	// tokens from that connection are refused before the body is read.
	if !s.acquireGrokCallbackConnection(connectionID) {
		closeUnadmittedCallback(w)
		writeJSON(w, http.StatusServiceUnavailable, problem{Error: "too many grok-bot callbacks in flight for this connection"})
		return
	}
	defer s.releaseGrokCallbackConnection(connectionID)
	// Only an accepted token reserves one of the callback slots. A full pool
	// closes the connection without reading the body.
	if !s.acquireGrokCallbackSlot() {
		closeUnadmittedCallback(w)
		writeJSON(w, http.StatusServiceUnavailable, problem{Error: "too many grok-bot callbacks in flight"})
		return
	}
	defer s.releaseGrokCallbackSlot()
	// decodeJSON stops at its size limit. Close the body before the slot and
	// the token are released so the server does not drain an unfinished
	// remainder afterward.
	defer closePublicRequestBody(r)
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

func (s *Server) acquireGrokCallbackSlot() bool {
	return acquireSlot(s.grokCallbackSlots)
}

func (s *Server) acquireGrokCallbackToken(token string) bool {
	if token == "" {
		return false
	}
	s.grokCallbackTokenMu.Lock()
	defer s.grokCallbackTokenMu.Unlock()
	if s.grokCallbackTokens == nil {
		s.grokCallbackTokens = make(map[string]struct{})
	}
	if _, busy := s.grokCallbackTokens[token]; busy {
		return false
	}
	s.grokCallbackTokens[token] = struct{}{}
	return true
}

func (s *Server) releaseGrokCallbackToken(token string) {
	s.grokCallbackTokenMu.Lock()
	defer s.grokCallbackTokenMu.Unlock()
	delete(s.grokCallbackTokens, token)
}

func (s *Server) acquireGrokCallbackConnection(connectionID string) bool {
	s.grokCallbackTokenMu.Lock()
	defer s.grokCallbackTokenMu.Unlock()
	if s.grokCallbackConnections == nil {
		s.grokCallbackConnections = make(map[string]int)
	}
	if s.grokCallbackConnections[connectionID] >= grokBotCallbackMaxPerConnection {
		return false
	}
	s.grokCallbackConnections[connectionID]++
	return true
}

func (s *Server) releaseGrokCallbackConnection(connectionID string) {
	s.grokCallbackTokenMu.Lock()
	defer s.grokCallbackTokenMu.Unlock()
	if s.grokCallbackConnections[connectionID] <= 1 {
		delete(s.grokCallbackConnections, connectionID)
		return
	}
	s.grokCallbackConnections[connectionID]--
}

func (s *Server) releaseGrokCallbackSlot() {
	releaseSlot(s.grokCallbackSlots)
}

func (s *Server) acquireTunnelRejectSlot() bool {
	return acquireSlot(s.tunnelRejectSlots)
}

func (s *Server) releaseTunnelRejectSlot() {
	releaseSlot(s.tunnelRejectSlots)
}

func acquireSlot(slots chan struct{}) bool {
	if slots == nil {
		return true
	}
	select {
	case slots <- struct{}{}:
		return true
	default:
		return false
	}
}

func releaseSlot(slots chan struct{}) {
	if slots == nil {
		return
	}
	select {
	case <-slots:
	default:
	}
}

// boundPublicTunnelReject bounds a request the public callback tunnel can
// deliver to a path other than the callback itself. The production server
// sets only ReadHeaderTimeout, and an unread body is drained after the
// handler returns. A full slot set refuses the request without reading.
// The caller must release the slot when this returns true.
func (s *Server) boundPublicTunnelReject(w http.ResponseWriter, r *http.Request) bool {
	if err := s.setGrokCallbackReadDeadline(w); err != nil {
		closeUnadmittedCallback(w)
		return false
	}
	if !s.acquireTunnelRejectSlot() {
		closeUnadmittedCallback(w)
		return false
	}
	// Close the body before returning so the slot stays held until the
	// server can no longer drain an unfinished remainder after the handler.
	closePublicRequestBody(r)
	return true
}

// closeUnadmittedCallback refuses a callback without reading its body. The
// connection is closed so the server does not drain an unfinished request
// after the handler returns.
func closeUnadmittedCallback(w http.ResponseWriter) {
	w.Header().Set("Connection", "close")
}

func closePublicRequestBody(r *http.Request) {
	if r == nil || r.Body == nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, (1<<20)+1))
	// Close drains the server's short post-handler window under the deadline
	// already set, then marks the body closed. A body that hit the read limit
	// is unfinished, so the connection is closed instead of reused.
	_ = r.Body.Close()
}

func (s *Server) setGrokCallbackReadDeadline(w http.ResponseWriter) error {
	timeout := s.grokCallbackBodyTimeout
	if timeout <= 0 {
		timeout = grokBotCallbackBodyTimeout
	}
	err := http.NewResponseController(w).SetReadDeadline(time.Now().Add(timeout))
	if errors.Is(err, http.ErrNotSupported) {
		return nil
	}
	return err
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
