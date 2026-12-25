package config_test

import (
	"testing"

	"github.com/croutoncreations/redline/internal/config"
)

func TestMuseCodeResetSignalsAreConfiguredSeparately(t *testing.T) {
	for name, tc := range map[string]struct {
		yaml                 string
		valid                bool
		codex                string
		monitored, museAlert bool
	}{
		"off by default":     {"  poll_interval: 10m\n", true, "off", false, false},
		"codex keys only":    {"  enabled: true\n  firesale: auto\n", true, "auto", true, false},
		"muse alone":         {"  muse_code:\n    enabled: true\n", true, "off", true, true},
		"both":               {"  enabled: true\n  notify: false\n  muse_code:\n    enabled: true\n    firesale: \"off\"\n", true, "notify", true, true},
		"muse muted":         {"  enabled: true\n  muse_code:\n    enabled: true\n    notify: false\n", true, "notify", true, false},
		"no notify firesale": {"  muse_code:\n    enabled: true\n    firesale: notify\n", false, "", false, false},
		"no auto firesale":   {"  enabled: true\n  firesale: auto\n  muse_code:\n    enabled: true\n    firesale: auto\n", false, "", false, false},
		"bad mode":           {"  muse_code:\n    enabled: true\n    firesale: maybe\n", false, "", false, false},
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
			muse := cfg.ResetSignalsFor("muse-code")
			if len(cfg.Warnings) > 0 || cfg.ResetSignalsEnabled() != tc.monitored || cfg.ResetSignalsFiresale() != tc.codex || muse.Notifies() != tc.museAlert || muse.FiresaleMode() != "off" {
				t.Fatalf("codex=%s muse=%+v warnings=%v", cfg.ResetSignalsFiresale(), muse, cfg.Warnings)
			}
		})
	}
}
