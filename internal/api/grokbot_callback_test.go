package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/grokbot"
	"github.com/croutoncreations/redline/internal/store/storetest"
)

func TestGrokBotCallbackAcceptsCompletedFailedBlocked(t *testing.T) {
	server, registry := newGrokBotCallbackServer(t)
	for _, status := range []string{grokbot.StatusCompleted, grokbot.StatusFailed, grokbot.StatusBlocked} {
		jobID := "job-" + status
		token, results, err := registry.Register(jobID)
		if err != nil {
			t.Fatal(err)
		}
		resp := postGrokCallback(t, server.URL, token, map[string]any{
			"job_id": jobID, "status": status, "summary": status + " summary",
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status=%d", status, resp.StatusCode)
		}
		payload := <-results
		if payload.Status != status || payload.Summary != status+" summary" {
			t.Fatalf("%s: %#v", status, payload)
		}
	}
}

func TestGrokBotCallbackRejectsBadAuthAndUnknownJob(t *testing.T) {
	server, registry := newGrokBotCallbackServer(t)
	token, _, err := registry.Register("pending")
	if err != nil {
		t.Fatal(err)
	}

	resp := postGrokCallback(t, server.URL, "wrong-token", map[string]any{
		"job_id": "pending", "status": "completed", "summary": "x",
	})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token status=%d", resp.StatusCode)
	}

	resp = postGrokCallback(t, server.URL, token, map[string]any{
		"job_id": "other-job", "status": "completed", "summary": "x",
	})
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown job status=%d", resp.StatusCode)
	}

	resp = postGrokCallback(t, server.URL, "", map[string]any{
		"job_id": "pending", "status": "completed",
	})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("missing bearer status=%d", resp.StatusCode)
	}
}

func TestGrokBotCallbackSkipsTrustedHostAndAPIToken(t *testing.T) {
	cfg := grokBotTestConfig(t)
	cfg.APIToken = "owner-secret"
	cfg.API.TrustedHosts = []string{"macbook.example.ts.net"}
	db, err := storetest.Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	srv := NewServer(cfg, db, func() time.Time { return time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC) })
	server := httptest.NewServer(srv)
	t.Cleanup(server.Close)

	req, err := http.NewRequest(http.MethodPost, server.URL+"/v1/external/grok-bot/callback",
		bytes.NewReader([]byte(`{"job_id":"none","status":"completed","summary":"x"}`)))
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "random-tunnel.trycloudflare.com"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer unused-token")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 from callback handler, got %d (host/API auth must be skipped)", resp.StatusCode)
	}
}

func TestCreateRuntimeConnectionAcceptsDiscoveryCreatedAt(t *testing.T) {
	server, _ := newGrokBotCallbackServer(t)
	body := map[string]any{
		"id": "hermes-desktop", "runtime": "hermes", "transport": "gateway",
		"url": "https://hermes.example", "credential_source": "hermes_desktop",
		"created_at": "0001-01-01T00:00:00Z",
	}
	encoded, _ := json.Marshal(body)
	req, err := http.NewRequest(http.MethodPost, server.URL+"/v1/runtime-connections", bytes.NewReader(encoded))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer test-token")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		var problem map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&problem)
		t.Fatalf("status=%d problem=%v", resp.StatusCode, problem)
	}
	var item domain.RuntimeConnection
	if err := json.NewDecoder(resp.Body).Decode(&item); err != nil {
		t.Fatal(err)
	}
	if item.CreatedAt.IsZero() || item.CreatedAt.Year() == 1 {
		t.Fatalf("created_at = %s, want server time", item.CreatedAt)
	}
}

func TestCreateGrokBotRuntimeConnection(t *testing.T) {
	server, _ := newGrokBotCallbackServer(t)
	body := map[string]any{
		"id": "grok-main", "runtime": "grok-bot", "transport": "webhook",
		"url": grokbot.DefaultWebhookURL, "credential_source": "environment",
		"credential_ref": "GROK_BOT_WEBHOOK_TOKEN", "callback_base_url": "https://tunnel.example",
		"timeout_seconds": 1800, "callback_store": map[string]any{"kind": "none"},
		"max_concurrent_runs": 1,
	}
	encoded, _ := json.Marshal(body)
	req, err := http.NewRequest(http.MethodPost, server.URL+"/v1/runtime-connections", bytes.NewReader(encoded))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer test-token")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		var problem map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&problem)
		t.Fatalf("status=%d problem=%v", resp.StatusCode, problem)
	}
	var item domain.RuntimeConnection
	if err := json.NewDecoder(resp.Body).Decode(&item); err != nil {
		t.Fatal(err)
	}
	if item.Runtime != "grok-bot" || item.CallbackBaseURL != "https://tunnel.example" ||
		item.TimeoutSeconds != 1800 || item.CallbackStore == "" {
		t.Fatalf("item = %#v", item)
	}
}

