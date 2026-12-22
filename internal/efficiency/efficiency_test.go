package efficiency_test

import (
	"encoding/json"
	"math"
	"sort"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/accounting"
	"github.com/croutoncreations/redline/internal/capacity"
	"github.com/croutoncreations/redline/internal/efficiency"
	"github.com/croutoncreations/redline/internal/store"
)

var now = time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

// weekOf returns readings for one weekly window ending at reset, with the
// allowance running down linearly from 1 to finalRemaining.
func weekOf(reset time.Time, finalRemaining float64) []store.WeeklyObservation {
	start := reset.Add(-7 * 24 * time.Hour)
	var out []store.WeeklyObservation
	for hour := 1; hour < 7*24; hour += 6 {
		at := start.Add(time.Duration(hour) * time.Hour)
		remaining := 1 - (1-finalRemaining)*float64(hour)/float64(7*24)
		out = append(out, store.WeeklyObservation{ObservedAt: at, Remaining: remaining, ResetsAt: reset})
	}
	out = append(out, store.WeeklyObservation{ObservedAt: reset.Add(-time.Minute), Remaining: finalRemaining, ResetsAt: reset})
	return out
}

func newWindow(reset time.Time) store.WeeklyObservation {
	return store.WeeklyObservation{ObservedAt: reset.Add(5 * time.Minute), Remaining: 1, ResetsAt: reset.Add(7 * 24 * time.Hour)}
}

func TestLastWindowReportsUsedAndLostForAWeeklyAccount(t *testing.T) {
	reset := now.Add(-2 * 24 * time.Hour)
	observations := append(weekOf(reset, 0.3), newWindow(reset))
	report := efficiency.Build(efficiency.Input{
		Now: now, Range: efficiency.RangeLast,
		Accounts: []efficiency.Account{{ID: "claude-main", Label: "Claude · main", Provider: "claude", Observations: observations}},
	})
	if len(report.Groups) != 1 || report.Groups[0].Period != efficiency.PeriodWeekly || report.Groups[0].Unit != "wk" {
		t.Fatalf("groups = %#v", report.Groups)
	}
	account := report.Groups[0].Accounts[0]
	if account.ProviderAccountID != "claude-main" || account.Windows != 1 || !near(account.Used, 0.7) || !near(account.Lost, 0.3) {
		t.Fatalf("account = %#v", account)
	}
	if account.LastWindow == nil || !account.LastWindow.EndedAt.Equal(reset) || !near(account.LastWindow.Lost, 0.3) {
		t.Fatalf("last window = %#v", account.LastWindow)
	}
	totals := report.Groups[0].Totals
	if totals.Windows != 1 || !near(totals.Used, 0.7) || !near(totals.Lost, 0.3) {
		t.Fatalf("totals = %#v", totals)
	}
}

// threeWeeks is a history of three scheduled windows (leftover .5, .2, .1),
// ending 15, 8 and 1 days before now.
func threeWeeks() []store.WeeklyObservation {
	var out []store.WeeklyObservation
	for i, left := range []float64{0.5, 0.2, 0.1} {
		reset := now.Add(-time.Duration(15-7*i) * 24 * time.Hour)
		out = append(out, weekOf(reset, left)...)
	}
	return append(out, newWindow(now.Add(-24*time.Hour)))
}

