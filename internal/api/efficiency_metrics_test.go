package api_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/api"
	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/efficiency"
	"github.com/croutoncreations/redline/internal/launchmetrics"
)

func saveWeeklyReadings(t *testing.T, save func(decision.UsageSnapshot), provider, account string, reset time.Time, final float64) {
	t.Helper()
	for _, reading := range []struct {
		at        time.Time
		remaining float64
	}{
		{reset.Add(-6 * 24 * time.Hour), 0.9},
		{reset.Add(-10 * time.Minute), final},
	} {
		save(decision.UsageSnapshot{Provider: provider, Account: account, Source: "native", ObservedAt: reading.at,
			Weekly: decision.UsageWindow{Remaining: reading.remaining, ResetsAt: reset}})
	}
	save(decision.UsageSnapshot{Provider: provider, Account: account, Source: "native", ObservedAt: reset.Add(5 * time.Minute),
		Weekly: decision.UsageWindow{Remaining: 1, ResetsAt: reset.Add(7 * 24 * time.Hour)}})
}

func TestEfficiencyMetricsReportLastWindowsByAccount(t *testing.T) {
	t.Parallel()
	server, db := newAPIServerConfigured(t, codexPayload, func(cfg *config.Config) {
		claude := cfg.Providers["claude-main"]
		claude.Label = "Claude · main"
		cfg.Providers["claude-main"] = claude
	})
	save := func(snapshot decision.UsageSnapshot) {
		t.Helper()
		if err := db.SaveSnapshot(t.Context(), snapshot, nil); err != nil {
			t.Fatal(err)
		}
	}
	saveWeeklyReadings(t, save, "claude", "claude-main", apiNow.Add(-2*24*time.Hour), 0.45)
	saveWeeklyReadings(t, save, "codex", "codex-main", apiNow.Add(-24*time.Hour), 0.1)

	var report efficiency.Report
	getJSON(t, server.URL+"/v1/metrics/efficiency", &report)
	if report.Range != efficiency.RangeLast || len(report.Groups) != 1 {
		t.Fatalf("report = %#v", report)
	}
	weekly := report.Groups[0]
	if len(weekly.Accounts) != 2 || weekly.Accounts[0].ProviderAccountID != "codex-main" ||
		weekly.Accounts[1].Label != "Claude · main" || weekly.Accounts[0].Label != "codex-main" {
		t.Fatalf("accounts = %#v", weekly.Accounts)
	}
	if !closeTo(weekly.Totals.Lost, 0.55) || weekly.Totals.Windows != 2 {
		t.Fatalf("totals = %#v", weekly.Totals)
	}
	// No calibration in this fixture, so the Redline share is unknown.
	if weekly.Totals.Redline != nil || weekly.Accounts[0].LastWindow == nil || len(weekly.Accounts[0].LastWindow.Curve) < 2 {
		t.Fatalf("redline/curve = %#v", weekly.Accounts[0])
	}

	var filtered efficiency.Report
	getJSON(t, server.URL+"/v1/metrics/efficiency?range=all&provider=claude-main", &filtered)
	if filtered.Range != efficiency.RangeAll || len(filtered.Groups[0].Accounts) != 1 ||
		filtered.Groups[0].Accounts[0].ProviderAccountID != "claude-main" {
		t.Fatalf("filtered = %#v", filtered)
	}

	for path, want := range map[string]int{
		"/v1/metrics/efficiency?range=week":          http.StatusBadRequest,
		"/v1/metrics/efficiency?exclude_early=maybe": http.StatusBadRequest,
		"/v1/metrics/efficiency?provider=missing":    http.StatusNotFound,
	} {
		resp, err := http.Get(server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("%s status = %d, want %d", path, resp.StatusCode, want)
		}
	}
}

func closeTo(a, b float64) bool { return a-b < 1e-6 && b-a < 1e-6 }

// The calibration behind the Redline share reads thousands of snapshots per
// account, so it is cached for a while: a page refresh must not redo it, but
// it is recomputed once the cache ages out.
func TestEfficiencyCalibrationIsCachedBriefly(t *testing.T) {
	t.Parallel()
	_, db := newAPIServer(t, codexPayload)
	clock := apiNow
	handler := api.NewServer(testConfig("http://unused.invalid"), db, func() time.Time { return clock })
	calls := 0
	api.CountCapacityEstimates(handler, func() { calls++ })
	request := func() {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/v1/metrics/efficiency", nil)
		req.RemoteAddr, req.Host = "127.0.0.1:1", "127.0.0.1"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d %s", rec.Code, rec.Body.String())
		}
	}
	request()
	first := calls
	if first == 0 {
		t.Fatal("calibration was never estimated")
	}
	request()
	if calls != first {
		t.Fatalf("second request re-estimated calibration: %d -> %d", first, calls)
	}
	clock = clock.Add(16 * time.Minute)
	request()
	if calls == first {
		t.Fatal("calibration was not refreshed after the cache aged out")
	}
}

