package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/api"
	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store"
)

// agyUsage is `agy usage --json` output at apiNow with the given fractions
// left in each pool. A negative fraction leaves the field out.
func agyUsage(geminiWeekly, geminiShort, partnerWeekly, partnerShort float64) string {
	bucket := func(id, window string, fraction float64, reset time.Time) string {
		value := ""
		if fraction >= 0 {
			value = fmt.Sprintf(`"remaining_fraction":%f,`, fraction)
		}
		return fmt.Sprintf(`{"id":%q,"name":"x","window":%q,%s"reset_time":%q}`, id, window, value, reset.Format(time.RFC3339))
	}
	weekly, short := apiNow.Add(3*24*time.Hour), apiNow.Add(2*time.Hour)
	return fmt.Sprintf(`{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[
	  {"name":"Gemini Models","buckets":[%s,%s]},
	  {"name":"Claude and GPT models","buckets":[%s,%s]}]}}}`,
		bucket("gemini-weekly", "weekly", geminiWeekly, weekly), bucket("gemini-5h", "5h", geminiShort, short),
		bucket("3p-weekly", "weekly", partnerWeekly, weekly), bucket("3p-5h", "5h", partnerShort, short))
}

type fakeAgyCLI struct {
	login     string
	loginCode int
	usage     string
}

func (f *fakeAgyCLI) run(_ context.Context, _ string, args ...string) (int, []byte, error) {
	switch strings.Join(args, " ") {
	case "login --status":
		return f.loginCode, []byte(f.login), nil
	case "usage --json":
		return 0, []byte(f.usage), nil
	case "--version":
		return 0, []byte("1.5.29\n"), nil
	}
	return 2, nil, nil
}

func newAntigravityServer(t *testing.T, agy *fakeAgyCLI) (*httptest.Server, *store.DB) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	cfg := testConfig("http://127.0.0.1:1")
	cfg.Providers["agy-gemini"] = config.Provider{Provider: "antigravity", AntigravityPool: "gemini", WindowWeeklyCost: 0.10}
	cfg.Providers["agy-partner"] = config.Provider{Provider: "antigravity", AntigravityPool: "partner", WindowWeeklyCost: 0.10}
	apiServer := api.NewServer(cfg, db, func() time.Time { return apiNow })
	apiServer.SetAgyRunner(agy.run)
	server := httptest.NewServer(apiServer)
	t.Cleanup(server.Close)
	return server, db
}

type antigravityDashboard struct {
	Providers []struct {
		ID            string                  `json:"id"`
		Provider      string                  `json:"provider"`
		Snapshot      *decision.UsageSnapshot `json:"snapshot"`
		SnapshotStale bool                    `json:"snapshot_stale"`
		UsageSource   struct {
			Active    string `json:"active"`
			LastError string `json:"last_error"`
			Reason    string `json:"reason"`
		} `json:"usage_source"`
	} `json:"providers"`
}

