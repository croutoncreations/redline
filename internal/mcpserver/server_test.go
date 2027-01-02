package mcpserver_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/apiclient"
	"github.com/croutoncreations/redline/internal/mcpserver"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func connect(t *testing.T, handler http.Handler) *mcp.ClientSession {
	t.Helper()
	api := httptest.NewServer(handler)
	t.Cleanup(api.Close)

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	server := mcpserver.New(apiclient.Client{BaseURL: api.URL, HTTPClient: api.Client()})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() {
		_ = server.Run(ctx, serverTransport)
	}()

	client := mcp.NewClient(&mcp.Implementation{Name: "redline-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func TestServerExposesAgentToolsWithSafetyAnnotations(t *testing.T) {
	session := connect(t, http.NotFoundHandler())
	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}

	expected := []string{
		"redline_overview",
		"redline_provider_status",
		"redline_provider_capacity",
		"redline_tasks_list",
		"redline_task_get",
		"redline_profiles_list",
		"redline_profile_get",
		"redline_runtime_connections_list",
		"redline_runtime_connection_get",
		"redline_agent_contexts_list",
		"redline_agent_context_get",
		"redline_runs_list",
		"redline_run_get",
		"redline_run_events",
		"redline_run_logs",
		"redline_task_create",
		"redline_task_update",
		"redline_task_control",
		"redline_task_delete",
		"redline_profile_create",
		"redline_profile_update",
		"redline_profile_delete",
		"redline_runtime_connection_create",
		"redline_runtime_connection_update",
		"redline_runtime_connection_delete",
		"redline_runtime_connection_discover",
		"redline_agent_context_create",
		"redline_agent_context_update",
		"redline_agent_context_delete",
		"redline_provider_control",
		"redline_provider_concurrency",
		"redline_scheduler_control",
		"redline_scheduler_evaluate",
		"redline_scheduler_dispatch",
	}
	names := make([]string, 0, len(result.Tools))
	tools := make(map[string]*mcp.Tool, len(result.Tools))
	for _, tool := range result.Tools {
		names = append(names, tool.Name)
		tools[tool.Name] = tool
	}
	slices.Sort(names)
	slices.Sort(expected)
	if !slices.Equal(names, expected) {
		t.Fatalf("tools = %v, want %v", names, expected)
	}
	readOnly := []string{
		"redline_overview", "redline_provider_status", "redline_provider_capacity",
		"redline_tasks_list", "redline_task_get", "redline_profiles_list",
		"redline_profile_get", "redline_runtime_connections_list", "redline_runtime_connection_get",
		"redline_agent_contexts_list", "redline_agent_context_get",
		"redline_runs_list", "redline_run_get", "redline_run_events", "redline_run_logs",
	}
	for _, name := range readOnly {
		if tools[name].Annotations == nil || !tools[name].Annotations.ReadOnlyHint {
			t.Errorf("%s should be annotated read-only", name)
		}
	}
	if tools["redline_scheduler_dispatch"].Annotations == nil ||
		tools["redline_scheduler_dispatch"].Annotations.ReadOnlyHint {
		t.Fatal("scheduler dispatch should be visibly mutating")
	}
	if tools["redline_scheduler_dispatch"].Annotations.DestructiveHint == nil ||
		!*tools["redline_scheduler_dispatch"].Annotations.DestructiveHint {
		t.Fatal("scheduler dispatch should be annotated as potentially destructive")
	}
	if tools["redline_scheduler_dispatch"].Annotations.OpenWorldHint == nil ||
		!*tools["redline_scheduler_dispatch"].Annotations.OpenWorldHint {
		t.Fatal("scheduler dispatch should be annotated as potentially interacting with external systems")
	}
	if tools["redline_task_update"].Annotations.DestructiveHint == nil ||
		!*tools["redline_task_update"].Annotations.DestructiveHint {
		t.Fatal("task update should be annotated as potentially destructive")
	}
	if tools["redline_task_control"].Annotations.IdempotentHint {
		t.Fatal("task control should not be annotated idempotent because retry can requeue work")
	}
	if tools["redline_profile_update"].Annotations.DestructiveHint == nil ||
		!*tools["redline_profile_update"].Annotations.DestructiveHint {
		t.Fatal("profile update should be annotated as potentially destructive")
	}
	if tools["redline_profile_delete"].Annotations.DestructiveHint == nil ||
		!*tools["redline_profile_delete"].Annotations.DestructiveHint {
		t.Fatal("profile delete should be annotated as destructive")
	}
	if tools["redline_profile_delete"].Annotations.IdempotentHint {
		t.Fatal("profile delete should not be annotated idempotent because a repeated delete returns not found")
	}
	if tools["redline_task_delete"].Annotations == nil || tools["redline_task_delete"].Annotations.ReadOnlyHint ||
		tools["redline_task_delete"].Annotations.DestructiveHint == nil ||
		!*tools["redline_task_delete"].Annotations.DestructiveHint {
		t.Fatal("task delete should be annotated as mutating and destructive")
	}
	if tools["redline_task_delete"].Annotations.IdempotentHint {
		t.Fatal("task delete should not be annotated idempotent because a repeated delete returns not found")
	}
	if tools["redline_runtime_connection_delete"].Annotations == nil ||
		tools["redline_runtime_connection_delete"].Annotations.DestructiveHint == nil ||
		!*tools["redline_runtime_connection_delete"].Annotations.DestructiveHint {
		t.Fatal("runtime connection delete should be annotated destructive")
	}
}

func TestHermesRuntimeAndContextToolsUseServiceAPI(t *testing.T) {
	var createdConnection, createdContext bool
	var discoveryRequest map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/runtime-connections", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `[{"id":"hermes-remote","runtime":"hermes","transport":"gateway","url":"https://gateway.example","max_concurrent_runs":1}]`)
	})
	mux.HandleFunc("POST /v1/runtime-connections", func(w http.ResponseWriter, r *http.Request) {
		createdConnection = true
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		_ = json.NewEncoder(w).Encode(body)
	})
	mux.HandleFunc("POST /v1/runtime-connections/hermes-remote/discover", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&discoveryRequest)
		fmt.Fprint(w, `{"version":"0.18.2","profiles":[{"name":"default"}],"profile_options":[],"truncated":true}`)
	})
	mux.HandleFunc("POST /v1/agent-contexts", func(w http.ResponseWriter, r *http.Request) {
		createdContext = true
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		_ = json.NewEncoder(w).Encode(body)
	})
	session := connect(t, mux)

	list := callTool(t, session, "redline_runtime_connections_list", map[string]any{})
	if list.IsError {
		t.Fatalf("list error: %s", contentText(list))
	}
	create := callTool(t, session, "redline_runtime_connection_create", map[string]any{
		"id": "hermes-remote", "runtime": "hermes", "transport": "gateway",
		"url": "https://gateway.example", "credential_source": "environment",
		"credential_ref": "HERMES_GATEWAY_CREDENTIAL",
	})
	if create.IsError || !createdConnection {
		t.Fatalf("create=%s called=%t", contentText(create), createdConnection)
	}
	discover := callTool(t, session, "redline_runtime_connection_discover", map[string]any{
		"id": "hermes-remote", "profile": "default", "provider": "anthropic",
		"include_models": true, "model_offset": 10, "model_limit": 25,
	})
	if discover.IsError {
		t.Fatalf("discover error: %s", contentText(discover))
	}
	if discoveryRequest["profile"] != "default" || discoveryRequest["provider"] != "anthropic" ||
		discoveryRequest["include_models"] != true || discoveryRequest["model_offset"] != float64(10) ||
		discoveryRequest["model_limit"] != float64(25) {
		t.Fatalf("discovery request = %#v", discoveryRequest)
	}
	contextResult := callTool(t, session, "redline_agent_context_create", map[string]any{
		"id": "hermes-default", "runtime_connection_id": "hermes-remote",
		"profile": "default", "working_directory": "/srv/project", "session_mode": "isolated",
	})
	if contextResult.IsError || !createdContext {
		t.Fatalf("context=%s called=%t", contentText(contextResult), createdContext)
	}
}

