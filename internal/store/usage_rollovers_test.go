package store_test

import (
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/store"
)

// The weekly-reading query is answered from covering indexes, so a long
// history is read from two small indexes instead of every snapshot row.
func TestWeeklyObservationsUseCoveringIndexes(t *testing.T) {
	db := openTaskDB(t)
	plan, err := db.ExplainWeeklyObservations(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(plan, "\n")
	if !strings.Contains(joined, "COVERING INDEX idx_usage_snapshots_weekly_readings") ||
		!strings.Contains(joined, "COVERING INDEX idx_allowance_windows_snapshot_period") ||
		strings.Contains(joined, "TEMP B-TREE") {
		t.Fatalf("plan = %q", plan)
	}
}

func saveReading(t *testing.T, db *store.DB, account string, at time.Time, remaining float64, reset time.Time) {
	t.Helper()
	if err := db.SaveSnapshot(t.Context(), decision.UsageSnapshot{Provider: "claude", Account: account, Source: "native",
		ObservedAt: at, Weekly: decision.UsageWindow{Remaining: remaining, ResetsAt: reset}}, nil); err != nil {
		t.Fatal(err)
	}
}

// Completed windows are kept in a summary table that is brought up to date
// from new readings only, and matches a rebuild from every reading.
func TestRolloversAreSummarisedIncrementallyAndMatchARebuild(t *testing.T) {
	db := openTaskDB(t)
	ctx := t.Context()
	week := 7 * 24 * time.Hour
	first := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	saveReading(t, db, "claude-main", first.Add(-2*time.Hour), 0.4, first)
	saveReading(t, db, "claude-main", first.Add(5*time.Minute), 1, first.Add(week))
	saveReading(t, db, "claude-other", first.Add(-time.Hour), 0.9, first)

	if _, err := db.RefreshRollovers(ctx, "claude-main", "claude"); err != nil {
		t.Fatal(err)
	}
	stored, err := db.ListRollovers(ctx, "claude-main", "claude")
	if err != nil {
		t.Fatal(err)
	}
	if len(stored) != 1 || stored[0].FinalRemaining != 0.4 || !stored[0].WindowEndedAt.Equal(first) ||
		stored[0].PeriodSeconds != int64(week/time.Second) || stored[0].Kind != store.RolloverScheduled {
		t.Fatalf("stored = %#v", stored)
	}

	// Later readings: another scheduled reset, then an early one. Only the
	// new readings are read.
	second := first.Add(week)
	saveReading(t, db, "claude-main", second.Add(-time.Hour), 0.25, second)
	saveReading(t, db, "claude-main", second.Add(10*time.Minute), 1, second.Add(week))
	saveReading(t, db, "claude-main", second.Add(2*24*time.Hour), 0.6, second.Add(week))
	early := second.Add(3 * 24 * time.Hour)
	saveReading(t, db, "claude-main", early, 1, early.Add(week))
	read, err := db.RefreshRollovers(ctx, "claude-main", "claude")
	if err != nil {
		t.Fatal(err)
	}
	if read != 4 {
		t.Fatalf("refresh read %d readings, want the 4 new ones", read)
	}
	incremental, _ := db.ListRollovers(ctx, "claude-main", "claude")
	if len(incremental) != 3 || incremental[1].FinalRemaining != 0.25 || incremental[2].Kind != store.RolloverEarly ||
		incremental[2].FinalRemaining != 0.6 || !incremental[2].NewWindowObservedAt.Equal(early) {
		t.Fatalf("incremental = %#v", incremental)
	}

	// A second refresh with nothing new reads nothing.
	if read, err := db.RefreshRollovers(ctx, "claude-main", "claude"); err != nil || read != 0 {
		t.Fatalf("idle refresh read %d, %v", read, err)
	}

	if err := db.RebuildRollovers(ctx, "claude-main", "claude"); err != nil {
		t.Fatal(err)
	}
	rebuilt, _ := db.ListRollovers(ctx, "claude-main", "claude")
	if len(rebuilt) != len(incremental) {
		t.Fatalf("rebuilt %d, incremental %d", len(rebuilt), len(incremental))
	}
	for i := range rebuilt {
		if rebuilt[i] != incremental[i] {
			t.Fatalf("rollover %d: rebuilt %#v, incremental %#v", i, rebuilt[i], incremental[i])
		}
	}
	if other, _ := db.ListRollovers(ctx, "claude-other", "claude"); len(other) != 0 {
		t.Fatalf("other account = %#v", other)
	}
}

// A reading that arrives late, older than the last one summarised (a
// restored backup, a slow source), can change which windows rolled over, so
// the account is rebuilt rather than patched.
func TestALateReadingRebuildsTheAccountsRollovers(t *testing.T) {
	db := openTaskDB(t)
	ctx := t.Context()
	week := 7 * 24 * time.Hour
	reset := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	saveReading(t, db, "claude-main", reset.Add(-48*time.Hour), 0.7, reset)
	saveReading(t, db, "claude-main", reset.Add(time.Hour), 1, reset.Add(week))
	if _, err := db.RefreshRollovers(ctx, "claude-main", "claude"); err != nil {
		t.Fatal(err)
	}
	// A reading taken just before the reset is saved only now.
	saveReading(t, db, "claude-main", reset.Add(-10*time.Minute), 0.2, reset)
	if _, err := db.RefreshRollovers(ctx, "claude-main", "claude"); err != nil {
		t.Fatal(err)
	}
	stored, _ := db.ListRollovers(ctx, "claude-main", "claude")
	if len(stored) != 1 || stored[0].FinalRemaining != 0.2 {
		t.Fatalf("stored = %#v", stored)
	}
}

// A reading later marked stale by its source no longer counts, so the
// account's summary is rebuilt on the next refresh.
func TestAReadingMarkedStaleRebuildsTheAccountsRollovers(t *testing.T) {
	db := openTaskDB(t)
	ctx := t.Context()
	week := 7 * 24 * time.Hour
	reset := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	saveReading(t, db, "claude-main", reset.Add(-48*time.Hour), 0.7, reset)
	saveReading(t, db, "claude-main", reset.Add(-10*time.Minute), 0.2, reset)
	saveReading(t, db, "claude-main", reset.Add(time.Hour), 1, reset.Add(week))
	if _, err := db.RefreshRollovers(ctx, "claude-main", "claude"); err != nil {
		t.Fatal(err)
	}
	// The same observation saved again, now known to be stale.
	if err := db.SaveSnapshot(ctx, decision.UsageSnapshot{Provider: "claude", Account: "claude-main", Source: "native",
		ObservedAt: reset.Add(-10 * time.Minute), SourceStale: true,
		Weekly: decision.UsageWindow{Remaining: 0.2, ResetsAt: reset}}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := db.RefreshRollovers(ctx, "claude-main", "claude"); err != nil {
		t.Fatal(err)
	}
	stored, _ := db.ListRollovers(ctx, "claude-main", "claude")
	if len(stored) != 1 || stored[0].FinalRemaining != 0.7 {
		t.Fatalf("stored = %#v", stored)
	}
}

// The incremental read starts at the last summarised snapshot id, so its
// cost is the readings saved since, not the account's whole history.
func TestNewRolloverReadingsWalkTheRowid(t *testing.T) {
	db := openTaskDB(t)
	plan, err := db.ExplainNewRolloverReadings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan) == 0 || !strings.Contains(plan[0], "INTEGER PRIMARY KEY (rowid>? AND rowid<?)") {
		t.Fatalf("plan = %q", plan)
	}
}

// Usage recorded before accounts existed and adopted later keeps its old,
// low snapshot ids; adopting it must make the next refresh rebuild the
// account so those windows are summarised.
func TestAdoptedLegacyUsageIsSummarised(t *testing.T) {
	db := openTaskDB(t)
	ctx := t.Context()
	week := 7 * 24 * time.Hour
	old := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	saveReading(t, db, "", old.Add(-time.Hour), 0.3, old)
	saveReading(t, db, "", old.Add(time.Hour), 1, old.Add(week))
	recent := old.Add(3 * week)
	saveReading(t, db, "claude-main", recent.Add(-time.Hour), 0.6, recent)
	saveReading(t, db, "claude-main", recent.Add(time.Hour), 1, recent.Add(week))
	if _, err := db.RefreshRollovers(ctx, "claude-main", "claude"); err != nil {
		t.Fatal(err)
	}
	if adopted, err := db.AdoptLegacyUsage(ctx, map[string][]string{"claude": {"claude-main"}}); err != nil || adopted == 0 {
		t.Fatalf("adopted %d, %v", adopted, err)
	}
	if _, err := db.RefreshRollovers(ctx, "claude-main", "claude"); err != nil {
		t.Fatal(err)
	}
	stored, _ := db.ListRollovers(ctx, "claude-main", "claude")
	if len(stored) < 2 || stored[0].FinalRemaining != 0.3 {
		t.Fatalf("stored = %#v", stored)
	}
}

// An account that stops reporting must not make every later refresh walk
// all the snapshots other accounts saved since its last reading.
func TestAnIdleAccountsCursorKeepsUp(t *testing.T) {
	db := openTaskDB(t)
	ctx := t.Context()
	at := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	saveReading(t, db, "claude-idle", at, 0.5, at.Add(24*time.Hour))
	if _, err := db.RefreshRollovers(ctx, "claude-idle", "claude"); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 5; i++ {
		saveReading(t, db, "claude-busy", at.Add(time.Duration(i)*time.Minute), 0.5, at.Add(24*time.Hour))
	}
	if _, err := db.RefreshRollovers(ctx, "claude-idle", "claude"); err != nil {
		t.Fatal(err)
	}
	scanned, err := db.RolloverRowsToScan(ctx, "claude-idle", "claude")
	if err != nil || scanned != 0 {
		t.Fatalf("rows left to scan after an idle refresh = %d, %v", scanned, err)
	}
}

// A source that keeps re-reporting a reading already marked stale must not
// force a rebuild on every poll.
func TestReSavingAnAlreadyStaleReadingDoesNotRebuild(t *testing.T) {
	db := openTaskDB(t)
	ctx := t.Context()
	reset := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	stale := decision.UsageSnapshot{Provider: "claude", Account: "claude-main", Source: "native",
		ObservedAt: reset.Add(-time.Hour), SourceStale: true, Weekly: decision.UsageWindow{Remaining: 0.2, ResetsAt: reset}}
	saveReading(t, db, "claude-main", reset.Add(-2*time.Hour), 0.5, reset)
	if err := db.SaveSnapshot(ctx, stale, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := db.RefreshRollovers(ctx, "claude-main", "claude"); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveSnapshot(ctx, stale, nil); err != nil {
		t.Fatal(err)
	}
	if read, err := db.RefreshRollovers(ctx, "claude-main", "claude"); err != nil || read != 0 {
		t.Fatalf("refresh after re-saving a stale reading read %d, %v", read, err)
	}
}

// Two readings with the same timestamp (from different sources) can disagree
// about the reset. The first transition is a real window ending and is kept;
// the second would be a window observed for no time at all, so it is not one.
func TestTransitionsSharingAnObservationTimeKeepOnlyTheRealWindow(t *testing.T) {
	db := openTaskDB(t)
	ctx := t.Context()
	week := 7 * 24 * time.Hour
	reset := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	saveReading(t, db, "claude-main", reset.Add(-time.Hour), 0.3, reset)
	at := reset.Add(time.Hour)
	for _, source := range []string{"native", "openusage"} {
		next := reset.Add(week)
		if source == "openusage" {
			next = reset.Add(2*week + 24*time.Hour) // an early reset of that window
		}
		if err := db.SaveSnapshot(ctx, decision.UsageSnapshot{Provider: "claude", Account: "claude-main", Source: source,
			ObservedAt: at, Weekly: decision.UsageWindow{Remaining: 1, ResetsAt: next}}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.RefreshRollovers(ctx, "claude-main", "claude"); err != nil {
		t.Fatal(err)
	}
	stored, err := db.ListRollovers(ctx, "claude-main", "claude")
	if err != nil || len(stored) != 1 || !stored[0].WindowEndedAt.Equal(reset) || stored[0].FinalRemaining != 0.3 {
		t.Fatalf("stored = %#v, %v", stored, err)
	}
}

// The oldest-snapshot lookup reads one index entry, not the table.
func TestOldestSnapshotTimeUsesAnIndex(t *testing.T) {
	db := openTaskDB(t)
	plan, err := db.ExplainOldestSnapshotTime(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if joined := strings.Join(plan, "\n"); !strings.Contains(joined, "idx_usage_snapshots_observed_at") {
		t.Fatalf("plan = %q", plan)
	}
}

// Migration 46 empties the derived summary so it is rebuilt with the
// current detection rules.
func TestMigration46RebuildsTheRolloverSummary(t *testing.T) {
	path := t.TempDir() + "/redline.db"
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	reset := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	saveReading(t, db, "claude-main", reset.Add(-time.Hour), 0.3, reset)
	saveReading(t, db, "claude-main", reset.Add(time.Hour), 1, reset.Add(7*24*time.Hour))
	if _, err := db.RefreshRollovers(t.Context(), "claude-main", "claude"); err != nil {
		t.Fatal(err)
	}
	if err := db.ForgetMigration(t.Context(), 46); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if db, err = store.Open(path); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if left, err := db.RolloverRowsToScan(t.Context(), "claude-main", "claude"); err != nil || left != 2 {
		t.Fatalf("after migration 46 the next refresh scans %d rows, %v; want a rebuild from every reading", left, err)
	}
	if read, err := db.RefreshRollovers(t.Context(), "claude-main", "claude"); err != nil || read != 2 {
		t.Fatalf("refresh read %d, %v", read, err)
	}
}

// A same-instant reading that detection skips must not become the reading
// the next refresh pairs with, or the incremental summary would differ from
// a rebuild.
func TestASkippedSameInstantReadingIsNotTheCursorsPartner(t *testing.T) {
	for _, next := range []string{"first", "second"} {
		t.Run(next, func(t *testing.T) { skippedSameInstant(t, next) })
	}
}

func skippedSameInstant(t *testing.T, next string) {
	db := openTaskDB(t)
	ctx := t.Context()
	week := 7 * 24 * time.Hour
	reset := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	saveReading(t, db, "claude-main", reset.Add(-time.Hour), 0.3, reset)
	at := reset.Add(time.Hour)
	saveReading(t, db, "claude-main", at, 1, reset.Add(week))
	if err := db.SaveSnapshot(ctx, decision.UsageSnapshot{Provider: "claude", Account: "claude-main", Source: "openusage",
		ObservedAt: at, Weekly: decision.UsageWindow{Remaining: 1, ResetsAt: reset.Add(3 * week)}}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := db.RefreshRollovers(ctx, "claude-main", "claude"); err != nil {
		t.Fatal(err)
	}
	// Either source can be right; check both follow-ups match a rebuild.
	if next == "first" {
		saveReading(t, db, "claude-main", reset.Add(week-time.Hour), 0.4, reset.Add(week))
		saveReading(t, db, "claude-main", reset.Add(week+time.Hour), 1, reset.Add(2*week))
	} else {
		saveReading(t, db, "claude-main", reset.Add(2*time.Hour), 0.9, reset.Add(3*week))
	}
	if _, err := db.RefreshRollovers(ctx, "claude-main", "claude"); err != nil {
		t.Fatal(err)
	}
	incremental, _ := db.ListRollovers(ctx, "claude-main", "claude")
	if err := db.RebuildRollovers(ctx, "claude-main", "claude"); err != nil {
		t.Fatal(err)
	}
	rebuilt, _ := db.ListRollovers(ctx, "claude-main", "claude")
	if len(incremental) != len(rebuilt) {
		t.Fatalf("incremental = %#v\nrebuilt = %#v", incremental, rebuilt)
	}
	for index := range rebuilt {
		if incremental[index] != rebuilt[index] {
			t.Fatalf("incremental[%d] = %#v, rebuilt %#v", index, incremental[index], rebuilt[index])
		}
	}
}
