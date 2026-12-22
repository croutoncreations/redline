package launchmetrics

import (
	"math"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store"
)

// Each Antigravity pool is its own account, so per-provider metrics are per
// pool: how often its 5-hour reserve held dispatch, and how many runs its
// 5-hour limit cut off.
func TestBuildCountsShortWindowBlocksAndCutOffRuns(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	failed := now.Add(-time.Hour)
	wait := func(account, reason string) domain.DispatchAttempt {
		return domain.DispatchAttempt{Trigger: "automatic", ProviderAccountID: account, Outcome: domain.DispatchWait, Decision: "WAIT", Reason: reason}
	}
	report := Build(Input{
		Since: now.Add(-7 * 24 * time.Hour), Until: now,
		Attempts: []domain.DispatchAttempt{
			wait("agy-gemini", decision.ReasonShortReserveProtected),
			wait("agy-gemini", decision.ReasonShortReserveProtected),
			wait("agy-gemini", "no actionable weekly overflow"),
			{Trigger: "automatic", ProviderAccountID: "agy-gemini", Outcome: domain.DispatchAdmitted, Decision: "RUN", RunID: "cut"},
			wait("agy-partner", decision.ReasonSessionReserveProtected),
			wait("agy-partner", "no pace threshold matched"),
			// Manual checks are not counted.
			{Trigger: "manual", ProviderAccountID: "agy-partner", Outcome: domain.DispatchWait, Decision: "WAIT", Reason: decision.ReasonShortReserveProtected},
		},
		Runs: map[string]domain.Run{"cut": {ID: "cut", State: domain.RunFailed, CompletedAt: &failed,
			Error: "Antigravity 5-hour limit reached for this model group; retry this job after the window resets."}},
	})
	byAccount := map[string]ProviderMetrics{}
	for _, provider := range report.Providers {
		byAccount[provider.Provider] = provider
	}
	gemini, partner := byAccount["agy-gemini"], byAccount["agy-partner"]
	if gemini.Decisions.ShortWindowBlocks != 2 || gemini.Decisions.ShortWindowBlockRate != .5 {
		t.Fatalf("gemini decisions = %#v", gemini.Decisions)
	}
	if partner.Decisions.ShortWindowBlocks != 1 || partner.Decisions.ShortWindowBlockRate != .5 {
		t.Fatalf("partner decisions = %#v", partner.Decisions)
	}
	if gemini.Jobs.ShortLimitFailures != 1 || partner.Jobs.ShortLimitFailures != 0 || report.Jobs.ShortLimitFailures != 1 {
		t.Fatalf("short-limit failures: gemini=%#v partner=%#v total=%#v", gemini.Jobs, partner.Jobs, report.Jobs)
	}
	if report.Decisions.ShortWindowBlocks != 3 {
		t.Fatalf("total = %#v", report.Decisions)
	}
}

// A window is identified by its reset; it counts as exhausted when read at
// or under 1% left, and stays blocked until it resets.
func TestSummarizeShortWindows(t *testing.T) {
	base := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	first, second, third := base.Add(5*time.Hour), base.Add(10*time.Hour), base.Add(15*time.Hour)
	reading := func(at time.Duration, remaining float64, reset time.Time) store.ShortWindowReading {
		return store.ShortWindowReading{ObservedAt: base.Add(at), Remaining: remaining, ResetsAt: reset}
	}
	got := SummarizeShortWindows([]store.ShortWindowReading{
		reading(time.Hour, .6, first),
		reading(3*time.Hour, .005, first), // exhausted 2h before reset
		reading(4*time.Hour, 0, first),
		// Same window: the reset drifts by seconds across a minute boundary.
		reading(6*time.Hour, .9, second.Add(-2*time.Second)),
		reading(7*time.Hour, .4, second.Add(2*time.Second)),
		reading(11*time.Hour, 0, third), // exhausted; report ends at 12h
	}, base.Add(12*time.Hour))
	if got.Windows != 3 || got.Exhausted != 2 || math.Abs(got.ExhaustedRate-2.0/3) > 1e-9 {
		t.Fatalf("summary = %#v", got)
	}
	if math.Abs(got.MinutesExhausted-(120+60)) > 1e-9 || got.LowestRemaining == nil || *got.LowestRemaining != 0 {
		t.Fatalf("minutes = %v lowest = %v", got.MinutesExhausted, got.LowestRemaining)
	}
	// An early (banked) reset ends the blocked time when the new window is
	// first read, not at the old window's scheduled reset.
	early := SummarizeShortWindows([]store.ShortWindowReading{
		reading(0, 0, first),                        // blocked from 00:00
		reading(time.Hour, 1, first.Add(time.Hour)), // refilled at 01:00
		reading(2*time.Hour, 0, first.Add(time.Hour)),
	}, base.Add(6*time.Hour))
	if early.Windows != 2 || early.Exhausted != 2 || math.Abs(early.MinutesExhausted-(60+240)) > 1e-9 {
		t.Fatalf("early reset = %#v", early)
	}
	if empty := SummarizeShortWindows(nil, base); empty.Windows != 0 || empty.ExhaustedRate != 0 || empty.LowestRemaining != nil {
		t.Fatalf("empty = %#v", empty)
	}
}

