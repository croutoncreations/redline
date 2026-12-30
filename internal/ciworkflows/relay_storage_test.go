package ciworkflows

import (
	"strings"
	"testing"
)

func TestRelayStorageOnNativeRunners(t *testing.T) {
	for job, parts := range map[string][]string{
		"windows-smoke": {"Test(PrivateState", "./internal/winstate", "./internal/config", "./internal/relay"},
		"linux-smoke":   {"dbus-run-session", "gnome-keyring-daemon --unlock", "REDLINE_TEST_KEYRING=1", "TestRelayKeyringLifecycle"},
	} {
		var spec struct {
			Steps []struct {
				Run      string
				Optional bool `yaml:"continue-on-error"`
			}
		}
		target := load(t, "ci.yml").Jobs[job]
		if err := target.Decode(&spec); err != nil {
			t.Fatal(err)
		}
		found := false
		for _, step := range spec.Steps {
			if step.Optional {
				continue
			}
			matches := true
			for _, part := range parts {
				matches = matches && strings.Contains(step.Run, part)
			}
			found = found || matches
		}
		if !found {
			t.Errorf("missing required relay storage test in %s", job)
		}
	}
}