func TestRuntimeConnectionToolsOmitCallbackStore(t *testing.T) {
	const secret = "callback-store-secret"
	connection := map[string]any{
		"id": "grok-main", "runtime": "grok-bot", "transport": "webhook",
		"url": "https://webhook.example/hook", "credential_source": "environment",
		"credential_ref": "GROK_BOT_WEBHOOK_TOKEN", "callback_base_url": "https://tunnel.example",
		"callback_store":      `{"kind":"http","status_url":"https://store.example/status?token=` + secret + `"}`,
		"max_concurrent_runs": 1,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/runtime-connections", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{connection})
	})
	mux.HandleFunc("GET /v1/runtime-connections/grok-main", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(connection)
	})
	mux.HandleFunc("POST /v1/runtime-connections", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(connection)
	})
	mux.HandleFunc("PATCH /v1/runtime-connections/grok-main", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(connection)
	})
	session := connect(t, mux)

	calls := []struct {
		name string
		args map[string]any
	}{
		{"redline_runtime_connections_list", map[string]any{}},
		{"redline_runtime_connection_get", map[string]any{"id": "grok-main"}},
		{"redline_runtime_connection_create", map[string]any{
			"id": "grok-main", "runtime": "grok-bot", "transport": "webhook",
			"url": "https://webhook.example/hook", "credential_source": "environment",
			"credential_ref": "GROK_BOT_WEBHOOK_TOKEN", "callback_base_url": "https://tunnel.example",
			"callback_store": map[string]any{"kind": "http", "status_url": "https://store.example/status?token=" + secret},
		}},
		{"redline_runtime_connection_update", map[string]any{"id": "grok-main", "timeout_seconds": 30}},
	}
	for _, call := range calls {
		t.Run(call.name, func(t *testing.T) {
			result := callTool(t, session, call.name, call.args)
			if result.IsError {
				t.Fatalf("%s error: %s", call.name, contentText(result))
			}
			text := contentText(result)
			structured, err := json.Marshal(result.StructuredContent)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(text, secret) || strings.Contains(text, "callback_store") ||
				strings.Contains(string(structured), secret) || strings.Contains(string(structured), "callback_store") {
				t.Fatalf("%s exposed callback_store: text=%s structured=%s", call.name, text, structured)
			}
			if !strings.Contains(text, "GROK_BOT_WEBHOOK_TOKEN") && !strings.Contains(string(structured), "GROK_BOT_WEBHOOK_TOKEN") {
				t.Fatalf("%s omitted the credential reference: text=%s structured=%s", call.name, text, structured)
			}
		})
	}
}

