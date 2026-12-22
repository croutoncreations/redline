package workspace_test

import (
	"context"
	"os"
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

func validationRepo(t *testing.T, commit bool) string {
	t.Helper()
	repo := t.TempDir()
	gitWorkspaceTest(t, repo, "init", "-b", "main")
	if commit {
		gitWorkspaceTest(t, repo, "-c", "user.name=t", "-c", "user.email=t@example.com",
			"commit", "--allow-empty", "-m", "first")
	}
	return repo
}

func TestLocalValidationAcceptsARepositoryWithTheBaseBranch(t *testing.T) {
	repo := validationRepo(t, true)
	for _, base := range []string{"", "main"} {
		profile := domain.ExecutionProfile{WorkspaceProvider: "git-worktree", Repository: repo, BaseBranch: base}
		if err := workspace.ValidateLocalRepository(context.Background(), profile); err != nil {
			t.Fatalf("base %q: %v", base, err)
		}
	}
}

func TestLocalValidationRejectsUnusableRepositories(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name    string
		profile domain.ExecutionProfile
		want    string
	}{
		{"missing path", domain.ExecutionProfile{Repository: filepath.Join(t.TempDir(), "nope")}, "existing directory"},
		{"regular file", domain.ExecutionProfile{Repository: file}, "existing directory"},
		{"not a git tree", domain.ExecutionProfile{Repository: t.TempDir()}, "Git working tree"},
		{"no commits yet", domain.ExecutionProfile{Repository: validationRepo(t, false)}, "base branch"},
		{"unknown base branch", domain.ExecutionProfile{Repository: validationRepo(t, true), BaseBranch: "missing"}, "base branch"},
		// A base branch must never be parsed as a git option.
		{"option-like base branch", domain.ExecutionProfile{Repository: validationRepo(t, true), BaseBranch: "--all"}, "base branch"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.profile.WorkspaceProvider = "git-worktree"
			err := workspace.ValidateLocalRepository(context.Background(), tc.profile)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestLocalValidationIgnoresInheritedGitEnvironment(t *testing.T) {
	good := validationRepo(t, true)
	other := validationRepo(t, true)
	// A service started from a git hook inherits GIT_DIR; the probe must still
	// inspect the selected directory, not the inherited repository.
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	plain := t.TempDir()
	err := workspace.ValidateLocalRepository(context.Background(), domain.ExecutionProfile{WorkspaceProvider: "git-worktree", Repository: plain})
	if err == nil || !strings.Contains(err.Error(), "Git working tree") {
		t.Fatalf("non-repo accepted through inherited GIT_DIR: %v", err)
	}
	if err := workspace.ValidateLocalRepository(context.Background(), domain.ExecutionProfile{WorkspaceProvider: "git-worktree", Repository: good}); err != nil {
		t.Fatalf("repo rejected under inherited GIT_DIR: %v", err)
	}
}
