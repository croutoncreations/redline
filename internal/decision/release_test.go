package decision_test

import (
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/domain"
)

const (
	protected   = "current 5-hour reserve protected"
	nearlyEmpty = "less than 2% of the 5-hour window left"
	shortReason = "5-hour window resets within 1h; reserve released"
	weekReason  = "week resets within 1h; using what is left"
)

// releaseInput is an account with both windows, inside its reserve, and with
// both leads at an hour.
func releaseInput(short float64, shortIn time.Duration, week float64, weekIn time.Duration) decision.Input {
	in := input(decision.UsageSnapshot{
		Provider: "claude", ObservedAt: now, Source: "test",
		Short:  &decision.UsageWindow{Remaining: short, ResetsAt: now.Add(shortIn)},
		Weekly: decision.UsageWindow{Remaining: week, ResetsAt: now.Add(weekIn)},
	})
	gap := .30
	in.PaceGapTrigger = &gap
	in.ReleaseBeforeShortReset, in.ReleaseBeforeWeeklyReset = time.Hour, time.Hour
	return in
}

func weeklyOnlyInput(week float64, weekIn time.Duration) decision.Input {
	in := releaseInput(1, time.Hour, week, weekIn)
	in.Snapshot.Provider, in.Snapshot.Short = "codex", nil
	return in
}