func TestRuntimeConnectionCreateAcceptsObjectCallbackStore(t *testing.T) {
	mux := http.NewServeMux()
	var got map[string]any
	mux.HandleFunc("POST /v1/runtime-connections", func(w http.ResponseWriter, r *http.Request) {
		decoder := json.NewDecoder(r.Body)
		decoder.UseNumber()
		if err := decoder.Decode(&got); err != nil {
			t.Errorf("decode create: %v", err)
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "grok-main"})
	})
	session := connect(t, mux)
	result := callTool(t, session, "redline_runtime_connection_create", map[string]any{
		"id": "grok-main", "runtime": "grok-bot", "transport": "webhook",
		"url": "https://webhook.example/hook", "credential_source": "environment",
		"credential_ref": "GROK_BOT_WEBHOOK_TOKEN", "callback_base_url": "https://tunnel.example",
		"callback_store":      map[string]any{"kind": "http", "status_url": "https://store.example/status", "id": json.Number("9007199254740993")},
		"max_concurrent_runs": 1,
	})
	if result.IsError {
		t.Fatalf("create rejected object callback_store: %s", contentText(result))
	}
	store, _ := got["callback_store"].(map[string]any)
	if store["kind"] != "http" || store["status_url"] != "https://store.example/status" {
		t.Fatalf("callback_store=%#v", got["callback_store"])
	}
}