func TestRangesSelectWindowsThatEndedInsideThem(t *testing.T) {
	for _, test := range []struct {
		name     efficiency.Range
		windows  int
		lost     float64
		firstEnd time.Time
	}{
		{efficiency.RangeLast, 1, 0.1, now.Add(-24 * time.Hour)},
		{efficiency.RangeAll, 3, 0.8, now.Add(-15 * 24 * time.Hour)},
		{efficiency.Range4, 3, 0.8, now.Add(-15 * 24 * time.Hour)},
	} {
		report := efficiency.Build(efficiency.Input{Now: now, Range: test.name,
			Accounts: []efficiency.Account{{ID: "a", Provider: "claude", Observations: threeWeeks()}}})
		account := report.Groups[0].Accounts[0]
		if account.Windows != test.windows || !near(account.Lost, test.lost) || !account.History[0].EndedAt.Equal(test.firstEnd) {
			t.Errorf("%s: account = %#v", test.name, account)
		}
	}
	// For a weekly account "4" is four weeks: a window that ended 30 days ago
	// is outside it, one that ended 22 days ago is inside.
	later := efficiency.Build(efficiency.Input{Now: now.Add(15 * 24 * time.Hour), Range: efficiency.Range4,
		Accounts: []efficiency.Account{{ID: "a", Provider: "claude", Observations: threeWeeks()}}})
	if got := later.Groups[0].Accounts[0]; got.Windows != 2 || !got.History[0].EndedAt.Equal(now.Add(-8*24*time.Hour)) {
		t.Errorf("4 weeks = %#v", got)
	}
	twelve := efficiency.Build(efficiency.Input{Now: now.Add(60 * 24 * time.Hour), Range: efficiency.Range12,
		Accounts: []efficiency.Account{{ID: "a", Provider: "claude", Observations: threeWeeks()}}})
	if len(twelve.Groups) != 1 || twelve.Groups[0].Accounts[0].Windows != 3 {
		t.Errorf("12 weeks = %#v", twelve.Groups)
	}
	old := efficiency.Build(efficiency.Input{Now: now.Add(130 * 24 * time.Hour), Range: efficiency.Range12,
		Accounts: []efficiency.Account{{ID: "a", Provider: "claude", Observations: threeWeeks()}}})
	if len(old.Groups) != 0 {
		t.Errorf("windows outside 12 weeks = %#v", old.Groups)
	}
	for value, want := range map[string]efficiency.Range{"": efficiency.RangeLast, "4": efficiency.Range4, "12": efficiency.Range12, "all": efficiency.RangeAll} {
		if got, ok := efficiency.ParseRange(value); !ok || got != want {
			t.Errorf("ParseRange(%q) = %q, %v", value, got, ok)
		}
	}
	if _, ok := efficiency.ParseRange("4mo"); ok {
		t.Error("4mo is no longer a range")
	}
}

// For a monthly account (Cursor) "4" is four months, not four weeks.
func TestNumberedRangesCountMonthsForMonthlyAccounts(t *testing.T) {
	var monthly []store.WeeklyObservation
	period := int64(30 * 24 * 3600)
	reset := now.AddDate(0, -3, 0)
	for i := 0; i < 3; i++ {
		next := reset.AddDate(0, 1, 0)
		monthly = append(monthly,
			store.WeeklyObservation{ObservedAt: reset.Add(-time.Hour), Remaining: 0.5, ResetsAt: reset, PeriodSeconds: period},
			store.WeeklyObservation{ObservedAt: reset.Add(time.Hour), Remaining: 1, ResetsAt: next, PeriodSeconds: period})
		reset = next
	}
	report := efficiency.Build(efficiency.Input{Now: now, Range: efficiency.Range4,
		Accounts: []efficiency.Account{{ID: "cursor-main", Provider: "cursor", Observations: monthly}}})
	if len(report.Groups) != 1 || report.Groups[0].Period != efficiency.PeriodMonthly || report.Groups[0].Accounts[0].Windows != 3 {
		t.Fatalf("report = %#v", report.Groups)
	}
}

