package api_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/launchmetrics"
	"github.com/croutoncreations/redline/internal/store"
)

func TestRolloverMetricsReportLeftoverWeeklyAllowance(t *testing.T) {
	t.Parallel()
	server, db := newAPIServer(t, codexPayload)
	oldReset := apiNow.Add(-3 * 24 * time.Hour)
	newReset := oldReset.Add(7 * 24 * time.Hour)
	for _, snapshot := range []decision.UsageSnapshot{
		{ObservedAt: oldReset.Add(-2 * time.Hour), Weekly: decision.UsageWindow{Remaining: 0.30, ResetsAt: oldReset}},
		{ObservedAt: oldReset.Add(-10 * time.Minute), Weekly: decision.UsageWindow{Remaining: 0.25, ResetsAt: oldReset}},
		{ObservedAt: oldReset.Add(5 * time.Minute), Weekly: decision.UsageWindow{Remaining: 1, ResetsAt: newReset}},
		{ObservedAt: apiNow.Add(-time.Hour), Weekly: decision.UsageWindow{Remaining: 0.6, ResetsAt: newReset}},
	} {
		snapshot.Provider, snapshot.Account, snapshot.Source = "codex", "codex-main", "native"
		if err := db.SaveSnapshot(t.Context(), snapshot, nil); err != nil {
			t.Fatal(err)
		}
	}
	// Another account's history never leaks into this one.
	if err := db.SaveSnapshot(t.Context(), decision.UsageSnapshot{
		Provider: "claude", Account: "claude-main", Source: "native", ObservedAt: apiNow.Add(-time.Hour),
		Weekly: decision.UsageWindow{Remaining: 0.9, ResetsAt: apiNow.Add(time.Hour)},
	}, nil); err != nil {
		t.Fatal(err)
	}

	var report launchmetrics.RolloverReport
	getJSON(t, server.URL+"/v1/metrics/rollovers?days=7", &report)
	if len(report.Accounts) != 2 || report.Accounts[0].ProviderAccountID != "claude-main" ||
		len(report.Accounts[0].Rollovers) != 0 || report.Accounts[1].ProviderAccountID != "codex-main" {
		t.Fatalf("accounts = %#v", report.Accounts)
	}
	codex := report.Accounts[1]
	if len(codex.Rollovers) != 1 || codex.Rollovers[0].FinalRemaining != 0.25 ||
		codex.Rollovers[0].Kind != store.RolloverScheduled ||
		codex.Rollovers[0].ObservationGapSeconds != 600 || codex.Summary.AverageFinalPercent != 25 {
		t.Fatalf("codex = %#v", codex)
	}

	var filtered launchmetrics.RolloverReport
	getJSON(t, server.URL+"/v1/metrics/rollovers?provider=codex-main&days=7", &filtered)
	if len(filtered.Accounts) != 1 || filtered.Accounts[0].ProviderAccountID != "codex-main" {
		t.Fatalf("filtered = %#v", filtered.Accounts)
	}
	// The rollover's new window was first seen three days ago, outside a one-day report.
	var recent launchmetrics.RolloverReport
	getJSON(t, server.URL+"/v1/metrics/rollovers?provider=codex-main&days=1", &recent)
	if len(recent.Accounts[0].Rollovers) != 0 {
		t.Fatalf("recent = %#v", recent.Accounts)
	}

	// A redeemed reset two hours ago starts a third window early.
	if err := db.SaveSnapshot(t.Context(), decision.UsageSnapshot{
		Provider: "codex", Account: "codex-main", Source: "native", ObservedAt: apiNow.Add(-30 * time.Minute),
		Weekly: decision.UsageWindow{Remaining: 1, ResetsAt: apiNow.Add(7 * 24 * time.Hour)},
	}, nil); err != nil {
		t.Fatal(err)
	}
	var withEarly launchmetrics.RolloverReport
	getJSON(t, server.URL+"/v1/metrics/rollovers?provider=codex-main&days=7", &withEarly)
	if rollovers := withEarly.Accounts[0].Rollovers; len(rollovers) != 2 || rollovers[1].Kind != store.RolloverEarly ||
		rollovers[1].FinalRemaining != 0.6 || withEarly.Accounts[0].Summary.EarlyRollovers != 1 ||
		withEarly.Accounts[0].Summary.AverageFinalPercent != 42.5 || withEarly.ExcludeEarly {
		t.Fatalf("with early = %#v", withEarly)
	}
	var withoutEarly launchmetrics.RolloverReport
	getJSON(t, server.URL+"/v1/metrics/rollovers?provider=codex-main&days=7&exclude_early=true", &withoutEarly)
	if rollovers := withoutEarly.Accounts[0].Rollovers; len(rollovers) != 1 || rollovers[0].Kind != store.RolloverScheduled ||
		withoutEarly.Accounts[0].Summary.Rollovers != 1 || withoutEarly.Accounts[0].Summary.AverageFinalPercent != 25 ||
		!withoutEarly.ExcludeEarly {
		t.Fatalf("without early = %#v", withoutEarly)
	}

	for path, want := range map[string]int{
		"/v1/metrics/rollovers?exclude_early=maybe": http.StatusBadRequest,
		"/v1/metrics/rollovers?days=0":              http.StatusBadRequest,
		"/v1/metrics/rollovers?until=yesterday":     http.StatusBadRequest,
		"/v1/metrics/rollovers?provider=missing":    http.StatusNotFound,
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
