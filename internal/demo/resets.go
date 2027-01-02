package demo

import (
	"context"
	"time"

	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/resetsignal"
)

// seedResets records synthetic announcements and banked resets, in every state
// the Resets page shows. The posts and links are made up.
func seedResets(ctx context.Context, env *Environment, now time.Time) error {
	day := 24 * time.Hour
	announce := func(id string, kind resetsignal.Kind, quote, source string, published time.Time, due *time.Time) resetsignal.Announcement {
		return resetsignal.Announcement{Key: "announcement:" + id, Kind: kind, Quote: quote, QuoteSource: source, QuoteFeed: "sample-tracker",
			URL: "https://example.com/posts/" + id, Account: "sample_author", PublishedAt: &published, WindowEnd: due,
			Feeds: []string{"sample-tracker"}, AttributionURLs: "https://example.com/"}
	}
	due, missed, kept := now.Add(3*time.Hour), now.Add(-19*day), now.Add(-4*day)
	seen := []struct {
		a  resetsignal.Announcement
		at time.Time
	}{
		{announce("104", resetsignal.KindPromised, "We’re resetting Codex limits for everyone this afternoon. Should be done within a few hours.", "original_post", now.Add(-2*time.Hour), &due), now.Add(-110 * time.Minute)},
		{announce("103", resetsignal.KindPromised, "Limits will be reset for all plans later today.", "original_post", now.Add(-4*day-3*time.Hour), &kept), now.Add(-4*day - 3*time.Hour)},
		{announce("103", resetsignal.KindCompleted, "Limits have been reset for all plans.", "original_post", now.Add(-4*day-3*time.Hour), nil), now.Add(-4 * day)},
		{announce("101", resetsignal.KindPromised, "Reset expected by the end of the day.", "tracker_summary", now.Add(-20*day), &missed), now.Add(-20 * day)},
	}
	withdrawn := announce("102", resetsignal.KindPromised, "A Gemini limit reset is on the way.", "original_post", now.Add(-13*day), nil)
	withdrawn.Provider, withdrawn.Pools = resetsignal.ProviderAntigravity, []string{resetsignal.PoolGemini}
	seen = append(seen, struct {
		a  resetsignal.Announcement
		at time.Time
	}{withdrawn, now.Add(-13 * day)})
	for _, entry := range seen {
		if _, err := env.Database.ObserveResetAnnouncement(ctx, entry.a, entry.at); err != nil {
			return err
		}
	}
	if err := env.Database.MarkResetWithdrawn(ctx, withdrawn.Key, now.Add(-12*day)); err != nil {
		return err
	}

	usable := true
	bank := func(account, id, kind string, expires time.Time) decision.BankedReset {
		return decision.BankedReset{ID: id, Kind: kind, ExpiresAt: &expires, Clears: []string{"five_hour", "weekly"}, UsableNow: &usable, ResetsLeft: 1, Claimable: account == "claude-main"}
	}
	for account, readings := range map[string][]struct {
		at     time.Time
		resets []decision.BankedReset
	}{
		"claude-main": {
			{now.Add(-9 * day), []decision.BankedReset{bank("claude-main", "demo-used", "full", now.Add(20*day))}},
			{now.Add(-8 * day), nil},
			{now, []decision.BankedReset{bank("claude-main", "demo-full", "full", now.Add(29*time.Hour))}},
		},
		"codex-main": {
			{now.Add(-10 * day), []decision.BankedReset{bank("codex-main", "demo-lapsed", "", now.Add(-9*day))}},
			{now.Add(-8 * day), nil},
			{now, []decision.BankedReset{bank("codex-main", "demo-a", "", now.Add(8*day)), bank("codex-main", "demo-b", "", now.Add(19*day))}},
		},
	} {
		for _, reading := range readings {
			snapshot := env.Snapshots[account]
			snapshot.Account, snapshot.ObservedAt = account, reading.at
			snapshot.ApplyBankedResets(&decision.BankedResets{Available: len(reading.resets), Details: reading.resets})
			if reading.at.Equal(now) {
				env.Snapshots[account] = snapshot // The caller saves the current reading.
				continue
			}
			if err := env.Database.SaveSnapshot(ctx, snapshot, nil); err != nil {
				return err
			}
		}
	}
	return nil
}