func TestRuntimeInventoryListsHonorDocumentedBounds(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/runtime-connections", func(w http.ResponseWriter, _ *http.Request) {
		items := make([]map[string]any, 105)
		for index := range items {
			items[index] = map[string]any{
				"id": fmt.Sprintf("runtime-%03d", index), "runtime": "hermes",
				"transport": "local", "max_concurrent_runs": 1,
			}
		}
		_ = json.NewEncoder(w).Encode(items)
	})
	mux.HandleFunc("GET /v1/agent-contexts", func(w http.ResponseWriter, _ *http.Request) {
		items := make([]map[string]any, 105)
		for index := range items {
			items[index] = map[string]any{
				"id":                    fmt.Sprintf("context-%03d", index),
				"runtime_connection_id": "runtime-000", "session_mode": "isolated",
				"max_concurrent_runs": 1,
			}
		}
		_ = json.NewEncoder(w).Encode(items)
	})
	session := connect(t, mux)

	for _, tool := range []string{"redline_runtime_connections_list", "redline_agent_contexts_list"} {
		t.Run(tool+" default", func(t *testing.T) {
			result := callTool(t, session, tool, map[string]any{})
			if result.IsError {
				t.Fatalf("list error: %s", contentText(result))
			}
			var output struct {
				Count     int  `json:"count"`
				Truncated bool `json:"truncated"`
			}
			decodeStructured(t, result, &output)
			if output.Count != 20 || !output.Truncated {
				t.Fatalf("output = %#v, want the documented default limit with truncation", output)
			}
		})
		t.Run(tool+" cap", func(t *testing.T) {
			result := callTool(t, session, tool, map[string]any{"limit": 200})
			if result.IsError {
				t.Fatalf("list error: %s", contentText(result))
			}
			var output struct {
				Count     int  `json:"count"`
				Truncated bool `json:"truncated"`
			}
			decodeStructured(t, result, &output)
			if output.Count != 100 || !output.Truncated {
				t.Fatalf("output = %#v, want the documented maximum limit with truncation", output)
			}
		})
	}
}

func TestReadToolsBoundListsAndLogTails(t *testing.T) {
	var requestedTail int
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/tasks", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `[
			{"id":"one","name":"One","priority":1,"state":"queued"},
			{"id":"two","name":"Two","priority":2,"state":"queued"},
			{"id":"three","name":"Three","priority":3,"state":"queued"}
		]`)
	})
	mux.HandleFunc("GET /v1/runs/run-1/logs", func(w http.ResponseWriter, r *http.Request) {
		requestedTail = queryInt(t, r.URL.Query(), "tail_bytes")
		fmt.Fprint(w, `{"stream":"stdout","content":"done\n","size":5,"truncated":false}`)
	})
	session := connect(t, mux)

	tasks := callTool(t, session, "redline_tasks_list", map[string]any{"limit": 2})
	if tasks.IsError {
		t.Fatalf("tasks error: %v", tasks.Content)
	}
	var taskOutput struct {
		Count     int               `json:"count"`
		Truncated bool              `json:"truncated"`
		Data      []json.RawMessage `json:"data"`
	}
	decodeStructured(t, tasks, &taskOutput)
	if taskOutput.Count != 2 || len(taskOutput.Data) != 2 || !taskOutput.Truncated {
		t.Fatalf("task output = %#v", taskOutput)
	}

	logs := callTool(t, session, "redline_run_logs", map[string]any{
		"run_id": "run-1", "stream": "stdout", "tail_bytes": 999_999,
	})
	if logs.IsError {
		t.Fatalf("logs error: %v", logs.Content)
	}
	if requestedTail != 32*1024 {
		t.Fatalf("tail_bytes = %d, want %d", requestedTail, 32*1024)
	}
}

func TestTaskResultsBoundLargePrompts(t *testing.T) {
	largePrompt := strings.Repeat("x", 100_000)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/tasks/large", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "large", "name": "Large", "prompt": largePrompt,
			"priority": 1, "state": "queued",
		})
	})
	session := connect(t, mux)
	result := callTool(t, session, "redline_task_get", map[string]any{"id": "large"})
	if result.IsError {
		t.Fatalf("task error: %s", contentText(result))
	}
	encoded, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if len(encoded) > 20_000 {
		t.Fatalf("task result is unbounded: %d bytes", len(encoded))
	}
	if !strings.Contains(string(encoded), `"prompt_truncated":true`) {
		t.Fatalf("task result does not explain truncation: %s", encoded)
	}
}

func TestRunEventsBoundLargePayloads(t *testing.T) {
	largePayload := strings.Repeat("x", 100_000)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/runs/run-1/events", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{{
			"id": 1, "run_id": "run-1", "type": "harness.completed",
			"occurred_at": "2026-07-24T12:00:00Z",
			"payload":     map[string]any{"output": largePayload},
		}})
	})
	session := connect(t, mux)
	result := callTool(t, session, "redline_run_events", map[string]any{
		"run_id": "run-1", "limit": 1,
	})
	if result.IsError {
		t.Fatalf("events error: %s", contentText(result))
	}
	encoded, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if len(encoded) > 20_000 {
		t.Fatalf("event result is unbounded: %d bytes", len(encoded))
	}
	if !strings.Contains(string(encoded), `"payload_truncated":true`) {
		t.Fatalf("event result does not explain truncation: %s", encoded)
	}
}

// store.ListRunEvents selects the newest `limit` rows (ORDER BY id DESC) and
// re-sorts them ascending, so the terminal event is last. Trimming the tail
// dropped exactly the event an agent polling for completion waits on.
func TestRunEventsKeepsMostRecentWhenTruncated(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/runs/run-1/events", func(w http.ResponseWriter, r *http.Request) {
		// Mirror the real endpoint: honor `limit`, return oldest-first.
		all := []map[string]any{
			{"id": 1, "run_id": "run-1", "type": "run.started", "occurred_at": "2026-07-24T12:00:00Z", "payload": map[string]any{}},
			{"id": 2, "run_id": "run-1", "type": "workspace.prepared", "occurred_at": "2026-07-24T12:00:01Z", "payload": map[string]any{}},
			{"id": 3, "run_id": "run-1", "type": "run.completed", "occurred_at": "2026-07-24T12:00:02Z", "payload": map[string]any{}},
		}
		if raw := r.URL.Query().Get("limit"); raw != "" {
			limit, err := strconv.Atoi(raw)
			if err != nil {
				t.Errorf("limit = %q, want an integer", raw)
			} else if limit < len(all) {
				all = all[len(all)-limit:]
			}
		}
		_ = json.NewEncoder(w).Encode(all)
	})
	session := connect(t, mux)
	result := callTool(t, session, "redline_run_events", map[string]any{
		"run_id": "run-1", "limit": 2,
	})
	if result.IsError {
		t.Fatalf("events error: %s", contentText(result))
	}
	encoded, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"type":"run.completed"`) {
		t.Fatalf("truncation dropped the newest event: %s", encoded)
	}
	if strings.Contains(string(encoded), `"type":"run.started"`) {
		t.Fatalf("truncation should drop the oldest event, got: %s", encoded)
	}
}

