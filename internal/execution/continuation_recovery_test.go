package execution_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/execution"
	"github.com/croutoncreations/redline/internal/harness"
	"github.com/croutoncreations/redline/internal/store"
	"github.com/croutoncreations/redline/internal/workspace"
)

type continuationRunFunc func(harness.Request) (harness.Result, error)

func (f continuationRunFunc) Run(_ context.Context, r harness.Request) (harness.Result, error) {
	return f(r)
}

type recoveryFixture struct {
	db       *store.DB
	task     domain.Task
	first    domain.Run
	a, b     domain.ExecutionProfile
	executor execution.Executor
	now      time.Time
}

func newRecoveryFixture(t *testing.T) *recoveryFixture {
	t.Helper()
	repo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git: %s %v", out, err)
		}
	}
	runGit("init", "-q")
	if err := os.WriteFile(filepath.Join(repo, "task.md"), []byte("Original task from file."), 0600); err != nil {
		t.Fatal(err)
	}
	runGit("add", "task.md")
	runGit("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "initial")
	db, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	f := &recoveryFixture{db: db, now: time.Date(2026, 12, 10, 1, 0, 0, 0, time.UTC)}
	f.a = domain.ExecutionProfile{ID: "a", ProviderAccountID: "a", HarnessType: "codex-cli", WorkspaceProvider: "git-worktree", Repository: repo, RetryAfterUsageLimit: true, CleanupPolicy: "always"}
	f.b = f.a
	f.b.ID = "b"
	f.b.ProviderAccountID = "b"
	for _, p := range []domain.ExecutionProfile{f.a, f.b} {
		if err := db.CreateProfile(t.Context(), p, f.now); err != nil {
			t.Fatal(err)
		}
	}
	f.task = domain.Task{ID: "t", Name: "Task", PromptFile: "task.md", Type: domain.OneOff, ExecutionProfileID: f.a.ID, FallbackExecutionProfileIDs: []string{f.b.ID}}
	if err := db.CreateTask(t.Context(), f.task, f.now); err != nil {
		t.Fatal(err)
	}
	f.first, err = db.AdmitTask(t.Context(), "first", f.task.ID, f.a.ProviderAccountID, "initial", f.now)
	if err != nil {
		t.Fatal(err)
	}
	f.executor = execution.Executor{Store: db, Workspaces: workspace.Manager{OutputDirectory: t.TempDir()}, OutputDirectory: t.TempDir(), Now: func() time.Time { return f.now }}
	f.now = f.now.Add(time.Minute)
	return f
}
func (f *recoveryFixture) startNext(t *testing.T, id string) domain.Run {
	t.Helper()
	var err error
	f.task, err = f.db.GetTask(t.Context(), f.task.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Minute)
	r, err := f.db.AdmitTaskWithLimits(t.Context(), id, f.task.ID, f.b.ProviderAccountID, "initial", nil, store.AdmissionLimits{Provider: 1, ExecutionProfileID: f.b.ID, SnapshotObservedAt: f.now}, f.now)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestContinuationFreezesPromptFileBeforeAgentCanChangeIt(t *testing.T) {
	for _, change := range []string{"replace", "remove"} {
		t.Run(change, func(t *testing.T) {
			f := newRecoveryFixture(t)
			f.executor.Harness = continuationRunFunc(func(r harness.Request) (harness.Result, error) {
				if !strings.HasSuffix(r.Task.Prompt, "Original task from file.") {
					t.Fatalf("wrong first prompt: %q", r.Task.Prompt)
				}
				path := filepath.Join(r.Workspace.Directory, "task.md")
				var err error
				if change == "remove" {
					err = os.Remove(path)
				} else {
					err = os.WriteFile(path, []byte("Different instructions from agent."), 0600)
				}
				if err != nil {
					t.Fatal(err)
				}
				return harness.Result{ExitCode: 1, Failure: "quota", UsageLimit: &harness.UsageLimit{}}, nil
			})
			if err := f.executor.Execute(t.Context(), f.first, f.task, f.a); err != nil {
				t.Fatal(err)
			}
			next := f.startNext(t, "second")
			if f.task.Continuation == nil || f.task.Continuation.Prompt != "Original task from file." {
				t.Fatalf("prompt not frozen: %+v", f.task.Continuation)
			}
			f.executor.Harness = continuationRunFunc(func(r harness.Request) (harness.Result, error) {
				if !strings.HasSuffix(r.Task.Prompt, "Original task from file.") || strings.Contains(r.Task.Prompt, "Different instructions") {
					t.Fatalf("mutated continuation prompt: %q", r.Task.Prompt)
				}
				return harness.Result{}, nil
			})
			if err := f.executor.Execute(t.Context(), next, f.task, f.b); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestUnavailableContinuationFailsClosedAndManualRetryStartsFresh(t *testing.T) {
	for _, damage := range []string{"moved", "branch-changed"} {
		t.Run(damage, func(t *testing.T) {
			f := newRecoveryFixture(t)
			oldDir := ""
			f.executor.Harness = continuationRunFunc(func(r harness.Request) (harness.Result, error) {
				oldDir = r.Workspace.Directory
				if err := os.WriteFile(filepath.Join(oldDir, "partial.txt"), []byte("keep this work"), 0600); err != nil {
					t.Fatal(err)
				}
				return harness.Result{ExitCode: 1, Failure: "quota", UsageLimit: &harness.UsageLimit{}}, nil
			})
			if err := f.executor.Execute(t.Context(), f.first, f.task, f.a); err != nil {
				t.Fatal(err)
			}
			retainedDir := oldDir
			if damage == "moved" {
				retainedDir = oldDir + "-saved"
				if err := os.Rename(oldDir, retainedDir); err != nil {
					t.Fatal(err)
				}
			} else {
				if out, err := exec.Command("git", "-C", oldDir, "checkout", "-qb", "changed-by-user").CombinedOutput(); err != nil {
					t.Fatalf("checkout: %s %v", out, err)
				}
			}
			next := f.startNext(t, "second")
			f.executor.Harness = continuationRunFunc(func(harness.Request) (harness.Result, error) {
				t.Fatal("ran harness in invalid workspace")
				return harness.Result{}, nil
			})
			if err := f.executor.Execute(t.Context(), next, f.task, f.b); err != nil {
				t.Fatal(err)
			}
			failed, err := f.db.GetTask(t.Context(), f.task.ID)
			if err != nil || failed.State != domain.Failed || failed.Continuation != nil {
				t.Fatalf("task remained trapped: %+v %v", failed, err)
			}
			run, err := f.db.GetRun(t.Context(), next.ID)
			if err != nil || run.Outcome != "continuation_unavailable" || !strings.Contains(run.Summary, "Retry will start in a fresh workspace") {
				t.Fatalf("recovery explanation: %+v %v", run, err)
			}
			if body, err := os.ReadFile(filepath.Join(retainedDir, "partial.txt")); err != nil || string(body) != "keep this work" {
				t.Fatalf("old files changed: %q %v", body, err)
			}
			if list, err := f.db.DispatchCandidates(t.Context(), f.b.ProviderAccountID); err != nil || len(list) != 0 {
				t.Fatal("recovery was automatically requeued")
			}
			if err := f.db.SetTaskControl(t.Context(), f.task.ID, "retry", f.now); err != nil {
				t.Fatal(err)
			}
			retry := f.startNext(t, "fresh")
			f.executor.Harness = continuationRunFunc(func(r harness.Request) (harness.Result, error) {
				if r.Workspace.Directory == oldDir || strings.Contains(r.Task.Prompt, "attempt first exhausted") {
					t.Fatal("manual retry reused invalid continuation")
				}
				return harness.Result{}, nil
			})
			if err := f.executor.Execute(t.Context(), retry, f.task, f.b); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(retainedDir, "partial.txt")); err != nil {
				t.Fatal("fresh cleanup deleted prior work")
			}
		})
	}
}

func TestUnavailableCheckpointPreservesHarnessLogs(t *testing.T) {
	f := newRecoveryFixture(t)
	f.executor.Harness = continuationRunFunc(func(r harness.Request) (harness.Result, error) {
		if out, err := exec.Command("git", "-C", r.Workspace.Directory, "checkout", "-qb", "changed-during-run").CombinedOutput(); err != nil {
			t.Fatalf("checkout: %s %v", out, err)
		}
		return harness.Result{ExitCode: 73, OutputFile: "stdout.log", ErrorFile: "stderr.log", Failure: "quota", UsageLimit: &harness.UsageLimit{}}, nil
	})
	if err := f.executor.Execute(t.Context(), f.first, f.task, f.a); err != nil {
		t.Fatal(err)
	}
	run, err := f.db.GetRun(t.Context(), f.first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Outcome != "continuation_unavailable" || (run.ExitCode == nil || *run.ExitCode != 73) || run.OutputFile != "stdout.log" || run.ErrorFile != "stderr.log" {
		t.Fatalf("lost stopped harness metadata: %+v", run)
	}
}
