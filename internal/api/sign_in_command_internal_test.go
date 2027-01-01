//go:build !windows

package api

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The account's sign-in text gives a command to paste into a shell, so it must
// reach claude with the profile directory intact.
func TestSignInGuidanceCommandKeepsTheProfileDirectoryWhole(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	profile := filepath.Join(home, "Claude Profiles/Sam's (work)")
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\nprintf %s \"$CLAUDE_CONFIG_DIR\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	guidance := signInGuidance("claude", "", profile)
	_, rest, found := strings.Cut(guidance, "`")
	command, _, closed := strings.Cut(rest, "`")
	if !found || !closed {
		t.Fatalf("no command in %q", guidance)
	}
	shell := exec.Command("/bin/sh", "-c", command)
	shell.Env = []string{"HOME=" + home, "PATH=" + bin}
	got, err := shell.CombinedOutput()
	if err != nil || string(got) != profile {
		t.Fatalf("running %q gave claude %q (err %v), want %q", command, got, err, profile)
	}
}
