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

type continuationHarness struct {
	t              *testing.T
	firstWorkspace string
	calls          int
}

func (h *continuationHarness) Run(_ context.Context, r harness.Request) (harness.Result, error) {
	h.calls++
	if !strings.Contains(r.Task.Prompt, ".redline/progress/first.md") {
		h.t.Fatalf("progress instruction missing: %s", r.Task.Prompt)
	}
	path := filepath.Join(r.Workspace.Directory, "progress.txt")
	if h.calls == 1 {
		h.firstWorkspace = r.Workspace.Directory
		if err := os.WriteFile(path, []byte("partial work"), 0600); err != nil {
			h.t.Fatal(err)
		}
		limit := time.Date(2026, 12, 10, 3, 0, 0, 0, time.UTC)
		return harness.Result{ExitCode: 1, Failure: "usage limit reached", UsageLimit: &harness.UsageLimit{ResetsAt: &limit}}, nil
	}
	if r.Workspace.Directory != h.firstWorkspace {
		h.t.Fatal("continuation switched workspaces")
	}
	if body, err := os.ReadFile(path); err != nil || string(body) != "partial work" {
		h.t.Fatal("lost previous work")
	}
	if !strings.Contains(r.Task.Prompt, "attempt first exhausted") {
		h.t.Fatal("continuation lineage not supplied")
	}
	return harness.Result{ExitCode: 0}, nil
}

func TestQuotaHandoffPreservesWorkspaceAndRunsLifecycleOnlyOnce(t *testing.T) {
	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "initial"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git: %s %v", out, err)
		}
	}
	db, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 12, 10, 1, 0, 0, 0, time.UTC)
	a := domain.ExecutionProfile{ID: "a", ProviderAccountID: "a", HarnessType: "codex-cli", Repository: repo, WorkspaceProvider: "git-worktree", RetryAfterUsageLimit: true, PrepareCommand: "echo prepare >> lifecycle.txt", FinalizeCommand: "echo finalize >> lifecycle.txt", CleanupPolicy: "never"}
	b := a
	b.ID = "b"
	b.ProviderAccountID = "b"
	b.HarnessType = "claude-code"
	for _, p := range []domain.ExecutionProfile{a, b} {
		if err := db.CreateProfile(t.Context(), p, now); err != nil {
			t.Fatal(err)
		}
	}
	task := domain.Task{ID: "task", Name: "Task", Prompt: "Finish this work", ExecutionProfileID: a.ID, FallbackExecutionProfileIDs: []string{b.ID}, Type: domain.OneOff}
	if err := db.CreateTask(t.Context(), task, now); err != nil {
		t.Fatal(err)
	}
	run, err := db.AdmitTask(t.Context(), "first", task.ID, a.ProviderAccountID, "", now)
	if err != nil {
		t.Fatal(err)
	}
	h := &continuationHarness{t: t}
	manager := workspace.Manager{OutputDirectory: t.TempDir()}
	executor := execution.Executor{Store: db, Workspaces: manager, Harness: h, OutputDirectory: t.TempDir(), Now: func() time.Time { return now }}
	now = now.Add(time.Minute)
	if err := executor.Execute(t.Context(), run, task, a); err != nil {
		t.Fatal(err)
	}
	task, err = db.GetTask(t.Context(), task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if task.ContinuationRunID != run.ID || task.State != domain.Queued {
		t.Fatalf("task=%+v", task)
	}
	if body, err := os.ReadFile(filepath.Join(h.firstWorkspace, "lifecycle.txt")); err != nil || string(body) != "prepare\n" {
		t.Fatalf("quota stop ran finalize: %q %v", body, err)
	}
	// Reopening the service database cannot lose the continuation.
	if err := db.RecoverInterruptedRuns(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	next, err := db.AdmitTaskWithLimits(t.Context(), "second", task.ID, b.ProviderAccountID, "", nil, store.AdmissionLimits{Provider: 1, ExecutionProfileID: b.ID, SnapshotObservedAt: now}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := executor.Execute(t.Context(), next, task, b); err != nil {
		t.Fatal(err)
	}
	if body, err := os.ReadFile(filepath.Join(h.firstWorkspace, "lifecycle.txt")); err != nil || string(body) != "prepare\nfinalize\n" {
		t.Fatalf("lifecycle duplicated: %q %v", body, err)
	}
	done, err := db.GetTask(t.Context(), task.ID)
	if err != nil || done.State != domain.Completed || done.Continuation != nil {
		t.Fatalf("done=%+v %v", done, err)
	}
}