func TestReserveRelease(t *testing.T) {
	const day = 24 * time.Hour
	with := func(in decision.Input, change func(*decision.Input)) decision.Input { change(&in); return in }
	event := func(source decision.ResetSource, in time.Duration) []decision.ResetEvent {
		return []decision.ResetEvent{{Source: source, At: now.Add(in), Clears: []string{"weekly"}}}
	}
	for _, tt := range []struct {
		name    string
		in      decision.Input
		want    decision.Decision
		reason  string
		release decision.ReserveRelease
		tier    domain.DispatchTier
	}{
		// 90% of the week left with two days to go is a clear surplus.
		{"5h just outside the lead", releaseInput(.20, time.Hour+time.Second, .9, 2*day), decision.Wait, protected, "", ""},
		{"5h exactly at the lead", releaseInput(.20, time.Hour, .9, 2*day), decision.Admit, shortReason, decision.ReleaseShortReset, domain.DispatchExpiring},
		{"5h inside the lead", releaseInput(.20, time.Minute, .9, 2*day), decision.Admit, shortReason, decision.ReleaseShortReset, domain.DispatchExpiring},
		{"5h lead off", with(releaseInput(.20, time.Minute, .9, 2*day), func(in *decision.Input) { in.ReleaseBeforeShortReset = 0 }), decision.Wait, protected, "", ""},
		{"5h lead set longer", with(releaseInput(.20, 2*time.Hour, .9, 2*day), func(in *decision.Input) { in.ReleaseBeforeShortReset = 150 * time.Minute }),
			decision.Admit, "5-hour window resets within 2h30m; reserve released", decision.ReleaseShortReset, domain.DispatchExpiring},
		{"5h reset near but week on pace", releaseInput(.20, 30*time.Minute, .3, 3*day), decision.Wait, "no actionable weekly overflow", decision.ReleaseShortReset, ""},
		{"room above the reserve keeps its own reason", releaseInput(.80, 30*time.Minute, .9, 2*day), decision.Admit, "weekly remaining is well behind pace", decision.ReleaseShortReset, domain.DispatchExpiring},
		{"floor: 1.9%", releaseInput(.019, 30*time.Minute, .9, 2*day), decision.Wait, nearlyEmpty, decision.ReleaseShortReset, ""},
		{"floor: 2%", releaseInput(.02, 30*time.Minute, .9, 2*day), decision.Admit, shortReason, decision.ReleaseShortReset, domain.DispatchExpiring},
		{"floor: 2% computed from used", releaseInput(1-.98, 30*time.Minute, .9, 2*day), decision.Admit, shortReason, decision.ReleaseShortReset, domain.DispatchExpiring},

		{"week just outside the lead", releaseInput(.20, 4*time.Hour, .05, time.Hour+time.Second), decision.Wait, protected, "", ""},
		{"week exactly at the lead, 5h reset hours away", releaseInput(.20, 4*time.Hour, .05, time.Hour), decision.Admit, weekReason, decision.ReleaseWeeklyReset, domain.DispatchExpiring},
		{"week inside the lead", releaseInput(.20, 4*time.Hour, .05, time.Minute), decision.Admit, weekReason, decision.ReleaseWeeklyReset, domain.DispatchExpiring},
		{"week lead off", with(releaseInput(.20, 4*time.Hour, .05, time.Minute), func(in *decision.Input) { in.ReleaseBeforeWeeklyReset = 0 }), decision.Wait, protected, "", ""},
		{"week ending, trigger margin would strand 1%", with(releaseInput(.80, 4*time.Hour, .01, time.Minute), func(in *decision.Input) { in.TriggerMargin = .5 }), decision.Admit, weekReason, decision.ReleaseWeeklyReset, domain.DispatchExpiring},
		{"week ending, under 1% left", releaseInput(.80, 4*time.Hour, .004, 30*time.Minute), decision.Wait, "no actionable weekly overflow", decision.ReleaseWeeklyReset, ""},
		{"week ending, 5h nearly empty", releaseInput(.019, 4*time.Hour, .5, 30*time.Minute), decision.Wait, nearlyEmpty, decision.ReleaseWeeklyReset, ""},

		{"week ending, no reserve configured, 5h nearly empty", with(releaseInput(.015, 4*time.Hour, .05, 30*time.Minute), func(in *decision.Input) { in.RollingReserve, in.TriggerMargin = 0, .5 }), decision.Wait, "no actionable weekly overflow", "", ""},

		{"weekly-only outside the lead", weeklyOnlyInput(.05, time.Hour+time.Second), decision.Wait, "no pace threshold matched", "", ""},
		{"weekly-only 1%", weeklyOnlyInput(.01, time.Hour), decision.Admit, weekReason, "", domain.DispatchExpiring},
		{"weekly-only 0.4%", weeklyOnlyInput(.004, time.Hour), decision.Wait, "no pace threshold matched", "", ""},
		{"weekly-only lead off", with(weeklyOnlyInput(.05, time.Minute), func(in *decision.Input) { in.ReleaseBeforeWeeklyReset = 0 }), decision.Wait, "no pace threshold matched", "", ""},
		// Past their week these go on to paid credits or top-ups.
		{"duet keeps its pace rules", with(weeklyOnlyInput(.05, time.Minute), func(in *decision.Input) { in.Snapshot.Provider = "duet" }), decision.Wait, "no pace threshold matched", "", ""},
		{"muse keeps its pace rules", with(weeklyOnlyInput(.05, time.Minute), func(in *decision.Input) { in.Snapshot.Provider = "Muse" }), decision.Wait, "no pace threshold matched", "", ""},
		{"duet with surplus still runs", with(weeklyOnlyInput(.5, time.Minute), func(in *decision.Input) { in.Snapshot.Provider = "duet" }), decision.Admit, "weekly remaining is well behind pace", "", domain.DispatchExpiring},
		{"no pace rules, week ending", with(weeklyOnlyInput(.05, time.Minute), func(in *decision.Input) { in.PaceGapTrigger = nil }), decision.Admit, weekReason, "", domain.DispatchExpiring},
		{"no pace rules otherwise", with(weeklyOnlyInput(.05, 2*time.Hour), func(in *decision.Input) { in.PaceGapTrigger = nil }), decision.Unknown, "", "", ""},
		{"untouched 5h window, week ending", with(weeklyOnlyInput(.05, time.Minute), func(in *decision.Input) { in.Snapshot.ShortWindowNotStarted = true }), decision.Admit, weekReason, "", domain.DispatchExpiring},
		{"unreadable 5h window, week ending", with(weeklyOnlyInput(.05, time.Minute), func(in *decision.Input) { in.Snapshot.ShortWindowUnavailable = true }), decision.Unknown, "", "", ""},

		{"banked reset alone does not release", with(releaseInput(.20, 4*time.Hour, .9, 2*day), func(in *decision.Input) { in.ResetEvents = event(decision.ResetBankedReset, 30*time.Minute) }), decision.Wait, protected, "", ""},
		{"announced reset alone does not release", with(releaseInput(.20, 4*time.Hour, .9, 2*day), func(in *decision.Input) {
			in.ResetEvents, in.ForceFiresale = event(decision.ResetPredictedGlobal, 30*time.Minute), true
		}), decision.Wait, protected, "", ""},
		{"banked reset is not the end of the week", with(weeklyOnlyInput(.05, 3*day), func(in *decision.Input) { in.ResetEvents = event(decision.ResetBankedReset, 30*time.Minute) }), decision.Wait, "no pace threshold matched", "", ""},
		{"real week ending under an earlier banked reset", with(releaseInput(.20, 4*time.Hour, .05, 50*time.Minute), func(in *decision.Input) { in.ResetEvents = event(decision.ResetBankedReset, 30*time.Minute) }), decision.Admit, weekReason, decision.ReleaseWeeklyReset, domain.DispatchExpiring},

		{"monthly period never releases", with(releaseInput(.20, 30*time.Minute, .05, 30*time.Minute), func(in *decision.Input) { in.Snapshot.Weekly.PeriodSeconds = 30 * 86400 }), decision.Wait, protected, "", ""},
		{"monthly-only account is not used up", with(weeklyOnlyInput(.05, 30*time.Minute), func(in *decision.Input) { in.Snapshot.Weekly.PeriodSeconds = 30 * 86400 }), decision.Wait, "no pace threshold matched", "", ""},

		{"stale", with(releaseInput(.20, time.Minute, .9, time.Minute), func(in *decision.Input) { in.Snapshot.ObservedAt = now.Add(-time.Hour) }), decision.Unknown, "usage snapshot is stale", "", ""},
		{"source stale", with(weeklyOnlyInput(.5, time.Minute), func(in *decision.Input) { in.Snapshot.SourceStale = true }), decision.Unknown, "", "", ""},
		{"future-dated", with(weeklyOnlyInput(.5, time.Minute), func(in *decision.Input) { in.Snapshot.ObservedAt = now.Add(time.Minute) }), decision.Unknown, "", "", ""},
		{"week already reset", releaseInput(.20, 4*time.Hour, .5, 0), decision.Unknown, "", "", ""},
		{"5h already reset", releaseInput(.20, 0, .9, 2*day), decision.Unknown, "", "", ""},
		{"guessed 5h reset does not release", with(releaseInput(.20, time.Minute, .9, 2*day), func(in *decision.Input) {
			in.Snapshot.Allowances = []decision.AllowanceWindow{{Key: "session", SourceLabel: "Session", Scope: "account", Role: "short", Remaining: .2, ResetsAt: now.Add(time.Minute), PeriodDurationSeconds: 18000, ResetInferred: true}}
		}), decision.Wait, protected, "", ""},
		// A policy that never kept a reserve has nothing to release.
		{"no reserve configured", with(releaseInput(.015, time.Minute, .9, 2*day), func(in *decision.Input) { in.RollingReserve = 0 }), decision.Admit, "weekly remaining is well behind pace", "", domain.DispatchExpiring},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := decision.Evaluate(tt.in)
			if got.Decision != tt.want || (tt.reason != "" && got.Reason != tt.reason) || got.ReserveReleased != tt.release || got.UnlockedTier != tt.tier {
				t.Fatalf("got %s %q released=%q tier=%q\nwant %s %q released=%q tier=%q", got.Decision, got.Reason, got.ReserveReleased, got.UnlockedTier,
					tt.want, tt.reason, tt.release, tt.tier)
			}
		})
	}
}

