package workspace_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/workspace"
)

// Hooks and devx run their own git commands, which GIT_DIR and friends would
// point away from the job's repository.
func TestHooksAndDevXDoNotInheritGitRepository(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell scripts as hooks and a fake devx")
	}
	dir, bin, seen := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "seen")
	record := `printf '%s:%s:%s:%s\n' "$0" "${GIT_DIR-}" "${GIT_WORK_TREE-}" "${GIT_INDEX_FILE-}" >> "` + seen + `"`
	devx := "#!/bin/sh\n" + record + "\nmkdir -p \".worktrees/$3\"\n"
	if err := os.WriteFile(filepath.Join(bin, "devx"), []byte(devx), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GIT_DIR", "/elsewhere/.git")
	t.Setenv("GIT_WORK_TREE", "/elsewhere")
	t.Setenv("GIT_INDEX_FILE", "/elsewhere/.git/index")

	manager := workspace.Manager{}
	profile := domain.ExecutionProfile{
		WorkspaceProvider: "devx", Repository: dir, CleanupPolicy: "always",
		PrepareCommand: record, FinalizeCommand: record,
	}
	prepared, err := manager.Prepare(context.Background(), "run-1", "Task", profile)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Finalize(context.Background(), workspace.FinalizeRequest{
		RunID: "run-1", Profile: profile, Workspace: prepared,
	}); err != nil {
		t.Fatal(err)
	}
	if err := manager.Cleanup(context.Background(), workspace.CleanupRequest{
		Success: true, Profile: profile, Workspace: prepared,
	}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(seen)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 4 {
		t.Fatalf("want devx create, prepare, finalize and devx rm, got %q", lines)
	}
	for _, line := range lines {
		if !strings.HasSuffix(line, ":::") {
			t.Errorf("inherited Git repository variables: %q", line)
		}
	}
}
