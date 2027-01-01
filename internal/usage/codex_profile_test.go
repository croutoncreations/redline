package usage_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/usage"
)

// A Codex profile's lockout is keyed on its directory, which is case
// sensitive (every macOS home is under /Users). A 429 must hold that
// profile's next request and redemption, including after a restart.
func TestCodexProfileRateLimitGatesRequestsAndSurvivesRestart(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	lockouts := filepath.Join(t.TempDir(), "usage-lockouts.json")
	native := &fakeSource{name: "native", results: []sourceResult{
		{err: retryAfterError(time.Hour)}, {snapshot: snapshot("native", now)}, {snapshot: snapshot("native", now)},
	}}
	provider := config.Provider{Provider: "codex", UsageSource: "native", CodexAppServer: true,
		CodexHome: filepath.Join(t.TempDir(), "Users", ".codex-Work")}
	manager := usage.NewManager(&fakeSource{name: "openusage"}, native, func() time.Time { return now })
	manager.SetLockoutPath(lockouts)

	if _, _, err := manager.Fetch(context.Background(), "codex-work", provider); err == nil {
		t.Fatal("expected the 429")
	}
	if until := manager.LoginBlockedUntil(provider); !until.Equal(now.Add(time.Hour)) {
		t.Errorf("LoginBlockedUntil = %v, want %v", until, now.Add(time.Hour))
	}
	if _, _, err := manager.Fetch(context.Background(), "codex-work", provider); err == nil || native.calls != 1 {
		t.Fatalf("sent a request inside Retry-After: calls=%d err=%v", native.calls, err)
	}
	restarted := usage.NewManager(&fakeSource{name: "openusage"}, native, func() time.Time { return now })
	restarted.SetLockoutPath(lockouts)
	if _, _, err := restarted.Fetch(context.Background(), "codex-work", provider); err == nil || native.calls != 1 {
		t.Fatalf("sent a request inside Retry-After after a restart: calls=%d err=%v", native.calls, err)
	}
}