func TestMonthlyAccountsAreReportedInTheirOwnGroup(t *testing.T) {
	reset := now.Add(-10 * 24 * time.Hour)
	monthStart := reset.AddDate(0, -1, 0)
	monthly := []store.WeeklyObservation{
		{ObservedAt: monthStart.Add(time.Hour), Remaining: 1, ResetsAt: reset, PeriodSeconds: int64(reset.Sub(monthStart) / time.Second)},
		{ObservedAt: reset.Add(-time.Minute), Remaining: 0.2, ResetsAt: reset, PeriodSeconds: int64(reset.Sub(monthStart) / time.Second)},
		{ObservedAt: reset.Add(time.Minute), Remaining: 1, ResetsAt: reset.AddDate(0, 1, 0), PeriodSeconds: 30 * 24 * 3600},
	}
	weeklyReset := now.Add(-24 * time.Hour)
	report := efficiency.Build(efficiency.Input{Now: now, Range: efficiency.RangeLast, Accounts: []efficiency.Account{
		{ID: "cursor-main", Provider: "cursor", Observations: monthly},
		{ID: "claude-main", Provider: "claude", Observations: append(weekOf(weeklyReset, 0.25), newWindow(weeklyReset))},
	}})
	if len(report.Groups) != 2 || report.Groups[0].Period != efficiency.PeriodWeekly || report.Groups[1].Period != efficiency.PeriodMonthly ||
		report.Groups[1].Unit != "mo" {
		t.Fatalf("groups = %#v", report.Groups)
	}
	weekly, month := report.Groups[0], report.Groups[1]
	if len(weekly.Accounts) != 1 || !near(weekly.Totals.Lost, 0.25) || len(month.Accounts) != 1 || !near(month.Totals.Lost, 0.2) {
		t.Fatalf("weekly = %#v monthly = %#v", weekly.Totals, month.Totals)
	}
	if window := month.Accounts[0].LastWindow; !window.StartedAt.Equal(monthStart) {
		t.Fatalf("monthly window start = %v, want %v", window.StartedAt, monthStart)
	}
}

// run is one completed Redline run whose priced usage is `tokens` output
// tokens of a priced Claude model.
func run(id string, completedAt time.Time, outputTokens int64) efficiency.Run {
	return efficiency.Run{ID: id, CompletedAt: completedAt, Observations: []capacity.TokenObservation{{
		Provider: "claude", Source: "redline-run", SourceID: id, ObservedAt: completedAt,
		Model: "claude-sonnet-4-5", OutputTokens: outputTokens,
	}}}
}

func priceOf(t *testing.T, outputTokens int64, at time.Time) (float64, accounting.Unit) {
	t.Helper()
	quote := accounting.Quote(accounting.Usage{Provider: "claude", Model: "claude-sonnet-4-5", Source: "redline-run",
		OutputTokens: outputTokens}, at)
	if !quote.Priced {
		t.Fatalf("test model is not priced: %#v", quote)
	}
	return (quote.Low + quote.High) / 2, quote.Unit
}

func TestRedlineShareIsRunUsageOverCalibratedCapacity(t *testing.T) {
	reset := now.Add(-24 * time.Hour)
	inWindow := reset.Add(-2 * 24 * time.Hour)
	price, unit := priceOf(t, 1_000_000, inWindow)
	weekCapacity := price * 10 // each run uses 10% of a week
	account := efficiency.Account{ID: "claude-main", Provider: "claude",
		Observations: append(weekOf(reset, 0.4), newWindow(reset)),
		Capacity:     &capacity.AccountingEstimate{Unit: unit, EstimatedCapacityLow: weekCapacity, EstimatedCapacityHigh: weekCapacity},
		Runs: []efficiency.Run{
			run("r1", inWindow, 1_000_000),
			run("r2", inWindow.Add(time.Hour), 1_000_000),
			run("before", reset.Add(-8*24*time.Hour), 1_000_000), // previous window
		}}
	report := efficiency.Build(efficiency.Input{Now: now, Range: efficiency.RangeLast, Accounts: []efficiency.Account{account}})
	got := report.Groups[0].Accounts[0]
	if got.Redline == nil || !near(*got.Redline, 0.2) || got.LastWindow.RedlineRuns != 2 || !near(*got.LastWindow.Redline, 0.2) {
		t.Fatalf("account = %#v window = %#v", got, got.LastWindow)
	}
	if totals := report.Groups[0].Totals; totals.Redline == nil || !near(*totals.Redline, 0.2) {
		t.Fatalf("totals = %#v", totals)
	}

	// Redline can never be credited with more than the window actually used.
	account.Runs = append(account.Runs, run("r3", inWindow.Add(2*time.Hour), 10_000_000))
	capped := efficiency.Build(efficiency.Input{Now: now, Range: efficiency.RangeLast, Accounts: []efficiency.Account{account}})
	if share := capped.Groups[0].Accounts[0].Redline; share == nil || !near(*share, 0.6) {
		t.Fatalf("capped share = %v", share)
	}

	// Without a calibrated capacity the share is unknown, not zero.
	account.Capacity = nil
	unknown := efficiency.Build(efficiency.Input{Now: now, Range: efficiency.RangeLast, Accounts: []efficiency.Account{account}})
	if got := unknown.Groups[0].Accounts[0]; got.Redline != nil || got.LastWindow.Redline != nil || got.LastWindow.RedlineRuns != 3 ||
		unknown.Groups[0].Totals.Redline != nil {
		t.Fatalf("uncalibrated = %#v", got)
	}
}

