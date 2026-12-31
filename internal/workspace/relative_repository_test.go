package workspace_test

import (
	"os"
	"path/filepath"
	"runtime"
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
	t.Run("usage limit hook", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("uses a POSIX shell")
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
	})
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

// Prepare works when .redline/worktrees is a symlink, so Cleanup has to as well,
// without letting a single workspace link lead out of the resolved root.
func TestGitWorktreeCleanupWithSymlinkedRoot(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repository := newRepository(t, filepath.Join(root, "project"))
	target, outside := filepath.Join(root, "target"), filepath.Join(root, "outside")
	for _, directory := range []string{filepath.Join(repository, ".redline"), target, outside} {
		if err := os.Mkdir(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(target, filepath.Join(repository, ".redline", "worktrees")); err != nil {
		t.Skip(err)
	}
	profile := domain.ExecutionProfile{WorkspaceProvider: "git-worktree", Repository: repository, CleanupPolicy: "always"}
	manager := workspace.Manager{}
	prepared, err := manager.Prepare(t.Context(), "run-1", "task", profile)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if err := manager.Cleanup(t.Context(), workspace.CleanupRequest{Success: true, Profile: profile, Workspace: prepared}); err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "run-1")); !os.IsNotExist(err) {
		t.Fatalf("worktree was not removed: %v", err)
	}

	escaped := domain.Workspace{Directory: filepath.Join(repository, ".redline", "worktrees", "run-2")}
	if err := os.Symlink(outside, escaped.Directory); err != nil {
		t.Fatal(err)
	}
	err = manager.Cleanup(t.Context(), workspace.CleanupRequest{Success: true, Profile: profile, Workspace: escaped})
	if err == nil || !strings.Contains(err.Error(), "outside managed worktree root") {
		t.Fatalf("cleanup through a symlink = %v, want refusal", err)
	}
}

// The recorded workspace may use a symlinked prefix the repository does not.
func TestGitWorktreeCleanupOfMissingWorkspace(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repository := newRepository(t, filepath.Join(root, "project"))
	link := filepath.Join(root, "link")
	if err := os.Symlink(repository, link); err != nil {
		t.Skip(err)
	}
	profile := domain.ExecutionProfile{WorkspaceProvider: "git-worktree", Repository: repository, CleanupPolicy: "always"}
	manager := workspace.Manager{}
	prepared, err := manager.Prepare(t.Context(), "run-1", "task", profile)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if err := os.RemoveAll(prepared.Directory); err != nil {
		t.Fatal(err)
	}
	missing := domain.Workspace{Directory: filepath.Join(link, ".redline", "worktrees", "run-1")}
	request := workspace.CleanupRequest{Success: true, Profile: profile, Workspace: missing}
	if err := manager.Cleanup(t.Context(), request); err != nil {
		t.Fatalf("cleanup of a deleted but registered worktree: %v", err)
	}
	if entries, err := os.ReadDir(filepath.Join(repository, ".git", "worktrees")); err == nil && len(entries) != 0 {
		t.Fatalf("worktree is still registered: %v", entries)
	}

	for _, directory := range []string{missing.Directory, filepath.Join(root, "gone")} {
		request.Workspace.Directory = directory
		err := manager.Cleanup(t.Context(), request)
		if err == nil || !strings.Contains(err.Error(), "does not exist") || strings.Contains(err.Error(), "outside") {
			t.Errorf("cleanup of %s = %v, want it reported as missing", directory, err)
		}
	}
}

func TestGitWorktreeRefusesUnresolvableRepository(t *testing.T) {
	link := filepath.Join(t.TempDir(), "loop")
	if err := os.Symlink(link, link); err != nil {
		t.Skip(err)
	}
	profile := domain.ExecutionProfile{WorkspaceProvider: "git-worktree", Repository: link}
	manager := workspace.Manager{}
	_, err := manager.Prepare(t.Context(), "run-1", "task", profile)
	if err == nil || !strings.Contains(err.Error(), "resolve repository") {
		t.Fatalf("prepare with symlink loop = %v, want resolution error", err)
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
