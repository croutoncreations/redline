package mcpserver_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// A disabled draft is never dispatched, so the create summary must not tell
// the agent it was queued.
func TestTaskCreateSummaryDoesNotCallADisabledDraftQueued(t *testing.T) {
	for state, want := range map[string]string{
		"queued":   "Created queued task job.",
		"disabled": "Created disabled task job. It will not run until enabled.",
	} {
		t.Run(state, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("POST /v1/tasks", func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusCreated)
				fmt.Fprintf(w, `{"id":"job","name":"Job","enabled":%t,"state":%q}`, state == "queued", state)
			})
			result := callTool(t, connect(t, mux), "redline_task_create", map[string]any{
				"name": "Job", "prompt": "Later.", "priority": 50, "execution_profile_id": "p",
				"type": "one_off", "dispatch_tier": "behind", "enabled": state == "queued",
			})
			if result.IsError {
				t.Fatalf("create error: %s", contentText(result))
			}
			if got := contentText(result); !strings.Contains(got, want) {
				t.Fatalf("summary = %q, want %q", got, want)
			}
		})
	}
}
