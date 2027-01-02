package mcpserver_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// redline_task_control and redline_provider_control interpolate a model-chosen
// control word into a POST path. They must reject anything outside the
// documented words before calling the API, so a tool call cannot reach another
// endpoint under the same prefix, and must escape the ID.
func TestTaskAndProviderControlOnlyReachDocumentedEndpoints(t *testing.T) {
	var requests []string
	session := connect(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.EscapedPath())
		fmt.Fprint(w, `{"id":"later/parser"}`)
	}))

	for _, control := range []string{"enable", "disable", "retry"} {
		result := callTool(t, session, "redline_task_control", map[string]any{"id": "later/parser", "control": control})
		if result.IsError {
			t.Fatalf("task %s: %s", control, contentText(result))
		}
		if !strings.Contains(contentText(result), control+" applied to task later/parser") {
			t.Fatalf("task %s summary = %s", control, contentText(result))
		}
	}
	for _, control := range []string{"pause", "resume"} {
		result := callTool(t, session, "redline_provider_control", map[string]any{"provider_account_id": "claude/work", "control": control})
		if result.IsError {
			t.Fatalf("provider %s: %s", control, contentText(result))
		}
	}
	want := []string{
		"POST /v1/tasks/later%2Fparser/enable",
		"POST /v1/tasks/later%2Fparser/disable",
		"POST /v1/tasks/later%2Fparser/retry",
		"POST /v1/providers/claude%2Fwork/pause",
		"POST /v1/providers/claude%2Fwork/resume",
	}
	if strings.Join(requests, "\n") != strings.Join(want, "\n") {
		t.Fatalf("requests = %q, want %q", requests, want)
	}

	requests = nil
	for _, bad := range []map[string]any{
		{"id": "t1", "control": "delete"},
		{"id": "t1", "control": "../runs"},
		{"id": "t1", "control": ""},
		{"id": "t1", "control": "Enable"},
	} {
		if result := callTool(t, session, "redline_task_control", bad); !result.IsError ||
			!strings.Contains(contentText(result), "control must be enable, disable, or retry") {
			t.Fatalf("task control %v: error=%v content=%s", bad, result.IsError, contentText(result))
		}
	}
	for _, control := range []string{"disable", "retry", "", "PAUSE"} {
		args := map[string]any{"provider_account_id": "claude", "control": control}
		if result := callTool(t, session, "redline_provider_control", args); !result.IsError ||
			!strings.Contains(contentText(result), "control must be pause or resume") {
			t.Fatalf("provider control %q: error=%v content=%s", control, result.IsError, contentText(result))
		}
	}
	if len(requests) != 0 {
		t.Fatalf("invalid controls reached the API: %q", requests)
	}
}

// Evaluate must never hit the launching endpoint, and both tools forward the
// repository revision used for repo-change eligibility.
func TestSchedulerEvaluateIsReadOnlyAndDispatchLaunches(t *testing.T) {
	type call struct {
		path string
		body map[string]string
	}
	var calls []call
	session := connect(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		calls = append(calls, call{r.Method + " " + r.URL.Path, body})
		fmt.Fprint(w, `{"result":{"decision":"WAIT","reason":"ahead of pace"}}`)
	}))
	args := map[string]any{"provider_account_id": "claude", "current_revision": "abc123"}

	evaluated := callTool(t, session, "redline_scheduler_evaluate", args)
	if evaluated.IsError || !strings.Contains(contentText(evaluated), "Evaluated scheduler for claude.") {
		t.Fatalf("evaluate: error=%v content=%s", evaluated.IsError, contentText(evaluated))
	}
	dispatched := callTool(t, session, "redline_scheduler_dispatch", args)
	if dispatched.IsError || !strings.Contains(contentText(dispatched), "No job launched for claude: WAIT, ahead of pace.") {
		t.Fatalf("dispatch: error=%v content=%s", dispatched.IsError, contentText(dispatched))
	}

	if len(calls) != 2 {
		t.Fatalf("calls = %#v", calls)
	}
	if calls[0].path != "POST /v1/scheduler/evaluate" || calls[1].path != "POST /v1/scheduler/execute" {
		t.Fatalf("paths = %q, %q", calls[0].path, calls[1].path)
	}
	for _, c := range calls {
		if c.body["provider_account_id"] != "claude" || c.body["current_revision"] != "abc123" {
			t.Fatalf("%s body = %#v", c.path, c.body)
		}
	}
}

func TestSchedulerToolsSurfaceAPIRefusals(t *testing.T) {
	session := connect(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		fmt.Fprint(w, `{"error":"conflict: provider paused"}`)
	}))
	for _, tool := range []string{"redline_scheduler_evaluate", "redline_scheduler_dispatch"} {
		result := callTool(t, session, tool, map[string]any{"provider_account_id": "claude"})
		if !result.IsError || !strings.Contains(contentText(result), "provider paused") {
			t.Fatalf("%s: error=%v content=%s", tool, result.IsError, contentText(result))
		}
	}
}

func TestTaskAndProviderControlsSurfaceMissingTargets(t *testing.T) {
	session := connect(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":"not found: missing target"}`)
	}))
	for name, args := range map[string]map[string]any{
		"redline_task_control":     {"id": "missing", "control": "retry"},
		"redline_provider_control": {"provider_account_id": "missing", "control": "pause"},
	} {
		result := callTool(t, session, name, args)
		if !result.IsError || !strings.Contains(contentText(result), "missing target") {
			t.Fatalf("%s: error=%v content=%s", name, result.IsError, contentText(result))
		}
	}
}
