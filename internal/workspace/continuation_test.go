package workspace_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/workspace"
)

func TestContinuationValidatesRegisteredManagedIdentity(t *testing.T) {
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", repo}, args...)...)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s %v", args, out, err)
		}
	}
	git("init", "-q")
	git("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "initial")
	m := workspace.Manager{OutputDirectory: t.TempDir()}
	p := domain.ExecutionProfile{WorkspaceProvider: "git-worktree", Repository: repo}
	w, err := m.Prepare(t.Context(), "origin", "Job", p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.ValidateContinuation(t.Context(), "origin", p, w); err != nil {
		t.Fatal(err)
	}
	forged := w
	forged.Directory = repo
	if _, err = m.ValidateContinuation(t.Context(), "origin", p, forged); err == nil {
		t.Fatal("accepted external workspace")
	}
	git("-C", w.Directory, "checkout", "-qb", "different")
	if _, err = m.ValidateContinuation(t.Context(), "origin", p, w); err == nil {
		t.Fatal("accepted changed branch")
	}
	// A DevX session uses the same Git registration plus its local session ID.
	p.WorkspaceProvider = "devx"
	session := "redline-devx-origin"
	dir := filepath.Join(repo, ".worktrees", session)
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		t.Fatal(err)
	}
	git("worktree", "add", "-b", session, dir, "HEAD")
	dw := domain.Workspace{Directory: dir, SessionID: session}
	dw, err = m.ValidateContinuation(t.Context(), "devx-origin", p, dw)
	if err != nil || dw.Branch != session {
		t.Fatalf("devx=%+v %v", dw, err)
	}
	dw.SessionID = "another"
	if _, err = m.ValidateContinuation(t.Context(), "devx-origin", p, dw); err == nil {
		t.Fatal("accepted different DevX session")
	}
}
