// Package efficiency reports how much paid allowance each account used, how
// much expired unused at reset, and how much Redline jobs put to work, from
// stored usage readings and run-scoped token evidence.
package efficiency

import (
	"math"
	"sort"
	"time"

	"github.com/croutoncreations/redline/internal/capacity"
	"github.com/croutoncreations/redline/internal/launchmetrics"
	"github.com/croutoncreations/redline/internal/store"
)

type Range string

// The numbered ranges count the account's own windows back from now: 4 and
// 12 weeks for a weekly account, 4 and 12 months for a monthly one (Cursor).
const (
	RangeLast Range = "last"
	Range4    Range = "4"
	Range12   Range = "12"
	RangeAll  Range = "all"
)

// ParseRange accepts the API's range names; empty means RangeLast.
func ParseRange(value string) (Range, bool) {
	switch Range(value) {
	case "", RangeLast:
		return RangeLast, true
	case Range4, Range12, RangeAll:
		return Range(value), true
	}
	return "", false
}

// Since is the earliest window end a range includes for an account whose
// windows are `monthly` or weekly, or zero for no bound. "last" has no time
// bound: it is each account's latest window.
func (r Range) Since(now time.Time, monthly bool) time.Time {
	count := map[Range]int{Range4: 4, Range12: 12}[r]
	switch {
	case count == 0:
		return time.Time{}
	case monthly:
		return monthsAgo(now, count)
	}
	return now.AddDate(0, 0, -7*count)
}

// monthsAgo steps back whole calendar months, clamping to the target month's
// last day; time.AddDate would overflow (Aug 31 - 4 months = May 1).
func monthsAgo(now time.Time, count int) time.Time {
	first := time.Date(now.Year(), now.Month(), 1, now.Hour(), now.Minute(), now.Second(), now.Nanosecond(), now.Location()).AddDate(0, -count, 0)
	last := first.AddDate(0, 1, -1).Day()
	return time.Date(first.Year(), first.Month(), min(now.Day(), last), now.Hour(), now.Minute(), now.Second(), now.Nanosecond(), now.Location())
}

// Earliest is the earliest window end the range includes for any account:
// what a caller must read from.
func (r Range) Earliest(now time.Time) time.Time {
	return r.Since(now, true)
}

type Period string

const (
	PeriodWeekly  Period = "weekly"
	PeriodMonthly Period = "monthly"
)

// monthlyAbove separates the groups: account windows longer than this (a
// billing month) are reported apart from weekly ones, never summed with them.
const monthlyAbove = 8 * 24 * time.Hour

// Account is one provider account's input: its stored account-window
// readings, oldest first, covering the report range plus one period before.
type Account struct {
	ID           string
	Label        string
	Provider     string
	Observations []store.WeeklyObservation
	// Rollovers, when set, are the account's ended windows from the store's
	// summary table, oldest first; Observations then only need to cover the
	// last window (for its curve). When nil they are detected from
	// Observations.
	Rollovers []store.Rollover
	// Runs are the account's completed Redline runs with their run-scoped
	// token evidence.
	Runs []Run
	// Capacity is the calibrated allowance of one window in accounting
	// units, or nil when it is unknown. Without it the Redline share is
	// unknown (nil), never zero.
	Capacity *capacity.AccountingEstimate
}

type Run struct {
	ID           string
	CompletedAt  time.Time
	Observations []capacity.TokenObservation
}

type Input struct {
	Now          time.Time
	Range        Range
	ExcludeEarly bool
	Accounts     []Account
}

