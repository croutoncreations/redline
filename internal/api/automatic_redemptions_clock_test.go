package api

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/nativeusage"
	"github.com/croutoncreations/redline/internal/store"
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

// Several resets can come due together, for example after the Mac wakes. Only
// one is spent per cycle, so the one that expires first must go first.
func TestAutomaticRedemptionSpendsEarliestExpiryFirst(t *testing.T) {
	for _, ids := range [][]string{{"far", "near"}, {"near", "far"}} {
		s, _, snapshot := redemptionServer(t, "codex")
		now := snapshot.ObservedAt
		expiries := map[string]time.Time{"far": now.Add(50 * time.Minute), "near": now.Add(4 * time.Minute)}
		var state automaticResetState
		for _, id := range ids {
			expires := expiries[id]
			state.details = append(state.details, decision.BankedReset{ID: id, ResetsLeft: 1, ExpiresAt: &expires})
		}
		if got, _ := s.nextAutomaticBankedReset(s.config.Providers["main"], state, now); got.ID != "near" {
			t.Fatalf("order %v selected %q, want near", ids, got.ID)
		}
	}
}

// The alert must go out on the last cycle before expiry even when the usual
// margin would fall between two cycles.
func TestAutomaticRedemptionFallbackAlertBeforeLastCycle(t *testing.T) {
	for _, tc := range []struct {
		name, lead, poll string
		before           time.Duration
	}{
		{"short lead", "8m", "5m", 4*time.Minute + 30*time.Second},
		{"slow poll", "1h", "1h", 50 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newExpiringResetHarness(t, "claude")
			h.err = errors.New("offline")
			h.server.config.UsageMonitor.PollInterval = tc.poll
			p := h.server.config.Providers["main"]
			p.BankedResets.RedeemLead = tc.lead
			h.server.config.Providers["main"] = p
			h.cycle(t, tc.before)
			if h.calls != 1 || h.redeemNowAlerts() != 1 {
				t.Fatalf("calls=%d alerts=%d, want 1 and 1", h.calls, h.redeemNowAlerts())
			}
		})
	}
}

// Monitor cycles start a little early or late. A retry must not be skipped
// because the next cycle came milliseconds inside the five-minute limit.
func TestAutomaticRedemptionRetriesOnSlightlyEarlyCycle(t *testing.T) {
	h := newExpiringResetHarness(t, "claude")
	h.err = errors.New("offline")
	h.cycle(t, 58*time.Minute)
	h.cycle(t, 53*time.Minute+200*time.Millisecond)
	if h.calls != 2 {
		t.Fatalf("calls=%d, want 2", h.calls)
	}
}

type hookNotifier struct {
	hook func(domain.NotificationEvent)
}

func (n hookNotifier) Notify(_ context.Context, e domain.NotificationEvent) error {
	n.hook(e)
	return nil
}

// A slow notification hook runs before the spend when an earlier reset has just
// expired. Turning automatic use off meanwhile, or clearing the saved setting
// that allowed it, must stop the spend.
func TestAutomaticRedemptionRespectsSettingsSavedDuringHook(t *testing.T) {
	for _, change := range []string{"off", "cleared"} {
		t.Run(change, func(t *testing.T) {
			h := newExpiringResetHarness(t, "claude")
			s := h.server
			s.config.Notifications.Events = []string{domain.EventResetRedeemFailed}
			p := s.config.Providers["main"]
			p.BankedResets.OnExpiry = "notify"
			s.config.Providers["main"] = p
			at := h.expires.Add(-20 * time.Minute)
			save := func(action string) {
				if err := s.store.SaveBankedResetSettings(t.Context(), store.BankedResetSettings{
					ProviderAccountID: "main", Login: config.MeteringIdentity(p), OnExpiry: action, RedeemLead: "1h", UpdatedAt: at,
				}); err != nil {
					t.Error(err)
				}
			}
			save("redeem")
			if err := s.store.SaveAutomaticBankedResetRedemption(t.Context(), store.AutomaticBankedResetRedemption{
				ProviderAccountID: "main", ResetID: "earlier", ExpiresAt: at.Add(-time.Minute),
				LastAttemptAt: at.Add(-10 * time.Minute), RetryAt: at.Add(-5 * time.Minute), Outcome: "failed",
			}); err != nil {
				t.Fatal(err)
			}
			hooks := 0
			s.notifier = hookNotifier{func(domain.NotificationEvent) {
				hooks++
				if change == "off" {
					save("off")
				} else if err := s.store.ClearBankedResetSettings(t.Context(), "main"); err != nil {
					t.Error(err)
				}
			}}
			h.cycle(t, 20*time.Minute)
			if hooks != 1 || h.calls != 0 {
				t.Fatalf("hooks=%d redeem calls=%d, want 1 and 0", hooks, h.calls)
			}
		})
	}
}

// After a redemption, a count reported before it still includes the spent
// reset. Alerting from that count would name the spent reset's deadline, and
// following the alert would spend a different reset that is good for months.
func TestNoRedeemNowAlertFromCountOlderThanRedemption(t *testing.T) {
	for _, tc := range []struct {
		name   string
		extra  []string // unspent resets sharing the spent one's deadline
		alerts int
	}{{"only a later reset remains", nil, 0}, {"another expiring reset remains", []string{"second"}, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			h := newExpiringResetHarness(t, "codex")
			h.cycle(t, 58*time.Minute)
			if h.calls != 1 {
				t.Fatalf("calls=%d, want 1", h.calls)
			}
			later := h.expires.Add(60 * 24 * time.Hour)
			details := []decision.BankedReset{{ID: "later", ResetsLeft: 1, ExpiresAt: &later}}
			for _, id := range tc.extra {
				details = append(details, decision.BankedReset{ID: id, ResetsLeft: 1, ExpiresAt: &h.expires})
			}
			count := len(details) + 1
			h.snapshot.BankedResetDetails = details
			h.snapshot.BankedResets, h.snapshot.BankedResetsExpireAt = &count, &h.expires
			p := h.server.config.Providers["main"]
			p.BankedResets.OnExpiry = "notify"
			h.server.config.Providers["main"] = p
			clock := h.expires.Add(-50 * time.Minute)
			h.server.now = func() time.Time { clock = clock.Add(time.Microsecond); return clock }
			h.snapshot.ObservedAt = h.expires.Add(-59 * time.Minute)
			h.server.handleExpiringBankedResets(t.Context(), "main", p, h.snapshot)
			if got := h.redeemNowAlerts(); got != tc.alerts {
				t.Fatalf("alerts=%d, want %d: %+v", got, tc.alerts, h.notifier.events)
			}
			for _, event := range h.notifier.events {
				if event.Type != domain.EventResetExpiring {
					continue
				}
				if event.Data["reset_id"] == "aggregate" || event.Data["count"] != "1" {
					t.Fatalf("alert used the old count: %+v", event)
				}
			}
			// A count observed after the redemption is trusted again.
			if tc.alerts == 0 {
				h.snapshot.ObservedAt = clock
				h.server.handleExpiringBankedResets(t.Context(), "main", p, h.snapshot)
				if got := h.redeemNowAlerts(); got != 1 {
					t.Fatalf("alerts from a newer count=%d, want 1", got)
				}
			}
		})
	}
}