func TestReserveReleaseAndForcedFiresales(t *testing.T) {
	for _, trigger := range []string{"manual", ""} {
		in := releaseInput(.20, time.Hour+time.Second, .1, 72*time.Hour)
		in.ForceFiresale, in.ForceFiresaleTrigger = true, trigger
		if got := decision.Evaluate(in); got.Decision != decision.Wait || got.Firesale {
			t.Fatalf("%q firesale spent the reserve outside the lead: %+v", trigger, got)
		}
		in.Snapshot.Short.ResetsAt = now.Add(time.Hour)
		if got := decision.Evaluate(in); got.Decision != decision.Admit || !got.Firesale || got.ReserveReleased != decision.ReleaseShortReset {
			t.Fatalf("%q firesale did not get the released reserve: %+v", trigger, got)
		}
		in.Snapshot.Short.Remaining = .019
		if got := decision.Evaluate(in); got.Decision != decision.Wait || got.Firesale || got.Reason != nearlyEmpty {
			t.Fatalf("%q firesale started on the last scrap: %+v", trigger, got)
		}
	}
}

func TestReserveReleaseLeavesSessionOnlyAlone(t *testing.T) {
	in := releaseInput(.40, time.Minute, 0, 0)
	in.Snapshot.Weekly, in.Snapshot.WeeklyUnavailable = decision.UsageWindow{}, true
	in.SessionOnly, in.SessionReserve = true, .5
	got := decision.Evaluate(in)
	if got.Decision != decision.Wait || got.Reason != decision.ReasonSessionReserveProtected || got.ReserveReleased != "" {
		t.Fatalf("session reserve released: %+v", got)
	}
}