type Window struct {
	StartedAt time.Time                  `json:"started_at"`
	EndedAt   time.Time                  `json:"ended_at"`
	Kind      launchmetrics.RolloverKind `json:"kind"`
	Used      float64                    `json:"used"`
	Lost      float64                    `json:"lost"`
	// Redline is the fraction of this window's allowance that Redline runs
	// used, capped at Used; nil when it cannot be priced.
	Redline     *float64 `json:"redline"`
	RedlineRuns int      `json:"redline_runs"`
	// Curve is set only on an account's last window: cumulative used and
	// Redline fractions through the window, oldest first.
	Curve []CurvePoint `json:"curve,omitempty"`
	// resetsAt identifies the window's readings; runShares are each run's
	// priced share, kept for the curve.
	resetsAt  time.Time
	runShares []runShare
}

type CurvePoint struct {
	At      time.Time `json:"at"`
	Used    float64   `json:"used"`
	Redline float64   `json:"redline"`
}

type runShare struct {
	at    time.Time
	share float64
}

// maxCurvePoints bounds the curve so a window polled every few minutes
// stays a small payload.
const maxCurvePoints = 96

type AccountReport struct {
	ProviderAccountID string   `json:"provider_account_id"`
	Label             string   `json:"label"`
	Provider          string   `json:"provider"`
	Windows           int      `json:"windows"`
	EarlyWindows      int      `json:"early_windows"`
	Used              float64  `json:"used"`
	Lost              float64  `json:"lost"`
	Redline           *float64 `json:"redline"`
	History           []Window `json:"history"`
	LastWindow        *Window  `json:"last_window"`
}

type Totals struct {
	Windows      int     `json:"windows"`
	EarlyWindows int     `json:"early_windows"`
	Used         float64 `json:"used"`
	Lost         float64 `json:"lost"`
	// Redline sums the accounts whose share is known; nil when none is.
	Redline *float64 `json:"redline"`
}

type Group struct {
	Period   Period          `json:"period"`
	Unit     string          `json:"unit"`
	Totals   Totals          `json:"totals"`
	Accounts []AccountReport `json:"accounts"`
}

type Report struct {
	Range Range `json:"range"`
	// ExcludeEarly says early windows were left out, so a client can tell
	// which reports it may compare.
	ExcludeEarly bool    `json:"exclude_early"`
	Groups       []Group `json:"groups"`
}

// Build turns account readings into the efficiency report: a weekly group
// first, then a monthly group, each present only when it has windows.
func Build(in Input) Report {
	report := Report{Range: in.Range, ExcludeEarly: in.ExcludeEarly, Groups: []Group{}}
	groups := map[Period]*Group{
		PeriodWeekly:  {Period: PeriodWeekly, Unit: "wk", Accounts: []AccountReport{}},
		PeriodMonthly: {Period: PeriodMonthly, Unit: "mo", Accounts: []AccountReport{}},
	}
	for _, account := range in.Accounts {
		rollovers := account.Rollovers
		if rollovers == nil {
			rollovers = store.DetectRollovers(account.Observations, time.Time{}, in.Now)
		}
		since := in.Range.Since(in.Now, accountIsMonthly(rollovers, in.Now))
		windows, accountPeriod := accountWindows(rollovers, in.Now, since, in.ExcludeEarly)
		if len(windows) == 0 {
			continue
		}
		group := groups[PeriodWeekly]
		if accountPeriod > monthlyAbove {
			group = groups[PeriodMonthly]
		}
		if in.Range == RangeLast {
			windows = windows[len(windows)-1:]
		}
		attributeRuns(windows, account)
		accountReport := AccountReport{ProviderAccountID: account.ID, Label: account.Label, Provider: account.Provider,
			Windows: len(windows), History: windows}
		unknownRedline := false
		for _, window := range windows {
			accountReport.Lost += window.Lost
			if window.Kind == launchmetrics.RolloverEarly {
				accountReport.EarlyWindows++
			}
			if window.Redline != nil {
				accountReport.Redline = add(accountReport.Redline, *window.Redline)
			} else {
				unknownRedline = true
			}
		}
		// One window Redline couldn't measure makes the account's total
		// unknown: showing the rest as a total would under-count.
		if unknownRedline {
			accountReport.Redline = nil
		}
		accountReport.Used = 1 - accountReport.Lost/float64(len(windows))
		last := windows[len(windows)-1]
		last.Curve = curve(last, account.Observations)
		accountReport.LastWindow = &last
		group.Accounts = append(group.Accounts, accountReport)
		group.Totals.Windows += len(windows)
		group.Totals.EarlyWindows += accountReport.EarlyWindows
		group.Totals.Lost += accountReport.Lost
		if accountReport.Redline != nil {
			group.Totals.Redline = add(group.Totals.Redline, *accountReport.Redline)
		}
	}
	for _, period := range []Period{PeriodWeekly, PeriodMonthly} {
		group := groups[period]
		if group.Totals.Windows == 0 {
			continue
		}
		group.Totals.Used = 1 - group.Totals.Lost/float64(group.Totals.Windows)
		// Most used first; on the same whole percentage (as shown), least lost.
		sort.SliceStable(group.Accounts, func(i, j int) bool {
			a, b := group.Accounts[i], group.Accounts[j]
			if pa, pb := math.Round(a.Used*100), math.Round(b.Used*100); pa != pb {
				return pa > pb
			}
			return a.Lost < b.Lost
		})
		report.Groups = append(report.Groups, *group)
	}
	return report
}

