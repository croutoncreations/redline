package store

import "time"

// rolloverShift is how far resets_at must move forward to count as a new
// window. Sources that derive resets_at from now + reset_after_seconds jitter
// by seconds between polls; a real rollover moves it by a whole period.
const rolloverShift = time.Hour

// rolloverJitter is how far before the old reset estimate a new window can be
// seen and still count as scheduled: estimates drift by seconds between polls.
const rolloverJitter = time.Minute

// RolloverKind says whether the old window ran out its clock or was replaced
// before its scheduled end (a redeemed banked reset or a provider reset).
type RolloverKind string

const (
	RolloverScheduled RolloverKind = "scheduled"
	RolloverEarly     RolloverKind = "early"
)

// Rollover is one observed weekly window ending, with the allowance that was
// still unused at the last reading before it ended.
type Rollover struct {
	Kind RolloverKind `json:"kind"`
	// WindowEndedAt is the old window's reported reset time.
	WindowEndedAt time.Time `json:"window_ended_at"`
	// FinalRemaining is the fraction (0-1) left at the last reading of the
	// old window. Usage between that reading and the reset is unseen, so it
	// is an upper bound on what actually went unused.
	FinalRemaining float64   `json:"final_remaining"`
	FinalPercent   float64   `json:"final_remaining_percent"`
	LastObservedAt time.Time `json:"last_observed_at"`
	// ObservationGapSeconds is how long before the window ended the last
	// reading was taken: before its reset time when scheduled, before the
	// first new-window reading when early.
	ObservationGapSeconds int64     `json:"observation_gap_seconds"`
	NewWindowObservedAt   time.Time `json:"new_window_observed_at"`
	NewWindowResetsAt     time.Time `json:"new_window_resets_at"`
	NewWindowRemaining    float64   `json:"new_window_remaining"`
	// PeriodSeconds is the ended window's length as recorded on its last
	// reading: a week, or a billing month for Cursor.
	PeriodSeconds int64 `json:"period_seconds,omitempty"`
}

// DetectRollovers finds weekly window rollovers in one account's readings,
// which must be ordered oldest first. Only rollovers whose new window is
// first observed in [since, until) are returned.
func DetectRollovers(observations []WeeklyObservation, since, until time.Time) []Rollover {
	rollovers, _ := detectRollovers(observations, since, until)
	return rollovers
}

// detectRollovers is DetectRollovers that also returns the reading the next
// one would be paired with (nil if none), so an incremental refresh resumes
// exactly where a full pass would be.
func detectRollovers(observations []WeeklyObservation, since, until time.Time) ([]Rollover, *WeeklyObservation) {
	rollovers := make([]Rollover, 0)
	var previous *WeeklyObservation
	for index := range observations {
		current := &observations[index]
		if !usableForRollover(*current) {
			continue
		}
		// Two sources can report at the same instant and disagree about the
		// reset; a window seen for no time at all didn't end, so keep pairing
		// with the earlier reading.
		if previous != nil && current.ResetsAt.Sub(previous.ResetsAt) >= rolloverShift && current.ObservedAt.Equal(previous.ObservedAt) {
			continue
		}
		if previous != nil && current.ResetsAt.Sub(previous.ResetsAt) >= rolloverShift &&
			!current.ObservedAt.Before(since) && current.ObservedAt.Before(until) {
			kind := RolloverScheduled
			if current.ObservedAt.Before(previous.ResetsAt.Add(-rolloverJitter)) {
				kind = RolloverEarly
			}
			gap := previous.ResetsAt.Sub(previous.ObservedAt)
			if kind == RolloverEarly {
				gap = current.ObservedAt.Sub(previous.ObservedAt)
			}
			rollovers = append(rollovers, Rollover{
				Kind:                  kind,
				WindowEndedAt:         previous.ResetsAt,
				FinalRemaining:        previous.Remaining,
				FinalPercent:          RoundPercent(previous.Remaining),
				LastObservedAt:        previous.ObservedAt,
				ObservationGapSeconds: max(int64(gap/time.Second), 0),
				NewWindowObservedAt:   current.ObservedAt,
				NewWindowResetsAt:     current.ResetsAt,
				NewWindowRemaining:    current.Remaining,
				PeriodSeconds:         previous.PeriodSeconds,
			})
		}
		previous = current
	}
	return rollovers, previous
}

// usableForRollover is whether a reading reports a live window: readings with
// no weekly limit or marked stale by their source are skipped, never paired.
func usableForRollover(observation WeeklyObservation) bool {
	return !observation.Unavailable && !observation.Stale && !observation.ResetsAt.IsZero()
}

// RoundPercent turns a 0-1 fraction into a percentage with two decimals.
func RoundPercent(fraction float64) float64 {
	return float64(int64(fraction*10000+0.5)) / 100
}
