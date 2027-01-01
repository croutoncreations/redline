//go:build !windows

package cli_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/cli"
)

// The sign-in command add-profile prints is pasted into a shell, so it must
// reach claude with the profile directory intact whatever the path contains.
func TestAddProfileSignInCommandKeepsTheProfileDirectoryWhole(t *testing.T) {
	const directory = "Claude Profiles/Sam's (work)"
	for name, metadata := range map[string]string{
		"signed out":      `{}`,
		"no stored login": `{"oauthAccount":{"accountUuid":"uuid-spaced","organizationType":"claude_team"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			home, configPath := profileHome(t)
			profile := filepath.Join(home, directory)
			if err := os.MkdirAll(profile, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(profile, ".claude.json"), []byte(metadata), 0o600); err != nil {
				t.Fatal(err)
			}
			var output bytes.Buffer
			cli.Run([]string{"--config", configPath, "account", "add-profile", "claude-spaced",
				"--dir", "~/" + directory, "--dry-run"}, &output, &output, time.Now)

			_, rest, found := strings.Cut(output.String(), "`")
			command, _, closed := strings.Cut(rest, "`")
			if !found || !closed {
				t.Fatalf("no sign-in command in output:\n%s", output.String())
			}
			// Stand in for claude: report the directory it was given.
			bin := t.TempDir()
			if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\nprintf %s \"$CLAUDE_CONFIG_DIR\"\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			shell := exec.Command("/bin/sh", "-c", command)
			shell.Env = []string{"HOME=" + home, "PATH=" + bin}
			got, err := shell.CombinedOutput()
			if err != nil || string(got) != profile {
				t.Fatalf("running %q gave claude %q (err %v), want %q", command, got, err, profile)
			}
		})
	}
}
