package api_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/api"
	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/store/storetest"
)

// A request the service refuses as invalid is the caller's to fix. These
// refusals were answered 500, which tells a client the service itself failed.
func TestRejectedSettingsAreBadRequests(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	cfg := testConfig("http://127.0.0.1:1")
	cfg.Providers = map[string]config.Provider{
		"duet-mac":    {Provider: "duet", DuetIdentity: "account", UsageSource: "native"},
		"muse-web":    {Provider: "muse", MuseIdentity: "account", UsageSource: "native"},
		"claude-work": {Provider: "claude", UsageSource: "native", ClaudeConfigDir: filepath.Join(t.TempDir(), "claude-work")},
	}
	server := httptest.NewServer(api.NewServer(cfg, db, func() time.Time { return apiNow }))
	t.Cleanup(server.Close)

	const connections = "/v1/runtime-connections"
	const contexts = "/v1/agent-contexts"
	requestStatus(t, http.MethodPost, server.URL+connections,
		`{"id":"hermes","runtime":"hermes","transport":"local"}`, http.StatusCreated)
	requestStatus(t, http.MethodPost, server.URL+contexts,
		`{"id":"default","runtime_connection_id":"hermes","session_mode":"isolated"}`, http.StatusCreated)

	for _, test := range []struct{ name, method, path, body, message string }{
		{"gateway without a URL", http.MethodPost, connections,
			`{"id":"gateway","runtime":"hermes","transport":"gateway"}`, "requires a URL"},
		{"negative connection limit", http.MethodPost, connections,
			`{"id":"negative","runtime":"hermes","transport":"local","max_concurrent_runs":-1}`, "cannot be negative"},
		{"negative connection limit on update", http.MethodPatch, connections + "/hermes",
			`{"max_concurrent_runs":-1}`, "cannot be negative"},
		{"negative context limit", http.MethodPost, contexts,
			`{"id":"negative","runtime_connection_id":"hermes","session_mode":"isolated","max_concurrent_runs":-1}`, "cannot be negative"},
		{"negative context limit on update", http.MethodPatch, contexts + "/default",
			`{"max_concurrent_runs":-1}`, "cannot be negative"},
		{"Muse profile with a model", http.MethodPost, "/v1/profiles",
			`{"provider_account_id":"muse-web","harness_type":"muse","model":"other","workspace_provider":"runtime-owned"}`, "Muse uses"},
		{"Duet profile with a command", http.MethodPost, "/v1/profiles",
			`{"provider_account_id":"duet-mac","harness_type":"duet","harness_command":"duet","workspace_provider":"runtime-owned"}`, "Duet uses"},
		{"Claude Code profile with another harness", http.MethodPost, "/v1/profiles",
			`{"provider_account_id":"claude-work","harness_type":"pi","model":"anthropic/claude-sonnet-4-6","workspace_provider":"runtime-owned"}`, "must use the claude-code harness"},
	} {
		t.Run(test.name, func(t *testing.T) {
			request, err := http.NewRequest(test.method, server.URL+test.path, strings.NewReader(test.body))
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Content-Type", "application/json")
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			body, err := io.ReadAll(response.Body)
			if err != nil {
				t.Fatal(err)
			}
			if response.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), test.message) {
				t.Errorf("status = %d, body = %s; want 400 mentioning %q", response.StatusCode, body, test.message)
			}
		})
	}
}
