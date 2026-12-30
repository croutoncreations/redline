package hermes_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/hermes"
)

// A Gateway streams a turn's events while other RPCs are still unanswered.
// Nothing reads events until the prompt.submit reply arrives, so the reader
// must not wait on them or that reply is never delivered.
func TestRunCompletesWhenEventsArriveBeforeAReply(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/auth/ws-ticket", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{"ticket": "one-shot-ticket"})
	})
	mux.HandleFunc("/api/ws", func(w http.ResponseWriter, r *http.Request) {
		socket, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer socket.CloseNow()
		for {
			var request struct {
				ID     string `json:"id"`
				Method string `json:"method"`
			}
			if err := wsjson.Read(r.Context(), socket, &request); err != nil {
				return
			}
			result := map[string]any{}
			switch request.Method {
			case "session.create":
				result = map[string]any{"session_id": "live-session", "stored_session_id": "stored-session"}
			case "prompt.submit":
				for range 200 {
					writeRPCEvent(t, r.Context(), socket, map[string]any{
						"type": "message.delta", "session_id": "live-session",
						"payload": map[string]any{"text": "."},
					})
				}
				writeRPCEvent(t, r.Context(), socket, map[string]any{
					"type": "message.complete", "session_id": "live-session",
					"payload": map[string]any{"text": "OK"},
				})
			}
			writeRPC(t, r.Context(), socket, request.ID, result)
		}
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	client := hermes.Client{HTTPClient: authenticatedClient(server.URL)}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result, err := client.Run(ctx, hermes.RunRequest{
		RunID: "run-1", Prompt: "hello",
		Connection: domain.RuntimeConnection{ID: "test", Runtime: "hermes", Transport: "gateway", URL: server.URL},
		Context:    domain.AgentContext{Profile: "default"},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Output != "OK" {
		t.Fatalf("output = %q, want OK", result.Output)
	}
}