// /v1/runs defaults to 50 rows when no limit is sent, so a request for more
// silently returned 50 and reported them as untruncated.
func TestRunsListForwardsRequestedLimit(t *testing.T) {
	const available = 200
	var sawQuery string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/runs", func(w http.ResponseWriter, r *http.Request) {
		sawQuery = r.URL.RawQuery
		// Mirror internal/api.listRuns -> store.ListRuns: absent or
		// non-positive limit falls back to 50.
		limit := 50
		if raw := r.URL.Query().Get("limit"); raw != "" {
			parsed, err := strconv.Atoi(raw)
			if err != nil {
				t.Errorf("limit = %q, want an integer", raw)
			} else if parsed > 0 {
				limit = parsed
			}
		}
		limit = min(limit, available)
		runs := make([]map[string]any, 0, limit)
		for i := range limit {
			runs = append(runs, map[string]any{
				"id": fmt.Sprintf("run-%d", i), "task_id": "task-1",
				"state": "completed", "started_at": "2026-07-24T12:00:00Z",
			})
		}
		_ = json.NewEncoder(w).Encode(runs)
	})
	session := connect(t, mux)

	result := callTool(t, session, "redline_runs_list", map[string]any{"limit": 100})
	if result.IsError {
		t.Fatalf("runs error: %s", contentText(result))
	}
	if sawQuery == "" {
		t.Fatal("runs_list did not forward a limit to /v1/runs")
	}
	var output struct {
		Count     int  `json:"count"`
		Truncated bool `json:"truncated"`
	}
	decodeStructured(t, result, &output)
	if output.Count != 100 {
		t.Fatalf("count = %d, want the 100 requested runs (query was %q)", output.Count, sawQuery)
	}
	if !output.Truncated {
		t.Fatal("truncated = false, want true since more runs remain available")
	}
}

// The default limit must still be respected when the caller omits one.
func TestRunsListUsesDefaultLimitWhenUnspecified(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/runs", func(w http.ResponseWriter, r *http.Request) {
		limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
		if err != nil {
			t.Errorf("limit = %q, want an integer", r.URL.Query().Get("limit"))
			limit = 1
		}
		runs := make([]map[string]any, 0, limit)
		for i := range limit {
			runs = append(runs, map[string]any{
				"id": fmt.Sprintf("run-%d", i), "task_id": "task-1",
				"state": "completed", "started_at": "2026-07-24T12:00:00Z",
			})
		}
		_ = json.NewEncoder(w).Encode(runs)
	})
	session := connect(t, mux)

	result := callTool(t, session, "redline_runs_list", map[string]any{})
	if result.IsError {
		t.Fatalf("runs error: %s", contentText(result))
	}
	var output struct {
		Count     int  `json:"count"`
		Truncated bool `json:"truncated"`
	}
	decodeStructured(t, result, &output)
	if output.Count != 20 {
		t.Fatalf("count = %d, want the default list limit of 20", output.Count)
	}
}

