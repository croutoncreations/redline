package config_test

import (
	"strings"
	"testing"

	"github.com/croutoncreations/redline/internal/config"
)

func TestResetSignalProvidersConfiguration(t *testing.T) {
	for _, tc := range []struct{ yaml, want string }{
		{"", "codex"},
		{"  providers: [codex, grok]\n", "codex,grok"},
		{"  providers: [Grok, grok]\n", "grok"},
		{"  providers: []\n", ""},
		{"  providers: [claude]\n", ""},
		{"  providers: [\"\"]\n", ""},
	} {
		t.Run(strings.TrimSpace(tc.yaml), func(t *testing.T) {
			cfg, err := config.Load(writeConfig(t, validConfig+"\nreset_signals:\n  enabled: true\n"+tc.yaml))
			if tc.want == "" {
				if err == nil || !strings.Contains(err.Error(), "reset_signals providers") {
					t.Fatalf("err=%v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(cfg.ResetSignalsProviders(), ","); got != tc.want {
				t.Fatalf("providers=%q want %q", got, tc.want)
			}
		})
	}
}