func TestRuntimeConnectionPreservesCallbackStoreNumbers(t *testing.T) {
	server, _ := newGrokBotCallbackServer(t)
	body := []byte(`{
		"id":"grok-main","runtime":"grok-bot","transport":"webhook",
		"url":"https://api2.cursor.sh/automations/webhook/example",
		"credential_source":"environment","credential_ref":"GROK_BOT_WEBHOOK_TOKEN",
		"callback_base_url":"https://tunnel.example",
		"callback_store":{"record_id":9007199254740993}
	}`)
	req, err := http.NewRequest(http.MethodPost, server.URL+"/v1/runtime-connections", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer test-token")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status=%d", resp.StatusCode)
	}
	var item domain.RuntimeConnection
	if err := json.NewDecoder(resp.Body).Decode(&item); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(item.CallbackStore, "9007199254740993") {
		t.Fatalf("callback_store = %s", item.CallbackStore)
	}
}

func TestCreateGrokBotRuntimeConnectionRejectsCleartextAndBadOrigin(t *testing.T) {
	server, _ := newGrokBotCallbackServer(t)
	for _, body := range []map[string]any{
		{
			"id": "http-remote", "runtime": "grok-bot", "transport": "webhook",
			"url": "http://webhook.example/hook", "credential_source": "environment",
			"credential_ref": "GROK_BOT_WEBHOOK_TOKEN",
		},
		{
			"id": "bad-origin", "runtime": "grok-bot", "transport": "webhook",
			"url": grokbot.DefaultWebhookURL, "credential_source": "environment",
			"credential_ref":    "GROK_BOT_WEBHOOK_TOKEN",
			"callback_base_url": "https://tunnel.example?source=grok",
		},
	} {
		encoded, _ := json.Marshal(body)
		req, err := http.NewRequest(http.MethodPost, server.URL+"/v1/runtime-connections", bytes.NewReader(encoded))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer test-token")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s: status=%d, want 400", body["id"], resp.StatusCode)
		}
	}
}

func TestGrokBotProfileRejectsNonRuntimeWorkspace(t *testing.T) {
	server, _ := newGrokBotCallbackServer(t)
	post := func(path string, body map[string]any) *http.Response {
		t.Helper()
		encoded, _ := json.Marshal(body)
		req, err := http.NewRequest(http.MethodPost, server.URL+path, bytes.NewReader(encoded))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer test-token")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = resp.Body.Close() })
		return resp
	}
	if resp := post("/v1/runtime-connections", map[string]any{
		"id": "grok-main", "runtime": "grok-bot", "transport": "webhook",
		"url": grokbot.DefaultWebhookURL, "credential_source": "environment",
		"credential_ref":    "GROK_BOT_WEBHOOK_TOKEN",
		"callback_base_url": "https://tunnel.example",
	}); resp.StatusCode != http.StatusCreated {
		t.Fatalf("connection status=%d", resp.StatusCode)
	}
	if resp := post("/v1/agent-contexts", map[string]any{
		"id": "grok-context", "runtime_connection_id": "grok-main", "session_mode": "isolated",
	}); resp.StatusCode != http.StatusCreated {
		t.Fatalf("context status=%d", resp.StatusCode)
	}
	resp := post("/v1/profiles", map[string]any{
		"id": "grok-profile", "provider_account_id": "cursor-main",
		"agent_context_id": "grok-context", "harness_type": "grok-bot",
		"workspace_provider": "existing-directory",
	})
	if resp.StatusCode != http.StatusBadRequest {
		var problem map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&problem)
		t.Fatalf("status=%d problem=%v, want 400", resp.StatusCode, problem)
	}
}

func newGrokBotCallbackServer(t *testing.T) (*httptest.Server, *grokbot.Registry) {
	t.Helper()
	cfg := grokBotTestConfig(t)
	db, err := storetest.Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	srv := NewServer(cfg, db, func() time.Time { return time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC) })
	server := httptest.NewServer(srv)
	t.Cleanup(server.Close)
	return server, srv.grokCallbacks
}

func postGrokCallback(t *testing.T, base, token string, body map[string]any) *http.Response {
	t.Helper()
	encoded, _ := json.Marshal(body)
	req, err := http.NewRequest(http.MethodPost, base+"/v1/external/grok-bot/callback", bytes.NewReader(encoded))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func grokBotTestConfig(t *testing.T) config.Config {
	t.Helper()
	return config.Config{
		Database:     filepath.Join(t.TempDir(), "unused.db"),
		ActivePolicy: "standard",
		APIToken:     "test-token",
		Providers: map[string]config.Provider{
			"cursor-main": {Provider: "cursor", UsageSource: "native", WindowWeeklyCost: 0.1},
		},
		Policies: map[string]config.Policy{
			"standard": {TriggerMargin: 0.02, RollingReserve: 0.25},
		},
	}
}
