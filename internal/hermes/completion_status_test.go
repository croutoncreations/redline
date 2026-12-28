package hermes_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/hermes"
)

// completingGateway ends every prompt with one message.complete event.
func completingGateway(t *testing.T, payload map[string]any) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/auth/ws-ticket", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{"ticket": "ticket"})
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
			if request.Method == "session.create" {
				result = map[string]any{"session_id": "live", "stored_session_id": "stored"}
			}
			writeRPC(t, r.Context(), socket, request.ID, result)
			if request.Method == "prompt.submit" {
				writeRPCEvent(t, r.Context(), socket, map[string]any{
					"type": "message.complete", "session_id": "live", "payload": payload,
				})
			}
		}
	})
	return httptest.NewServer(mux)
}

// Hermes ends a failed or interrupted turn with message.complete too, and says
// which in payload.status. See tui_gateway/prompt_turn.py and
// session_auto_continue.py in NousResearch/hermes-agent.
func TestRunFailsWhenHermesCompletesTheTurnUnsuccessfully(t *testing.T) {
	cases := map[string]struct {
		payload map[string]any
		want    string // empty means the run succeeds
	}{
		"returned error": {
			payload: map[string]any{"status": "error", "text": "Provider rejected the request: HTTP 429"},
			want:    "Provider rejected the request: HTTP 429",
		},
		"raised error with partial reply": {
			payload: map[string]any{"status": "error", "text": "I started to", "error": "connection reset"},
			want:    "connection reset",
		},
		"interrupted": {
			payload: map[string]any{"status": "interrupted", "text": ""},
			want:    "interrupted",
		},
		"long error text": {
			payload: map[string]any{"status": "error", "text": strings.Repeat("é", 2000)},
			want:    "é...",
		},
		"complete":  {payload: map[string]any{"status": "complete", "text": "OK"}},
		"no status": {payload: map[string]any{"text": "OK"}},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			server := completingGateway(t, test.payload)
			defer server.Close()
			result, err := (hermes.Client{HTTPClient: authenticatedClient(server.URL)}).Run(t.Context(), hermes.RunRequest{
				RunID: "run", Prompt: "work",
				Connection: domain.RuntimeConnection{ID: "hermes", Runtime: "hermes", Transport: "gateway", URL: server.URL},
				Context:    domain.AgentContext{Profile: "default"},
			})
			if test.want == "" {
				if err != nil || result.Output != "OK" {
					t.Fatalf("result = %#v, error = %v", result, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("result = %#v, error = %v, want a failure mentioning %q", result, err, test.want)
			}
			if len(err.Error()) > 600 || !utf8.ValidString(err.Error()) {
				t.Fatalf("error is %d bytes or not UTF-8", len(err.Error()))
			}
		})
	}
}
