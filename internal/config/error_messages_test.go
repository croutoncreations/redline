package config_test

import (
	"strings"
	"testing"

	"github.com/croutoncreations/redline/internal/config"
)

func TestConfigErrorsNameTheOffendingValue(t *testing.T) {
	cases := []struct {
		name, edit, want string
	}{
		{"reset poll too short", "reset_signals:\n  poll_interval: 1m\n", `reset_signals poll_interval "1m" must be at least 5m`},
		{"reset poll unparseable", "reset_signals:\n  poll_interval: soon\n", `reset_signals poll_interval "soon" is not a valid duration`},
		{"unknown weekly policy", "", `weekly_policy "other" must be empty or session_only`},
		{"firesale value", "reset_signals:\n  firesale: sometimes\n", `reset_signals firesale "sometimes" must be off, notify, or auto`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := validConfig + tc.edit
			if tc.name == "unknown weekly policy" {
				body = strings.Replace(body, "    window_weekly_cost: 0.10\n", "    window_weekly_cost: 0.10\n    weekly_policy: other\n", 1)
			}
			_, err := config.Load(writeConfig(t, body))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
		})
	}
}
