package api

import (
	"sort"
	"time"

	"github.com/croutoncreations/redline/internal/decision"
)

// meaningfulRemaining is the share of a window an account must have left for
// its reset to count as allowance about to be lost.
const meaningfulRemaining = 0.10

// orderDashboardProviders puts accounts in the order to look at them, which
// every client keeps (see providers[] in docs/api.md): accounts whose numbers
// cannot be trusted first, in ID order; then accounts with something to lose,
// soonest deadline first; then accounts with nothing to lose. Deadlines are
// fixed times, so the order changes only when one passes or an account
// crosses meaningfulRemaining. Paused accounts are not treated differently:
// their allowance can still be used by hand.
func orderDashboardProviders(providers []dashboardProvider, now time.Time) {
	type ranked struct {
		tier     int
		deadline time.Time
		item     dashboardProvider
	}
	rows := make([]ranked, len(providers))
	for i, item := range providers {
		rows[i] = ranked{tier: 2, item: item}
		if item.AccountStatus != "ok" {
			rows[i].tier = 0
		} else if deadline, ok := lossDeadline(item, now); ok {
			rows[i].tier, rows[i].deadline = 1, deadline
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.tier != b.tier {
			return a.tier < b.tier
		}
		if !a.deadline.Equal(b.deadline) {
			return a.deadline.Before(b.deadline)
		}
		return a.item.ID < b.item.ID
	})
	for i, row := range rows {
		providers[i] = row.item
	}
}

// lossDeadline is when an account next loses allowance it has not used: its
// window resetting with a meaningful share left, or a banked reset expiring
// unspent. False when it has nothing to lose.
func lossDeadline(item dashboardProvider, now time.Time) (time.Time, bool) {
	if item.Snapshot == nil {
		return time.Time{}, false
	}
	var soonest time.Time
	consider := func(at time.Time) {
		if at.After(now) && (soonest.IsZero() || at.Before(soonest)) {
			soonest = at
		}
	}
	if window, ok := pacedWindow(*item.Snapshot, now); ok && window.Remaining >= meaningfulRemaining {
		consider(window.ResetsAt)
	}
	for _, expiry := range resetExpiries(*item.Snapshot, now) {
		consider(expiry)
	}
	return soonest, !soonest.IsZero()
}

// pacedWindow is the allowance an account is paced against: the weekly (or
// monthly, or credit-grant) window, or the 5-hour window when the source
// reports no weekly limit. A window whose reset has passed since the last
// reading is skipped: its numbers describe a period that is over.
func pacedWindow(snapshot decision.UsageSnapshot, now time.Time) (decision.UsageWindow, bool) {
	current := func(w decision.UsageWindow) bool { return w.ResetsAt.After(now) }
	if !snapshot.WeeklyUnavailable {
		if current(snapshot.Weekly) {
			return snapshot.Weekly, true
		}
		if weekly, ok := snapshot.Allowance("weekly"); ok && weekly.ResetsAt.After(now) {
			return decision.UsageWindow{Remaining: weekly.Remaining, ResetsAt: weekly.ResetsAt}, true
		}
	}
	if snapshot.Short != nil && current(*snapshot.Short) {
		return *snapshot.Short, true
	}
	return decision.UsageWindow{}, false
}

// resetExpiries are the deadlines of banked resets the account can spend.
// The per-reset details are used where given, skipping resets that are
// paused or not yet usable. The source's own soonest spendable deadline is
// always included as well: a source can count a reset it could not list
// (Claude omits one with no ID from the details), and that deadline must not
// be lost.
func resetExpiries(snapshot decision.UsageSnapshot, now time.Time) []time.Time {
	if snapshot.BankedResets == nil || *snapshot.BankedResets <= 0 {
		return nil
	}
	var expiries []time.Time
	if snapshot.BankedResetsExpireAt != nil {
		expiries = append(expiries, *snapshot.BankedResetsExpireAt)
	}
	if len(snapshot.BankedResetDetails) > 0 {
		for _, reset := range snapshot.BankedResetDetails {
			if reset.Spendable(now) && reset.ExpiresAt != nil {
				expiries = append(expiries, *reset.ExpiresAt)
			}
		}
		return expiries
	}
	return append(expiries, snapshot.BankedResetsExpiries...)
}