func refreshAntigravity(t *testing.T, server *httptest.Server) {
	t.Helper()
	for _, id := range []string{"agy-gemini", "agy-partner"} {
		resp, err := http.Post(server.URL+"/v1/providers/"+id+"/refresh", "application/json", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
}

func dashboardFor(t *testing.T, server *httptest.Server) antigravityDashboard {
	t.Helper()
	resp, err := http.Get(server.URL + "/v1/dashboard")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var dashboard antigravityDashboard
	if err := json.NewDecoder(resp.Body).Decode(&dashboard); err != nil {
		t.Fatal(err)
	}
	return dashboard
}

// Each pool account shows its own windows on the dashboard, read through the
// agy CLI and stored like any other provider's usage.
func TestAntigravityPoolsAreMonitoredSeparately(t *testing.T) {
	agy := &fakeAgyCLI{login: "Signed in as owner@example.com (Google OAuth).\n", usage: agyUsage(0.96, 0.84, 0.50, 0.25)}
	server, db := newAntigravityServer(t, agy)
	refreshAntigravity(t, server)
	got := map[string]float64{}
	for _, provider := range dashboardFor(t, server).Providers {
		if provider.Provider != "antigravity" {
			continue
		}
		if provider.Snapshot == nil || provider.Snapshot.Short == nil || provider.SnapshotStale {
			t.Fatalf("%s: snapshot = %#v stale=%v source=%+v", provider.ID, provider.Snapshot, provider.SnapshotStale, provider.UsageSource)
		}
		got[provider.ID] = provider.Snapshot.Weekly.Remaining
		if provider.UsageSource.Active != "native" {
			t.Fatalf("%s: source = %+v", provider.ID, provider.UsageSource)
		}
	}
	if fmt.Sprintf("%.2f %.2f", got["agy-gemini"], got["agy-partner"]) != "0.96 0.50" {
		t.Fatalf("weekly remaining = %v", got)
	}
	snapshot, raw, err := db.LatestSnapshot(t.Context(), "agy-partner", "antigravity")
	if err != nil || snapshot.Short == nil || snapshot.Short.Remaining != 0.25 {
		t.Fatalf("stored snapshot = %#v err=%v", snapshot, err)
	}
	if strings.Contains(string(raw), "@") || !strings.Contains(string(raw), `"agy_version":"1.5.29"`) {
		t.Fatalf("stored payload = %s", raw)
	}
}

// A signed-out CLI is named as such, and nothing is scheduled.
func TestAntigravitySignedOutIsNamed(t *testing.T) {
	agy := &fakeAgyCLI{login: "Not signed in.\n", loginCode: 1, usage: agyUsage(0.96, 0.84, 0.5, 0.25)}
	server, db := newAntigravityServer(t, agy)
	createAntigravityCandidate(t, db, "agy-gemini", "agy-neon", "gemini-4-neon-medium", "gemini-task")
	refreshAntigravity(t, server)
	for _, provider := range dashboardFor(t, server).Providers {
		if provider.ID == "agy-gemini" && provider.UsageSource.Reason != "signed_out" {
			t.Fatalf("usage source = %+v", provider.UsageSource)
		}
	}
	// Nothing is scheduled: the evaluation fails on unreadable usage.
	response := request(t, server, http.MethodPost, "/v1/scheduler/evaluate", map[string]any{"provider_account_id": "agy-gemini"})
	body := readBody(t, response)
	if (response.StatusCode == http.StatusOK && strings.Contains(body, `"selected_task":{`)) || !strings.Contains(body, "agy login") {
		t.Fatalf("status = %d body = %s", response.StatusCode, body)
	}
}

// Missing telemetry is UNKNOWN, never RUN.
func TestAntigravityMissingFractionIsUnknown(t *testing.T) {
	agy := &fakeAgyCLI{login: "Signed in as owner@example.com (Google OAuth).\n", usage: agyUsage(-1, 0.84, 0.5, 0.25)}
	server, _ := newAntigravityServer(t, agy)
	resp, err := http.Post(server.URL+"/v1/providers/agy-gemini/decision", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode < 400 {
		t.Fatalf("decision on unreadable usage: status %d", resp.StatusCode)
	}
	// The other pool still reads.
	var partner struct {
		Snapshot decision.UsageSnapshot `json:"snapshot"`
	}
	resp, err = http.Post(server.URL+"/v1/providers/agy-partner/decision", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(&partner); err != nil || partner.Snapshot.Short == nil {
		t.Fatalf("partner pool: %v %#v", err, partner)
	}
}

func createAntigravityCandidate(t *testing.T, db *store.DB, account, profileID, model, taskID string) {
	t.Helper()
	if err := db.CreateProfile(t.Context(), domain.ExecutionProfile{
		ID: profileID, ProviderAccountID: account, HarnessType: "antigravity", Model: model, WorkspaceProvider: "devx",
	}, apiNow); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateTask(t.Context(), domain.Task{
		ID: taskID, Name: taskID, Priority: 50, ExecutionProfileID: profileID, Type: domain.OneOff,
	}, apiNow); err != nil {
		t.Fatal(err)
	}
}

// Each pool schedules on its own quota: with Gemini nearly used up and the
// Claude and GPT pool fresh, only the partner pool's job is selected.
func TestAntigravitySchedulesEachPoolOnItsOwnQuota(t *testing.T) {
	agy := &fakeAgyCLI{login: "Signed in as owner@example.com (Google OAuth).\n", usage: agyUsage(0.02, 0.01, 1, 1)}
	server, db := newAntigravityServer(t, agy)
	createAntigravityCandidate(t, db, "agy-gemini", "agy-neon", "gemini-4-neon-medium", "gemini-task")
	createAntigravityCandidate(t, db, "agy-partner", "agy-sonnet", "claude-sonnet-5-5-medium", "partner-task")

	partner := postJSON[cursorEvaluation](t, server.URL+"/v1/scheduler/evaluate", map[string]any{"provider_account_id": "agy-partner"})
	if partner.SelectedTask == nil || partner.SelectedTask.ID != "partner-task" || partner.Result.Decision == decision.Wait {
		t.Fatalf("partner evaluate = %#v", partner)
	}
	gemini := postJSON[cursorEvaluation](t, server.URL+"/v1/scheduler/evaluate", map[string]any{"provider_account_id": "agy-gemini"})
	if gemini.SelectedTask != nil {
		t.Fatalf("gemini pool nearly empty but selected %#v (%#v)", gemini.SelectedTask, gemini.Result)
	}
}

// A pool nobody has used since its weekly reset reports full buckets with no
// reset time. The account reads (it is not left stale on last week's
// numbers), but with no reset to pace against nothing is scheduled on it.
func TestAntigravityUntouchedPoolReadsButHoldsDispatch(t *testing.T) {
	weekly, short := apiNow.Add(3*24*time.Hour).Format(time.RFC3339), apiNow.Add(2*time.Hour).Format(time.RFC3339)
	usage := fmt.Sprintf(`{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[
	  {"name":"Gemini Models","buckets":[
	    {"id":"gemini-weekly","name":"x","window":"weekly","remaining_fraction":0.98,"reset_time":%q},
	    {"id":"gemini-5h","name":"x","window":"5h","remaining_fraction":0.97,"reset_time":%q}]},
	  {"name":"Claude and GPT models","buckets":[
	    {"id":"3p-weekly","name":"x","window":"weekly","remaining_fraction":1},
	    {"id":"3p-5h","name":"x","window":"5h","remaining_fraction":1}]}]}}}`, weekly, short)
	agy := &fakeAgyCLI{login: "Signed in as owner@example.com (Google OAuth).\n", usage: usage}
	server, db := newAntigravityServer(t, agy)
	createAntigravityCandidate(t, db, "agy-partner", "agy-sonnet", "claude-sonnet-5-5-medium", "partner-task")
	refreshAntigravity(t, server)

	found := false
	for _, provider := range dashboardFor(t, server).Providers {
		if provider.ID != "agy-partner" {
			continue
		}
		found = true
		if provider.Snapshot == nil || provider.SnapshotStale || provider.UsageSource.LastError != "" {
			t.Fatalf("snapshot = %#v stale=%v source=%+v", provider.Snapshot, provider.SnapshotStale, provider.UsageSource)
		}
		if !provider.Snapshot.WeeklyUnavailable || !provider.Snapshot.ShortWindowNotStarted || !provider.Snapshot.Weekly.ResetsAt.IsZero() {
			t.Fatalf("snapshot = %#v", provider.Snapshot)
		}
	}
	if !found {
		t.Fatal("agy-partner is missing from the dashboard")
	}

	response := request(t, server, http.MethodPost, "/v1/scheduler/evaluate", map[string]any{"provider_account_id": "agy-partner"})
	body := readBody(t, response)
	if strings.Contains(body, `"selected_task":{`) || strings.Contains(body, `"decision":"RUN"`) || strings.Contains(body, `"decision":"ADMIT"`) {
		t.Fatalf("untouched pool admitted work: status = %d body = %s", response.StatusCode, body)
	}
	if !strings.Contains(body, "weekly limit not reported") {
		t.Fatalf("status = %d body = %s, want the weekly hold named", response.StatusCode, body)
	}
}

// The launch metrics report each pool's 5-hour windows and how often its
// reserve held dispatch, from the readings and checks the service stored.
func TestAntigravityLaunchMetricsShowFiveHourBlocksPerPool(t *testing.T) {
	agy := &fakeAgyCLI{login: "Signed in as owner@example.com (Google OAuth).\n", usage: agyUsage(0.9, 0.0, 0.9, 0.9)}
	server, db := newAntigravityServer(t, agy)
	createAntigravityCandidate(t, db, "agy-gemini", "agy-neon", "gemini-4-neon-medium", "gemini-task")
	refreshAntigravity(t, server)
	// An automatic check on the empty Gemini 5-hour window waits on its
	// reserve and is stored as a dispatch attempt.
	if _, err := db.RecordDispatchAttempt(t.Context(), domain.DispatchAttempt{
		ProviderAccountID: "agy-gemini", Trigger: "automatic", Outcome: domain.DispatchWait,
		Decision: "WAIT", Mode: "window_slots", Reason: decision.ReasonShortReserveProtected,
		StartedAt: apiNow.Add(-time.Minute), CompletedAt: apiNow.Add(-time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	var report struct {
		Providers []struct {
			Provider  string `json:"provider"`
			Decisions struct {
				ShortWindowBlocks    int     `json:"short_window_blocks"`
				ShortWindowBlockRate float64 `json:"short_window_block_rate"`
			} `json:"decisions"`
			ShortWindows *struct {
				Windows   int `json:"windows"`
				Exhausted int `json:"exhausted"`
			} `json:"short_windows"`
		} `json:"providers"`
	}
	resp, err := http.Get(server.URL + "/v1/metrics/launch?days=1&until=" + apiNow.Add(time.Minute).Format(time.RFC3339))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(&report); err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, provider := range report.Providers {
		switch provider.Provider {
		case "agy-gemini":
			found++
			if provider.Decisions.ShortWindowBlocks != 1 || provider.Decisions.ShortWindowBlockRate != 1 ||
				provider.ShortWindows == nil || provider.ShortWindows.Windows != 1 || provider.ShortWindows.Exhausted != 1 {
				t.Fatalf("gemini = %+v windows = %+v", provider.Decisions, provider.ShortWindows)
			}
		case "agy-partner":
			found++
			if provider.ShortWindows == nil || provider.ShortWindows.Exhausted != 0 || provider.Decisions.ShortWindowBlocks != 0 {
				t.Fatalf("partner = %+v windows = %+v", provider.Decisions, provider.ShortWindows)
			}
		}
	}
	if found != 2 {
		t.Fatalf("report = %+v", report)
	}
}

// Profiles on an Antigravity account must use agy with a model from the
// account's pool; the API says what to choose instead.
func TestAntigravityProfilesAreCheckedAgainstTheirPool(t *testing.T) {
	agy := &fakeAgyCLI{login: "Signed in as owner@example.com (Google OAuth).\n", usage: agyUsage(1, 1, 1, 1)}
	server, _ := newAntigravityServer(t, agy)
	for _, tc := range []struct {
		body map[string]any
		want string
	}{
		{map[string]any{"harness_type": "antigravity", "model": "claude-opus-5-5-high"}, "draws on the other pool"},
		{map[string]any{"harness_type": "antigravity", "model": "default"}, "must name an agy model"},
		{map[string]any{"harness_type": "command", "harness_command": "true"}, "its harness must be antigravity"},
		{map[string]any{"harness_type": "antigravity", "model": "gemini-4-neon-low", "harness_args": []string{"--settings", "{}"}}, `"--settings\" is unsupported`},
	} {
		tc.body["id"], tc.body["provider_account_id"], tc.body["workspace_provider"] = "bad", "agy-gemini", "devx"
		response := request(t, server, http.MethodPost, "/v1/profiles", tc.body)
		body := readBody(t, response)
		if response.StatusCode != http.StatusBadRequest || !strings.Contains(body, tc.want) {
			t.Fatalf("%v: status = %d body = %s", tc.body, response.StatusCode, body)
		}
	}
	response := request(t, server, http.MethodPost, "/v1/profiles", map[string]any{
		"id": "ok", "provider_account_id": "agy-gemini", "harness_type": "antigravity", "model": "gemini-4-hydrogen-low",
		"harness_args": []string{"--dangerously-skip-permissions"}, "workspace_provider": "devx",
	})
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d body = %s", response.StatusCode, readBody(t, response))
	}
}
