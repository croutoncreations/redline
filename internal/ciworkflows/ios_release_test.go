package ciworkflows

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestIOSReleaseDefaults(t *testing.T) {
	for file, needle := range map[string]string{
		workflowDir + "/ios-beta.yml":  `default: "1.0.0"`,
		"../../mobile/ios/project.yml": `MARKETING_VERSION: "1.0.0"`,
		"../../scripts/release-ios.sh": "REDLINE_IOS_VERSION:-1.0.0",
	} {
		data, err := os.ReadFile(file)
		if err != nil || !strings.Contains(string(data), needle) {
			t.Errorf("missing 1.0.0 default in %s: %v", file, err)
		}
	}
}

func TestIOSDemoPreflight(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"xcodebuild", "xcodegen"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		url   string
		valid bool
	}{
		{"", true},
		{"https://redline-relay.croutonhq.com/v1/mobile/demo/session", true},
		{"http://redline-relay.croutonhq.com/v1/mobile/demo/session", false},
		{"https://redline-relay.croutonhq.com/wrong", false},
		{"https://demo.example.org/v1/mobile/demo/session", false},
		{"https://demo.invalid/v1/mobile/demo/session", false},
		{"https://demo.local/v1/mobile/demo/session", false},
		{"https://[::1]/v1/mobile/demo/session", false},
	} {
		cmd := exec.Command("bash", "../../scripts/release-ios.sh", "preflight")
		cmd.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "REDLINE_IOS_BUILD_NUMBER=1", "REDLINE_IOS_DEMO_SESSION_URL=" + tc.url}
		out, err := cmd.CombinedOutput()
		if (err == nil) != tc.valid || (tc.url == "" && !strings.Contains(string(out), "Built-in demo only")) {
			t.Errorf("preflight %q: %v %s", tc.url, err, out)
		}
	}
}
