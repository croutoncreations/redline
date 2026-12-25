package launchmetrics_test

import (
	"math"
	"testing"

	"github.com/croutoncreations/redline/internal/launchmetrics"
	"github.com/croutoncreations/redline/internal/store"
)

func TestWithoutEarlyAndSummarizeRollovers(t *testing.T) {
	rollovers := []store.Rollover{
		{Kind: store.RolloverScheduled, FinalRemaining: 0.35},
		{Kind: store.RolloverEarly, FinalRemaining: 0.70},
	}
	if scheduledOnly := launchmetrics.WithoutEarly(rollovers); len(scheduledOnly) != 1 || scheduledOnly[0].Kind != store.RolloverScheduled {
		t.Fatalf("without early = %#v", scheduledOnly)
	}
	// An early reset's leftover was paid for and unused, so it counts as lost.
	summary := launchmetrics.SummarizeRollovers(rollovers)
	if summary.Rollovers != 2 || summary.ScheduledRollovers != 1 || summary.EarlyRollovers != 1 ||
		math.Abs(summary.AverageFinalRemaining-0.525) > 1e-9 || summary.AverageFinalPercent != 52.5 ||
		math.Abs(summary.TotalFinalRemaining-1.05) > 1e-9 ||
		summary.MinFinalRemaining != 0.35 || summary.MaxFinalRemaining != 0.70 {
		t.Fatalf("summary = %#v", summary)
	}
}

func TestSummarizeRolloversCountsEarlyOnlyAccountsAsLost(t *testing.T) {
	summary := launchmetrics.SummarizeRollovers([]store.Rollover{{Kind: store.RolloverEarly, FinalRemaining: 0.5}})
	if summary.Rollovers != 1 || summary.EarlyRollovers != 1 || summary.AverageFinalRemaining != 0.5 || summary.MinFinalRemaining != 0.5 {
		t.Fatalf("summary = %#v", summary)
	}
	if empty := launchmetrics.SummarizeRollovers(nil); empty != (launchmetrics.RolloverSummary{}) {
		t.Fatalf("empty = %#v", empty)
	}
}
