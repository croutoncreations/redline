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

func TestProgressNotesRemainUnstagedInManagedWorkspace(t *testing.T) {
	for _, kind := range []string{"git-worktree", "devx"} {
		t.Run(kind, func(t *testing.T) {
			repo := t.TempDir()
			git := func(dir string, args ...string) string {
				t.Helper()
				out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
				if err != nil {
					t.Fatalf("git %v: %s %v", args, out, err)
				}
				return string(out)
			}
			git(repo, "init", "-q")
			git(repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "initial")
			p := domain.ExecutionProfile{Repository: repo, WorkspaceProvider: kind, RetryAfterUsageLimit: true}
			m := workspace.Manager{OutputDirectory: t.TempDir()}
			var w domain.Workspace
			var err error
			if kind == "git-worktree" {
				w, err = m.Prepare(t.Context(), "origin", "Job", p)
			} else {
				session := "redline-origin"
				dir := filepath.Join(repo, ".worktrees", session)
				os.MkdirAll(filepath.Dir(dir), 0700)
				git(repo, "worktree", "add", "-b", session, dir, "HEAD")
				w, err = m.ValidateContinuation(t.Context(), "origin", p, domain.Workspace{Directory: dir, SessionID: session})
			}
			if err != nil {
				t.Fatal(err)
			}
			note := filepath.Join(w.Directory, ".redline", "progress", "origin.md")
			if err := os.MkdirAll(filepath.Dir(note), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(note, []byte("private progress"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(w.Directory, "change.txt"), []byte("project change"), 0600); err != nil {
				t.Fatal(err)
			}
			git(w.Directory, "add", "-A")
			staged := git(w.Directory, "diff", "--cached", "--name-only")
			if staged != "change.txt\n" {
				t.Fatalf("progress leaked into staged changes: %q", staged)
			}
			// Existing links must not turn preparation into an outside write.
			if err := os.RemoveAll(filepath.Join(w.Directory, ".redline")); err != nil {
				t.Fatal(err)
			}
			outside := t.TempDir()
			if err := os.Symlink(outside, filepath.Join(w.Directory, ".redline")); err != nil {
				t.Skipf("symlink unavailable: %v", err)
			}
			if _, err := m.ValidateContinuation(t.Context(), "origin", p, w); err == nil {
				t.Fatal("followed redirected progress directory")
			}
			entries, err := os.ReadDir(outside)
			if err != nil || len(entries) != 0 {
				t.Fatalf("wrote outside workspace: %v %v", entries, err)
			}
		})
	}
}