func TestLastWindowCurveFillsUpToWhatWasUsed(t *testing.T) {
	reset := now.Add(-24 * time.Hour)
	inWindow := reset.Add(-2 * 24 * time.Hour)
	price, unit := priceOf(t, 1_000_000, inWindow)
	account := efficiency.Account{ID: "claude-main", Provider: "claude",
		Observations: append(weekOf(reset, 0.4), newWindow(reset)),
		Capacity:     &capacity.AccountingEstimate{Unit: unit, EstimatedCapacityLow: price * 10, EstimatedCapacityHigh: price * 10},
		Runs:         []efficiency.Run{run("r1", inWindow, 1_000_000)}}
	report := efficiency.Build(efficiency.Input{Now: now, Range: efficiency.RangeAll, Accounts: []efficiency.Account{account}})
	curve := report.Groups[0].Accounts[0].LastWindow.Curve
	if len(curve) < 2 || len(curve) > 96 {
		t.Fatalf("curve has %d points", len(curve))
	}
	first, last := curve[0], curve[len(curve)-1]
	if !first.At.Equal(reset.Add(-7*24*time.Hour)) || first.Used != 0 || !last.At.Equal(reset) || !near(last.Used, 0.6) || !near(last.Redline, 0.1) {
		t.Fatalf("first = %#v last = %#v", first, last)
	}
	for index := 1; index < len(curve); index++ {
		previous, point := curve[index-1], curve[index]
		if point.At.Before(previous.At) || point.Used < previous.Used || point.Redline < previous.Redline || point.Redline > point.Used {
			t.Fatalf("curve not monotonic at %d: %#v then %#v", index, previous, point)
		}
	}
	// Redline's band starts at the run, not before it.
	for _, point := range curve {
		if point.At.Before(inWindow) && point.Redline != 0 {
			t.Fatalf("redline credited before its run: %#v", point)
		}
	}
	// Only the latest window carries a curve; history stays light.
	if history := report.Groups[0].Accounts[0].History; history[len(history)-1].Curve != nil {
		t.Fatalf("history window carries a curve")
	}
}

// Sources derive resets_at from "now + seconds left", so it jitters by
// milliseconds to seconds between polls. Those readings belong to the same
// window and must all shape its curve.
func TestCurveKeepsReadingsWhoseResetTimeJitters(t *testing.T) {
	reset := now.Add(-24 * time.Hour)
	readings := weekOf(reset, 0.4)
	for index := range readings {
		readings[index].ResetsAt = reset.Add(time.Duration(index%5) * 300 * time.Millisecond)
	}
	report := efficiency.Build(efficiency.Input{Now: now, Range: efficiency.RangeLast,
		Accounts: []efficiency.Account{{ID: "a", Provider: "claude", Observations: append(readings, newWindow(reset))}}})
	if curve := report.Groups[0].Accounts[0].LastWindow.Curve; len(curve) < len(readings) {
		t.Fatalf("curve has %d points from %d readings", len(curve), len(readings))
	}
}

