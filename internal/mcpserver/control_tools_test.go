package mcpserver_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// The control tools are thin wrappers, but each one picks an endpoint from
// model-supplied input. These tests pin that the right endpoint is hit, that
// identifiers are path-escaped, and that invalid controls never reach the API.

func TestTaskControlRoutesEachControlToItsEndpoint(t *testing.T) {
	var calls []string
	session := connect(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.EscapedPath())
		fmt.Fprint(w, `{"id":"later/parser"}`)
	}))
	for _, control := range []string{"enable", "disable", "retry"} {
		result := callTool(t, session, "redline_task_control", map[string]any{"id": "later/parser", "control": control})
		if result.IsError {
			t.Fatalf("%s: %s", control, contentText(result))
		}
		if !strings.Contains(contentText(result), control+" applied to task later/parser") {
			t.Fatalf("%s summary = %s", control, contentText(result))
		}
	}
	want := []string{
		"POST /v1/tasks/later%2Fparser/enable",
		"POST /v1/tasks/later%2Fparser/disable",
		"POST /v1/tasks/later%2Fparser/retry",
	}
	if strings.Join(calls, "|") != strings.Join(want, "|") {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
}

func TestTaskControlRejectsUnknownControlBeforeCallingAPI(t *testing.T) {
	called := false
	session := connect(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))
	// "../runs" would otherwise be spliced into the URL path.
	for _, control := range []string{"", "delete", "../runs", "ENABLE"} {
		result := callTool(t, session, "redline_task_control", map[string]any{"id": "t1", "control": control})
		if !result.IsError || !strings.Contains(contentText(result), "control must be enable, disable, or retry") {
			t.Fatalf("control %q: error=%v content=%s", control, result.IsError, contentText(result))
		}
	}
	if called {
		t.Fatal("invalid control reached the API")
	}
}

func TestProviderControlRoutesPauseAndResumeAndEscapesProvider(t *testing.T) {
	var calls []string
	session := connect(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.EscapedPath())
		fmt.Fprint(w, `{"paused":true}`)
	}))
	for _, control := range []string{"pause", "resume"} {
		result := callTool(t, session, "redline_provider_control", map[string]any{"provider_account_id": "codex/work", "control": control})
		if result.IsError {
			t.Fatalf("%s: %s", control, contentText(result))
		}
	}
	want := "POST /v1/providers/codex%2Fwork/pause|POST /v1/providers/codex%2Fwork/resume"
	if got := strings.Join(calls, "|"); got != want {
		t.Fatalf("calls = %s, want %s", got, want)
	}
}

func TestProviderControlRejectsUnknownControlBeforeCallingAPI(t *testing.T) {
	called := false
	session := connect(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))
	// "concurrency" is a real provider endpoint that this tool must not reach.
	for _, control := range []string{"", "concurrency", "stop"} {
		result := callTool(t, session, "redline_provider_control", map[string]any{"provider_account_id": "codex", "control": control})
		if !result.IsError || !strings.Contains(contentText(result), "control must be pause or resume") {
			t.Fatalf("control %q: error=%v content=%s", control, result.IsError, contentText(result))
		}
	}
	if called {
		t.Fatal("invalid control reached the API")
	}
}

// Evaluate is documented as never launching a task, so it must use the
// evaluate endpoint and not the execute one that dispatch uses.
func TestSchedulerEvaluateUsesEvaluateEndpointAndForwardsInput(t *testing.T) {
	var path string
	var body map[string]string
	session := connect(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.Method + " " + r.URL.Path
		_ = decodeBody(r, &body)
		fmt.Fprint(w, `{"decision":"WAIT"}`)
	}))
	result := callTool(t, session, "redline_scheduler_evaluate", map[string]any{
		"provider_account_id": "codex", "current_revision": "abc123",
	})
	if result.IsError {
		t.Fatal(contentText(result))
	}
	if path != "POST /v1/scheduler/evaluate" {
		t.Fatalf("request = %s", path)
	}
	if body["provider_account_id"] != "codex" || body["current_revision"] != "abc123" {
		t.Fatalf("body = %v", body)
	}
	if !strings.Contains(contentText(result), "Evaluated scheduler for codex.") {
		t.Fatalf("summary = %s", contentText(result))
	}
}

func TestControlToolsSurfaceAPIFailures(t *testing.T) {
	session := connect(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":"not found: nope"}`)
	}))
	for name, args := range map[string]map[string]any{
		"redline_task_control":       {"id": "nope", "control": "retry"},
		"redline_provider_control":   {"provider_account_id": "nope", "control": "pause"},
		"redline_scheduler_evaluate": {"provider_account_id": "nope"},
	} {
		result := callTool(t, session, name, args)
		if !result.IsError || !strings.Contains(contentText(result), "not found") {
			t.Fatalf("%s: error=%v content=%s", name, result.IsError, contentText(result))
		}
	}
}

func decodeBody(r *http.Request, v any) error {
	return json.NewDecoder(r.Body).Decode(v)
}
