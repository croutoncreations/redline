package decision

import (
	"strings"
	"time"
)

// The reserve is kept for the person until a period is nearly over. After
// that whatever is left is lost at the reset, so it is released.

// MinReleasedShortRemaining is the least a released 5-hour window must still
// hold to start a job: on less, the job would be cut off almost at once.
const MinReleasedShortRemaining = 0.02

// minWeeklyLeftover is the least of an ending week worth starting a job for.
const minWeeklyLeftover = 0.01

// remainingTolerance absorbs rounding in values computed as 1 - used.
const remainingTolerance = 1e-9

// ReasonShortNearlyEmpty is the WAIT reason when the reserve is released but
// the 5-hour window holds less than MinReleasedShortRemaining.
const ReasonShortNearlyEmpty = "less than 2% of the 5-hour window left"

// ReserveRelease says which reset released the 5-hour reserve. Empty while it
// is held, or when there is none.
type ReserveRelease string

const (
	ReleaseShortReset  ReserveRelease = "5h_reset"
	ReleaseWeeklyReset ReserveRelease = "weekly_reset"
)

// ReleaseLeads is how long before each reset the reserve is released. Zero
// keeps it to the end.
type ReleaseLeads struct {
	ReleaseBeforeShortReset  time.Duration
	ReleaseBeforeWeeklyReset time.Duration
}

// Reserve is the reserve in force for one 5-hour window.
type Reserve struct {
	// Effective is the fraction held back now: zero once released.
	Effective float64
	Released  ReserveRelease
}

// Dispatchable is how much of the window background work may use. Zero or
// less holds the work.
func (r Reserve) Dispatchable(remaining float64) float64 {
	if r.Released != "" && remaining < MinReleasedShortRemaining-remainingTolerance {
		return 0
	}
	return remaining - r.Effective
}

// ReserveFor is the one place that decides whether a reserve is released.
// The snapshot must carry the provider's own weekly reset, never a banked or
// announced one: those can fail to happen, and the reserve would be gone.
// short is the account's 5-hour window or a model's; modelWeeks are that
// model's own weekly pools. Guessed reset times never release anything, and
// neither does an account whose week is hidden or is really a month, where
// using more than the allowance can cost money. An empty week has nothing to
// use up, and a window whose reset has passed is an out-of-date reading.
func (l ReleaseLeads) ReserveFor(s UsageSnapshot, now time.Time, configured float64, short AllowanceWindow, modelWeeks ...AllowanceWindow) Reserve {
	held := Reserve{Effective: configured}
	week, reported := s.accountWeek()
	if configured <= 0 || !reported || week.Remaining <= 0 || week.monthly() || !short.ResetsAt.After(now) {
		return held
	}
	for _, week := range append([]AllowanceWindow{week}, modelWeeks...) {
		if l.weekEnding(week, now) {
			return Reserve{Released: ReleaseWeeklyReset}
		}
	}
	if !short.ResetInferred && within(short.ResetsAt, now, l.ReleaseBeforeShortReset) {
		return Reserve{Released: ReleaseShortReset}
	}
	return held
}

// AccountReserve is ReserveFor the account's own 5-hour window. Without a
// running one there is nothing to release.
func (l ReleaseLeads) AccountReserve(s UsageSnapshot, now time.Time, configured float64) Reserve {
	if s.Short == nil {
		return Reserve{Effective: configured}
	}
	reported, _ := s.Allowance("session")
	return l.ReserveFor(s, now, configured, AllowanceWindow{ResetsAt: s.Short.ResetsAt, ResetInferred: reported.ResetInferred})
}

func (l ReleaseLeads) weekEnding(week AllowanceWindow, now time.Time) bool {
	return !week.ResetInferred && !week.monthly() && within(week.ResetsAt, now, l.ReleaseBeforeWeeklyReset)
}

// keepsWeekRemainder names providers whose jobs go on to paid credits or
// top-ups once the plan's week runs out, with no cap Redline can set. Using up
// the last of their week could cost money, so their pace rules always apply.
func keepsWeekRemainder(provider string) bool {
	return strings.EqualFold(provider, "duet") || strings.EqualFold(provider, "muse")
}

// accountWeek is the account-wide weekly window, from Weekly itself: the copy
// in Allowances only says whether its reset time was guessed.
func (s UsageSnapshot) accountWeek() (AllowanceWindow, bool) {
	if s.WeeklyUnavailable || s.Weekly.ResetsAt.IsZero() {
		return AllowanceWindow{}, false
	}
	reported, _ := s.Allowance("weekly")
	return AllowanceWindow{Remaining: s.Weekly.Remaining, ResetsAt: s.Weekly.ResetsAt,
		PeriodDurationSeconds: s.Weekly.PeriodSeconds, ResetInferred: reported.ResetInferred}, true
}

func (w AllowanceWindow) monthly() bool {
	return UsageWindow{PeriodSeconds: w.PeriodDurationSeconds}.Monthly()
}

// within reports whether reset is still ahead and no more than lead away.
func within(reset, now time.Time, lead time.Duration) bool {
	left := reset.Sub(now)
	return left > 0 && left <= lead
}

func shortReleaseReason(lead time.Duration) string {
	return "5-hour window resets within " + shortDuration(lead) + "; reserve released"
}

func weeklyReleaseReason(lead time.Duration) string {
	return "week resets within " + shortDuration(lead) + "; using what is left"
}

// shortDuration writes 1h0m0s as 1h and 30m0s as 30m.
func shortDuration(d time.Duration) string {
	text := d.String()
	if strings.HasSuffix(text, "m0s") {
		text = strings.TrimSuffix(text, "0s")
	}
	if strings.HasSuffix(text, "h0m") {
		text = strings.TrimSuffix(text, "0m")
	}
	return text
}
