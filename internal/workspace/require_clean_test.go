package workspace_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/croutoncreations/redline/internal/domain"
	redprocess "github.com/croutoncreations/redline/internal/process"
	"github.com/croutoncreations/redline/internal/workspace"
)

// require_clean protects uncommitted work from an agent. When git cannot say
// whether the tree is clean it prints nothing on stdout, which must not be read
// as "clean".
func TestExistingDirectoryRequireCleanRefusesWhenTreeCannotBeChecked(t *testing.T) {
	prepare := func(manager workspace.Manager, repo string) (domain.Workspace, error) {
		return manager.Prepare(context.Background(), "run-1", "Task", domain.ExecutionProfile{
			WorkspaceProvider: "existing-directory", Repository: repo, RequireClean: true,
		})
	}

	t.Run("git exits with an error", func(t *testing.T) {
		// A checkout whose git directory is gone, like a pruned worktree. The
		// .git file also stops git from finding a repository further up.
		repo := t.TempDir()
		gitFile := "gitdir: " + filepath.Join(repo, "missing") + "\n"
		if err := os.WriteFile(filepath.Join(repo, ".git"), []byte(gitFile), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := prepare(workspace.Manager{}, repo)
		if err == nil {
			t.Fatalf("unverifiable tree accepted: %#v", got)
		}
		for _, want := range []string{repo, "exited with code 128", "fatal:"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q missing %q", err, want)
			}
		}
	})

	t.Run("git cannot be run", func(t *testing.T) {
		repo := t.TempDir()
		cause := errors.New("git: executable file not found")
		got, err := prepare(workspace.Manager{Runner: &fakeRunner{run: func(redprocess.Command) (int, error) {
			return 0, cause
		}}}, repo)
		if !errors.Is(err, cause) {
			t.Fatalf("Prepare = %#v, %v; want %v", got, err, cause)
		}
		if !strings.Contains(err.Error(), repo) {
			t.Errorf("error %q does not name %q", err, repo)
		}
	})
}

// A service started from a Git hook inherits GIT_DIR and friends, which
// override -C. The check must still look at the profile's repository, not
// at a clean one named by the environment.
func TestExistingDirectoryRequireCleanIgnoresInheritedGitEnvironment(t *testing.T) {
	// A personal status.showUntrackedFiles=no would hide the scratch file.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)

	initRepo := func() string {
		dir := t.TempDir()
		gitWorkspaceTest(t, dir, "init")
		// HOME does not cover the system config, and the check drops
		// GIT_CONFIG_NOSYSTEM, so pin the setting in the repository itself.
		gitWorkspaceTest(t, dir, "config", "status.showUntrackedFiles", "normal")
		return dir
	}
	dirty, clean := initRepo(), initRepo()
	if err := os.WriteFile(filepath.Join(dirty, "scratch.txt"), []byte("unsaved"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_DIR", filepath.Join(clean, ".git"))
	t.Setenv("GIT_WORK_TREE", clean)

	prepare := func(repo string) error {
		_, err := workspace.Manager{}.Prepare(context.Background(), "run-1", "Task", domain.ExecutionProfile{
			WorkspaceProvider: "existing-directory", Repository: repo, RequireClean: true,
		})
		return err
	}
	if err := prepare(dirty); err == nil || !strings.Contains(err.Error(), "scratch.txt") {
		t.Fatalf("dirty repository: err = %v, want a refusal naming scratch.txt", err)
	}
	// The same check accepts a clean tree, so the refusal above is about
	// its contents.
	if err := os.Remove(filepath.Join(dirty, "scratch.txt")); err != nil {
		t.Fatal(err)
	}
	if err := prepare(dirty); err != nil {
		t.Fatalf("clean repository refused: %v", err)
	}
}
