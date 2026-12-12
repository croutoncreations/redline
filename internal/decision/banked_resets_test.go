package decision_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/decision"
)

func TestApplyBankedResetDetails(t *testing.T) {
	now := time.Now().UTC()
	s := decision.UsageSnapshot{Provider: "claude", ObservedAt: now, Weekly: decision.UsageWindow{ResetsAt: now.Add(time.Hour)}}
	details := []decision.BankedReset{{ID: "grant", ResetsLeft: 2, Claimable: true, Clears: []string{"five_hour", "seven_day", "seven_day_overage_included", "unknown"}}}
	s.ApplyBankedResets(&decision.BankedResets{Available: 2, Details: details})
	if len(s.BankedResetDetails) != 1 || !s.BankedResetDetails[0].Claimable || !reflect.DeepEqual(s.BankedResetDetails[0].Clears, []string{"five_hour", "weekly", "fable"}) {
		t.Fatalf("details = %#v", s.BankedResetDetails)
	}
	details[0].ID = "changed"
	if s.BankedResetDetails[0].ID != "grant" {
		t.Fatal("details were not copied")
	}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	s.ApplyBankedResets(nil)
	if s.BankedResetDetails != nil {
		t.Fatal("nil report left details behind")
	}
}

func TestApplyBankedResetsPreservesBothDeadlineReports(t *testing.T) {
	soon, later := time.Now().UTC(), time.Now().UTC().Add(time.Hour)
	details := []decision.BankedReset{{ID: "later", ResetsLeft: 1, ExpiresAt: &later}, {ID: "soon", ResetsLeft: 1, ExpiresAt: &soon}}
	for _, expiries := range [][]time.Time{nil, {later, soon}} {
		var snapshot decision.UsageSnapshot
		snapshot.ApplyBankedResets(&decision.BankedResets{Available: 2, Expiries: expiries, Details: details})
		if !reflect.DeepEqual(snapshot.BankedResetsExpiries, []time.Time{soon, later}) || snapshot.BankedResetsExpireAt == nil || !snapshot.BankedResetsExpireAt.Equal(soon) || len(snapshot.BankedResetDetails) != 2 {
			t.Fatalf("lost reset telemetry: %+v", snapshot)
		}
		snapshot.ApplyBankedResets(nil)
		if snapshot.BankedResets != nil || snapshot.BankedResetsExpireAt != nil || len(snapshot.BankedResetsExpiries) != 0 || len(snapshot.BankedResetDetails) != 0 {
			t.Fatalf("nil report left reset telemetry: %+v", snapshot)
		}
	}
}

// Paused and not-yet-started resets are not in the count, so their deadlines
// must not stand in for those of the resets that are.
func TestApplyBankedResetsIgnoresDeadlinesOfHeldResets(t *testing.T) {
	now := time.Date(2026, 9, 10, 0, 0, 0, 0, time.UTC)
	soon, later, startsAt := now.Add(24*time.Hour), now.Add(30*24*time.Hour), now.Add(time.Hour)
	held := []decision.BankedReset{
		{ID: "paused", ResetsLeft: 1, Paused: true, ExpiresAt: &soon},
		{ID: "future", ResetsLeft: 1, StartsAt: &startsAt, ExpiresAt: &soon},
	}
	for name, test := range map[string]struct {
		live     decision.BankedReset
		expiries []time.Time
		expireAt *time.Time
	}{
		"spendable reset expires later":   {decision.BankedReset{ID: "live", ResetsLeft: 1, ExpiresAt: &later}, []time.Time{later}, &later},
		"spendable reset has no deadline": {decision.BankedReset{ID: "live", ResetsLeft: 1}, nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			snapshot := decision.UsageSnapshot{ObservedAt: now}
			snapshot.ApplyBankedResets(&decision.BankedResets{Available: 1, NextExpiresAt: test.live.ExpiresAt,
				Details: append(append([]decision.BankedReset(nil), held...), test.live)})
			if !reflect.DeepEqual(snapshot.BankedResetsExpiries, test.expiries) || !reflect.DeepEqual(snapshot.BankedResetsExpireAt, test.expireAt) {
				t.Fatalf("expiries = %v, expire_at = %v; want %v, %v",
					snapshot.BankedResetsExpiries, snapshot.BankedResetsExpireAt, test.expiries, test.expireAt)
			}
		})
	}
}

// A cached report counts at its own time, so a reset that started between the
// snapshot and the report is counted and its deadline must be kept.
func TestApplyBankedResetsJudgesDerivedDeadlinesAtReportTime(t *testing.T) {
	observed := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	startsAt, counted := observed.Add(time.Minute), observed.Add(2*time.Minute)
	soon, later := observed.Add(24*time.Hour), observed.Add(7*24*time.Hour)
	snapshot := decision.UsageSnapshot{ObservedAt: observed}
	snapshot.ApplyBankedResets(&decision.BankedResets{Available: 2, NextExpiresAt: &soon, ObservedAt: counted, Details: []decision.BankedReset{
		{ID: "new", ResetsLeft: 1, StartsAt: &startsAt, ExpiresAt: &soon},
		{ID: "old", ResetsLeft: 1, ExpiresAt: &later},
	}})
	if want := []time.Time{soon, later}; !reflect.DeepEqual(snapshot.BankedResetsExpiries, want) {
		t.Fatalf("expiries = %v, want %v", snapshot.BankedResetsExpiries, want)
	}
}

