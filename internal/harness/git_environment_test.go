package harness_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/harness"
)

// A service started from a Git hook inherits GIT_DIR and friends, which
// override the run's working directory: the agent's commits would land in
// that other repository rather than in its workspace.
func TestRunIgnoresInheritedGitRepository(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as the fake codex")
	}
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		for _, entry := range os.Environ() {
			if !strings.HasPrefix(entry, "GIT_") {
				cmd.Env = append(cmd.Env, entry)
			}
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	initRepo := func() string {
		dir := t.TempDir()
		git(dir, "init", "-b", "main")
		git(dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "--allow-empty", "-m", "init")
		return dir
	}
	workspace, other := initRepo(), initRepo()
	bin := t.TempDir()
	script := "#!/bin/sh\ngit -c user.name=t -c user.email=t@example.com commit --allow-empty -m agent-work\n"
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)

	result, err := harness.Adapter{}.Run(context.Background(), harness.Request{
		RunID: "run-1", OutputDirectory: t.TempDir(),
		Task:      domain.Task{ID: "task-1", Prompt: "work"},
		Profile:   domain.ExecutionProfile{HarnessType: "codex-cli"},
		Workspace: domain.Workspace{Directory: workspace},
	})
	if err != nil || result.ExitCode != 0 {
		t.Fatalf("run: exit %d, %v", result.ExitCode, err)
	}
	if got := git(workspace, "log", "-1", "--format=%s"); got != "agent-work" {
		t.Errorf("workspace head = %q, want the agent's commit", got)
	}
	if got := git(other, "log", "-1", "--format=%s"); got != "init" {
		t.Errorf("unrelated repository head = %q, want it untouched", got)
	}
}
