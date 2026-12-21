package launchmetrics

import (
	"time"

	"github.com/croutoncreations/redline/internal/store"
)

// ShortWindowExhaustedBelow is the 5-hour remaining fraction at or under
// which a window counts as used up.
const ShortWindowExhaustedBelow = 0.01

// ShortWindowRecoveryRise is how far a window's remaining must rise, with
// no reset, to count as allowance coming back mid-window. Smaller rises
// are noise or settled charges (agy refunds part of an up-front estimate).
const ShortWindowRecoveryRise = 0.05

// ShortWindowMetrics describes the 5-hour windows seen for one account.
type ShortWindowMetrics struct {
	// Windows is how many distinct 5-hour windows were read.
	Windows int `json:"windows"`
	// Exhausted is how many of them were read at or under 1% left.
	Exhausted int `json:"exhausted"`
	// ExhaustedRate is Exhausted / Windows: how often this pool's 5-hour
	// limit was reached.
	ExhaustedRate float64 `json:"exhausted_rate"`
	// MinutesExhausted adds up the time from each first reading at the
	// limit until capacity came back: the reset, an early reset, or a
	// mid-window recovery. Roughly how long the pool sat blocked.
	MinutesExhausted float64 `json:"minutes_exhausted"`
	// LowestRemaining is the least left in any window read.
	LowestRemaining *float64 `json:"lowest_remaining,omitempty"`
	// MidWindowRecoveries counts times a window's remaining rose by more
	// than 5 points without a reset, holding for two readings in a row
	// above a low that also held for two readings.
	MidWindowRecoveries int `json:"mid_window_recoveries"`
	// RecoveredWithoutReset adds up those rises, as fractions of a window.
	RecoveredWithoutReset float64 `json:"recovered_without_reset"`
}

// shortWindowShift is how far a reading's reset must move from the current
// window's for it to start a new window. Sources that derive the reset from
// "seconds until reset" drift by seconds between polls, and a new 5-hour
// window resets hours later than the last one.
const shortWindowShift = time.Hour

// SummarizeShortWindows splits readings into 5-hour windows by their reset
// time and counts the windows that ran out, and allowance that came back
// inside a window. Readings must be oldest first.
func SummarizeShortWindows(readings []store.ShortWindowReading, until time.Time) ShortWindowMetrics {
	var metrics ShortWindowMetrics
	type window struct {
		readings []store.ShortWindowReading
		// endsAt is the reset, or the first reading of the next window when
		// an early (banked) reset replaced this one sooner.
		endsAt time.Time
	}
	var windows []*window
	for _, reading := range readings {
		if len(windows) > 0 {
			last := windows[len(windows)-1]
			first := last.readings[0].ResetsAt
			if shift := reading.ResetsAt.Sub(first); shift < shortWindowShift && shift > -shortWindowShift {
				last.readings = append(last.readings, reading)
				continue
			}
			if reading.ObservedAt.Before(last.endsAt) {
				last.endsAt = reading.ObservedAt
			}
		}
		windows = append(windows, &window{readings: []store.ShortWindowReading{reading}, endsAt: reading.ResetsAt})
	}
	metrics.Windows = len(windows)
	for _, item := range windows {
		end := item.endsAt
		if end.After(until) {
			end = until
		}
		summary := summarizeWindow(item.readings, end)
		if summary.exhausted {
			metrics.Exhausted++
		}
		metrics.MinutesExhausted += summary.minutesExhausted
		metrics.MidWindowRecoveries += summary.recoveries
		metrics.RecoveredWithoutReset += summary.recovered
		if summary.seen && (metrics.LowestRemaining == nil || summary.lowest < *metrics.LowestRemaining) {
			lowest := summary.lowest
			metrics.LowestRemaining = &lowest
		}
	}
	if metrics.Windows > 0 {
		metrics.ExhaustedRate = float64(metrics.Exhausted) / float64(metrics.Windows)
	}
	return metrics
}

type windowSummary struct {
	exhausted        bool
	minutesExhausted float64
	recoveries       int
	recovered        float64
	lowest           float64
	// seen is whether any reading fell inside the window.
	seen bool
}

// summarizeWindow reads one window's readings, oldest first, up to end.
//
// A recovery needs two readings in a row more than ShortWindowRecoveryRise
// above the window's settled low, where the settled low is the lowest level
// two readings in a row stayed at or under. So a single high or low reading
// never counts. After a recovery the settled low starts again from there.
func summarizeWindow(readings []store.ShortWindowReading, end time.Time) windowSummary {
	var summary windowSummary
	var exhaustedAt time.Time
	closeExhausted := func(at time.Time) {
		if !exhaustedAt.IsZero() && at.After(exhaustedAt) {
			summary.minutesExhausted += at.Sub(exhaustedAt).Minutes()
		}
		exhaustedAt = time.Time{}
	}
	settled, haveSettled := 0.0, false
	from := 0 // first reading since the last recovery
	for i, reading := range readings {
		if !reading.ObservedAt.Before(end) {
			// Read after the window ended (its reset, or the range end):
			// it says nothing about this window.
			break
		}
		if summary.seen {
			summary.lowest = min(summary.lowest, reading.Remaining)
		} else {
			summary.lowest, summary.seen = reading.Remaining, true
		}
		if i > from {
			prev := readings[i-1]
			if haveSettled && min(prev.Remaining, reading.Remaining) > settled+ShortWindowRecoveryRise {
				summary.recoveries++
				summary.recovered += min(prev.Remaining, reading.Remaining) - settled
				closeExhausted(prev.ObservedAt)
				haveSettled, from = false, i
			} else if level := max(prev.Remaining, reading.Remaining); !haveSettled || level < settled {
				settled, haveSettled = level, true
			}
		}
		if reading.Remaining <= ShortWindowExhaustedBelow && exhaustedAt.IsZero() {
			exhaustedAt = reading.ObservedAt
			summary.exhausted = true
		}
	}
	closeExhausted(end)
	return summary
}
