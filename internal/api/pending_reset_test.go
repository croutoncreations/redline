package api

import (
	"slices"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/resetsignal"
)

func TestDashboardNotesPendingCodexReset(t *testing.T) {
	s, _, _ := firesaleFixture(t, "notify")
	if err := s.pollResetSignals(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	dash, err := s.dashboardData(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(dash.Providers) != 1 {
		t.Fatalf("providers=%+v", dash.Providers)
	}
	got := dash.Providers[0].PendingReset
	if got == nil || got.Kind != "PROMISED" || got.AnnouncementKey != "announcement:123" || got.Source != "thsottiaux" || got.Firesale {
		t.Fatalf("pending=%+v", got)
	}
	if want := s.now().Add(time.Hour).UTC(); !got.ExpectedBy.Equal(want) {
		t.Fatalf("expected_by=%v want %v", got.ExpectedBy, want)
	}
}

func TestDashboardPendingResetMarksActiveFiresale(t *testing.T) {
	s, _, _ := firesaleFixture(t, "auto")
	if err := s.pollResetSignals(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	dash, err := s.dashboardData(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got := dash.Providers[0].PendingReset; got == nil || !got.Firesale {
		t.Fatalf("pending=%+v", got)
	}
}

func TestPendingResetForSkipsUntimedOtherProvidersAndPassed(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	end, past := now.Add(time.Hour), now.Add(-time.Minute)
	announced := func(kind resetsignal.Kind, windowEnd *time.Time) *resetsignal.State {
		return &resetsignal.State{Announcement: &resetsignal.Announcement{Key: "k", Kind: kind, WindowEnd: windowEnd}}
	}
	for name, tc := range map[string]struct {
		state    *resetsignal.State
		provider string
	}{
		"monitoring off":  {nil, "codex"},
		"no announcement": {&resetsignal.State{}, "codex"},
		"no deadline":     {announced(resetsignal.KindPromised, nil), "codex"},
		"deadline passed": {announced(resetsignal.KindPromised, &past), "codex"},
		"completed":       {announced(resetsignal.KindCompleted, &end), "codex"},
		"prediction":      {announced(resetsignal.KindPrediction, &end), "codex"},
		"claude":          {announced(resetsignal.KindScheduled, &end), "claude"},
	} {
		if got := pendingResetFor(tc.state, "main", config.Provider{Provider: tc.provider}, now); got != nil {
			t.Errorf("%s: pending=%+v", name, got)
		}
	}
	scheduled := announced(resetsignal.KindScheduled, &end)
	scheduled.Announcement.Feeds = []string{"codex-reset", "resetbeacon"}
	if got := pendingResetFor(scheduled, "main", config.Provider{Provider: "Codex"}, now); got == nil || got.Kind != "SCHEDULED" || !slices.Equal(got.Feeds, scheduled.Announcement.Feeds) {
		t.Fatalf("scheduled codex: %+v", got)
	}
}

// Each provider's announcement is noted only on its own accounts, and an
// Antigravity one only on the model groups it covers.
func TestPendingResetIsScopedToProviderAndPool(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	end := now.Add(time.Hour)
	state := &resetsignal.State{Antigravity: &resetsignal.State{Announcement: &resetsignal.Announcement{
		Key: "a", Provider: resetsignal.ProviderAntigravity, Pools: []string{"gemini"}, Kind: resetsignal.KindPromised, WindowEnd: &end}}}
	for _, tc := range []struct {
		provider config.Provider
		want     bool
	}{
		{config.Provider{Provider: "antigravity", AntigravityPool: "gemini"}, true},
		{config.Provider{Provider: "antigravity", AntigravityPool: "partner"}, false},
		{config.Provider{Provider: "codex"}, false},
	} {
		if got := pendingResetFor(state, "main", tc.provider, now); (got != nil) != tc.want {
			t.Errorf("%+v: pending=%+v want %v", tc.provider, got, tc.want)
		}
	}
}

// Only accounts in this announcement's firesale are marked as running one.
func TestPendingResetFiresaleMembershipIsPerAccountAndAnnouncement(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	end := now.Add(time.Hour)
	codex := config.Provider{Provider: "codex"}
	state := &resetsignal.State{
		Announcement: &resetsignal.Announcement{Key: "k", Kind: resetsignal.KindPromised, WindowEnd: &end},
		Firesale:     resetsignal.FiresaleState{Active: true, AnnouncementKey: "k", Providers: []string{"codex-a"}},
	}
	if got := pendingResetFor(state, "codex-a", codex, now); got == nil || !got.Firesale {
		t.Fatalf("member: %+v", got)
	}
	if got := pendingResetFor(state, "codex-b", codex, now); got == nil || got.Firesale {
		t.Fatalf("non-member: %+v", got)
	}
	state.Firesale.AnnouncementKey = "older"
	if got := pendingResetFor(state, "codex-a", codex, now); got == nil || got.Firesale {
		t.Fatalf("other announcement's sale: %+v", got)
	}
}
