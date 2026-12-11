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
	server, _ := newAntigravityServer(t, agy)
	refreshAntigravity(t, server)
	for _, provider := range dashboardFor(t, server).Providers {
		if provider.ID == "agy-gemini" && provider.UsageSource.Reason != "signed_out" {
			t.Fatalf("usage source = %+v", provider.UsageSource)
		}
	}
	result := postJSON[cursorEvaluation](t, server.URL+"/v1/scheduler/evaluate", map[string]any{"provider_account_id": "agy-gemini"})
	if result.Result.Decision == decision.Admit || result.SelectedTask != nil {
		t.Fatalf("admitted: %#v", result)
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

// Monitoring only: a queued task never starts, however much quota is left,
// the decision is WAIT (never RUN or a firesale), and the dashboard says why.
func TestAntigravityAccountsRunNothingYet(t *testing.T) {
	agy := &fakeAgyCLI{login: "Signed in as owner@example.com (Google OAuth).\n", usage: agyUsage(1, 1, 1, 1)}
	server, db := newAntigravityServer(t, agy)
	if err := db.CreateProfile(t.Context(), domain.ExecutionProfile{
		ID: "agy-command", ProviderAccountID: "agy-gemini", HarnessType: "command", WorkspaceProvider: "devx",
	}, apiNow); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateTask(t.Context(), domain.Task{
		ID: "agy-task", Name: "agy-task", Priority: 50, ExecutionProfileID: "agy-command", Type: domain.OneOff,
	}, apiNow); err != nil {
		t.Fatal(err)
	}
	result := postJSON[cursorEvaluation](t, server.URL+"/v1/scheduler/evaluate", map[string]any{"provider_account_id": "agy-gemini"})
	if result.SelectedTask != nil || result.Result.Decision != decision.Wait || result.Result.Mode != decision.ModeMonitorOnly {
		t.Fatalf("evaluate = %#v", result)
	}
	decided := postJSON[decisionResponseForTest](t, server.URL+"/v1/providers/agy-partner/decision", map[string]any{})
	if decided.Result.Decision != decision.Wait || decided.Result.Mode != decision.ModeMonitorOnly || decided.Snapshot.Short == nil {
		t.Fatalf("decision = %#v", decided)
	}
	resp, err := http.Get(server.URL + "/v1/dashboard")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var dashboard struct {
		Providers []struct {
			ID          string `json:"id"`
			MonitorOnly string `json:"monitor_only"`
		} `json:"providers"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&dashboard); err != nil {
		t.Fatal(err)
	}
	for _, provider := range dashboard.Providers {
		monitorOnly := strings.HasPrefix(provider.ID, "agy-")
		if (provider.MonitorOnly != "") != monitorOnly {
			t.Fatalf("%s monitor_only = %q", provider.ID, provider.MonitorOnly)
		}
	}
}
