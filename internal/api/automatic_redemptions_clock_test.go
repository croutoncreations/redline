package api

import (
	"errors"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/nativeusage"
)

// expiringResetHarness runs monitor-cycle reset handling against a clock that
// moves on every read, as the real one does. A frozen clock hides comparisons
// between two separate reads: automatic redemption once never fired because of
// one, while every frozen-clock test passed.
type expiringResetHarness struct {
	server   *Server
	snapshot decision.UsageSnapshot
	notifier *redemptionNotifier
	expires  time.Time
	calls    int
	outcome  string
	err      error
}

func newExpiringResetHarness(t *testing.T, provider string) *expiringResetHarness {
	t.Helper()
	s, _, snapshot := redemptionServer(t, provider)
	h := &expiringResetHarness{server: s, snapshot: snapshot, notifier: &redemptionNotifier{},
		expires: *snapshot.BankedResetDetails[0].ExpiresAt, outcome: "redeemed"}
	s.config.UsageMonitor.Enabled = true
	s.config.Notifications = config.Notifications{Enabled: true, Events: []string{domain.EventResetExpiring}}
	p := s.config.Providers["main"]
	p.BankedResets = config.BankedResets{OnExpiry: "redeem", RemindBefore: []string{}}
	s.config.Providers["main"] = p
	s.notifier = h.notifier
	s.redeemer = testRedeemer{prepare: func() nativeusage.RedeemRequest {
		return nativeusage.RedeemRequest{ResetID: "reset", RequestID: "key"}
	}, redeem: func(nativeusage.RedeemRequest) (nativeusage.RedeemResult, error) {
		h.calls++
		return nativeusage.RedeemResult{Outcome: h.outcome}, h.err
	}}
	return h
}

func (h *expiringResetHarness) cycle(t *testing.T, beforeExpiry time.Duration) {
	t.Helper()
	clock := h.expires.Add(-beforeExpiry)
	h.server.now = func() time.Time {
		clock = clock.Add(time.Microsecond)
		return clock
	}
	h.snapshot.ObservedAt = clock
	h.server.handleExpiringBankedResets(t.Context(), "main", h.server.config.Providers["main"], h.snapshot)
}

func (h *expiringResetHarness) redeemNowAlerts() int {
	count := 0
	for _, event := range h.notifier.events {
		if event.Type == domain.EventResetExpiring && event.Data["action"] == "redeem_now" {
			count++
		}
	}
	return count
}

func TestAutomaticRedemptionFiresWithMovingClock(t *testing.T) {
	for _, provider := range []string{"claude", "codex"} {
		t.Run(provider, func(t *testing.T) {
			h := newExpiringResetHarness(t, provider)
			h.cycle(t, 61*time.Minute)
			if h.calls != 0 {
				t.Fatalf("redeemed before the lead: calls=%d", h.calls)
			}
			h.cycle(t, 58*time.Minute)
			if h.calls != 1 {
				t.Fatalf("redeem calls=%d, want 1", h.calls)
			}
			if got := h.redeemNowAlerts(); got != 0 {
				t.Fatalf("redeem_now alerts=%d after success, want 0", got)
			}
		})
	}
}

func TestAutomaticRedemptionFallbackAlertWhenStillUnredeemed(t *testing.T) {
	h := newExpiringResetHarness(t, "claude")
	h.err = errors.New("offline")
	h.cycle(t, 58*time.Minute)
	h.cycle(t, 31*time.Minute)
	if h.calls != 2 || h.redeemNowAlerts() != 0 {
		t.Fatalf("early: calls=%d alerts=%d, want 2 and 0", h.calls, h.redeemNowAlerts())
	}
	h.cycle(t, 25*time.Minute)
	if h.calls != 3 || h.redeemNowAlerts() != 1 {
		t.Fatalf("overdue: calls=%d alerts=%d, want 3 and 1", h.calls, h.redeemNowAlerts())
	}
	// Retries continue, and the alert is sent once per deadline.
	h.cycle(t, 19*time.Minute)
	if h.calls != 4 || h.redeemNowAlerts() != 1 {
		t.Fatalf("later: calls=%d alerts=%d, want 4 and 1", h.calls, h.redeemNowAlerts())
	}
}

// A Mac that wakes shortly before expiry tries to redeem first; the alert is
// only for a reset that is still unspent afterwards.
func TestAutomaticRedemptionFallbackAlertFollowsTheAttempt(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		alerts int
	}{{"succeeds", nil, 0}, {"fails", errors.New("offline"), 1}} {
		t.Run(tc.name, func(t *testing.T) {
			h := newExpiringResetHarness(t, "claude")
			h.err = tc.err
			h.cycle(t, 10*time.Minute)
			if h.calls != 1 || h.redeemNowAlerts() != tc.alerts {
				t.Fatalf("calls=%d alerts=%d, want 1 and %d", h.calls, h.redeemNowAlerts(), tc.alerts)
			}
		})
	}
}

// Telemetry can keep listing a reset for a while after it was spent.
func TestNoRedeemNowAlertForSpentResetStillInTelemetry(t *testing.T) {
	for _, outcome := range []string{"redeemed", "gone"} {
		t.Run(outcome, func(t *testing.T) {
			h := newExpiringResetHarness(t, "codex")
			h.outcome = outcome
			for _, before := range []time.Duration{58, 50, 25, 5} {
				h.cycle(t, before*time.Minute)
			}
			if h.calls != 1 || h.redeemNowAlerts() != 0 {
				t.Fatalf("calls=%d alerts=%d, want 1 and 0", h.calls, h.redeemNowAlerts())
			}
		})
	}
}
