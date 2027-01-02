package api

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/grokbot"
)

// grokBotOwnerOnlyText replaces a remote Grok Bot identifier or summary when a
// paired device reads run history. A callback_store secret can come back as a
// transform that redaction does not recognize, so that remote text stays with
// the owner.
const grokBotOwnerOnlyText = "Grok Bot result is visible to the owner."

func (s *Server) runsForRequest(r *http.Request, runs []domain.Run) []domain.Run {
	if !isPairedDevice(r) || len(runs) == 0 {
		return runs
	}
	out := make([]domain.Run, len(runs))
	copy(out, runs)
	hidden := map[string]bool{}
	for i := range out {
		if s.grokBotRemoteHidden(r.Context(), out[i], hidden) {
			out[i] = hideGrokBotRemote(out[i])
		}
	}
	return out
}

func (s *Server) runForRequest(r *http.Request, run domain.Run) domain.Run {
	if isPairedDevice(r) && s.grokBotRemoteHidden(r.Context(), run, nil) {
		return hideGrokBotRemote(run)
	}
	return run
}

func hideGrokBotRemote(run domain.Run) domain.Run {
	run.Summary = grokBotOwnerOnlyText
	if run.Error != "" {
		run.Error = grokBotOwnerOnlyText
	}
	run.Warnings = nil
	run.Artifacts = nil
	run.External.RunID = ""
	run.External.SessionID = ""
	return run
}

func (s *Server) grokBotRemoteHidden(ctx context.Context, run domain.Run, cache map[string]bool) bool {
	connectionID := run.RuntimeConnectionID
	if connectionID == "" {
		connectionID = run.External.RuntimeConnectionID
	}
	if connectionID == "" {
		return run.ActualProvider == "grok-bot"
	}
	if cache != nil {
		if hidden, ok := cache[connectionID]; ok {
			return hidden
		}
	}
	hidden := s.grokBotConnectionHidesRemote(ctx, connectionID, run.ActualProvider)
	if cache != nil {
		cache[connectionID] = hidden
	}
	return hidden
}

func (s *Server) grokBotConnectionHidesRemote(ctx context.Context, connectionID, actualProvider string) bool {
	connection, err := s.store.GetRuntimeConnection(ctx, connectionID)
	if err != nil {
		// A missing connection cannot show that the store held no secret.
		// Keep a known non-Grok result visible, and hide the rest.
		return actualProvider == "" || actualProvider == "grok-bot"
	}
	if connection.Runtime != "grok-bot" {
		return false
	}
	return grokbot.CallbackStoreHasSecrets(connection.CallbackStore)
}

func (s *Server) hideGrokBotLogs(r *http.Request, run domain.Run, stream string) bool {
	if stream != "stdout" && stream != "stderr" {
		return false
	}
	return isPairedDevice(r) && s.grokBotRemoteHidden(r.Context(), run, nil)
}

func (s *Server) eventsForRequest(r *http.Request, run domain.Run, events []domain.RunEvent) []domain.RunEvent {
	if !isPairedDevice(r) || !s.grokBotRemoteHidden(r.Context(), run, nil) {
		return events
	}
	out := make([]domain.RunEvent, len(events))
	copy(out, events)
	for i := range out {
		out[i].Payload = json.RawMessage(`{}`)
	}
	return out
}

func (s *Server) notificationsForRequest(r *http.Request, deliveries []domain.NotificationDelivery) []domain.NotificationDelivery {
	if !isPairedDevice(r) || len(deliveries) == 0 {
		return deliveries
	}
	out := make([]domain.NotificationDelivery, len(deliveries))
	copy(out, deliveries)
	hidden := map[string]bool{}
	for i := range out {
		out[i].Payload = s.hideGrokBotNotification(r.Context(), out[i].Payload, hidden)
	}
	return out
}

func (s *Server) hideGrokBotNotification(ctx context.Context, payload json.RawMessage, cache map[string]bool) json.RawMessage {
	var event domain.NotificationEvent
	if json.Unmarshal(payload, &event) != nil || event.RunID == "" || event.Data == nil {
		return payload
	}
	if _, ok := event.Data["error"]; !ok {
		return payload
	}
	run, err := s.store.GetRun(ctx, event.RunID)
	hide := err != nil
	if err == nil {
		hide = s.grokBotRemoteHidden(ctx, run, cache)
	}
	if !hide {
		return payload
	}
	event.Data["error"] = grokBotOwnerOnlyText
	encoded, err := json.Marshal(event)
	if err != nil {
		return payload
	}
	return encoded
}