func TestMutationToolsUseExistingAPIValidation(t *testing.T) {
	var created map[string]any
	var dispatched map[string]any
	var concurrency map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/tasks", func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&created); err != nil {
			t.Fatal(err)
		}
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, `{"id":"agent-task","name":"Agent task","priority":50,"execution_profile_id":"codex-devx","type":"one_off","dispatch_tier":"behind","enabled":true,"state":"queued","min_interval":3600000000000}`)
	})
	mux.HandleFunc("POST /v1/scheduler/execute", func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&dispatched); err != nil {
			t.Fatal(err)
		}
		w.WriteHeader(http.StatusAccepted)
		fmt.Fprint(w, `{"result":{"decision":"run","reason":"surplus"},"run":{"id":"run-1"}}`)
	})
	mux.HandleFunc("PATCH /v1/providers/codex-main/concurrency", func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&concurrency); err != nil {
			t.Fatal(err)
		}
		fmt.Fprint(w, `{"max_concurrent_runs":2,"default_max_concurrent_runs":1,"source":"override"}`)
	})
	session := connect(t, mux)

	createdResult := callTool(t, session, "redline_task_create", map[string]any{
		"id":                   "agent-task",
		"name":                 "Agent task",
		"prompt":               "Reply with one word.",
		"priority":             50,
		"execution_profile_id": "codex-devx",
		"type":                 "one_off",
		"dispatch_tier":        "behind",
		"min_interval":         "1h",
	})
	if createdResult.IsError {
		t.Fatalf("create error: %s", contentText(createdResult))
	}
	if created["min_interval"] != "1h" || created["execution_profile_id"] != "codex-devx" {
		t.Fatalf("created body = %#v", created)
	}
	if _, present := created["enabled"]; present {
		t.Fatalf("enabled should be omitted when not requested so the API default applies: %#v", created)
	}

	draftResult := callTool(t, session, "redline_task_create", map[string]any{
		"id": "draft-task", "name": "Draft task", "prompt": "Later.", "priority": 50,
		"execution_profile_id": "codex-devx", "type": "one_off", "dispatch_tier": "behind",
		"enabled": false,
	})
	if draftResult.IsError {
		t.Fatalf("draft create error: %s", contentText(draftResult))
	}
	if enabled, ok := created["enabled"].(bool); !ok || enabled {
		t.Fatalf("draft create should forward enabled=false, body = %#v", created)
	}

	dispatchResult := callTool(t, session, "redline_scheduler_dispatch", map[string]any{
		"provider_account_id": "codex-main",
	})
	if dispatchResult.IsError {
		t.Fatalf("dispatch error: %v", dispatchResult.Content)
	}
	if dispatched["provider_account_id"] != "codex-main" {
		t.Fatalf("dispatch body = %#v", dispatched)
	}
	concurrencyResult := callTool(t, session, "redline_provider_concurrency", map[string]any{
		"provider_account_id": "codex-main", "max_concurrent_runs": 2,
	})
	if concurrencyResult.IsError || concurrency["max_concurrent_runs"] != float64(2) {
		t.Fatalf("concurrency result=%s body=%#v", contentText(concurrencyResult), concurrency)
	}
}

