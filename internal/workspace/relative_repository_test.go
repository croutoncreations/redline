package workspace_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/workspace"
)

// A relative repository passes profile validation, which resolves it against
// the service's working directory. Preparing and cleaning up the worktree have
// to agree with that.
func TestGitWorktreeWithRelativeRepository(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repository := filepath.Join(root, "project")
	git := func(args ...string) string {
		t.Helper()
		command := exec.Command("git", append([]string{"-C", repository}, args...)...)
		for _, entry := range os.Environ() {
			if !strings.HasPrefix(entry, "GIT_") {
				command.Env = append(command.Env, entry)
			}
		}
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, output)
		}
		return string(output)
	}
	if err := os.Mkdir(repository, 0o700); err != nil {
		t.Fatal(err)
	}
	git("init", "--quiet")
	git("-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "--quiet", "--allow-empty", "-m", "first")
	t.Chdir(root)

	profile := domain.ExecutionProfile{WorkspaceProvider: "git-worktree", Repository: "project", CleanupPolicy: "always"}
	if err := workspace.ValidateLocalRepository(t.Context(), profile); err != nil {
		t.Fatalf("the profile is accepted: %v", err)
	}
	manager := workspace.Manager{}
	prepared, err := manager.Prepare(t.Context(), "run-1", "task", profile)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	want := filepath.Join(repository, ".redline", "worktrees", "run-1")
	if prepared.Directory != want {
		t.Fatalf("directory = %q, want %q", prepared.Directory, want)
	}
	if err := manager.Cleanup(t.Context(), workspace.CleanupRequest{Success: true, Profile: profile, Workspace: prepared}); err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if _, err := os.Stat(want); !os.IsNotExist(err) {
		t.Fatalf("worktree was not removed: %v", err)
	}
}
