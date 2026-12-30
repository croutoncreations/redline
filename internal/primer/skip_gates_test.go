package primer_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/primer"
)

type brokenRunCount struct{ primer.Store }

func (brokenRunCount) ActiveRunCount(context.Context, string) (int, error) {
	return 0, errors.New("database is locked")
}

// A ping spends allowance, so it must not be sent when Redline cannot tell that
// it is safe. Forcing a ping overrides an open window or an active run, and
// nothing else.
func TestForcedPingStillRespectsSafetyGates(t *testing.T) {
	const (
		paused    = "Account paused or status unavailable."
		stale     = "Waiting for fresh five-hour usage."
		noWeekly  = "Weekly usage unavailable."
		exhausted = "Weekly allowance exhausted."
	)
	type setup struct {
		h        *harness
		snapshot decision.UsageSnapshot
		err      error
	}
	pausedAs := func(value bool, err error) func(*setup) {
		return func(s *setup) {
			s.h.service.Paused = func(context.Context, string) (bool, error) { return value, err }
		}
	}
	observed := func(age time.Duration) func(*setup) {
		return func(s *setup) { s.snapshot.ObservedAt = s.h.now.Add(-age) }
	}
	for _, test := range []struct {
		name   string
		change func(*setup)
		// skip is the recorded reason, or empty when the ping must be sent.
		skip string
	}{
		{name: "healthy idle account", change: func(*setup) {}},
		{name: "not paused", change: pausedAs(false, nil)},
		{name: "paused", change: pausedAs(true, nil), skip: paused},
		{name: "pause status unreadable", change: pausedAs(false, errors.New("database is locked")), skip: paused},
		{name: "active runs uncountable", change: func(s *setup) {
			s.h.service.Store = brokenRunCount{s.h.db}
		}, skip: "Cannot check active jobs."},
		{name: "usage fetch failed", change: func(s *setup) { s.err = errors.New("rate limited") }, skip: stale},
		{name: "sample five minutes old", change: observed(5 * time.Minute)},
		{name: "sample too old", change: observed(5*time.Minute + time.Second), skip: stale},
		{name: "sample a minute ahead", change: observed(-time.Minute)},
		{name: "sample too far ahead", change: observed(-time.Minute - time.Second), skip: stale},
		{name: "five-hour window unreadable", change: func(s *setup) {
			s.snapshot.ShortWindowUnavailable = true
		}, skip: stale},
		{name: "no five-hour information", change: func(s *setup) {
			s.snapshot.ShortWindowNotStarted = false
		}, skip: stale},
		{name: "five-hour window already past its reset", change: func(s *setup) {
			s.snapshot.ShortWindowNotStarted = false
			s.snapshot.Short = &decision.UsageWindow{Remaining: 1, ResetsAt: s.h.now}
		}, skip: stale},
		{name: "weekly usage unreadable", change: func(s *setup) {
			// A leftover remaining figure must not count as a reading.
			s.snapshot.WeeklyUnavailable = true
		}, skip: noWeekly},
		{name: "weekly allowance used up", change: func(s *setup) {
			s.snapshot.Weekly.Remaining = 0
		}, skip: exhausted},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := newHarness(t)
			s := &setup{h: h, snapshot: decision.UsageSnapshot{
				ObservedAt: h.now, ShortWindowNotStarted: true,
				Weekly: decision.UsageWindow{Remaining: .5},
			}}
			test.change(s)
			h.service.Refresh = func(context.Context, string) (decision.UsageSnapshot, error) {
				return s.snapshot, s.err
			}

			got, err := h.service.PingNow(context.Background(), "claude-main", true)
			if err != nil {
				t.Fatal(err)
			}
			want, pings := domain.PrimerSkipped, 0
			if test.skip == "" {
				want, pings = domain.PrimerFired, 1
			}
			if got.Outcome != want || h.pinger.count() != pings {
				t.Fatalf("outcome=%s reason=%q pings=%d, want %s with %d pings",
					got.Outcome, got.Reason, h.pinger.count(), want, pings)
			}
			if test.skip == "" {
				return
			}
			stored := h.attempts(t)
			if len(stored) != 1 || stored[0].Outcome != domain.PrimerSkipped || stored[0].Reason != test.skip {
				t.Fatalf("stored attempts=%#v, want one skipped with reason %q", stored, test.skip)
			}
		})
	}
}
