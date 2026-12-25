package config_test

import (
	"slices"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
)

func TestLoadResetSignalsProviders(t *testing.T) {
	for _, tc := range []struct {
		name, lines, firesale string
		valid                 bool
	}{
		{"default is codex", "", "notify", true},
		{"both", "  providers: [codex, muse-code]\n", "notify", true},
		{"muse only", "  providers: [muse-code]\n", "off", true},
		{"muse only cannot firesale", "  providers: [muse-code]\n  firesale: auto\n", "", false},
		{"unknown", "  providers: [grok]\n", "", false},
		{"duplicate", "  providers: [codex, codex]\n", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := config.Load(writeConfig(t, validConfig+"\nreset_signals:\n  enabled: true\n"+tc.lines))
			if !tc.valid {
				if err == nil {
					t.Fatal("invalid providers accepted")
				}
				return
			}
			if err != nil || cfg.ResetSignalsFiresale() != tc.firesale || len(cfg.Warnings) > 0 {
				t.Fatalf("firesale=%q warnings=%v err=%v", cfg.ResetSignalsFiresale(), cfg.Warnings, err)
			}
			if tc.lines == "" && !slices.Equal(cfg.ResetSignalsProviders(), []string{"codex"}) {
				t.Fatalf("providers=%v", cfg.ResetSignalsProviders())
			}
		})
	}
}

func TestLoadResetSignalsConfiguration(t *testing.T) {
	for _, interval := range []string{"4m59s", "5m", "10m", "invalid"} {
		t.Run(interval, func(t *testing.T) {
			raw := validConfig + "\nreset_signals:\n  enabled: true\n  poll_interval: " + interval + "\n  notify: false\nnotifications:\n  events: [reset.announced]\n"
			cfg, err := config.Load(writeConfig(t, raw))
			if interval == "4m59s" || interval == "invalid" {
				if err == nil {
					t.Fatal("invalid reset poll interval accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := cfg.ResetSignalsInterval()
			want, _ := time.ParseDuration(interval)
			if err != nil || got != want || !cfg.ResetSignals.Enabled || cfg.ResetSignalsNotify() || len(cfg.Warnings) > 0 || !cfg.NotificationEvents()["reset.announced"] {
				t.Fatalf("cfg=%+v interval=%v err=%v", cfg, got, err)
			}
		})
	}
}