func TestEarlyWindowStartsAtThePreviousResetAndCountsAsLost(t *testing.T) {
	reset := now.Add(-5 * 24 * time.Hour)
	observations := append(weekOf(reset, 0.4), newWindow(reset))
	// Two days into the new week a banked reset starts another window early.
	earlyAt := reset.Add(2 * 24 * time.Hour)
	observations = append(observations,
		store.WeeklyObservation{ObservedAt: earlyAt.Add(-time.Minute), Remaining: 0.6, ResetsAt: reset.Add(7 * 24 * time.Hour)},
		store.WeeklyObservation{ObservedAt: earlyAt, Remaining: 1, ResetsAt: earlyAt.Add(7 * 24 * time.Hour)})
	report := efficiency.Build(efficiency.Input{Now: now, Range: efficiency.RangeAll,
		Accounts: []efficiency.Account{{ID: "a", Provider: "codex", Observations: observations}}})
	account := report.Groups[0].Accounts[0]
	if account.Windows != 2 || account.EarlyWindows != 1 || !near(account.Lost, 1.0) || report.Groups[0].Totals.EarlyWindows != 1 {
		t.Fatalf("account = %#v", account)
	}
	// Windows are contiguous: the early window starts at the scheduled reset,
	// not at the first reading after it.
	early := account.History[1]
	if early.Kind != "early" || !early.StartedAt.Equal(reset) || !early.EndedAt.Equal(earlyAt) || !near(early.Lost, 0.6) {
		t.Fatalf("early window = %#v", early)
	}
	if first := account.History[0]; !first.StartedAt.Equal(reset.Add(-7 * 24 * time.Hour)) {
		t.Fatalf("first window start = %v", first.StartedAt)
	}

	excluded := efficiency.Build(efficiency.Input{Now: now, Range: efficiency.RangeAll, ExcludeEarly: true,
		Accounts: []efficiency.Account{{ID: "a", Provider: "codex", Observations: observations}}})
	if got := excluded.Groups[0].Accounts[0]; got.Windows != 1 || got.EarlyWindows != 0 || !near(got.Lost, 0.4) {
		t.Fatalf("excluded = %#v", got)
	}
}

// Accounts are ranked by allowance used; when two use the same whole
// percentage, the one that lost fewer windows' worth of allowance ranks
// first, so "most efficient" never crowns the account that lost the most.
func TestAccountsWithTheSameUsedPercentRankByLeastLost(t *testing.T) {
	var busy []store.WeeklyObservation
	for i := 0; i < 3; i++ {
		busy = append(busy, weekOf(now.Add(-time.Duration(15-7*i)*24*time.Hour), 0.296)...)
	}
	busy = append(busy, newWindow(now.Add(-24*time.Hour)))
	quiet := append(weekOf(now.Add(-24*time.Hour), 0.3), newWindow(now.Add(-24*time.Hour)))
	report := efficiency.Build(efficiency.Input{
		Now: now, Range: efficiency.RangeAll,
		Accounts: []efficiency.Account{
			{ID: "busy", Label: "Busy", Provider: "claude", Observations: busy},
			{ID: "quiet", Label: "Quiet", Provider: "claude", Observations: quiet},
		},
	})
	accounts := report.Groups[0].Accounts
	if accounts[0].ProviderAccountID != "quiet" || accounts[1].ProviderAccountID != "busy" {
		t.Fatalf("order = %s (used %.3f, lost %.3f), %s (used %.3f, lost %.3f)",
			accounts[0].ProviderAccountID, accounts[0].Used, accounts[0].Lost, accounts[1].ProviderAccountID, accounts[1].Used, accounts[1].Lost)
	}
}

// A window whose Redline runs could not be priced (no token evidence, or a
// model the accounting card doesn't know) has an unknown share, not zero. A
// window with no runs at all used none of its allowance on Redline: zero.
func TestRedlineShareIsUnknownWhenNoRunCouldBePriced(t *testing.T) {
	reset := now.Add(-24 * time.Hour)
	inWindow := reset.Add(-2 * 24 * time.Hour)
	price, unit := priceOf(t, 1_000_000, inWindow)
	unpriced := run("mystery", inWindow, 1_000_000)
	unpriced.Observations[0].Model = "not-a-real-model"
	account := efficiency.Account{ID: "claude-main", Provider: "claude",
		Observations: append(weekOf(reset, 0.4), newWindow(reset)),
		Capacity:     &capacity.AccountingEstimate{Unit: unit, EstimatedCapacityLow: price * 10, EstimatedCapacityHigh: price * 10},
		Runs:         []efficiency.Run{unpriced}}
	report := efficiency.Build(efficiency.Input{Now: now, Range: efficiency.RangeLast, Accounts: []efficiency.Account{account}})
	got := report.Groups[0].Accounts[0]
	if got.LastWindow.RedlineRuns != 1 || got.LastWindow.Redline != nil || got.Redline != nil {
		t.Fatalf("unpriced: window redline = %v runs = %d account = %v", got.LastWindow.Redline, got.LastWindow.RedlineRuns, got.Redline)
	}

	account.Runs = nil
	none := efficiency.Build(efficiency.Input{Now: now, Range: efficiency.RangeLast, Accounts: []efficiency.Account{account}})
	if share := none.Groups[0].Accounts[0].LastWindow.Redline; share == nil || *share != 0 {
		t.Fatalf("no runs: share = %v", share)
	}
}

