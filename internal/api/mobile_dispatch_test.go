package api_test

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/api"
	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store/storetest"
)

// "Run now" from a phone answers with far less than the desktop response: no
// job, prompt or usage reading, and no scheduler reason for an account whose
// readings must stay on the computer (the reason quotes them).
func TestPhoneDispatchResponseWithholdsDesktopDetail(t *testing.T) {
	const hidden = "Check the job on your computer for details."
	const blocked = "repository revision is unavailable"
	for _, tt := range []struct {
		name, namespace, provider, source string
		blocked                           bool
		status                            int
		// An empty reason means the scheduler's own reason is passed through.
		reason string
	}{
		{name: "android readable account", namespace: "android", provider: "codex", source: "openusage", status: http.StatusAccepted},
		{name: "ios readable account", namespace: "ios", provider: "codex", source: "openusage", status: http.StatusAccepted},
		{name: "android readable account waiting", namespace: "android", provider: "codex", source: "openusage", blocked: true, status: http.StatusOK},
		{name: "android unsupported collector", namespace: "android", provider: "codex", source: "native", status: http.StatusAccepted, reason: "Job started."},
		{name: "ios unsupported collector", namespace: "ios", provider: "codex", source: "native", status: http.StatusAccepted, reason: "Job started."},
		{name: "android unsupported collector waiting", namespace: "android", provider: "codex", source: "native", blocked: true, status: http.StatusOK, reason: hidden},
		{name: "ios unsupported collector waiting", namespace: "ios", provider: "codex", source: "native", blocked: true, status: http.StatusOK, reason: hidden},
		{name: "android desktop-only provider", namespace: "android", provider: "claude", source: "openusage", status: http.StatusAccepted, reason: "Job started."},
		{name: "android desktop-only provider waiting", namespace: "android", provider: "claude", source: "openusage", blocked: true, status: http.StatusOK, reason: hidden},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db, err := storetest.Open(filepath.Join(t.TempDir(), "redline.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			cfg := testConfig("http://unused")
			cfg.Providers = map[string]config.Provider{"account": {Provider: tt.provider, WindowWeeklyCost: 0.10}}
			snapshot := decision.UsageSnapshot{
				Provider: tt.provider, Account: "account", ObservedAt: apiNow, Source: tt.source, Confidence: "high",
				Weekly: decision.UsageWindow{Remaining: .6, ResetsAt: apiNow.Add(48 * time.Hour)},
			}
			harnessType := "codex-cli"
			if tt.provider == "claude" {
				harnessType = "claude-code"
			}
			profile := domain.ExecutionProfile{ID: "profile", ProviderAccountID: "account", HarnessType: harnessType, WorkspaceProvider: "devx"}
			if err := db.CreateProfile(t.Context(), profile, apiNow); err != nil {
				t.Fatal(err)
			}
			task := domain.Task{ID: "job", Name: "desktop-only name", Prompt: "desktop-only prompt",
				ExecutionProfileID: profile.ID, Type: domain.OneOff, RequireRepoChange: tt.blocked}
			if err := db.CreateTask(t.Context(), task, apiNow); err != nil {
				t.Fatal(err)
			}
			server := api.NewDemoServer(cfg, db, func() time.Time { return apiNow },
				map[string]decision.UsageSnapshot{"account": snapshot}, &fakeHarnessDiscoverer{},
				fakeExecutor{execute: func(context.Context, domain.Run, domain.Task, domain.ExecutionProfile) error { return nil }})
			defer server.Wait()

			request := httptest.NewRequest(http.MethodPost, "http://localhost/v1/"+tt.namespace+"/tasks/job/dispatch", nil)
			response := httptest.NewRecorder()
			server.ServeHTTP(response, request)
			if response.Code != tt.status {
				t.Fatalf("status = %d, want %d: %s", response.Code, tt.status, response.Body)
			}

			// Compare the exact field names so that a new desktop field has to be
			// allowed here deliberately before a phone can receive it.
			var body map[string]map[string]any
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			wantSections := []string{"result"}
			if !tt.blocked {
				wantSections = append(wantSections, "run")
				if got := slices.Sorted(maps.Keys(body["run"])); !slices.Equal(got, []string{"id"}) || body["run"]["id"] == "" {
					t.Errorf("run = %v, want only its id", body["run"])
				}
			}
			if got := slices.Sorted(maps.Keys(body)); !slices.Equal(got, wantSections) {
				t.Errorf("sections = %v, want %v", got, wantSections)
			}
			if got := slices.Sorted(maps.Keys(body["result"])); !slices.Equal(got, []string{"decision", "mode", "reason"}) {
				t.Errorf("result fields = %v", got)
			}
			reason, _ := body["result"]["reason"].(string)
			switch {
			case tt.reason != "":
				if reason != tt.reason {
					t.Errorf("reason = %q, want %q", reason, tt.reason)
				}
			case tt.blocked:
				if !strings.Contains(reason, blocked) {
					t.Errorf("reason = %q, want the scheduler's %q", reason, blocked)
				}
			default:
				if reason == "" || reason == hidden || reason == "Job started." {
					t.Errorf("reason = %q, want the scheduler's own", reason)
				}
			}
		})
	}
}
