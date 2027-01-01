package api_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/croutoncreations/redline/internal/domain"
)

// The create response is the stored record: a session mode left out of the
// request is answered with the default that was saved, which a client can
// send straight back.
func TestCreatedAgentContextReportsTheDefaultSessionMode(t *testing.T) {
	t.Parallel()
	server, _ := newAPIServer(t, codexPayload)
	postJSON[domain.RuntimeConnection](t, server.URL+"/v1/runtime-connections", map[string]any{
		"id": "hermes", "runtime": "hermes", "transport": "gateway", "url": "https://hermes.example",
	})
	created := postJSON[domain.AgentContext](t, server.URL+"/v1/agent-contexts", map[string]any{
		"id": "context", "runtime_connection_id": "hermes", "profile": "default",
	})
	if created.SessionMode != "isolated" {
		t.Errorf("created session_mode = %q, want %q", created.SessionMode, "isolated")
	}
	echoed, err := json.Marshal(map[string]any{"session_mode": created.SessionMode})
	if err != nil {
		t.Fatal(err)
	}
	requestStatus(t, http.MethodPatch, server.URL+"/v1/agent-contexts/context", string(echoed), http.StatusOK)
}