func TestProfileCRUDToolsUseExistingAPIValidation(t *testing.T) {
	var created map[string]any
	var updated map[string]any
	var deleted bool
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/profiles", func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&created); err != nil {
			t.Fatal(err)
		}
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, `{
			"id":"agent-profile","provider_account_id":"codex-main",
			"harness_type":"pi","model":"openai-codex/gpt-5.6-sol",
			"harness_args":["--mode","json"],"workspace_provider":"devx",
			"repository":"/repo","base_branch":"main","require_clean":true
		}`)
	})
	mux.HandleFunc("GET /v1/profiles/agent-profile", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{
			"id":"agent-profile","provider_account_id":"codex-main",
			"harness_type":"pi","model":"openai-codex/gpt-5.6-sol",
			"workspace_provider":"devx","repository":"/repo"
		}`)
	})
	mux.HandleFunc("PATCH /v1/profiles/agent-profile", func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&updated); err != nil {
			t.Fatal(err)
		}
		fmt.Fprint(w, `{
			"id":"agent-profile","provider_account_id":"codex-main",
			"harness_type":"pi","model":"openai-codex/gpt-5.6-terra",
			"workspace_provider":"git-worktree","repository":"/repo"
		}`)
	})
	mux.HandleFunc("DELETE /v1/profiles/agent-profile", func(w http.ResponseWriter, _ *http.Request) {
		deleted = true
		w.WriteHeader(http.StatusNoContent)
	})
	session := connect(t, mux)

	createResult := callTool(t, session, "redline_profile_create", map[string]any{
		"id": "agent-profile", "provider_account_id": "codex-main",
		"harness_type": "pi", "model": "openai-codex/gpt-5.6-sol",
		"harness_args": []string{"--mode", "json"}, "workspace_provider": "devx",
		"repository": "/repo", "base_branch": "main", "require_clean": true,
	})
	if createResult.IsError {
		t.Fatalf("create profile error: %s", contentText(createResult))
	}
	if created["provider_account_id"] != "codex-main" ||
		created["workspace_provider"] != "devx" {
		t.Fatalf("created profile body = %#v", created)
	}
	if args, ok := created["harness_args"].([]any); !ok || len(args) != 2 {
		t.Fatalf("created harness args = %#v", created["harness_args"])
	}

	getResult := callTool(t, session, "redline_profile_get", map[string]any{"id": "agent-profile"})
	if getResult.IsError {
		t.Fatalf("get profile error: %s", contentText(getResult))
	}

	updateResult := callTool(t, session, "redline_profile_update", map[string]any{
		"id": "agent-profile", "model": "openai-codex/gpt-5.6-terra",
		"workspace_provider": "git-worktree",
	})
	if updateResult.IsError {
		t.Fatalf("update profile error: %s", contentText(updateResult))
	}
	if updated["model"] != "openai-codex/gpt-5.6-terra" ||
		updated["workspace_provider"] != "git-worktree" {
		t.Fatalf("updated profile body = %#v", updated)
	}

	deleteResult := callTool(t, session, "redline_profile_delete", map[string]any{"id": "agent-profile"})
	if deleteResult.IsError {
		t.Fatalf("delete profile error: %s", contentText(deleteResult))
	}
	if !deleted {
		t.Fatal("profile delete endpoint was not called")
	}
}

func TestTaskDeleteToolCallsDeleteEndpoint(t *testing.T) {
	var deletedPath string
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /v1/tasks/{task}", func(w http.ResponseWriter, r *http.Request) {
		deletedPath = r.URL.EscapedPath()
		w.WriteHeader(http.StatusNoContent)
	})
	session := connect(t, mux)
	result := callTool(t, session, "redline_task_delete", map[string]any{"id": "later/parser"})
	if result.IsError {
		t.Fatalf("delete error: %s", contentText(result))
	}
	if deletedPath != "/v1/tasks/later%2Fparser" {
		t.Fatalf("delete path = %q", deletedPath)
	}
	var output struct {
		Data struct {
			ID      string `json:"id"`
			Deleted bool   `json:"deleted"`
		} `json:"data"`
	}
	decodeStructured(t, result, &output)
	if output.Data.ID != "later/parser" || !output.Data.Deleted {
		t.Fatalf("structured output = %#v", output)
	}

	empty := callTool(t, session, "redline_task_delete", map[string]any{"id": ""})
	if !empty.IsError {
		t.Fatal("empty id should be rejected before calling the API")
	}
}

func TestTaskDeleteConflictBecomesVisibleToolError(t *testing.T) {
	session := connect(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		fmt.Fprint(w, `{"error":"conflict: task \"ran\" has run or scheduler history; disable it instead"}`)
	}))
	result := callTool(t, session, "redline_task_delete", map[string]any{"id": "ran"})
	if !result.IsError || !strings.Contains(contentText(result), "disable it instead") {
		t.Fatalf("expected visible conflict, got error=%v content=%s", result.IsError, contentText(result))
	}
}

func TestAPIErrorsBecomeVisibleToolErrors(t *testing.T) {
	session := connect(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error":"provider is paused"}`)
	}))
	result := callTool(t, session, "redline_scheduler_dispatch", map[string]any{
		"provider_account_id": "claude-main",
	})
	if !result.IsError {
		t.Fatal("expected an MCP tool error")
	}
	text := contentText(result)
	if !strings.Contains(text, "provider is paused") {
		t.Fatalf("error content = %s", text)
	}
}

