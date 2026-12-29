package config

import (
	"path/filepath"
	"testing"
)

func TestProviderInputs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "windows.json")
	for _, p := range []Provider{{Provider: "codex", CodexAppServer: true, CodexHome: t.TempDir()}, {Provider: "codex", CodexAppServer: true}, {Provider: "claude", ClaudeStatusLineFile: path}} {
		if err := validateAccountFields("test", p); err != nil || p.EffectiveUsageSource() != "native" {
			t.Fatalf("valid input: %v, %s", err, p.EffectiveUsageSource())
		}
		m := ManagedAccountFrom("test", p)
		b, err := encodeManagedAccounts([]ManagedAccount{m})
		if err != nil {
			t.Fatal(err)
		}
		accounts, err := decodeManagedAccounts(b, "test")
		if err != nil {
			t.Fatal(err)
		}
		got := accounts[0].ProviderConfig()
		if got.CodexHome != p.CodexHome || got.CodexAppServer != p.CodexAppServer || got.ClaudeStatusLineFile != p.ClaudeStatusLineFile {
			t.Fatal("lost input on round trip")
		}
	}
	for _, p := range []Provider{{Provider: "codex", ClaudeStatusLineFile: path}, {Provider: "claude", CodexAppServer: true}, {Provider: "claude", ClaudeStatusLineFile: "relative"}, {Provider: "claude", ClaudeStatusLineFile: path, UsageSource: "auto"}, {Provider: "codex", CodexAppServer: true, UsageSource: "openusage", OpenUsageURL: DefaultOpenUsageURL}} {
		if err := validateAccountFields("test", p); err == nil {
			t.Errorf("accepted invalid settings: %+v", p)
		}
	}
}

func TestCodexAppServerRequiresOneDefaultLogin(t *testing.T) {
	for _, other := range []Provider{{Provider: "codex", UsageSource: "native"}, {Provider: "codex", CodexAppServer: true}, {Provider: "codex", UsageSource: "auto"}} {
		for _, id := range []string{"a", "z"} {
			accounts := map[string]Provider{id: {Provider: "codex", CodexAppServer: true}, "middle": other}
			if _, err := accountIdentityConflicts(accounts, map[string]bool{}); err == nil {
				t.Fatalf("accepted duplicate login: %s", id)
			}
		}
	}
}

func TestCodexAppServerDistinctHomes(t *testing.T) {
	work := Provider{Provider: "codex", CodexAppServer: true, CodexHome: t.TempDir()}
	accounts := map[string]Provider{"default": {Provider: "codex", CodexAppServer: true}, "work": work}
	if _, err := accountIdentityConflicts(accounts, nil); err != nil {
		t.Fatal(err)
	}
	accounts["alias"] = work
	if _, err := accountIdentityConflicts(accounts, nil); err == nil {
		t.Fatal("duplicate profile accepted")
	}
	work.CodexHome = "relative"
	if validateAccountFields("work", work) == nil {
		t.Fatal("relative profile accepted")
	}
}
