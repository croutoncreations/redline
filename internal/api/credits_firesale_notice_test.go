package api

import (
	"context"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/apicredits"
	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/usage"
)

// savedKeys stands in for the Keychain, holding only synthetic values.
type savedKeys struct{}

func (savedKeys) Load(context.Context, string, string) (string, error) {
	return "sk-proj-SYNTHETIC", nil
}
func (savedKeys) Replace(context.Context, string, string, string) error { return nil }
func (savedKeys) Clear(context.Context, string, string) error           { return nil }

// A credits firesale is about money that is about to lapse. It has no weekly
// pace, and the balance's "pace gap" is negative once most of it is spent.
func TestCreditsFiresaleNoticeNamesTheExpiringCredit(t *testing.T) {
	s, _, notifier := creditsAlertServer(t)
	s.SetAPICredits(apicredits.Client{}, savedKeys{})
	s.config.ActivePolicy = "standard"
	s.config.Policies = map[string]config.Policy{"standard": {}}
	now := s.now()
	effective, expires := now.Add(-28*24*time.Hour), now.Add(48*time.Hour)
	snapshot := decision.UsageSnapshot{Provider: "openai-api-credits", Source: "native", ObservedAt: now,
		Weekly: decision.UsageWindow{Remaining: .05, ResetsAt: expires, PeriodSeconds: 30 * 24 * 60 * 60},
		Credits: &decision.CreditsBalance{PromoRemaining: 5.5, PromoGranted: 110, MinPromoBalance: 5,
			EffectiveAt: &effective, ExpiresAt: &expires, FiresaleWindowSeconds: 72 * 60 * 60}}
	source := freshRedemptionSource{fetch: func() decision.UsageSnapshot { return snapshot }}
	s.usageSources = usage.NewManager(source, source, s.now)

	if err := s.dispatchAutomatic(context.Background(), "openai-credits"); err != nil {
		t.Fatal(err)
	}
	if len(notifier.events) != 1 || notifier.events[0].Type != domain.EventFiresaleStarted {
		t.Fatalf("events = %+v", notifier.events)
	}
	want := "Promotional API credit expires Sat 12:00 UTC. All job tiers unlocked."
	if got := notifier.events[0].Message; got != want {
		t.Fatalf("message = %q, want %q", got, want)
	}
}
