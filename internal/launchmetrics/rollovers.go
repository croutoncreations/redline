package launchmetrics

import (
	"time"

	"github.com/croutoncreations/redline/internal/store"
)

// The rollover model and its detection live in store, which keeps a summary
// table of them; these names keep the metrics API unchanged.
type (
	Rollover     = store.Rollover
	RolloverKind = store.RolloverKind
)

const (
	RolloverScheduled = store.RolloverScheduled
	RolloverEarly     = store.RolloverEarly
)

// DetectRollovers finds rollovers in one account's readings, oldest first,
// whose new window was first observed in [since, until).
func DetectRollovers(observations []store.WeeklyObservation, since, until time.Time) []Rollover {
	return store.DetectRollovers(observations, since, until)
}

type RolloverSummary struct {
	Rollovers          int `json:"rollovers"`
	ScheduledRollovers int `json:"scheduled_rollovers"`
	EarlyRollovers     int `json:"early_rollovers"`
	// The averages and total cover every summarized rollover. Allowance left
	// when an early reset replaced the window was still paid for and unused,
	// so it counts as lost just like a scheduled reset's leftover.
	AverageFinalRemaining float64 `json:"average_final_remaining"`
	AverageFinalPercent   float64 `json:"average_final_remaining_percent"`
	MinFinalRemaining     float64 `json:"min_final_remaining"`
	MaxFinalRemaining     float64 `json:"max_final_remaining"`
	// TotalFinalRemaining sums the forfeited fractions, in weeks of allowance.
	TotalFinalRemaining float64 `json:"total_final_remaining"`
}

type AccountRollovers struct {
	ProviderAccountID string          `json:"provider_account_id"`
	Provider          string          `json:"provider"`
	Summary           RolloverSummary `json:"summary"`
	Rollovers         []Rollover      `json:"rollovers"`
}

type RolloverReport struct {
	Since time.Time `json:"since"`
	Until time.Time `json:"until"`
	// ExcludeEarly is true when early rollovers were filtered out of both
	// the per-account lists and their summaries.
	ExcludeEarly bool               `json:"exclude_early"`
	Accounts     []AccountRollovers `json:"accounts"`
	Methodology  []string           `json:"methodology"`
}

// WithoutEarly returns only the scheduled rollovers.
func WithoutEarly(rollovers []Rollover) []Rollover {
	scheduled := make([]Rollover, 0, len(rollovers))
	for _, rollover := range rollovers {
		if rollover.Kind == RolloverScheduled {
			scheduled = append(scheduled, rollover)
		}
	}
	return scheduled
}

// RolloverMethodology documents how the report is derived.
var RolloverMethodology = []string{
	"A rollover is detected when an account's weekly resets_at moves forward by at least one hour between consecutive usable readings.",
	"final_remaining is the weekly fraction left at the last reading before the rollover; usage after that reading is unseen, so it is an upper bound on forfeited allowance.",
	"A rollover first observed more than a minute before the old window's reset time is 'early' (a redeemed or provider-issued reset). Its leftover was paid for and unused, so it counts as lost like any other. exclude_early=true leaves early rollovers out of both the lists and the summaries.",
	"Readings with no weekly limit or marked stale by their source are ignored, as is a second reading at the same instant whose reset is at least an hour later. A rollover is included when its new window was first observed inside [since, until).",
	"For accounts with a monthly allowance (Cursor) the account window is monthly, so each rollover is a month.",
}

// SummarizeRollovers aggregates the leftover allowance of every rollover
// given, scheduled and early alike.
func SummarizeRollovers(rollovers []Rollover) RolloverSummary {
	summary := RolloverSummary{Rollovers: len(rollovers)}
	for index, rollover := range rollovers {
		if rollover.Kind == RolloverEarly {
			summary.EarlyRollovers++
		} else {
			summary.ScheduledRollovers++
		}
		if index == 0 || rollover.FinalRemaining < summary.MinFinalRemaining {
			summary.MinFinalRemaining = rollover.FinalRemaining
		}
		if rollover.FinalRemaining > summary.MaxFinalRemaining {
			summary.MaxFinalRemaining = rollover.FinalRemaining
		}
		summary.TotalFinalRemaining += rollover.FinalRemaining
	}
	if summary.Rollovers > 0 {
		summary.AverageFinalRemaining = summary.TotalFinalRemaining / float64(summary.Rollovers)
		summary.AverageFinalPercent = store.RoundPercent(summary.AverageFinalRemaining)
	}
	return summary
}