func TestProfileDeleteConflictBecomesVisibleToolError(t *testing.T) {
	session := connect(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete || r.URL.Path != "/v1/profiles/in-use" {
			t.Fatalf("request = %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusConflict)
		fmt.Fprint(w, `{"error":"execution profile is referenced by a task"}`)
	}))
	result := callTool(t, session, "redline_profile_delete", map[string]any{"id": "in-use"})
	if !result.IsError {
		t.Fatal("expected an MCP tool error")
	}
	if text := contentText(result); !strings.Contains(text, "referenced by a task") {
		t.Fatalf("error content = %s", text)
	}
}

// The overview bounds the lists it returns, but its summary must still count
// everything: an agent repeats those numbers to the user.
func TestOverviewSummaryCountsItemsBeyondTheListBound(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/dashboard", func(w http.ResponseWriter, _ *http.Request) {
		providers := make([]map[string]any, 23)
		for index := range providers {
			providers[index] = map[string]any{"id": fmt.Sprintf("provider-%02d", index)}
		}
		tasks := make([]map[string]any, 35)
		for index := range tasks {
			tasks[index] = map[string]any{"id": fmt.Sprintf("task-%02d", index)}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"health":    map[string]any{"status": "healthy", "active_runs": 2},
			"providers": providers, "tasks": tasks,
		})
	})
	session := connect(t, mux)

	result := callTool(t, session, "redline_overview", map[string]any{})
	if result.IsError {
		t.Fatalf("overview error: %s", contentText(result))
	}
	var output struct {
		Summary string `json:"summary"`
		Data    struct {
			Providers          []json.RawMessage `json:"providers"`
			ProvidersTruncated bool              `json:"providers_truncated"`
			Tasks              []json.RawMessage `json:"tasks"`
			TasksTruncated     bool              `json:"tasks_truncated"`
		} `json:"data"`
	}
	decodeStructured(t, result, &output)
	if len(output.Data.Providers) != 20 || !output.Data.ProvidersTruncated ||
		len(output.Data.Tasks) != 20 || !output.Data.TasksTruncated {
		t.Fatalf("lists = %d providers, %d tasks; want both bounded to 20 and marked truncated",
			len(output.Data.Providers), len(output.Data.Tasks))
	}
	want := "Redline is healthy with 23 provider(s), 35 task(s), and 2 active run(s)."
	if output.Summary != want {
		t.Fatalf("summary = %q, want %q", output.Summary, want)
	}
}

func contentText(result *mcp.CallToolResult) string {
	var parts []string
	for _, content := range result.Content {
		if text, ok := content.(*mcp.TextContent); ok {
			parts = append(parts, text.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func callTool(t *testing.T, session *mcp.ClientSession, name string, arguments map[string]any) *mcp.CallToolResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: arguments})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func decodeStructured(t *testing.T, result *mcp.CallToolResult, output any) {
	t.Helper()
	data, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, output); err != nil {
		t.Fatal(err)
	}
}

func queryInt(t *testing.T, values url.Values, key string) int {
	t.Helper()
	var value int
	if _, err := fmt.Sscan(values.Get(key), &value); err != nil {
		t.Fatalf("%s = %q: %v", key, values.Get(key), err)
	}
	return value
}

func TestProviderCapacitySummaryUsesSingularCounts(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/providers/codex/capacity", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"confidence":"low","snapshot_count":1,"token_observation_count":1}`)
	})
	session := connect(t, mux)
	result := callTool(t, session, "redline_provider_capacity", map[string]any{"provider_account_id": "codex"})
	if result.IsError {
		t.Fatalf("capacity error: %s", contentText(result))
	}
	text := contentText(result)
	if !strings.Contains(text, "from 1 snapshot and 1 token observation.") {
		t.Fatalf("summary = %s, want singular counts", text)
	}
}

func TestSchedulingControl(t *testing.T) {
	session := connect(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/scheduler/enable" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		fmt.Fprint(w, `{"enabled":true}`)
	}))
	result := callTool(t, session, "redline_scheduler_control", map[string]any{"action": "enable"})
	if result.IsError {
		t.Fatal(result)
	}
}
