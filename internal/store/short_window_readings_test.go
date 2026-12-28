package store_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/store/storetest"
)

// One account's readings in range, oldest first; readings without a 5-hour
// window, marked stale, outside the range, or another account's are left out.
func TestListShortWindowReadings(t *testing.T) {
	db, err := storetest.Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	base := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	snapshot := func(account string, at time.Duration, short *decision.UsageWindow, stale bool) decision.UsageSnapshot {
		observed := base.Add(at)
		return decision.UsageSnapshot{Provider: "antigravity", Account: account, ObservedAt: observed, Source: "native",
			Weekly: decision.UsageWindow{Remaining: .8, ResetsAt: base.Add(72 * time.Hour)}, Short: short, SourceStale: stale}
	}
	window := func(remaining float64) *decision.UsageWindow {
		return &decision.UsageWindow{Remaining: remaining, ResetsAt: base.Add(5 * time.Hour)}
	}
	for _, s := range []decision.UsageSnapshot{
		snapshot("agy-gemini", 2*time.Hour, window(.2), false),
		snapshot("agy-gemini", time.Hour, window(.5), false),
		snapshot("agy-gemini", 3*time.Hour, nil, false),
		snapshot("agy-gemini", 4*time.Hour, window(.1), true),
		snapshot("agy-gemini", 30*time.Hour, window(0), false),
		snapshot("agy-partner", time.Hour, window(0), false),
	} {
		if err := db.SaveSnapshot(ctx, s, nil); err != nil {
			t.Fatal(err)
		}
	}
	got, err := db.ListShortWindowReadings(ctx, "agy-gemini", "antigravity", base, base.Add(24*time.Hour))
	if err != nil || len(got) != 2 || got[0].Remaining != .5 || got[1].Remaining != .2 ||
		!got[0].ResetsAt.Equal(base.Add(5*time.Hour)) || !got[0].ObservedAt.Equal(base.Add(time.Hour)) {
		t.Fatalf("readings = %#v err = %v", got, err)
	}
	if _, err := db.ListShortWindowReadings(ctx, "agy-gemini", "antigravity", base, base); err == nil {
		t.Fatal("empty range accepted")
	}
}
