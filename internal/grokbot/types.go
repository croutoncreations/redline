// Package grokbot dispatches Redline runs to Growth Bot / Grok Bot over a
// webhook and waits for an authenticated completion callback (or timeout).
package grokbot

import (
	"bytes"
	"encoding/json"
	"time"
)

// Status values Growth Bot posts back on the callback.
const (
	StatusCompleted = "completed"
	StatusFailed    = "failed"
	StatusBlocked   = "blocked"
)

// DefaultTimeout is used when a runtime connection leaves timeout_seconds unset.
const DefaultTimeout = time.Hour

// DefaultWebhookURL is the Growth Bot automation webhook. Connections may
// override URL; this is only a documented default, never the sole hard-coded
// destination in production configs.
const DefaultWebhookURL = "https://api2.cursor.sh/automations/webhook/f615ca62-3c5d-5c61-a166-b68f69a2b306"

// DispatchRequest is the JSON body POSTed to Growth Bot.
type DispatchRequest struct {
	JobID         string         `json:"job_id"`
	Task          string         `json:"task"`
	Context       map[string]any `json:"context"`
	CallbackURL   string         `json:"callback_url,omitempty"`
	CallbackToken string         `json:"callback_token,omitempty"`
	CallbackStore map[string]any `json:"callback_store,omitempty"`
}

// DispatchResponse is Growth Bot's immediate ack (async start).
type DispatchResponse struct {
	Success bool   `json:"success"`
	RunUUID string `json:"runUuid"`
}

// CallbackPayload is POSTed by Growth Bot when the remote run finishes.
type CallbackPayload struct {
	JobID   string `json:"job_id"`
	Status  string `json:"status"`
	Summary string `json:"summary"`
}

// CallbackStoreConfig is the optional Redline-side view of callback_store.
// Unknown fields stay in the opaque map passed to Growth Bot. When Kind is
// "http" and StatusURL is set, Redline also polls that URL for the same
// CallbackPayload shape (GET; 404 means not ready yet).
type CallbackStoreConfig struct {
	Kind                string `json:"kind,omitempty"`
	StatusURL           string `json:"status_url,omitempty"`
	PollIntervalSeconds int    `json:"poll_interval_seconds,omitempty"`
}

// ParseCallbackStore decodes an opaque JSON object into a typed config while
// preserving the raw map for the dispatch payload.
func ParseCallbackStore(raw json.RawMessage) (CallbackStoreConfig, map[string]any, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return CallbackStoreConfig{}, nil, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var opaque map[string]any
	if err := decoder.Decode(&opaque); err != nil {
		return CallbackStoreConfig{}, nil, err
	}
	var typed CallbackStoreConfig
	if err := json.Unmarshal(raw, &typed); err != nil {
		return CallbackStoreConfig{}, opaque, err
	}
	return typed, opaque, nil
}

func ValidStatus(status string) bool {
	switch status {
	case StatusCompleted, StatusFailed, StatusBlocked:
		return true
	default:
		return false
	}
}
