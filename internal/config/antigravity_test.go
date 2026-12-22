package config_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/croutoncreations/redline/internal/config"
)

func TestAntigravityAccountsValidate(t *testing.T) {
	cfg, err := config.Load(writeConfig(t, claudeConfig))
	if err != nil {
		t.Fatal(err)
	}
	good := []config.ManagedAccount{
		{ID: "agy-gemini", Provider: "antigravity", AntigravityPool: "gemini"},
		{ID: "agy-partner", Provider: "antigravity", AntigravityPool: "Partner", AgyPath: "~/.local/bin/agy"},
	}
	loaded, err := cfg.WithManagedAccounts(good)
	if err != nil {
		t.Fatalf("valid accounts: %v", err)
	}
	if got := loaded.Providers["agy-gemini"].EffectiveUsageSource(); got != "native" {
		t.Fatalf("usage source = %q, want native: OpenUsage has no Antigravity card", got)
	}
	cases := map[string]config.ManagedAccount{
		"require antigravity_pool":           {ID: "a1", Provider: "antigravity"},
		"must be gemini or partner":          {ID: "a2", Provider: "antigravity", AntigravityPool: "claude"},
		"usage_source must be native":        {ID: "a3", Provider: "antigravity", AntigravityPool: "gemini", UsageSource: "openusage", OpenUsageURL: "http://127.0.0.1:6736"},
		"openusage_card is not supported":    {ID: "a4", Provider: "antigravity", AntigravityPool: "gemini", OpenUsageCard: "antigravity"},
		"absolute path":                      {ID: "a5", Provider: "antigravity", AntigravityPool: "gemini", AgyPath: "bin/agy"},
		"antigravity_pool is only for":       {ID: "a6", Provider: "claude", AntigravityPool: "gemini"},
		"agy_path is only for":               {ID: "a7", Provider: "codex", AgyPath: "/usr/local/bin/agy"},
		"claude_config_dir is only for":      {ID: "a8", Provider: "antigravity", AntigravityPool: "gemini", ClaudeConfigDir: "~/.claude-cc-x"},
		"api_credits settings apply only to": {ID: "a9", Provider: "antigravity", AntigravityPool: "gemini", APICredits: &config.APICredits{}},
	}
	for want, account := range cases {
		if _, err := cfg.WithManagedAccounts([]config.ManagedAccount{account}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: err = %v, want it to mention %q", account, err, want)
		}
	}
}

// Snapshots are stored, and every client matches, under the exact name.
func TestAntigravityProviderNameIsExact(t *testing.T) {
	path := writeConfig(t, strings.Replace(claudeConfig, "providers:\n", "providers:\n  agy:\n    provider: Antigravity\n    antigravity_pool: gemini\n    window_weekly_cost: 0.1\n", 1))
	if _, err := config.Load(path); err == nil || !strings.Contains(err.Error(), `must be written "antigravity"`) {
		t.Fatalf("err = %v", err)
	}
}

// Two config-file accounts on one pool would each schedule work against the
// same quota; unlike older doubled Claude cards, that is refused, not a
// warning.
func TestConfigFileAntigravityPoolReadTwiceIsRefused(t *testing.T) {
	_, err := config.Load(writeConfig(t, `
database: redline.db
active_policy: standard
providers:
  agy-a:
    provider: antigravity
    antigravity_pool: gemini
    window_weekly_cost: 0.10
  agy-b:
    provider: antigravity
    antigravity_pool: gemini
    window_weekly_cost: 0.10
policies:
  standard:
    trigger_margin: 0.02
    rolling_reserve: 0.25
`))
	if !errors.Is(err, config.ErrAccountConflict) {
		t.Fatalf("err = %v", err)
	}
}

func TestOneAntigravityPoolReadTwiceIsAConflict(t *testing.T) {
	err := config.ValidateAccountIdentities(map[string]config.Provider{
		"a": {Provider: "antigravity", AntigravityPool: "gemini"},
		"b": {Provider: "antigravity", AntigravityPool: "GEMINI"},
	})
	if !errors.Is(err, config.ErrAccountConflict) || !strings.Contains(err.Error(), "Antigravity gemini pool") {
		t.Fatalf("err = %v", err)
	}
	if err := config.ValidateAccountIdentities(map[string]config.Provider{
		"a": {Provider: "antigravity", AntigravityPool: "gemini"},
		"b": {Provider: "antigravity", AntigravityPool: "partner"},
	}); err != nil {
		t.Fatalf("one account per pool: %v", err)
	}
}
