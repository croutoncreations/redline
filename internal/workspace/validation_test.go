package workspace_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/workspace"
)

func TestLocalValidationLeavesManagedAndCustomPathSemanticsToTheirProvider(t *testing.T) {
	for _, profile := range []domain.ExecutionProfile{
		{WorkspaceProvider: "git-worktree", AgentContextID: "remote-runtime", Repository: "/remote/repository"},
		{WorkspaceProvider: "devx", Repository: "/managed/repository"},
		{WorkspaceProvider: "command", Repository: "/custom/repository"},
		{WorkspaceProvider: "runtime-owned", Repository: "/runtime/repository"},
	} {
		if err := workspace.ValidateLocalRepository(context.Background(), profile); err != nil {
			t.Fatalf("provider %s should own validation: %v", profile.WorkspaceProvider, err)
		}
	}
}

func validationRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "init"},
	} {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

func TestValidateLocalRepositoryAcceptsCheckoutWithDefaultAndNamedBase(t *testing.T) {
	repo := validationRepo(t)
	for _, base := range []string{"", "main"} {
		profile := domain.ExecutionProfile{WorkspaceProvider: "git-worktree", Repository: repo, BaseBranch: base}
		if err := workspace.ValidateLocalRepository(context.Background(), profile); err != nil {
			t.Fatalf("base %q: %v", base, err)
		}
	}
}

func TestValidateLocalRepositoryRejectsBadRepositories(t *testing.T) {
	repo := validationRepo(t)
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		profile domain.ExecutionProfile
		want    string
	}{
		"missing":      {domain.ExecutionProfile{WorkspaceProvider: "git-worktree", Repository: filepath.Join(repo, "nope")}, "existing directory"},
		"regular file": {domain.ExecutionProfile{WorkspaceProvider: "git-worktree", Repository: file}, "existing directory"},
		"not git":      {domain.ExecutionProfile{WorkspaceProvider: "git-worktree", Repository: t.TempDir()}, "Git working tree"},
		"bad base":     {domain.ExecutionProfile{WorkspaceProvider: "git-worktree", Repository: repo, BaseBranch: "missing-branch"}, "base branch"},
		// A base starting with "-" must be treated as a ref, not a git option.
		"option-like base": {domain.ExecutionProfile{WorkspaceProvider: "git-worktree", Repository: repo, BaseBranch: "--all"}, "base branch"},
	} {
		t.Run(name, func(t *testing.T) {
			err := workspace.ValidateLocalRepository(context.Background(), tc.profile)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestValidateLocalRepositoryIgnoresInheritedGitEnvironment(t *testing.T) {
	repo := validationRepo(t)
	other := t.TempDir() // not a repository
	// A service started from a Git hook inherits these; they must not
	// redirect the probe away from the selected directory.
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	profile := domain.ExecutionProfile{WorkspaceProvider: "git-worktree", Repository: repo}
	if err := workspace.ValidateLocalRepository(context.Background(), profile); err != nil {
		t.Fatalf("inherited GIT_* leaked into probe: %v", err)
	}
	profile.Repository = other
	if err := workspace.ValidateLocalRepository(context.Background(), profile); err == nil {
		t.Fatal("non-repository accepted when GIT_DIR points elsewhere")
	}
}