// API credits accounts store a grant's expiry as their "reset" and the share
// of all promo credit left as "remaining". A grant expiring or being spent
// moves that reset without any allowance expiring, so neither report may
// count it as a rollover.
func TestEfficiencyAndRolloverReportsLeaveOutAPICreditsAccounts(t *testing.T) {
	t.Parallel()
	server, db := newAPIServerConfigured(t, codexPayload, func(cfg *config.Config) {
		cfg.Providers["api-credits"] = config.Provider{Provider: config.ProviderAPICredits, Label: "API credits",
			WindowWeeklyCost: 0.05, APICredits: &config.APICredits{OrganizationID: "org-synthetic"}}
	})
	save := func(snapshot decision.UsageSnapshot) {
		t.Helper()
		if err := db.SaveSnapshot(t.Context(), snapshot, nil); err != nil {
			t.Fatal(err)
		}
	}
	saveWeeklyReadings(t, save, config.ProviderAPICredits, "api-credits", apiNow.Add(-2*24*time.Hour), 0.6)
	saveWeeklyReadings(t, save, "codex", "codex-main", apiNow.Add(-24*time.Hour), 0.1)

	for _, path := range []string{"/v1/metrics/efficiency", "/v1/metrics/efficiency?range=all"} {
		var report efficiency.Report
		getJSON(t, server.URL+path, &report)
		for _, group := range report.Groups {
			for _, account := range group.Accounts {
				if account.ProviderAccountID == "api-credits" {
					t.Fatalf("%s reported the credits account: %#v", path, account)
				}
			}
		}
	}
	var rollovers launchmetrics.RolloverReport
	getJSON(t, server.URL+"/v1/metrics/rollovers?days=7", &rollovers)
	for _, account := range rollovers.Accounts {
		if account.ProviderAccountID == "api-credits" {
			t.Fatalf("rollovers reported the credits account: %#v", account)
		}
	}
}

// The report reads the stored rollover summary: after the first request
// summarises an account, a later request reads only readings saved since
// (and the last window's readings for its curve), and new resets appear.
func TestEfficiencyMetricsKeepTheRolloverSummaryCurrent(t *testing.T) {
	t.Parallel()
	server, db := newAPIServer(t, codexPayload)
	save := func(snapshot decision.UsageSnapshot) {
		t.Helper()
		if err := db.SaveSnapshot(t.Context(), snapshot, nil); err != nil {
			t.Fatal(err)
		}
	}
	saveWeeklyReadings(t, save, "claude", "claude-main", apiNow.Add(-9*24*time.Hour), 0.45)
	var first efficiency.Report
	getJSON(t, server.URL+"/v1/metrics/efficiency?range=all", &first)
	if len(first.Groups) != 1 || first.Groups[0].Accounts[0].Windows != 1 {
		t.Fatalf("first = %#v", first)
	}
	if stored, err := db.ListRollovers(t.Context(), "claude-main", "claude"); err != nil || len(stored) != 1 {
		t.Fatalf("stored = %#v, %v", stored, err)
	}
	// The next window ends two days ago with 30% left.
	saveWeeklyReadings(t, save, "claude", "claude-main", apiNow.Add(-2*24*time.Hour), 0.3)
	var second efficiency.Report
	getJSON(t, server.URL+"/v1/metrics/efficiency?range=all", &second)
	account := second.Groups[0].Accounts[0]
	if account.Windows != 2 || !closeTo(account.Lost, 0.75) || len(account.LastWindow.Curve) < 3 {
		t.Fatalf("second = %#v", account)
	}
}

// With early resets left out, an account's last shown window can be older
// than its last rollover by more than a period; its curve still has that
// window's readings.
func TestEfficiencyCurveCoversTheLastShownWindowWhenEarlyResetsAreHidden(t *testing.T) {
	t.Parallel()
	server, db := newAPIServer(t, codexPayload)
	day := 24 * time.Hour
	reading := func(at time.Time, remaining float64, reset time.Time) {
		t.Helper()
		if err := db.SaveSnapshot(t.Context(), decision.UsageSnapshot{Provider: "claude", Account: "claude-main", Source: "native",
			ObservedAt: at, Weekly: decision.UsageWindow{Remaining: remaining, ResetsAt: reset}}, nil); err != nil {
			t.Fatal(err)
		}
	}
	r1 := apiNow.Add(-20 * day)
	reading(r1.Add(-6*day), 0.9, r1)
	reading(r1.Add(-10*time.Minute), 0.45, r1)
	// Window B: r1 to r1+7d, scheduled, with readings through it.
	reading(r1.Add(5*time.Minute), 1, r1.Add(7*day))
	reading(r1.Add(3*day), 0.7, r1.Add(7*day))
	reading(r1.Add(7*day-10*time.Minute), 0.4, r1.Add(7*day))
	reading(r1.Add(7*day+5*time.Minute), 1, r1.Add(14*day))
	// Two early resets after it.
	reading(r1.Add(9*day-time.Hour), 0.8, r1.Add(14*day))
	reading(r1.Add(9*day), 1, r1.Add(16*day))
	reading(r1.Add(12*day-time.Hour), 0.6, r1.Add(16*day))
	reading(r1.Add(12*day), 1, r1.Add(19*day))

	var report efficiency.Report
	getJSON(t, server.URL+"/v1/metrics/efficiency?range=all&exclude_early=true", &report)
	if !report.ExcludeEarly {
		t.Fatal("the report must say early windows were left out")
	}
	last := report.Groups[0].Accounts[0].LastWindow
	if last == nil || !last.EndedAt.Equal(r1.Add(7*day)) || len(last.Curve) < 4 {
		t.Fatalf("last window = %#v", last)
	}
}