func TestProjectTriggerAtFindsTheRelease(t *testing.T) {
	// Holds on the reserve now, with surplus: starts an hour before the reset.
	in := releaseInput(.20, 3*time.Hour, .9, 48*time.Hour)
	if got := decision.ProjectTriggerAt(in, 5*time.Minute); got == nil || !got.Equal(now.Add(2*time.Hour)) {
		t.Fatalf("5-hour release projected at %v, want %v", got, now.Add(2*time.Hour))
	}
	// On pace with no five-hour window: starts an hour before the week ends.
	in = weeklyOnlyInput(.10, 30*time.Hour)
	if got := decision.ProjectTriggerAt(in, 5*time.Minute); got == nil || !got.Equal(now.Add(29*time.Hour)) {
		t.Fatalf("weekly release projected at %v, want %v", got, now.Add(29*time.Hour))
	}
}

func TestNearlyEmptyCountsAsAShortWindowBlock(t *testing.T) {
	for _, reason := range []string{protected, nearlyEmpty, decision.ReasonSessionReserveProtected} {
		if !decision.IsShortWindowBlock(reason) {
			t.Errorf("%q is not classified as a 5-hour block", reason)
		}
	}
}

// A model's 5-hour window (Spark) follows its own reset, and a guessed reset
// time releases nothing.
func TestReserveForAModelWindow(t *testing.T) {
	leads := decision.ReleaseLeads{ReleaseBeforeShortReset: time.Hour, ReleaseBeforeWeeklyReset: time.Hour}
	pool := func(in time.Duration, inferred bool) decision.AllowanceWindow {
		return decision.AllowanceWindow{Remaining: .2, ResetsAt: now.Add(in), ResetInferred: inferred}
	}
	week := func(seconds int64) decision.UsageSnapshot {
		return decision.UsageSnapshot{Weekly: decision.UsageWindow{Remaining: .5, ResetsAt: now.Add(48 * time.Hour), PeriodSeconds: seconds}}
	}
	for _, tt := range []struct {
		name     string
		snapshot decision.UsageSnapshot
		short    decision.AllowanceWindow
		weeks    []decision.AllowanceWindow
		want     decision.ReserveRelease
	}{
		{"own reset outside", week(0), pool(time.Hour+time.Second, false), nil, ""},
		{"own reset at the lead", week(0), pool(time.Hour, false), nil, decision.ReleaseShortReset},
		{"guessed reset", week(0), pool(time.Minute, true), nil, ""},
		{"expired reading, own week ending", week(0), pool(-time.Minute, false), []decision.AllowanceWindow{pool(time.Hour, false)}, ""},
		{"week used up", decision.UsageSnapshot{Weekly: decision.UsageWindow{ResetsAt: now.Add(48 * time.Hour)}}, pool(time.Minute, false), nil, ""},
		{"own week ending", week(0), pool(4*time.Hour, false), []decision.AllowanceWindow{pool(time.Hour, false)}, decision.ReleaseWeeklyReset},
		{"guessed own week", week(0), pool(4*time.Hour, false), []decision.AllowanceWindow{pool(time.Hour, true)}, ""},
		{"monthly account", week(30 * 86400), pool(time.Minute, false), nil, ""},
		{"weekly cap hidden", decision.UsageSnapshot{WeeklyUnavailable: true}, pool(time.Minute, false), nil, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := leads.ReserveFor(tt.snapshot, now, .25, tt.short, tt.weeks...)
			wantEffective := .25
			if tt.want != "" {
				wantEffective = 0
			}
			if got.Released != tt.want || got.Effective != wantEffective {
				t.Fatalf("got %+v, want released %q", got, tt.want)
			}
		})
	}
}
