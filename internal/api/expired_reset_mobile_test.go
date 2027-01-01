package api

import (
	"testing"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store"
)

// A reset that expires unused has no pending request to carry its collector,
// yet phones only accept reset alerts that name a supported one. The tag
// needs both the account setting and the current reading.
func TestExpiredUnusedResetAlertReachesPhones(t *testing.T) {
	for _, tc := range []struct{ account, reading bool }{
		{true, true}, {true, false}, {false, true}, {false, false},
	} {
		appServer := tc.account && tc.reading
		s, db, snapshot := redemptionServer(t, "codex")
		now := snapshot.ObservedAt
		provider := s.config.Providers["main"]
		provider.CodexAppServer = tc.account
		provider.BankedResets = config.BankedResets{OnExpiry: "redeem"}
		s.config.Providers["main"] = provider
		s.config.UsageMonitor = config.UsageMonitor{Enabled: true, PollInterval: "1h"}
		s.config.Notifications = config.Notifications{Enabled: true, Events: []string{domain.EventResetRedeemFailed}}
		notifier := &redemptionNotifier{}
		s.notifier = notifier
		snapshot.CodexAppServer = tc.reading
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
		if got := notifier.events[0].Data["collector"] == "codex-app-server"; got != appServer {
			t.Fatalf("account=%v reading=%v: collector=%q", tc.account, tc.reading, notifier.events[0].Data["collector"])
		}
		if got := s.mobileEventAllowed(notifier.events[0]); got != appServer {
			t.Fatalf("account=%v reading=%v: phones allowed=%v, data=%v", tc.account, tc.reading, got, notifier.events[0].Data)
		}
	}
}
