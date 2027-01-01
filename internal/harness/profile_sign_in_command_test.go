//go:build !windows

package harness_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/harness"
)

// The signed-out run failure gives a command to paste into a shell, so it must
// reach claude with the profile directory intact.
func TestSignedOutProfileRunCommandKeepsTheProfileDirectoryWhole(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	profile := filepath.Join(home, "Claude Profiles/Sam's (work)")
	result, err := harness.Adapter{Runner: claudeSignedOutRunner{}}.Run(context.Background(), harness.Request{
		RunID: "run-signed-out", OutputDirectory: t.TempDir(),
		Task:      domain.Task{ID: "task", Prompt: "p"},
		Profile:   domain.ExecutionProfile{HarnessType: "claude-code", ClaudeConfigDir: profile},
		Workspace: domain.Workspace{Directory: t.TempDir()},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, rest, found := strings.Cut(result.Failure, "`")
	command, _, closed := strings.Cut(rest, "`")
	if !found || !closed {
		t.Fatalf("no command in %q", result.Failure)
	}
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
}