// A run that completes after a reset but before the first reading of the new
// window (the laptop slept across the reset) belongs to the new window.
func TestRunsCompletingBeforeTheFirstNewReadingCountInTheNewWindow(t *testing.T) {
	first := now.Add(-10 * 24 * time.Hour)
	second := first.Add(7 * 24 * time.Hour)
	observations := weekOf(first, 0.5)
	// Asleep for three hours across the first reset.
	observations = append(observations, store.WeeklyObservation{ObservedAt: first.Add(3 * time.Hour), Remaining: 0.9, ResetsAt: second})
	observations = append(observations, weekOf(second, 0.3)[1:]...)
	observations = append(observations, newWindow(second))
	price, unit := priceOf(t, 1_000_000, first)
	account := efficiency.Account{ID: "a", Provider: "claude", Observations: observations,
		Capacity: &capacity.AccountingEstimate{Unit: unit, EstimatedCapacityLow: price * 10, EstimatedCapacityHigh: price * 10},
		Runs:     []efficiency.Run{run("asleep", first.Add(time.Hour), 1_000_000)}}
	report := efficiency.Build(efficiency.Input{Now: now, Range: efficiency.RangeAll, Accounts: []efficiency.Account{account}})
	history := report.Groups[0].Accounts[0].History
	if len(history) != 2 || !history[1].StartedAt.Equal(first) || history[1].RedlineRuns != 1 || history[1].Redline == nil || !near(*history[1].Redline, 0.1) {
		t.Fatalf("history = %#v", history)
	}
}

// Across several windows, an account whose Redline runs could not be priced
// is not "0 used by Redline": windows with no runs are zero, but a window
// with unpriced runs makes the account's total unknown.
func TestAccountRedlineIsUnknownWhenAnyWindowsRunsCouldNotBePriced(t *testing.T) {
	_, unit := priceOf(t, 1_000_000, now)
	unpriced := run("mystery", now.Add(-4*24*time.Hour), 1_000_000) // inside the last of threeWeeks
	unpriced.Observations[0].Model = "not-a-real-model"
	account := efficiency.Account{ID: "a", Provider: "claude", Observations: threeWeeks(),
		Capacity: &capacity.AccountingEstimate{Unit: unit, EstimatedCapacityLow: 100, EstimatedCapacityHigh: 100},
		Runs:     []efficiency.Run{unpriced}}
	report := efficiency.Build(efficiency.Input{Now: now, Range: efficiency.RangeAll, Accounts: []efficiency.Account{account}})
	got := report.Groups[0].Accounts[0]
	if got.Windows != 3 || got.History[2].RedlineRuns != 1 || got.Redline != nil || report.Groups[0].Totals.Redline != nil {
		t.Fatalf("account redline = %v windows = %d last runs = %d totals = %v", got.Redline, got.Windows, got.History[2].RedlineRuns, report.Groups[0].Totals.Redline)
	}
}

