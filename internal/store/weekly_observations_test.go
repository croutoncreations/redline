package store_test

import (
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/decision"
)

func TestOldestSnapshotTimeIsTheFirstObservation(t *testing.T) {
	db := openTaskDB(t)
	if oldest, err := db.OldestSnapshotTime(t.Context()); err != nil || !oldest.IsZero() {
		t.Fatalf("empty oldest = %v, %v", oldest, err)
	}
	at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	for _, observed := range []time.Time{at.Add(time.Hour), at} {
		if err := db.SaveSnapshot(t.Context(), decision.UsageSnapshot{Provider: "claude", Account: "claude-main", Source: "native",
			ObservedAt: observed, Weekly: decision.UsageWindow{Remaining: 0.5, ResetsAt: at.Add(24 * time.Hour)}}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if oldest, err := db.OldestSnapshotTime(t.Context()); err != nil || !oldest.Equal(at) {
		t.Fatalf("oldest = %v, %v", oldest, err)
	}
}

func TestWeeklyObservationsCarryTheAccountWindowPeriod(t *testing.T) {
	db := openTaskDB(t)
	at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	monthSeconds := int64(31 * 24 * 3600)
	for _, snapshot := range []decision.UsageSnapshot{
		{Provider: "cursor", Account: "cursor-main", Source: "native", ObservedAt: at,
			Weekly: decision.UsageWindow{Remaining: 0.8, ResetsAt: at.Add(10 * 24 * time.Hour), PeriodSeconds: monthSeconds}},
		{Provider: "claude", Account: "claude-main", Source: "native", ObservedAt: at,
			Weekly: decision.UsageWindow{Remaining: 0.5, ResetsAt: at.Add(2 * 24 * time.Hour)}},
	} {
		if err := db.SaveSnapshot(t.Context(), snapshot, nil); err != nil {
			t.Fatal(err)
		}
	}
	monthly, err := db.ListWeeklyObservations(t.Context(), "cursor-main", "cursor", at.Add(-time.Hour), at.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(monthly) != 1 || monthly[0].PeriodSeconds != monthSeconds || monthly[0].Remaining != 0.8 {
		t.Fatalf("monthly = %#v", monthly)
	}
	weekly, err := db.ListWeeklyObservations(t.Context(), "claude-main", "claude", at.Add(-time.Hour), at.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(weekly) != 1 || weekly[0].PeriodSeconds != decision.WeekSeconds {
		t.Fatalf("weekly = %#v", weekly)
	}
}
