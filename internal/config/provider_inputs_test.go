package config

import (
	"path/filepath"
	"testing"
)

func TestProviderInputs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "windows.json")
	for _, p := range []Provider{{Provider: "codex", CodexAppServer: true}, {Provider: "claude", ClaudeStatusLineFile: path}} {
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
		if got.CodexAppServer != p.CodexAppServer || got.ClaudeStatusLineFile != p.ClaudeStatusLineFile {
			t.Fatal("lost input on round trip")
		}
	}
	for _, p := range []Provider{{Provider: "codex", ClaudeStatusLineFile: path}, {Provider: "claude", CodexAppServer: true}, {Provider: "claude", ClaudeStatusLineFile: "relative"}, {Provider: "claude", ClaudeStatusLineFile: path, UsageSource: "auto"}, {Provider: "codex", CodexAppServer: true, UsageSource: "openusage", OpenUsageURL: DefaultOpenUsageURL}} {
		if err := validateAccountFields("test", p); err == nil {
			t.Errorf("accepted invalid settings: %+v", p)
		}
	}
}
