package api

import (
	"slices"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/decision"
)

var orderNow = time.Date(2026, 7, 16, 18, 0, 0, 0, time.UTC)

func weeklyAccount(id string, remaining float64, resetsIn time.Duration) dashboardProvider {
	return dashboardProvider{ID: id, Provider: "claude", AccountStatus: "ok", Snapshot: &decision.UsageSnapshot{
		Weekly: decision.UsageWindow{Remaining: remaining, ResetsAt: orderNow.Add(resetsIn)},
	}}
}

func assertOrder(t *testing.T, providers []dashboardProvider, want ...string) {
	t.Helper()
	orderDashboardProviders(providers, orderNow)
	got := make([]string, len(providers))
	for i, p := range providers {
		got[i] = p.ID
	}
	if !slices.Equal(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

// What is lost first is shown first: a window ending in hours leads one
// with more left that ends in days, and one ending weeks away comes later.
func TestAccountsWhoseAllowanceEndsSoonestComeFirst(t *testing.T) {
	assertOrder(t, []dashboardProvider{
		weeklyAccount("a-weeks-away", 1, 15*24*time.Hour),
		weeklyAccount("b-full-days", .96, 58*time.Hour),
		weeklyAccount("c-half-hours", .45, 6*time.Hour),
		weeklyAccount("d-half-day", .54, 19*time.Hour),
	}, "c-half-hours", "d-half-day", "b-full-days", "a-weeks-away")
}

// A credits account mirrors its promotional grant as the weekly window, so
// it is ranked by the grant's expiry; with nothing left it has nothing to lose.
func TestACreditsAccountIsRankedByItsGrantExpiry(t *testing.T) {
	credits := weeklyAccount("a-credits", .62, 2*24*time.Hour)
	credits.Snapshot.Weekly.PeriodSeconds = int64(30 * 24 * time.Hour / time.Second)
	credits.Snapshot.Credits = &decision.CreditsBalance{PromoRemaining: 62, PromoGranted: 100}
	spent := dashboardProvider{ID: "b-spent", AccountStatus: "ok", Snapshot: &decision.UsageSnapshot{
		WeeklyUnavailable: true, Credits: &decision.CreditsBalance{},
	}}
	assertOrder(t, []dashboardProvider{
		spent, weeklyAccount("c-week", .50, 3*24*time.Hour), credits,
	}, "a-credits", "c-week", "b-spent")
}

// A reset that passed since the last reading describes a week that is
// over; the account's 5-hour window is what it can lose now.
func TestAWeeklyResetAlreadyPastFallsBackToTheSession(t *testing.T) {
	past := weeklyAccount("b-past-reset", .10, -time.Hour)
	past.Snapshot.Short = &decision.UsageWindow{Remaining: .90, ResetsAt: orderNow.Add(2 * time.Hour)}
	assertOrder(t, []dashboardProvider{
		weeklyAccount("a-later", .50, 3*time.Hour), past,
	}, "b-past-reset", "a-later")
}

// An account with no snapshot and an ok status (nothing collected to rank
// by) goes with the accounts that have nothing to lose.
func TestAnAccountWithNoSnapshotHasNothingToLose(t *testing.T) {
	assertOrder(t, []dashboardProvider{
		{ID: "a-empty", AccountStatus: "ok"}, weeklyAccount("b-week", .50, 3*24*time.Hour),
	}, "b-week", "a-empty")
}

// Sources that report only a count of banked resets and their deadlines
// rank the same way as those that list each reset.
func TestLegacyBankedResetDeadlinesCount(t *testing.T) {
	legacy := weeklyAccount("b-legacy", .02, 4*24*time.Hour)
	two, expiry := 2, orderNow.Add(5*time.Hour)
	legacy.Snapshot.BankedResets, legacy.Snapshot.BankedResetsExpiries = &two, []time.Time{expiry}
	none := weeklyAccount("a-none-held", .02, 4*24*time.Hour)
	zero := 0
	none.Snapshot.BankedResets, none.Snapshot.BankedResetsExpiries = &zero, []time.Time{expiry}
	assertOrder(t, []dashboardProvider{
		none, weeklyAccount("c-week", .50, 2*24*time.Hour), legacy,
	}, "b-legacy", "c-week", "a-none-held")
}

// An account with almost nothing left has nothing to lose at its reset.
func TestNearlyUsedUpAccountsGoLast(t *testing.T) {
	assertOrder(t, []dashboardProvider{
		weeklyAccount("a-used-up", .05, 2*time.Hour),
		weeklyAccount("b-later", .60, 5*24*time.Hour),
	}, "b-later", "a-used-up")
}

// An account whose numbers cannot be trusted is what to look at first.
func TestAccountsNeedingAttentionComeBeforeHealthyOnes(t *testing.T) {
	stale := weeklyAccount("a-stale", .10, 6*24*time.Hour)
	stale.AccountStatus = "stale"
	signedOut := dashboardProvider{ID: "z-signed-out", AccountStatus: "signed_out"}
	assertOrder(t, []dashboardProvider{
		weeklyAccount("b-soon", .90, 1*time.Hour), signedOut, stale,
	}, "a-stale", "z-signed-out", "b-soon")
}

// Redline does not dispatch to a paused account, but its allowance is still
// there for a person to use, so it ranks like any other.
func TestPausedAccountsAreRankedNormally(t *testing.T) {
	paused := weeklyAccount("b-paused", .90, 12*time.Hour)
	paused.Paused = true
	assertOrder(t, []dashboardProvider{
		weeklyAccount("a-later", .50, 3*24*time.Hour), paused,
	}, "b-paused", "a-later")
}

// withResets sets banked resets the way a source reports them: the count of
// spendable resets beside each reset's details, with no aggregate deadline
// unless one is given.
func withResets(account dashboardProvider, available int, details ...decision.BankedReset) dashboardProvider {
	account.Snapshot.BankedResets = &available
	account.Snapshot.BankedResetDetails = details
	return account
}

// A banked reset that lapses unspent is lost allowance too, even on an
// account that has used up its week, and whatever is left of the window. One
// that is paused or not yet usable cannot be spent, so it does not count.
func TestABankedResetAboutToExpireRaisesTheAccount(t *testing.T) {
	expiry, later := orderNow.Add(3*time.Hour), orderNow.Add(time.Hour)
	expiring := withResets(weeklyAccount("c-reset-expiring", .02, 4*24*time.Hour), 1,
		decision.BankedReset{ID: "r1", ResetsLeft: 1, ExpiresAt: &expiry})
	paused := withResets(weeklyAccount("a-reset-paused", .02, 4*24*time.Hour), 0,
		decision.BankedReset{ID: "r2", ResetsLeft: 1, Paused: true, ExpiresAt: &expiry})
	notStarted := withResets(weeklyAccount("d-reset-not-started", .02, 4*24*time.Hour), 1,
		decision.BankedReset{ID: "r3", ResetsLeft: 1, StartsAt: &later, ExpiresAt: &expiry})
	assertOrder(t, []dashboardProvider{
		weeklyAccount("b-weekly", .70, 2*24*time.Hour), notStarted, paused, expiring,
	}, "c-reset-expiring", "b-weekly", "a-reset-paused", "d-reset-not-started")
}

// Claude counts a reset it cannot list (one with no ID) and reports its
// deadline only as the soonest expiry; that deadline still ranks the account.
func TestAnUnlistedResetsDeadlineStillCounts(t *testing.T) {
	soon, later := orderNow.Add(time.Hour), orderNow.Add(3*24*time.Hour)
	unlisted := withResets(weeklyAccount("b-unlisted", .02, 5*24*time.Hour), 2,
		decision.BankedReset{ID: "r1", ResetsLeft: 1, ExpiresAt: &later})
	unlisted.Snapshot.BankedResetsExpireAt = &soon
	assertOrder(t, []dashboardProvider{
		weeklyAccount("a-tomorrow", .50, 24*time.Hour), unlisted,
	}, "b-unlisted", "a-tomorrow")
}

// A Team seat with no weekly limit loses its 5-hour window at that reset.
func TestAnAccountWithoutAWeeklyLimitUsesItsSessionReset(t *testing.T) {
	team := dashboardProvider{ID: "b-team", AccountStatus: "ok", Snapshot: &decision.UsageSnapshot{
		WeeklyUnavailable: true,
		Short:             &decision.UsageWindow{Remaining: .95, ResetsAt: orderNow.Add(30 * time.Minute)},
	}}
	assertOrder(t, []dashboardProvider{weeklyAccount("a-week", .50, 3*24*time.Hour), team}, "b-team", "a-week")
}

// Equal deadlines keep ID order, so the list never shuffles on a tie.
func TestEqualDeadlinesKeepIDOrder(t *testing.T) {
	assertOrder(t, []dashboardProvider{
		weeklyAccount("b", .90, 3*24*time.Hour),
		weeklyAccount("a", .50, 3*24*time.Hour),
	}, "a", "b")
}
