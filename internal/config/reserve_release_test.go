package config_test

import (
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
)

func TestReserveReleaseLeads(t *testing.T) {
	for _, tt := range []struct {
		name, short, weekly   string
		wantShort, wantWeekly time.Duration
		wantErr               string
	}{
		{name: "absent means an hour", wantShort: time.Hour, wantWeekly: time.Hour},
		{name: "set", short: "30m", weekly: "3h", wantShort: 30 * time.Minute, wantWeekly: 3 * time.Hour},
		{name: "zero is off", short: "0", weekly: "0s"},
		{name: "one off leaves the other at its default", weekly: "0", wantShort: time.Hour},
		{name: "upper limits", short: "5h", weekly: "24h", wantShort: 5 * time.Hour, wantWeekly: 24 * time.Hour},
		{name: "5h too long", short: "5h1s", wantErr: "reserve_release_before_5h_reset"},
		{name: "weekly too long", weekly: "24h1s", wantErr: "reserve_release_before_weekly_reset"},
		{name: "negative", short: "-1m", wantErr: `reserve_release_before_5h_reset "-1m"`},
		{name: "not a duration", weekly: "soon", wantErr: `reserve_release_before_weekly_reset "soon"`},
		{name: "number without a unit", weekly: "1", wantErr: "reserve_release_before_weekly_reset"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			lines := "    rolling_reserve: 0.25"
			if tt.short != "" {
				lines += "\n    reserve_release_before_5h_reset: " + tt.short
			}
			if tt.weekly != "" {
				lines += "\n    reserve_release_before_weekly_reset: " + tt.weekly
			}
			cfg, err := config.Load(writeConfig(t, strings.Replace(validConfig, "    rolling_reserve: 0.25", lines, 1)))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) || !strings.Contains(err.Error(), `policy "standard"`) {
					t.Fatalf("error = %v, want it to name %s", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			short, weekly, err := cfg.Policies["standard"].ReserveReleaseLeads()
			if err != nil || short != tt.wantShort || weekly != tt.wantWeekly {
				t.Fatalf("leads = %v, %v, %v; want %v, %v", short, weekly, err, tt.wantShort, tt.wantWeekly)
			}
		})
	}
}