// accountWindows lists the completed windows that ended in [since, now), and
// the account window's period as of its latest reading. A window starts one
// period before its scheduled reset, or where the previous window ended when
// an earlier reset replaced the previous one.
func accountWindows(rollovers []store.Rollover, now, since time.Time, excludeEarly bool) ([]Window, time.Duration) {
	windows := make([]Window, 0, len(rollovers))
	var previousStart time.Time
	accountPeriod := defaultPeriod
	for _, rollover := range rollovers {
		if !rollover.NewWindowObservedAt.Before(now) {
			continue
		}
		ended := rollover.WindowEndedAt
		if rollover.Kind == launchmetrics.RolloverEarly {
			ended = rollover.NewWindowObservedAt
		}
		accountPeriod = defaultPeriod
		if rollover.PeriodSeconds > 0 {
			accountPeriod = time.Duration(rollover.PeriodSeconds) * time.Second
		}
		started := rollover.WindowEndedAt.Add(-accountPeriod)
		if previousStart.After(started) {
			started = previousStart
		}
		// The next window starts where this one ended: at the scheduled
		// reset, or when an early reset was first seen. Windows are
		// contiguous, so a run completing while polling was paused across a
		// reset still lands in one of them.
		previousStart = ended
		if ended.Before(since) || (excludeEarly && rollover.Kind == launchmetrics.RolloverEarly) {
			continue
		}
		windows = append(windows, Window{
			StartedAt: started, EndedAt: ended, Kind: rollover.Kind,
			Used: 1 - rollover.FinalRemaining, Lost: rollover.FinalRemaining,
			resetsAt: rollover.WindowEndedAt,
		})
	}
	return windows, accountPeriod
}

const defaultPeriod = 7 * 24 * time.Hour

// accountIsMonthly is whether an account's windows are monthly, by the period
// recorded on its latest ended window (the same rule that picks its group).
func accountIsMonthly(rollovers []store.Rollover, now time.Time) bool {
	for index := len(rollovers) - 1; index >= 0; index-- {
		if rollovers[index].NewWindowObservedAt.Before(now) {
			return time.Duration(rollovers[index].PeriodSeconds)*time.Second > monthlyAbove
		}
	}
	return false
}

