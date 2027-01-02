package api

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/croutoncreations/redline/internal/apiclient"
	"github.com/croutoncreations/redline/internal/domain"
)

// grokBotOwnerOnlyText replaces a remote Grok Bot identifier or summary when a
// paired device or an MCP client reads run history. Every dispatch sends the
// webhook bearer, and a remote result can echo a transform that redaction does
// not recognize, so that remote text stays with the owner API.
const grokBotOwnerOnlyText = "Grok Bot result is visible to the owner."

// hidesGrokBotRemoteText reports a reader that must not receive Grok Bot remote
// text. Paired devices and the MCP server are both in that set.
// The MCP process authenticates with the owner token, so the request header is
// what distinguishes it from the owner CLI and dashboard.
func hidesGrokBotRemoteText(r *http.Request) bool {
	return isPairedDevice(r) || r.Header.Get(apiclient.MCPHeader) == "1"
}

func (s *Server) runsForRequest(r *http.Request, runs []domain.Run) []domain.Run {
	if !hidesGrokBotRemoteText(r) || len(runs) == 0 {
		return runs
	}
	out := make([]domain.Run, len(runs))
	copy(out, runs)
	for i := range out {
		if s.grokBotRemoteHidden(r.Context(), out[i]) {
			out[i] = hideGrokBotRemote(out[i])
		}
	}
	return out
}

func (s *Server) runForRequest(r *http.Request, run domain.Run) domain.Run {
	if hidesGrokBotRemoteText(r) && s.grokBotRemoteHidden(r.Context(), run) {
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

func (s *Server) grokBotRemoteHidden(ctx context.Context, run domain.Run) bool {
	switch run.RemoteTextPolicy {
	case domain.RemoteTextPolicyOwnerOnly, domain.RemoteTextPolicyVisible:
		// Visible was recorded for a Grok Bot run whose callback_store held no
		// secret. The webhook bearer still went to the remote, so that text
		// stays with the owner.
		return true
	}
	// A run with no snapshot cannot show that its remote text is safe to
	// share. Hide it when the run is, or may be, a Grok Bot run.
	connectionID := run.RuntimeConnectionID
	if connectionID == "" {
		connectionID = run.External.RuntimeConnectionID
	}
	if connectionID == "" {
		return run.ActualProvider == "grok-bot"
	}
	connection, err := s.store.GetRuntimeConnection(ctx, connectionID)
	if err != nil {
		return run.ActualProvider == "" || run.ActualProvider == "grok-bot"
	}
	return connection.Runtime == "grok-bot"
}

func (s *Server) hideGrokBotLogs(r *http.Request, run domain.Run, stream string) bool {
	if stream != "stdout" && stream != "stderr" {
		return false
	}
	return hidesGrokBotRemoteText(r) && s.grokBotRemoteHidden(r.Context(), run)
}

func (s *Server) eventsForRequest(r *http.Request, run domain.Run, events []domain.RunEvent) []domain.RunEvent {
	if !hidesGrokBotRemoteText(r) || !s.grokBotRemoteHidden(r.Context(), run) {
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
	if !hidesGrokBotRemoteText(r) || len(deliveries) == 0 {
		return deliveries
	}
	out := make([]domain.NotificationDelivery, len(deliveries))
	copy(out, deliveries)
	for i := range out {
		out[i].Payload = s.hideGrokBotNotification(r.Context(), out[i].Payload)
	}
	return out
}

func (s *Server) hideGrokBotNotification(ctx context.Context, payload json.RawMessage) json.RawMessage {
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
		hide = s.grokBotRemoteHidden(ctx, run)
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
