//go:build !windows

package nativeusage_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/croutoncreations/redline/internal/nativeusage"
)

// Both profile errors reach the dashboard and give a command to paste into a
// shell, so it must reach claude with the profile directory intact.
func TestProfileErrorCommandsKeepTheProfileDirectoryWhole(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	profile := filepath.Join(home, "Claude Profiles/Sam's (work)")
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\nprintf %s \"$CLAUDE_CONFIG_DIR\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, signedOut := nativeusage.NewDefaultCredentials().AccessClaudeProfile(context.Background(), profile)
	if signedOut == nil {
		t.Fatal("a missing profile directory was not reported as signed out")
	}
	for name, check := range map[string]struct{ message, start, end string }{
		"signed out":    {signedOut.Error(), "run `", "`"},
		"needs session": {nativeusage.ProfileNeedsSession(profile).Error(), "with this profile (", ") and it refreshes"},
	} {
		_, rest, found := strings.Cut(check.message, check.start)
		command, _, closed := strings.Cut(rest, check.end)
		if !found || !closed {
			t.Fatalf("%s: no command in %q", name, check.message)
		}
		shell := exec.Command("/bin/sh", "-c", command)
		shell.Env = []string{"HOME=" + home, "PATH=" + bin}
		got, err := shell.CombinedOutput()
		if err != nil || string(got) != profile {
			t.Errorf("%s: running %q gave claude %q (err %v), want %q", name, command, got, err, profile)
		}
	}
}