// curve samples a window's readings into cumulative used and Redline
// fractions. Used never decreases (polling noise is flattened) and ends at
// the window's final value; Redline accrues at each run's completion, never
// exceeds what has been used so far, and ends at the window's capped share.
func curve(window Window, observations []store.WeeklyObservation) []CurvePoint {
	points := []CurvePoint{{At: window.StartedAt}}
	for _, observation := range observations {
		if observation.Unavailable || observation.Stale || !sameWindow(observation.ResetsAt, window.resetsAt) ||
			!observation.ObservedAt.After(window.StartedAt) || !observation.ObservedAt.Before(window.EndedAt) {
			continue
		}
		points = append(points, CurvePoint{At: observation.ObservedAt, Used: 1 - observation.Remaining})
	}
	points = append(points, CurvePoint{At: window.EndedAt, Used: window.Used})
	points = downsample(points, maxCurvePoints)
	finalRedline := 0.0
	if window.Redline != nil {
		finalRedline = *window.Redline
	}
	var used, credited float64
	for index := range points {
		used = max(used, min(points[index].Used, window.Used))
		if index == len(points)-1 {
			used = window.Used
		}
		points[index].Used = used
		var accrued float64
		for _, run := range window.runShares {
			if !run.at.After(points[index].At) {
				accrued += run.share
			}
		}
		credited = max(credited, min(accrued, finalRedline, used))
		if index == len(points)-1 {
			credited = finalRedline
		}
		points[index].Redline = credited
	}
	return points
}

// sameWindow treats reset times within the rollover tolerance as one window:
// sources that compute resets_at as now + seconds left jitter between polls.
func sameWindow(a, b time.Time) bool {
	difference := a.Sub(b)
	return difference < sameWindowTolerance && difference > -sameWindowTolerance
}

const sameWindowTolerance = time.Hour

// downsample keeps the first and last points and evenly spaced ones between.
func downsample(points []CurvePoint, limit int) []CurvePoint {
	if len(points) <= limit {
		return points
	}
	sampled := make([]CurvePoint, 0, limit)
	for index := 0; index < limit; index++ {
		sampled = append(sampled, points[index*(len(points)-1)/(limit-1)])
	}
	return sampled
}

func add(total *float64, value float64) *float64 {
	sum := value
	if total != nil {
		sum += *total
	}
	return &sum
}

// attributeRuns credits each Redline run completed inside a window to it,
// priced against the account's calibrated window capacity (the midpoint of
// its low/high estimate) and capped at what the window actually used.
func attributeRuns(windows []Window, account Account) {
	priceable := account.Capacity != nil && account.Capacity.EstimatedCapacityLow > 0 && account.Capacity.EstimatedCapacityHigh > 0
	for index := range windows {
		window := &windows[index]
		var share float64
		priced := 0
		for _, run := range account.Runs {
			if run.CompletedAt.Before(window.StartedAt) || !run.CompletedAt.Before(window.EndedAt) {
				continue
			}
			window.RedlineRuns++
			if !priceable {
				continue
			}
			low, high, ok, _ := launchmetrics.PricedRunUsage(account.Provider, account.Capacity.Unit, run.Observations)
			if ok {
				priced++
				runFraction := (low + high) / 2 / ((account.Capacity.EstimatedCapacityLow + account.Capacity.EstimatedCapacityHigh) / 2)
				share += runFraction
				window.runShares = append(window.runShares, runShare{at: run.CompletedAt, share: runFraction})
			}
		}
		// Unknown, not zero, when the window had runs but none could be
		// priced. Runs that partly priced count what could be priced.
		if priceable && (window.RedlineRuns == 0 || priced > 0) {
			capped := min(share, window.Used)
			window.Redline = &capped
		}
	}
}

// LastShown is the rollover that ends the last window Build reports: the
// newest one observed before now, skipping early resets when they are left
// out. Its readings are all the last window's curve needs.
func LastShown(rollovers []store.Rollover, now time.Time, excludeEarly bool) (store.Rollover, bool) {
	for index := len(rollovers) - 1; index >= 0; index-- {
		rollover := rollovers[index]
		if !rollover.NewWindowObservedAt.Before(now) || (excludeEarly && rollover.Kind == store.RolloverEarly) {
			continue
		}
		return rollover, true
	}
	return store.Rollover{}, false
}
