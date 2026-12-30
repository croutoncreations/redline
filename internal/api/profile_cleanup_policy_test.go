package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/api"
	"github.com/croutoncreations/redline/internal/store/storetest"
)

// A misspelled cleanup_policy used to be saved, and was only refused when each
// run cleaned up its workspace: every run then ended with a failed finalize
// state and its worktree was left behind.
func TestProfileRefusesAnUnsupportedCleanupPolicy(t *testing.T) {
	db, err := storetest.Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	server := httptest.NewServer(api.NewServer(testConfig("http://127.0.0.1:1"), db, func() time.Time { return apiNow }))
	defer server.Close()
	profile := map[string]any{"id": "tidy", "provider_account_id": "codex-main", "harness_type": "codex-cli",
		"workspace_provider": "existing-directory", "repository": t.TempDir(), "cleanup_policy": "on-success"}

	status, _, raw := accountRequest(t, http.MethodPost, server.URL+"/v1/profiles", profile)
	if status != http.StatusBadRequest || !strings.Contains(raw, "cleanup_policy") {
		t.Fatalf("create = %d %s", status, raw)
	}

	profile["cleanup_policy"] = "on_success"
	if status, _, raw = accountRequest(t, http.MethodPost, server.URL+"/v1/profiles", profile); status != http.StatusCreated {
		t.Fatalf("create = %d %s", status, raw)
	}
	status, _, raw = accountRequest(t, http.MethodPatch, server.URL+"/v1/profiles/tidy", map[string]any{"cleanup_policy": "alway"})
	if status != http.StatusBadRequest || !strings.Contains(raw, "cleanup_policy") {
		t.Fatalf("update = %d %s", status, raw)
	}
	saved, err := db.GetProfile(context.Background(), "tidy")
	if err != nil || saved.CleanupPolicy != "on_success" {
		t.Fatalf("saved cleanup_policy = %q, %v", saved.CleanupPolicy, err)
	}

	// A profile saved before this check can still have other fields edited.
	saved.CleanupPolicy = "retain"
	if err := db.UpdateProfile(context.Background(), saved); err != nil {
		t.Fatal(err)
	}
	if status, _, raw = accountRequest(t, http.MethodPatch, server.URL+"/v1/profiles/tidy", map[string]any{"model": "gpt-6-sol"}); status != http.StatusOK {
		t.Fatalf("update of an earlier profile = %d %s", status, raw)
	}
}
