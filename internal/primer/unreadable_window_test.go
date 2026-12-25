package primer_test

import (
	"context"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/domain"
)

// A sample whose five hour window could not be read says nothing about
// whether the ping opened one. It must not be recorded as "no open window",
// which counts as a failed ping, alerts, and re-arms reset mode.
func TestUnreadableWindowDoesNotFailAPing(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.observe(nil)
	for range 3 {
		if _, err := h.service.PingNow(ctx, "claude-main", false); err != nil {
			t.Fatal(err)
		}
		h.now = h.now.Add(31 * time.Minute)
		h.snapshot = &decision.UsageSnapshot{
			Provider: "claude", ObservedAt: h.now, ShortWindowUnavailable: true,
			Weekly: decision.UsageWindow{Remaining: .8, ResetsAt: h.now.Add(72 * time.Hour)},
		}
		h.service.Tick(ctx)
		if got := h.attempts(t)[0]; got.Verification != domain.PrimerVerifyUnknown || got.Failed() {
			t.Fatalf("verification=%q failed=%v reason=%q, want unknown", got.Verification, got.Failed(), got.Reason)
		}
		h.now = h.now.Add(6 * time.Hour)
		h.observe(nil)
	}
	if len(h.notified) != 0 {
		t.Fatalf("notified=%#v, want no primer failure alert", h.notified)
	}
}

// An unreadable sample is not a verdict: a readable one arriving before the
// give-up deadline still verifies the ping.
func TestUnreadableWindowIsVerifiedByALaterReadableSample(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.observe(nil)
	if _, err := h.service.PingNow(ctx, "claude-main", false); err != nil {
		t.Fatal(err)
	}
	reset := h.now.Add(5 * time.Hour)
	h.now = h.now.Add(2 * time.Minute)
	h.snapshot = &decision.UsageSnapshot{
		Provider: "claude", ObservedAt: h.now, ShortWindowUnavailable: true,
		Weekly: decision.UsageWindow{Remaining: .8, ResetsAt: h.now.Add(72 * time.Hour)},
	}
	h.service.Tick(ctx)
	if got := h.attempts(t)[0]; got.Verification != domain.PrimerVerifyPending {
		t.Fatalf("verification=%q, want still pending", got.Verification)
	}
	h.now = h.now.Add(4 * time.Minute)
	h.observe(&reset)
	h.service.Tick(ctx)
	if got := h.attempts(t)[0]; got.Verification != domain.PrimerVerified {
		t.Fatalf("verification=%q reason=%q, want verified", got.Verification, got.Reason)
	}
}
