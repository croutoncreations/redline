package api_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/api"
	"github.com/croutoncreations/redline/internal/store/storetest"
)

// A Codex account added with native usage reads the Codex CLI through its app
// server, a setting no client can see or send. Changing where the account
// reads usage has to carry it along, or every such change is refused.
func TestUpdateAccountSwitchesCodexCollector(t *testing.T) {
	for name, change := range map[string]map[string]any{
		"openusage":      {"usage_source": "openusage", "openusage_url": "http://127.0.0.1:6736"},
		"auto":           {"usage_source": "auto"},
		"openusage card": {"usage_source": "openusage", "openusage_url": "http://127.0.0.1:6736", "openusage_card": "codex@ab12cd34"},
	} {
		t.Run(name, func(t *testing.T) {
			directory := t.TempDir()
			db, err := storetest.Open(filepath.Join(directory, "redline.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			cfg := testConfig("http://127.0.0.1:1")
			delete(cfg.Providers, "codex-main") // leave the default Codex login free
			cfg.ConfigPath = filepath.Join(directory, "redline.yaml")
			server := httptest.NewServer(api.NewServer(cfg, db, func() time.Time { return apiNow }))
			t.Cleanup(server.Close)
			accountsPath := filepath.Join(directory, "accounts.yaml")
			saved := func() string {
				data, err := os.ReadFile(accountsPath)
				if err != nil {
					t.Fatal(err)
				}
				return string(data)
			}
			status, _, raw := accountRequest(t, http.MethodPost, server.URL+"/v1/accounts", map[string]any{
				"id": "codex-work", "provider": "codex", "usage_source": "native",
			})
			if status != http.StatusCreated {
				t.Fatalf("create = %d %s", status, raw)
			}
			if !strings.Contains(saved(), "codex_app_server: true") {
				t.Fatalf("create saved:\n%s", saved())
			}
			url := server.URL + "/v1/accounts/codex-work"
			// An unrelated edit leaves the collector alone.
			status, _, raw = accountRequest(t, http.MethodPatch, url, map[string]any{"label": "Work"})
			if status != http.StatusOK || !strings.Contains(saved(), "codex_app_server: true") {
				t.Fatalf("rename = %d %s\n%s", status, raw, saved())
			}
			status, _, raw = accountRequest(t, http.MethodPatch, url, change)
			if status != http.StatusOK || strings.Contains(saved(), "codex_app_server") {
				t.Fatalf("switch away = %d %s\n%s", status, raw, saved())
			}
			// Back to native usage on the default login.
			status, _, raw = accountRequest(t, http.MethodPatch, url, map[string]any{"usage_source": "native", "openusage_card": ""})
			if status != http.StatusOK || !strings.Contains(saved(), "codex_app_server: true") {
				t.Fatalf("switch back = %d %s\n%s", status, raw, saved())
			}
		})
	}
}
