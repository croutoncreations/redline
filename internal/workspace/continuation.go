package workspace

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/croutoncreations/redline/internal/domain"
	redprocess "github.com/croutoncreations/redline/internal/process"
)

// ValidateContinuation verifies the managed identity, not just directory
// existence. It may prepare the ignored progress directory, but never creates,
// resets, cleans, or finalizes the workspace itself.
// DevX preparation does not record a branch, so its first checkpoint captures
// the registered branch; every subsequent validation compares that snapshot.
func (m Manager) ValidateContinuation(ctx context.Context, originRunID string, p domain.ExecutionProfile, w domain.Workspace) (domain.Workspace, error) {
	name := safeName(originRunID)
	expected, expectedBranch := "", ""
	switch p.WorkspaceProvider {
	case "git-worktree":
		expected = filepath.Join(p.Repository, ".redline", "worktrees", name)
		expectedBranch = "redline/" + name
	case "devx":
		session := "redline-" + name
		if w.SessionID != session {
			return w, fmt.Errorf("preserved DevX session identity does not match its originating run")
		}
		expected = filepath.Join(p.Repository, ".worktrees", session)
		expectedBranch = w.Branch
	default:
		return w, fmt.Errorf("continuation requires a managed git-worktree or local DevX workspace")
	}
	if filepath.Clean(w.Directory) != filepath.Clean(expected) {
		return w, fmt.Errorf("preserved workspace path does not match its originating run")
	}
	info, err := os.Lstat(expected)
	if err != nil {
		return w, fmt.Errorf("inspect preserved workspace: %w", err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return w, fmt.Errorf("preserved workspace must be a directory, not a symlink")
	}
	repo, err := filepath.EvalSymlinks(p.Repository)
	if err != nil {
		return w, err
	}
	resolved, err := filepath.EvalSymlinks(expected)
	if err != nil {
		return w, err
	}
	rel, err := filepath.Rel(p.Repository, expected)
	if err != nil {
		return w, err
	}
	if resolved != filepath.Join(repo, rel) {
		return w, fmt.Errorf("preserved workspace parents were redirected")
	}
	var out bytes.Buffer
	code, err := m.runner().Run(ctx, redprocess.Command{Name: "git", Args: []string{"-C", p.Repository, "worktree", "list", "--porcelain", "-z"}, Env: redprocess.ServiceEnvironment(), Stdout: &out})
	if err != nil || code != 0 {
		return w, fmt.Errorf("cannot verify preserved git worktree registration")
	}
	registered, branch := "", ""
	found := false
	for _, field := range strings.Split(out.String(), "\x00") {
		if strings.HasPrefix(field, "worktree ") {
			registered = strings.TrimPrefix(field, "worktree ")
			branch = ""
		}
		if strings.HasPrefix(field, "branch ") {
			branch = strings.TrimPrefix(field, "branch refs/heads/")
			real, e := filepath.EvalSymlinks(registered)
			if e == nil && real == resolved {
				if expectedBranch != "" && branch != expectedBranch {
					return w, fmt.Errorf("preserved workspace branch changed")
				}
				if branch == "" || strings.HasPrefix(branch, "refs/") {
					return w, fmt.Errorf("preserved workspace has no local branch")
				}
				w.Branch = branch
				found = true
			}
		}
	}
	if !found {
		return w, fmt.Errorf("preserved workspace is no longer registered on a local branch")
	}
	if p.RetryAfterUsageLimit {
		if err := m.prepareProgressDirectory(ctx, w.Directory); err != nil {
			return w, err
		}
	}
	return w, nil
}
