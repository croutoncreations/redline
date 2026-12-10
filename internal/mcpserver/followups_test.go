package mcpserver_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestAgentsCanListAndQueueFollowups(t *testing.T) {
	var queuedBody map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/followups", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("state") != "open" {
			t.Errorf("state = %q", r.URL.Query().Get("state"))
		}
		_, _ = io.WriteString(w, `{"items":[{"id":"fu_1","title":"Confirmation email is slow","severity":"high","state":"proposed",
"finding":{"summary":"Took 3 minutes."},"prompt":"`+strings.Repeat("x", 20000)+`","proposed_prompt":"p","task_name":"Audit"}],
"summary":{"open":1,"unread":1,"unread_high":1}}`)
	})
	mux.HandleFunc("POST /v1/followups/fu_1/queue", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&queuedBody)
		_, _ = io.WriteString(w, `{"followup":{"id":"fu_1","state":"queued"},"task":{"id":"followup-1","name":"Follow-up: Confirmation email is slow","execution_profile_id":"tc-joe"}}`)
	})
	session := connect(t, mux)

	var listed struct {
		Summary string `json:"summary"`
		Count   int    `json:"count"`
		Data    struct {
			Items []map[string]any `json:"items"`
		} `json:"data"`
	}
	decodeStructured(t, callTool(t, session, "redline_followups_list", map[string]any{}), &listed)
	if listed.Count != 1 || !strings.Contains(listed.Summary, "1 open") || len(listed.Data.Items) != 1 {
		t.Fatalf("list = %+v", listed)
	}
	if prompt, _ := listed.Data.Items[0]["prompt"].(string); len(prompt) > 8*1024+16 {
		t.Fatalf("prompt should be bounded, got %d bytes", len(prompt))
	}

	var queued struct {
		Summary string `json:"summary"`
	}
	decodeStructured(t, callTool(t, session, "redline_followup_queue", map[string]any{"id": "fu_1", "note": "SES first"}), &queued)
	if !strings.Contains(queued.Summary, "followup-1") || queuedBody["note"] != "SES first" {
		t.Fatalf("queued = %+v body=%+v", queued, queuedBody)
	}
}
