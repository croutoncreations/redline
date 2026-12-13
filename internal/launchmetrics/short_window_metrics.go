package launchmetrics

import (
	"time"

	"github.com/croutoncreations/redline/internal/store"
)

// ShortWindowExhaustedBelow is the 5-hour remaining fraction at or under
// which a window counts as used up.
const ShortWindowExhaustedBelow = 0.01

// ShortWindowMetrics describes the 5-hour windows seen for one account.
type ShortWindowMetrics struct {
	// Windows is how many distinct 5-hour windows were read.
	Windows int `json:"windows"`
	// Exhausted is how many of them were read at or under 1% left.
	Exhausted int `json:"exhausted"`
	// ExhaustedRate is Exhausted / Windows: how often this pool's 5-hour
	// limit was reached.
	ExhaustedRate float64 `json:"exhausted_rate"`
	// MinutesExhausted adds up, per exhausted window, the time from the
	// first reading at the limit to the window's reset: roughly how long
	// the pool sat blocked.
	MinutesExhausted float64 `json:"minutes_exhausted"`
	// LowestRemaining is the least left in any window read.
	LowestRemaining *float64 `json:"lowest_remaining,omitempty"`
}

// shortWindowShift is how far a reading's reset must move from the current
// window's for it to start a new window. Sources that derive the reset from
// "seconds until reset" drift by seconds between polls, and a new 5-hour
// window resets hours later than the last one.
const shortWindowShift = time.Hour

// SummarizeShortWindows splits readings into 5-hour windows by their reset
// time and counts the windows that ran out. Readings must be oldest first.
func SummarizeShortWindows(readings []store.ShortWindowReading, until time.Time) ShortWindowMetrics {
	var metrics ShortWindowMetrics
	type window struct {
		exhaustedAt time.Time
		resetsAt    time.Time
		// endsAt is the reset, or the first reading of the next window when
		// an early (banked) reset replaced this one sooner.
		endsAt time.Time
	}
	var windows []*window
	for _, reading := range readings {
		var item *window
		if len(windows) > 0 {
			last := windows[len(windows)-1]
			if shift := reading.ResetsAt.Sub(last.resetsAt); shift < shortWindowShift && shift > -shortWindowShift {
				item = last
			} else if reading.ObservedAt.Before(last.endsAt) {
				last.endsAt = reading.ObservedAt
			}
		}
		if item == nil {
			item = &window{resetsAt: reading.ResetsAt, endsAt: reading.ResetsAt}
			windows = append(windows, item)
		}
		if metrics.LowestRemaining == nil || reading.Remaining < *metrics.LowestRemaining {
			lowest := reading.Remaining
			metrics.LowestRemaining = &lowest
		}
		if reading.Remaining <= ShortWindowExhaustedBelow && item.exhaustedAt.IsZero() {
			item.exhaustedAt = reading.ObservedAt
		}
	}
	metrics.Windows = len(windows)
	for _, item := range windows {
		if item.exhaustedAt.IsZero() {
			continue
		}
		metrics.Exhausted++
		end := item.endsAt
		if end.After(until) {
			end = until
		}
		if end.After(item.exhaustedAt) {
			metrics.MinutesExhausted += end.Sub(item.exhaustedAt).Minutes()
		}
	}
	if metrics.Windows > 0 {
		metrics.ExhaustedRate = float64(metrics.Exhausted) / float64(metrics.Windows)
	}
	return metrics
}
