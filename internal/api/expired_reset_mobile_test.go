package api

import (
	"testing"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store"
)

// A reset that expires unused has no pending request to carry its collector,
// yet phones only accept reset alerts that name a supported one.
func TestExpiredUnusedResetAlertReachesPhones(t *testing.T) {
	for _, appServer := range []bool{true, false} {
		s, db, snapshot := redemptionServer(t, "codex")
		now := snapshot.ObservedAt
		provider := s.config.Providers["main"]
		provider.CodexAppServer = appServer
		provider.BankedResets = config.BankedResets{OnExpiry: "redeem"}
		s.config.Providers["main"] = provider
		s.config.UsageMonitor = config.UsageMonitor{Enabled: true, PollInterval: "1h"}
		s.config.Notifications = config.Notifications{Enabled: true, Events: []string{domain.EventResetRedeemFailed}}
		notifier := &redemptionNotifier{}
		s.notifier = notifier
		snapshot.CodexAppServer = appServer
		snapshot.BankedResetDetails = nil // providers drop expired credits
		if err := db.SaveAutomaticBankedResetRedemption(t.Context(), store.AutomaticBankedResetRedemption{
			ProviderAccountID: "main", ResetID: "reset", ExpiresAt: now,
			LastAttemptAt: now.Add(-1), RetryAt: now, Outcome: "nothing_to_reset",
		}); err != nil {
			t.Fatal(err)
		}
		if err := s.redeemExpiringBankedReset(t.Context(), "main", provider, snapshot); err != nil {
			t.Fatal(err)
		}
		if len(notifier.events) != 1 || notifier.events[0].Data["reason"] != "expired unused" {
			t.Fatalf("events=%+v", notifier.events)
		}
		if got := s.mobileEventAllowed(notifier.events[0]); got != appServer {
			t.Fatalf("app server=%v: phones allowed=%v, data=%v", appServer, got, notifier.events[0].Data)
		}
	}
}