// Only accounts with readings get short_windows.
func TestBuildAttachesShortWindowsPerAccount(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	report := Build(Input{
		Since: now.Add(-24 * time.Hour), Until: now, Providers: []string{"agy-gemini", "cursor-main"},
		ShortWindows: map[string][]store.ShortWindowReading{"agy-gemini": {{ObservedAt: now.Add(-time.Hour), Remaining: 0, ResetsAt: now.Add(time.Hour)}}},
	})
	for _, provider := range report.Providers {
		if (provider.ShortWindows != nil) != (provider.Provider == "agy-gemini") {
			t.Fatalf("%s short windows = %#v", provider.Provider, provider.ShortWindows)
		}
	}
}

// Allowance only counts as coming back mid-window when it rises more than 5
// points and holds for two readings, above a low that also held for two.
func TestSummarizeShortWindowsMidWindowRecovery(t *testing.T) {
	base := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	reset := base.Add(5 * time.Hour)
	series := func(values ...float64) []store.ShortWindowReading {
		readings := make([]store.ShortWindowReading, len(values))
		for i, value := range values {
			readings[i] = store.ShortWindowReading{ObservedAt: base.Add(time.Duration(i) * 10 * time.Minute), Remaining: value, ResetsAt: reset}
		}
		return readings
	}
	for _, tc := range []struct {
		name       string
		values     []float64
		recoveries int
		recovered  float64
	}{
		// Live Antigravity readings: one-reading blips and settled charges.
		{"one-reading rise", []float64{.887, .887, .895, .887, .887}, 0, 0},
		{"refund under 5 points", []float64{.979, .97, .97, .979, .979}, 0, 0},
		{"lasting rise under 5 points", []float64{.977, .977, .996, .996, .996}, 0, 0},
		{"one-reading dip", []float64{.9, .9, .3, .9, .9}, 0, 0},
		{"one-reading spike", []float64{.3, .3, .9, .3, .3}, 0, 0},
		{"rise seen once at the end", []float64{.3, .3, .9}, 0, 0},
		{"lasting recovery", []float64{.9, .3, .3, .5, .5}, 1, .2},
		{"two recoveries", []float64{.2, .2, .4, .4, .1, .1, .3, .3}, 2, .4},
	} {
		got := SummarizeShortWindows(series(tc.values...), reset)
		if got.Windows != 1 || got.MidWindowRecoveries != tc.recoveries || math.Abs(got.RecoveredWithoutReset-tc.recovered) > 1e-9 {
			t.Errorf("%s: %#v", tc.name, got)
		}
	}
	// A recovery ends the blocked time: at the limit from 00:10 until the
	// window came back at 00:30, then again from 01:00 to the reset.
	blocked := SummarizeShortWindows(series(.5, 0, 0, .4, .4, .4, 0, 0), reset)
	if blocked.Exhausted != 1 || blocked.MidWindowRecoveries != 1 || math.Abs(blocked.MinutesExhausted-(20+240)) > 1e-9 {
		t.Fatalf("blocked = %#v", blocked)
	}
	// Readings taken after the window's reset do not belong to it: blocked
	// from 04:30 to the 05:00 reset, and no recovery.
	late := SummarizeShortWindows([]store.ShortWindowReading{
		{ObservedAt: base.Add(270 * time.Minute), Remaining: 0, ResetsAt: reset},
		{ObservedAt: base.Add(280 * time.Minute), Remaining: 0, ResetsAt: reset},
		{ObservedAt: base.Add(310 * time.Minute), Remaining: .4, ResetsAt: reset},
		{ObservedAt: base.Add(320 * time.Minute), Remaining: .4, ResetsAt: reset},
	}, base.Add(6*time.Hour))
	if late.MidWindowRecoveries != 0 || math.Abs(late.MinutesExhausted-30) > 1e-9 {
		t.Fatalf("late = %#v", late)
	}
	// A one-reading spike out of the limit does not end the blocked time.
	spike := SummarizeShortWindows(series(0, 0, .5, 0, 0), reset)
	if spike.MidWindowRecoveries != 0 || math.Abs(spike.MinutesExhausted-300) > 1e-9 {
		t.Fatalf("spike = %#v", spike)
	}
}

// A reading taken after its window's reset says nothing about that window, so
// it must not set the lowest remaining either.
func TestSummarizeShortWindowsLowestIgnoresReadingAfterReset(t *testing.T) {
	base := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	reset := base.Add(5 * time.Hour)
	got := SummarizeShortWindows([]store.ShortWindowReading{
		{ObservedAt: base.Add(time.Hour), Remaining: .6, ResetsAt: reset},
		{ObservedAt: base.Add(2 * time.Hour), Remaining: .5, ResetsAt: reset},
		{ObservedAt: base.Add(6 * time.Hour), Remaining: 0, ResetsAt: reset},
	}, base.Add(8*time.Hour))
	if got.LowestRemaining == nil || *got.LowestRemaining != .5 {
		t.Fatalf("lowest = %v, want 0.5", got.LowestRemaining)
	}
	stale := SummarizeShortWindows([]store.ShortWindowReading{
		{ObservedAt: base.Add(6 * time.Hour), Remaining: 0, ResetsAt: reset},
	}, base.Add(8*time.Hour))
	if stale.Exhausted != 0 || stale.LowestRemaining != nil {
		t.Fatalf("stale = %#v, want no exhausted window and no lowest", stale)
	}
}
