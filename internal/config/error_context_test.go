package config_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/croutoncreations/redline/internal/config"
)

func TestLoadErrorsNameTheValuesToFix(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope.yaml")
	_, err := config.Load(missing)
	if err == nil || !strings.Contains(err.Error(), missing) || !strings.Contains(err.Error(), "--config") {
		t.Fatalf("missing file error lacks path or hint: %v", err)
	}

	cases := map[string]struct{ old, new, want string }{
		"unknown active policy":  {"active_policy: ", "active_policy: nonexistent # ", `"nonexistent" is not defined under policies (defined: `},
		"invalid reset interval": {"", "\nreset_signals:\n  enabled: true\n  poll_interval: invalid\n  notify: false\nnotifications:\n  events: [reset.announced]\n", `poll_interval "invalid" is not a valid duration`},
		"short reset interval":   {"", "\nreset_signals:\n  enabled: true\n  poll_interval: 1m\n  notify: false\nnotifications:\n  events: [reset.announced]\n", `poll_interval "1m" must be at least 5m`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			raw := validConfig + tc.new
			if tc.old != "" {
				raw = strings.Replace(validConfig, tc.old, tc.new, 1)
			}
			_, err := config.Load(writeConfig(t, raw))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want containing %q", err, tc.want)
			}
		})
	}
}
