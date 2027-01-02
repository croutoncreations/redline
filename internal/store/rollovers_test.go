package store_test

import (
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/store"
)

func TestDetectRolloversRecordsLeftoverAtScheduledAndEarlyRollovers(t *testing.T) {
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	week1 := start.Add(24 * time.Hour)
	week2 := week1.Add(7 * 24 * time.Hour)
	week3 := week2.Add(7 * 24 * time.Hour)
	at := func(offset time.Duration) time.Time { return start.Add(offset) }
	observations := []store.WeeklyObservation{
		{ObservedAt: at(0), Remaining: 0.40, ResetsAt: week1},
		// Seconds of jitter in resets_at is not a rollover.
		{ObservedAt: at(20 * time.Hour), Remaining: 0.35, ResetsAt: week1.Add(3 * time.Second)},
		// Unusable readings are skipped, never paired.
		{ObservedAt: at(23 * time.Hour), Unavailable: true},
		{ObservedAt: at(23*time.Hour + 30*time.Minute), Remaining: 1, ResetsAt: week2, Stale: true},
		// First reading after the reset: scheduled rollover with 35% left.
		{ObservedAt: at(24*time.Hour + 5*time.Minute), Remaining: 1, ResetsAt: week2},
		{ObservedAt: at(48 * time.Hour), Remaining: 0.70, ResetsAt: week2},
		// A new window two days before week2 ends: an early (redeemed) reset.
		{ObservedAt: at(6 * 24 * time.Hour), Remaining: 1, ResetsAt: week3},
	}
	rollovers := store.DetectRollovers(observations, start, start.Add(30*24*time.Hour))
	if len(rollovers) != 2 {
		t.Fatalf("rollovers = %#v", rollovers)
	}
	scheduled := rollovers[0]
	if scheduled.Kind != store.RolloverScheduled || scheduled.FinalRemaining != 0.35 ||
		scheduled.FinalPercent != 35 || !scheduled.WindowEndedAt.Equal(week1.Add(3*time.Second)) ||
		scheduled.ObservationGapSeconds != int64((4*time.Hour+3*time.Second)/time.Second) ||
		!scheduled.NewWindowResetsAt.Equal(week2) {
		t.Fatalf("scheduled = %#v", scheduled)
	}
	early := rollovers[1]
	if early.Kind != store.RolloverEarly || early.FinalRemaining != 0.70 ||
		early.ObservationGapSeconds != int64((4*24*time.Hour)/time.Second) {
		t.Fatalf("early = %#v", early)
	}
}

func TestDetectRolloversOnlyCountsNewWindowsObservedInRange(t *testing.T) {
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	reset := start.Add(time.Hour)
	observations := []store.WeeklyObservation{
		{ObservedAt: start, Remaining: 0.2, ResetsAt: reset},
		{ObservedAt: reset.Add(time.Minute), Remaining: 1, ResetsAt: reset.Add(7 * 24 * time.Hour)},
	}
	if got := store.DetectRollovers(observations, reset.Add(time.Hour), reset.Add(48*time.Hour)); len(got) != 0 {
		t.Fatalf("rollover before since = %#v", got)
	}
	if got := store.DetectRollovers(observations, start, reset); len(got) != 0 {
		t.Fatalf("rollover at until = %#v", got)
	}
	if got := store.DetectRollovers(observations, start, reset.Add(time.Hour)); len(got) != 1 {
		t.Fatalf("rollover in range = %#v", got)
	}
}

// Each rollover carries the ended window's length (from the last reading of
// that window), so stored rollovers can be grouped without the readings.
func TestDetectRolloversCarriesTheEndedWindowsPeriod(t *testing.T) {
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	month := 30 * 24 * time.Hour
	observations := []store.WeeklyObservation{
		{ObservedAt: start, Remaining: 0.4, ResetsAt: start.Add(24 * time.Hour), PeriodSeconds: int64(month / time.Second)},
		{ObservedAt: start.Add(25 * time.Hour), Remaining: 1, ResetsAt: start.Add(24*time.Hour + month), PeriodSeconds: 7 * 24 * 3600},
	}
	rollovers := store.DetectRollovers(observations, start, start.Add(60*24*time.Hour))
	if len(rollovers) != 1 || rollovers[0].PeriodSeconds != int64(month/time.Second) {
		t.Fatalf("rollovers = %#v", rollovers)
	}
}

// A new window seen a few seconds before the old reset estimate is reset-time
// jitter, not an early reset.
func TestDetectRolloversToleratesResetJitterWhenClassifying(t *testing.T) {
	reset := time.Date(2026, 11, 8, 12, 0, 3, 0, time.UTC)
	observations := []store.WeeklyObservation{
		{ObservedAt: reset.Add(-time.Hour), Remaining: 0.2, ResetsAt: reset},
		{ObservedAt: reset.Add(-2 * time.Second), Remaining: 1, ResetsAt: reset.Add(7 * 24 * time.Hour)},
		// Ten minutes early is a real early reset.
		{ObservedAt: reset.Add(7*24*time.Hour - 10*time.Minute), Remaining: 1, ResetsAt: reset.Add(14 * 24 * time.Hour)},
	}
	rollovers := store.DetectRollovers(observations, time.Time{}, reset.Add(30*24*time.Hour))
	if len(rollovers) != 2 || rollovers[0].Kind != store.RolloverScheduled || rollovers[1].Kind != store.RolloverEarly {
		t.Fatalf("rollovers = %#v", rollovers)
	}
}

// A second reading at the same instant can't end a window it was never seen in.
func TestDetectRolloversIgnoresAZeroLengthWindow(t *testing.T) {
	reset := time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)
	at := reset.Add(time.Hour)
	observations := []store.WeeklyObservation{
		{ObservedAt: reset.Add(-time.Hour), Remaining: 0.2, ResetsAt: reset},
		{ObservedAt: at, Remaining: 1, ResetsAt: reset.Add(7 * 24 * time.Hour)},
		{ObservedAt: at, Remaining: 1, ResetsAt: reset.Add(15 * 24 * time.Hour)},
	}
	rollovers := store.DetectRollovers(observations, time.Time{}, reset.Add(30*24*time.Hour))
	if len(rollovers) != 1 || !rollovers[0].WindowEndedAt.Equal(reset) {
		t.Fatalf("rollovers = %#v", rollovers)
	}
}
