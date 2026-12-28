package api_test

import (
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

// Duet drives one Mac app and its bridge refuses a second run, so a concurrency
// override must neither be accepted nor, if already stored, applied.
func TestDuetConcurrencyStaysAtOne(t *testing.T) {
	db, err := storetest.Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	cfg := testConfig("http://127.0.0.1:1")
	cfg.Providers = map[string]config.Provider{
		"duet-mac": {Provider: "duet", DuetIdentity: "account", UsageSource: "native"},
	}
	server := httptest.NewServer(api.NewServer(cfg, db, func() time.Time { return apiNow }))
	t.Cleanup(server.Close)
	url := server.URL + "/v1/providers/duet-mac/concurrency"

	code, _, raw := accountRequest(t, http.MethodPatch, url, map[string]int{"max_concurrent_runs": 3})
	if code != http.StatusBadRequest || !strings.Contains(raw, "one job at a time") {
		t.Fatalf("raising Duet concurrency: HTTP %d %s", code, raw)
	}

	// An override saved by an earlier version.
	if err := db.SetProviderMaxConcurrentRuns(t.Context(), "duet-mac", 3); err != nil {
		t.Fatal(err)
	}
	code, _, raw = accountRequest(t, http.MethodGet, server.URL+"/v1/dashboard", nil)
	if code != http.StatusOK || !strings.Contains(raw, `"max_concurrent_runs":1,`) {
		t.Fatalf("stored Duet override still applies: HTTP %d %s", code, raw)
	}
}
