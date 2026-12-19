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

func TestLocalValidationIgnoresInheritedGitDirectory(t *testing.T) {
	repository := t.TempDir()
	gitWorkspaceTest(t, repository, "init")
	if err := os.WriteFile(filepath.Join(repository, "README.md"), []byte("test repository\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitWorkspaceTest(t, repository, "add", "README.md")
	gitWorkspaceTest(t, repository, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "initial")

	// A Git hook or agent may leave repository-local overrides in the service
	// environment. Validation must inspect the selected directory rather than
	// allowing that inherited repository to make an ordinary directory pass.
	t.Setenv("GIT_DIR", filepath.Join(repository, ".git"))
	selected := t.TempDir()
	err := workspace.ValidateLocalRepository(t.Context(), domain.ExecutionProfile{
		WorkspaceProvider: "git-worktree",
		Repository:        selected,
	})
	if err == nil || !strings.Contains(err.Error(), "must be a Git working tree") {
		t.Fatalf("validation error = %v, want selected-directory rejection", err)
	}
}
