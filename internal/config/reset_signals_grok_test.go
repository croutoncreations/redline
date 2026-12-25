package config_test

import (
	"testing"

	"github.com/croutoncreations/redline/internal/config"
)

func TestGrokResetSignalsAreConfiguredSeparately(t *testing.T) {
	for name, tc := range map[string]struct {
		yaml               string
		valid              bool
		codex, grok string
		notifies           bool
	}{
		"codex keys mean codex": {"  enabled: true\n  firesale: auto\n", true, "auto", "off", false},
		"grok alone":     {"  grok:\n    enabled: true\n", true, "off", "notify", true},
		"both":                  {"  enabled: true\n  firesale: \"off\"\n  grok:\n    enabled: true\n    notify: false\n    firesale: auto\n", true, "off", "auto", false},
		"needs its own enabled": {"  enabled: true\n  grok:\n    firesale: auto\n", false, "", "", false},
		"bad mode":              {"  grok:\n    enabled: true\n    firesale: maybe\n", false, "", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := config.Load(writeConfig(t, validConfig+"\nreset_signals:\n"+tc.yaml))
			if !tc.valid {
				if err == nil {
					t.Fatal("invalid config accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got := cfg.ResetSignalsFor("grok")
			if len(cfg.Warnings) > 0 || !cfg.ResetSignalsEnabled() || cfg.ResetSignalsFiresale() != tc.codex || got.FiresaleMode() != tc.grok || got.Notifies() != tc.notifies {
				t.Fatalf("codex=%s grok=%+v warnings=%v", cfg.ResetSignalsFiresale(), got, cfg.Warnings)
			}
			if cfg.ResetSignalsFor("claude").Enabled {
				t.Fatal("claude has no public reset tracking")
			}
		})
	}
}