// The API passes rollovers from the store's summary table and only the last
// window's readings (for the curve); the report must be the same as when
// every reading is passed and rollovers are detected from them.
func TestStoredRolloversGiveTheSameReport(t *testing.T) {
	reset := now.Add(-5 * 24 * time.Hour)
	observations := append(threeWeeks()[:len(threeWeeks())-1], weekOf(reset, 0.4)...)
	observations = append(observations, newWindow(reset))
	earlyAt := reset.Add(2 * 24 * time.Hour)
	observations = append(observations,
		store.WeeklyObservation{ObservedAt: earlyAt.Add(-time.Minute), Remaining: 0.6, ResetsAt: reset.Add(7 * 24 * time.Hour)},
		store.WeeklyObservation{ObservedAt: earlyAt, Remaining: 1, ResetsAt: earlyAt.Add(7 * 24 * time.Hour)})
	sortByTime(observations)
	price, unit := priceOf(t, 1_000_000, reset)
	full := efficiency.Account{ID: "a", Label: "Alpha", Provider: "claude", Observations: observations,
		Capacity: &capacity.AccountingEstimate{Unit: unit, EstimatedCapacityLow: price * 10, EstimatedCapacityHigh: price * 10},
		Runs:     []efficiency.Run{run("r1", reset.Add(-24*time.Hour), 1_000_000), run("r2", earlyAt.Add(-time.Hour), 1_000_000)}}
	rollovers := store.DetectRollovers(observations, time.Time{}, now)
	for _, in := range []efficiency.Input{
		{Now: now, Range: efficiency.RangeLast}, {Now: now, Range: efficiency.RangeAll},
		{Now: now, Range: efficiency.RangeAll, ExcludeEarly: true}, {Now: now, Range: efficiency.Range4},
	} {
		// Like the API: only the readings the last window shown needs.
		last, _ := efficiency.LastShown(rollovers, now, in.ExcludeEarly)
		var lastWindowReadings []store.WeeklyObservation
		for _, observation := range observations {
			if !observation.ObservedAt.Before(last.WindowEndedAt.Add(-8*24*time.Hour)) && observation.ObservedAt.Before(last.NewWindowObservedAt.Add(time.Second)) {
				lastWindowReadings = append(lastWindowReadings, observation)
			}
		}
		summarised := full
		summarised.Observations, summarised.Rollovers = lastWindowReadings, rollovers
		in.Accounts = []efficiency.Account{full}
		want, _ := json.Marshal(efficiency.Build(in))
		in.Accounts = []efficiency.Account{summarised}
		got, _ := json.Marshal(efficiency.Build(in))
		if string(got) != string(want) {
			t.Fatalf("%s/%v:\nfull       %s\nsummarised %s", in.Range, in.ExcludeEarly, want, got)
		}
	}
}

func sortByTime(observations []store.WeeklyObservation) {
	sort.SliceStable(observations, func(i, j int) bool { return observations[i].ObservedAt.Before(observations[j].ObservedAt) })
}

func TestLastShownSkipsResetsBuildLeavesOut(t *testing.T) {
	at := func(days int) time.Time { return now.Add(time.Duration(days) * 24 * time.Hour) }
	rollovers := []store.Rollover{
		{Kind: store.RolloverScheduled, NewWindowObservedAt: at(-9)},
		{Kind: store.RolloverEarly, NewWindowObservedAt: at(-2)},
		{Kind: store.RolloverScheduled, NewWindowObservedAt: at(1)}, // observed after now
	}
	if last, ok := efficiency.LastShown(rollovers, now, false); !ok || !last.NewWindowObservedAt.Equal(at(-2)) {
		t.Fatalf("last = %v, %v", last.NewWindowObservedAt, ok)
	}
	if last, ok := efficiency.LastShown(rollovers, now, true); !ok || !last.NewWindowObservedAt.Equal(at(-9)) {
		t.Fatalf("last without early = %v, %v", last.NewWindowObservedAt, ok)
	}
	if _, ok := efficiency.LastShown(rollovers[2:], now, false); ok {
		t.Fatal("a reset observed after now must not be shown")
	}
}

func TestRangeSinceClampsToEndOfShorterMonth(t *testing.T) {
	aug := time.Date(2026, time.August, 31, 12, 0, 0, 0, time.UTC)
	// Four months before Aug 31 is Apr 30; Go's AddDate would normalize the
	// nonexistent Apr 31 to May 1 and drop a day of history.
	want := time.Date(2026, time.April, 30, 12, 0, 0, 0, time.UTC)
	if got := efficiency.Range4.Since(aug, true); !got.Equal(want) {
		t.Fatalf("Range4.Since(%s, monthly) = %s, want %s", aug, got, want)
	}
	march := time.Date(2026, time.March, 31, 0, 0, 0, 0, time.UTC)
	wantYear := time.Date(2025, time.March, 31, 0, 0, 0, 0, time.UTC)
	if got := efficiency.Range12.Since(march, true); !got.Equal(wantYear) {
		t.Fatalf("Range12.Since = %s, want %s", got, wantYear)
	}
}
