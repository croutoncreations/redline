package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/api"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store"
)

func TestDigestAPIAuthenticationAndValidation(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cfg := testConfig("http://unused")
	cfg.APIToken = "test-token-that-is-at-least-thirty-two-characters"
	server := httptest.NewServer(api.NewServer(cfg, db, func() time.Time { return apiNow }))
	defer server.Close()
	for _, tc := range []struct {
		method, path, body, token string
		status                    int
	}{
		{"GET", "/v1/digest", "", "", 401},
		{"POST", "/v1/digest/check", `{"through_sequence":0}`, "", 401},
		{"GET", "/v1/digest", "", cfg.APIToken, 200},
		{"POST", "/v1/digest/check", `{}`, cfg.APIToken, 400},
		{"POST", "/v1/digest/check", `{"through_sequence":-1}`, cfg.APIToken, 400},
		{"POST", "/v1/digest/check", `{"through_sequence":1}`, cfg.APIToken, 400},
		{"POST", "/v1/digest/check", `{"through_sequence":0}`, cfg.APIToken, 200},
	} {
		req, _ := http.NewRequest(tc.method, server.URL+tc.path, strings.NewReader(tc.body))
		if tc.token != "" {
			req.Header.Set("Authorization", "Bearer "+tc.token)
		}
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != tc.status {
			t.Errorf("%s %s %s: status=%d want %d", tc.method, tc.path, tc.body, response.StatusCode, tc.status)
		}
		if tc.method == "GET" && tc.status == 200 {
			var digest store.Digest
			if err := json.NewDecoder(response.Body).Decode(&digest); err != nil {
				t.Fatal(err)
			}
			if digest.Runs == nil || digest.Total != 0 || digest.CheckedAt != nil || digest.GeneratedAt != apiNow.UTC().Format(time.RFC3339Nano) || digest.Briefing.Summary == nil || digest.Briefing.SummarySources == nil || digest.Briefing.NeedsYou == nil || digest.Briefing.Outcomes == nil || digest.Briefing.Headline == "" {
				t.Errorf("empty digest=%+v", digest)
			}
		}
		response.Body.Close()
	}
}

func TestDigestCacheScopeIsStableOnlyWithinServerInstance(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "scope.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cfg := testConfig("http://unused")
	cfg.APIToken = "test-token-that-is-at-least-thirty-two-characters"
	first := httptest.NewServer(api.NewServer(cfg, db, func() time.Time { return apiNow }))
	defer first.Close()
	second := httptest.NewServer(api.NewServer(cfg, db, func() time.Time { return apiNow }))
	defer second.Close()
	scope := func(server *httptest.Server) string {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, server.URL+"/v1/digest", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+cfg.APIToken)
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("status=%d", response.StatusCode)
		}
		var digest store.Digest
		if err := json.NewDecoder(response.Body).Decode(&digest); err != nil {
			t.Fatal(err)
		}
		if digest.CacheScope == "" || digest.CacheScope == cfg.APIToken {
			t.Fatalf("invalid cache scope %q", digest.CacheScope)
		}
		return digest.CacheScope
	}
	original := scope(first)
	body, err := json.Marshal(map[string]any{"through_sequence": 0, "cache_scope": original})
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodPost, first.URL+"/v1/digest/check", strings.NewReader(string(body)))
	req.Header.Set("Authorization", "Bearer "+cfg.APIToken)
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("matching scope status=%d", response.StatusCode)
	}

	if scope(first) != original {
		t.Fatal("same server changed scope")
	}
	if scope(second) == original {
		t.Fatal("new instance reused scope despite identical database and credentials")
	}
}

func TestDigestCheckRejectsMismatchedScopeBeforeAcknowledgement(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "scope.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cfg := testConfig("http://unused")
	cfg.APIToken = "test-token-that-is-at-least-thirty-two-characters"
	server := httptest.NewServer(api.NewServer(cfg, db, func() time.Time { return apiNow }))
	defer server.Close()
	profile := domain.ExecutionProfile{ID: "scope-profile", ProviderAccountID: "codex-main", HarnessType: "codex-cli", WorkspaceProvider: "existing-directory"}
	if err := db.CreateProfile(t.Context(), profile, apiNow); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateTask(t.Context(), domain.Task{ID: "scope-job", Name: "Finished job", ExecutionProfileID: profile.ID, Type: domain.OneOff}, apiNow); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AdmitTask(t.Context(), "scope-run", "scope-job", profile.ProviderAccountID, "", apiNow); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteRun(t.Context(), "scope-run", domain.RunCompletion{State: domain.RunCompleted}, apiNow); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{`{"through_sequence":1,"cache_scope":"another-server"}`, `{"through_sequence":1,"cache_scope":""}`} {
		req, _ := http.NewRequest(http.MethodPost, server.URL+"/v1/digest/check", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+cfg.APIToken)
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusConflict {
			t.Fatalf("mismatched scope status=%d", response.StatusCode)
		}
		digest, err := db.RunDigest(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if digest.CheckedThrough != 0 || digest.Total != 1 {
			t.Fatalf("wrong-server acknowledgement changed checkpoint: %+v", digest)
		}
	}
}
