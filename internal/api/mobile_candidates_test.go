package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/api"
	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store/storetest"
)

type candidatesBody struct {
	DispatchAvailable  bool       `json:"dispatch_available"`
	ProviderReason     string     `json:"provider_reason"`
	SnapshotObservedAt *time.Time `json:"snapshot_observed_at"`
	SnapshotStale      bool       `json:"snapshot_stale"`
	SelectedTaskID     string     `json:"selected_task_id"`
	Candidates         []struct {
		TaskID     string     `json:"task_id"`
		Eligible   bool       `json:"eligible"`
		Reason     string     `json:"reason"`
		EligibleAt *time.Time `json:"eligible_at"`
	} `json:"candidates"`
}

// The Android queue preview keeps which jobs can run, but for an account whose
// readings must stay on the computer it drops everything derived from them:
// when they were taken, whether they are stale, the scheduler's reasons and
// the time a job becomes eligible.
func TestAndroidCandidatesWithholdDesktopOnlyReadings(t *testing.T) {
	const providerHidden = "Check this account on your computer."
	const jobHidden = "Check this job on your computer."
	for _, tt := range []struct {
		name, provider, source string
		age                    time.Duration
		withheld               bool
	}{
		{name: "readable account", provider: "codex", source: "openusage"},
		{name: "readable account with a stale reading", provider: "codex", source: "openusage", age: time.Hour},
		{name: "unsupported collector", provider: "codex", source: "native", withheld: true},
		{name: "unsupported collector with a stale reading", provider: "codex", source: "native", age: time.Hour, withheld: true},
		{name: "desktop-only provider", provider: "claude", source: "openusage", withheld: true},
		{name: "desktop-only provider with a stale reading", provider: "claude", source: "openusage", age: time.Hour, withheld: true},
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
				Provider: tt.provider, Account: "account", ObservedAt: apiNow.Add(-tt.age), Source: tt.source, Confidence: "high",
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
			if err := db.SaveSnapshot(t.Context(), snapshot, []byte(`{}`)); err != nil {
				t.Fatal(err)
			}
			completed := apiNow.Add(-time.Minute)
			for _, task := range []domain.Task{
				{ID: "cooling", Name: "cooling", Prompt: "prompt", ExecutionProfileID: profile.ID, Type: domain.Recurring,
					Priority: 2, MinInterval: time.Hour, LastCompletedAt: &completed},
				{ID: "ready", Name: "ready", Prompt: "prompt", ExecutionProfileID: profile.ID, Type: domain.OneOff, Priority: 1},
			} {
				if err := db.CreateTask(t.Context(), task, apiNow); err != nil {
					t.Fatal(err)
				}
			}
			server := api.NewDemoServer(cfg, db, func() time.Time { return apiNow },
				map[string]decision.UsageSnapshot{"account": snapshot}, &fakeHarnessDiscoverer{},
				fakeExecutor{execute: func(context.Context, domain.Run, domain.Task, domain.ExecutionProfile) error { return nil }})
			defer server.Wait()

			get := func(path string) candidatesBody {
				t.Helper()
				response := httptest.NewRecorder()
				server.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "http://localhost"+path, nil))
				if response.Code != http.StatusOK {
					t.Fatalf("GET %s = %d: %s", path, response.Code, response.Body)
				}
				var body candidatesBody
				if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if len(body.Candidates) != 2 || body.Candidates[0].TaskID != "cooling" || body.Candidates[1].TaskID != "ready" {
					t.Fatalf("GET %s candidates = %+v", path, body.Candidates)
				}
				return body
			}

			// The desktop response shows there is something to withhold, and
			// is what a readable account's phone must match.
			desktop := get("/v1/providers/account/candidates")
			stale := tt.age > 0
			if desktop.SnapshotObservedAt == nil || desktop.SnapshotStale != stale || (desktop.ProviderReason != "") != stale ||
				desktop.Candidates[0].Reason == "" || desktop.Candidates[0].EligibleAt == nil ||
				desktop.Candidates[1].Eligible == stale || (desktop.Candidates[1].Reason != "") != stale {
				t.Fatalf("desktop response = %+v", desktop)
			}
			phone := get("/v1/android/providers/account/candidates")

			want := desktop
			if tt.withheld {
				want.SnapshotObservedAt, want.SnapshotStale = nil, false
				if stale {
					want.ProviderReason = providerHidden
				}
				want.Candidates = append(want.Candidates[:0:0], desktop.Candidates...)
				want.Candidates[0].EligibleAt = nil
				want.Candidates[0].Reason = jobHidden
				// A job with no reason has none made up for it.
				if stale {
					want.Candidates[1].Reason = jobHidden
				}
			}
			got, _ := json.Marshal(phone)
			expected, _ := json.Marshal(want)
			if string(got) != string(expected) {
				t.Errorf("phone response = %s\nwant %s", got, expected)
			}
			// Withholding readings must not change what can be run.
			if wantSelected := map[bool]string{false: "ready", true: ""}[stale]; phone.SelectedTaskID != wantSelected || phone.DispatchAvailable == stale {
				t.Errorf("selected = %q, dispatch available = %v", phone.SelectedTaskID, phone.DispatchAvailable)
			}
		})
	}
}
