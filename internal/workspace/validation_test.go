package workspace_test

import (
	"context"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/workspace"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	repo := t.TempDir()
	gitWorkspaceTest(t, repo, "init", "-b", "main")
	gitWorkspaceTest(t, repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "--allow-empty", "-m", "init")
	return repo
}

func TestValidateLocalRepositoryAcceptsGitCheckout(t *testing.T) {
	repo := validationRepo(t)
	for _, branch := range []string{"", "main"} {
		profile := domain.ExecutionProfile{WorkspaceProvider: "git-worktree", Repository: repo, BaseBranch: branch}
		if err := workspace.ValidateLocalRepository(context.Background(), profile); err != nil {
			t.Fatalf("base %q: %v", branch, err)
		}
	}
}

func TestValidateLocalRepositoryRejectsBadRepositories(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	empty := t.TempDir()
	gitWorkspaceTest(t, empty, "init", "-b", "main") // no commits yet
	repo := validationRepo(t)
	tests := []struct {
		name, repository, base, want string
	}{
		{"missing path", filepath.Join(t.TempDir(), "nope"), "", "existing directory"},
		{"regular file", file, "", "existing directory"},
		{"not a git tree", t.TempDir(), "", "Git working tree"},
		{"no commits", empty, "", "base branch"},
		{"unknown base branch", repo, "does-not-exist", "base branch"},
		{"option-like base branch", repo, "--all", "base branch"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			profile := domain.ExecutionProfile{WorkspaceProvider: "git-worktree", Repository: test.repository, BaseBranch: test.base}
			err := workspace.ValidateLocalRepository(context.Background(), profile)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("want error containing %q, got %v", test.want, err)
			}
		})
	}
}

func TestValidateLocalRepositoryIgnoresInheritedGitEnvironment(t *testing.T) {
	repo := validationRepo(t)
	other := t.TempDir()
	// A service launched from a Git hook inherits GIT_DIR; the probe must
	// still inspect the selected directory, not the inherited repository.
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	profile := domain.ExecutionProfile{WorkspaceProvider: "git-worktree", Repository: repo, BaseBranch: "main"}
	if err := workspace.ValidateLocalRepository(context.Background(), profile); err != nil {
		t.Fatalf("inherited GIT_* leaked into probe: %v", err)
	}
	notRepo := domain.ExecutionProfile{WorkspaceProvider: "git-worktree", Repository: t.TempDir()}
	t.Setenv("GIT_DIR", filepath.Join(repo, ".git"))
	if err := workspace.ValidateLocalRepository(context.Background(), notRepo); err == nil {
		t.Fatal("plain directory accepted because of inherited GIT_DIR")
	}
}
