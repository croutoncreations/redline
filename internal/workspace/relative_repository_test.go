package workspace_test

import (
	"os"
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
	repository := newRepository(t, filepath.Join(root, "project"))
	t.Chdir(root)

	profile := domain.ExecutionProfile{
		WorkspaceProvider: "git-worktree", Repository: "project", CleanupPolicy: "always",
		OnUsageLimitCommand: `printf %s "$REDLINE_REPO" > "$REDLINE_RESULT_FILE"`,
	}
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
	result := filepath.Join(root, "repo.txt")
	if err := manager.RunUsageLimitHook(t.Context(), workspace.UsageLimitRequest{
		RunID: "run-1", ResultFile: result, Profile: profile, Workspace: prepared,
	}); err != nil {
		t.Fatalf("usage limit hook: %v", err)
	}
	if got, _ := os.ReadFile(result); string(got) != repository {
		t.Fatalf("REDLINE_REPO = %q, want %q", got, repository)
	}
	if err := manager.Cleanup(t.Context(), workspace.CleanupRequest{Success: true, Profile: profile, Workspace: prepared}); err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if _, err := os.Stat(want); !os.IsNotExist(err) {
		t.Fatalf("worktree was not removed: %v", err)
	}
}

// Git reads link/.. physically, and Cleanup must not follow a symlink out.
func TestGitWorktreeResolvesSymlinksPhysically(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	wanted := newRepository(t, filepath.Join(root, "a"))
	child := newRepository(t, filepath.Join(wanted, "child"))
	newRepository(t, filepath.Join(root, "b"))
	if err := os.Symlink(child, filepath.Join(root, "b", "link")); err != nil {
		t.Skip(err)
	}
	profile := domain.ExecutionProfile{WorkspaceProvider: "git-worktree", Repository: filepath.Join(root, "b", "link") + string(filepath.Separator) + "..", CleanupPolicy: "always"}
	manager := workspace.Manager{}
	prepared, err := manager.Prepare(t.Context(), "run-1", "task", profile)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if want := filepath.Join(wanted, ".redline", "worktrees", "run-1"); prepared.Directory != want {
		t.Fatalf("directory = %q, want %q", prepared.Directory, want)
	}
	profile.Repository = filepath.Join(root, "b")
	escaped := domain.Workspace{Directory: filepath.Join(root, "b", ".redline", "worktrees", "run-2")}
	if err := os.MkdirAll(filepath.Dir(escaped.Directory), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(prepared.Directory, escaped.Directory); err != nil {
		t.Fatal(err)
	}
	if err := manager.Cleanup(t.Context(), workspace.CleanupRequest{Success: true, Profile: profile, Workspace: escaped}); err == nil || !strings.Contains(err.Error(), "outside managed worktree root") {
		t.Fatalf("cleanup through a symlink = %v, want refusal", err)
	}
	if _, err := os.Stat(prepared.Directory); err != nil {
		t.Fatalf("worktree outside the root was removed: %v", err)
	}
}

func newRepository(t *testing.T, path string) string {
	t.Helper()
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	gitWorkspaceTest(t, path, "init", "--quiet")
	gitWorkspaceTest(t, path, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "--quiet", "--allow-empty", "-m", "first")
	return path
}
