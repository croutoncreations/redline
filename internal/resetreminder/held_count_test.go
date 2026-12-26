package resetreminder_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/resetreminder"
	"github.com/croutoncreations/redline/internal/store"
)

// A provider's count leaves out paused and not-yet-started resets while still
// listing them, so holding one must not make the itemized list look outdated.
func TestCheckerKeepsItemizedDeadlinesBesideHeldResets(t *testing.T) {
	now := time.Date(2026, 10, 22, 12, 0, 0, 0, time.UTC)
	soon, later, starts := now.Add(30*time.Minute), now.Add(12*time.Hour), now.Add(time.Hour)
	for name, held := range map[string]decision.BankedReset{
		"paused":      {ID: "held", ExpiresAt: &later, ResetsLeft: 1, Paused: true},
		"not started": {ID: "held", ExpiresAt: &later, ResetsLeft: 1, StartsAt: &starts},
	} {
		for _, mode := range []string{"notify", "redeem"} {
			t.Run(name+"/"+mode, func(t *testing.T) {
				db, err := store.Open(filepath.Join(t.TempDir(), "notices.db"))
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				n := &resetNotifier{}
				r := resetreminder.Checker{Enabled: true, Store: db, Notifier: n,
					AutoRedeems: func(reset decision.BankedReset) bool { return reset.ID == "soon" || reset.ID == "later" }}
				p := config.Provider{Provider: "claude", BankedResets: config.BankedResets{OnExpiry: mode, RemindBefore: []string{}}}
				count := 2
				snapshot := decision.UsageSnapshot{ObservedAt: now, BankedResets: &count, BankedResetsExpireAt: &soon,
					BankedResetDetails: []decision.BankedReset{
						{ID: "soon", ExpiresAt: &soon, ResetsLeft: 1},
						{ID: "later", ExpiresAt: &later, ResetsLeft: 1},
						held,
					}}
				if err := r.Check(t.Context(), "claude-main", p, snapshot, now); err != nil {
					t.Fatal(err)
				}
				if mode == "redeem" {
					if len(n.events) != 0 {
						t.Fatalf("automatic redemption handles this reset, events=%+v", n.events)
					}
					return
				}
				if len(n.events) != 1 || n.events[0].Data["reset_id"] != "soon" || n.events[0].Data["count"] != "1" {
					t.Fatalf("events=%+v", n.events)
				}
			})
		}
	}
}

// A cached report can be counted after the snapshot was observed. A reset
// that started in between is in the count, so the itemized list still matches.
func TestCheckerJudgesHeldResetsWhenTheReportWasCounted(t *testing.T) {
	now := time.Date(2026, 10, 22, 12, 0, 0, 0, time.UTC)
	observed, started := now.Add(-time.Hour), now.Add(-30*time.Minute)
	soon, later := now.Add(30*time.Minute), now.Add(12*time.Hour)
	db, err := store.Open(filepath.Join(t.TempDir(), "notices.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	n := &resetNotifier{}
	r := resetreminder.Checker{Enabled: true, Store: db, Notifier: n}
	p := config.Provider{Provider: "claude", BankedResets: config.BankedResets{OnExpiry: "notify", RemindBefore: []string{}}}
	snapshot := decision.UsageSnapshot{ObservedAt: observed}
	snapshot.ApplyBankedResets(&decision.BankedResets{Available: 2, NextExpiresAt: &soon, ObservedAt: now,
		Details: []decision.BankedReset{
			{ID: "soon", ExpiresAt: &soon, ResetsLeft: 1},
			{ID: "later", ExpiresAt: &later, ResetsLeft: 1, StartsAt: &started},
		}})
	if got := snapshot.BankedResetsCountedAt(); !got.Equal(now) {
		t.Fatalf("BankedResetsCountedAt = %v, want %v", got, now)
	}
	if err := r.Check(t.Context(), "claude-main", p, snapshot, now); err != nil {
		t.Fatal(err)
	}
	if len(n.events) != 1 || n.events[0].Data["reset_id"] != "soon" || n.events[0].Data["count"] != "1" {
		t.Fatalf("events=%+v", n.events)
	}
}
