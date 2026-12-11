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
			if digest.Runs == nil || digest.Total != 0 || digest.CheckedAt != nil || digest.GeneratedAt != apiNow.UTC().Format(time.RFC3339Nano) || digest.Briefing.Summary == nil || digest.Briefing.NeedsYou == nil || digest.Briefing.Outcomes == nil || digest.Briefing.Headline == "" {
				t.Errorf("empty digest=%+v", digest)
			}
		}
		response.Body.Close()
	}
}