// A Fable reset clears the 5-hour window and the Fable allowance
// (seven_day_overage_included) but not the week. Mapping that allowance to
// "weekly" would treat it as a weekly reset when scheduling and verifying.
func TestFableResetDoesNotClearTheWeek(t *testing.T) {
	var s decision.UsageSnapshot
	s.ApplyBankedResets(&decision.BankedResets{Available: 1, Details: []decision.BankedReset{
		{ID: "fable", Kind: "fable", ResetsLeft: 1, Clears: []string{"five_hour", "seven_day_overage_included"}}}})
	if got := s.BankedResetDetails[0].Clears; !reflect.DeepEqual(got, []string{"five_hour", "fable"}) {
		t.Fatalf("clears = %v", got)
	}
}

func TestModelScopedResetWindowsKeepTheirNames(t *testing.T) {
	var s decision.UsageSnapshot
	s.ApplyBankedResets(&decision.BankedResets{Available: 1, Details: []decision.BankedReset{{ID: "g", ResetsLeft: 1,
		Clears:   []string{"seven_day_opus", "seven_day_sonnet", "seven_day_cowork"},
		Blocking: []string{"seven_day", "five_hour", "seven_day_oauth_apps"}}}})
	d := s.BankedResetDetails[0]
	if !reflect.DeepEqual(d.Clears, []string{"opus", "sonnet"}) || !reflect.DeepEqual(d.Blocking, []string{"weekly", "five_hour"}) {
		t.Fatalf("clears=%v blocking=%v", d.Clears, d.Blocking)
	}
}

func TestBankedResetSpendable(t *testing.T) {
	now := time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC)
	future, past := now.Add(time.Hour), now.Add(-time.Hour)
	for name, tc := range map[string]struct {
		reset decision.BankedReset
		want  bool
	}{
		"held":        {decision.BankedReset{ResetsLeft: 1}, true},
		"started":     {decision.BankedReset{ResetsLeft: 1, StartsAt: &past}, true},
		"spent":       {decision.BankedReset{ResetsLeft: 0}, false},
		"paused":      {decision.BankedReset{ResetsLeft: 1, Paused: true}, false},
		"not started": {decision.BankedReset{ResetsLeft: 1, StartsAt: &future}, false},
	} {
		if got := tc.reset.Spendable(now); got != tc.want {
			t.Errorf("%s: spendable = %v, want %v", name, got, tc.want)
		}
	}
	if decision.ResetUnavailableText("blocked_opus") != "can't be used while you're at your Opus limit" ||
		decision.ResetUnavailableText("something_new") != "can't be used right now" || decision.ResetUnavailableText("") != "" {
		t.Fatal("unexpected unavailable text")
	}
}

func TestBankedResetDetailsValidation(t *testing.T) {
	now := time.Now().UTC()
	for _, detail := range []decision.BankedReset{{ResetsLeft: 1}, {ID: "grant", ResetsLeft: -1}} {
		s := decision.UsageSnapshot{Provider: "claude", ObservedAt: now, Weekly: decision.UsageWindow{ResetsAt: now.Add(time.Hour)}, BankedResetDetails: []decision.BankedReset{detail}}
		if s.Validate() == nil {
			t.Fatalf("accepted invalid detail: %#v", detail)
		}
	}
}

// One grant can hold several resets sharing its deadline, and the deadline
// list names each reset's own, so such a grant must contribute one per reset.
func TestApplyBankedResetsListsADeadlinePerResetOfAMultiUseGrant(t *testing.T) {
	now := time.Date(2026, 9, 10, 0, 0, 0, 0, time.UTC)
	soon, later := now.Add(24*time.Hour), now.Add(30*24*time.Hour)
	snapshot := decision.UsageSnapshot{ObservedAt: now}
	snapshot.ApplyBankedResets(&decision.BankedResets{Available: 3, Details: []decision.BankedReset{
		{ID: "multi", ResetsLeft: 2, ExpiresAt: &soon},
		{ID: "single", ResetsLeft: 1, ExpiresAt: &later},
	}})
	want := []time.Time{soon, soon, later}
	if !reflect.DeepEqual(snapshot.BankedResetsExpiries, want) {
		t.Fatalf("expiries = %v, want %v", snapshot.BankedResetsExpiries, want)
	}
}

// A provider-reported count sizes the deadline list only up to a fixed cap,
// so an implausible count cannot make it allocate one deadline per reset.
func TestApplyBankedResetsBoundsTheDeadlineListForAnImplausibleCount(t *testing.T) {
	now := time.Date(2026, 9, 10, 0, 0, 0, 0, time.UTC)
	soon, later := now.Add(24*time.Hour), now.Add(30*24*time.Hour)
	snapshot := decision.UsageSnapshot{ObservedAt: now}
	snapshot.ApplyBankedResets(&decision.BankedResets{Available: 1_000_000_001, Details: []decision.BankedReset{
		{ID: "huge", ResetsLeft: 1_000_000_000, ExpiresAt: &later},
		{ID: "single", ResetsLeft: 1, ExpiresAt: &soon},
	}})
	if got := *snapshot.BankedResets; got != 1_000_000_001 {
		t.Fatalf("count = %d, want the reported count", got)
	}
	if got := len(snapshot.BankedResetsExpiries); got != 100 {
		t.Fatalf("listed %d deadlines, want the cap of 100", got)
	}
	if !snapshot.BankedResetsExpiries[0].Equal(soon) || !snapshot.BankedResetsExpiries[99].Equal(later) {
		t.Fatalf("expiries = %v .. %v, want the soonest first", snapshot.BankedResetsExpiries[0], snapshot.BankedResetsExpiries[99])
	}
}
