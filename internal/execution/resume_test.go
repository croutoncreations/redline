package execution_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/execution"
	"github.com/croutoncreations/redline/internal/harness"
	"github.com/croutoncreations/redline/internal/store"
	"github.com/croutoncreations/redline/internal/store/storetest"
	"github.com/croutoncreations/redline/internal/workspace"
)

var resetsAt = time.Date(2026, 7, 16, 22, 0, 0, 0, time.UTC)

func usageLimited(sessionID string) harness.Result {
	return harness.Result{
		ExitCode: 1, SessionID: sessionID,
		Failure:    "Claude Code reached the account's usage limit (five hour); it resets at 2026-07-16T22:00:00Z.",
		UsageLimit: &harness.UsageLimit{ResetsAt: &resetsAt, LimitType: "five_hour"},
	}
}

func claudeRun(t *testing.T) (*store.DB, domain.Run, domain.Task, domain.ExecutionProfile) {
	t.Helper()
	db, err := storetest.Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	now := time.Date(2026, 7, 16, 18, 0, 0, 0, time.UTC)
	profile := domain.ExecutionProfile{RetryAfterUsageLimit: true,
		ID: "profile", ProviderAccountID: "claude-main", HarnessType: "claude-code",
		WorkspaceProvider: "git-worktree", CleanupPolicy: "always", Repository: t.TempDir(),
	}
	task := domain.Task{ID: "task", Name: "Task", Prompt: "work", Priority: 50,
		ExecutionProfileID: profile.ID, Type: domain.OneOff}
	if err := db.CreateProfile(t.Context(), profile, now); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateTask(t.Context(), task, now); err != nil {
		t.Fatal(err)
	}
	run, err := db.AdmitTask(t.Context(), "run-1", task.ID, profile.ProviderAccountID, "abc", now)
	if err != nil {
		t.Fatal(err)
	}
	return db, run, task, profile
}

// workDir makes a run workspace inside the profile's repository, as the
// git-worktree provider does.
func workDir(t *testing.T, profile domain.ExecutionProfile) string {
	t.Helper()
	dir, err := os.MkdirTemp(profile.Repository, "worktree-")
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

type recordingHarness struct {
	results  []harness.Result
	requests []harness.Request
}

func (h *recordingHarness) Run(_ context.Context, request harness.Request) (harness.Result, error) {
	h.requests = append(h.requests, request)
	result := h.results[0]
	h.results = h.results[1:]
	return result, nil
}

type countingWorkspaces struct {
	fakeWorkspaces
	prepared  int
	finalizes int
	cleanups  int
}

func (c *countingWorkspaces) Prepare(ctx context.Context, runID, name string, profile domain.ExecutionProfile) (domain.Workspace, error) {
	c.prepared++
	return c.fakeWorkspaces.Prepare(ctx, runID, name, profile)
}

func (c *countingWorkspaces) Finalize(ctx context.Context, request workspace.FinalizeRequest) error {
	c.finalizes++
	return c.fakeWorkspaces.Finalize(ctx, request)
}

func (c *countingWorkspaces) Cleanup(ctx context.Context, request workspace.CleanupRequest) error {
	c.cleanups++
	return c.fakeWorkspaces.Cleanup(ctx, request)
}

func admitAgain(t *testing.T, db *store.DB, runID string, task domain.Task, at time.Time) (domain.Run, domain.Task) {
	t.Helper()
	run, err := db.AdmitTask(t.Context(), runID, task.ID, "claude-main", "abc", at)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := db.GetTask(t.Context(), task.ID)
	if err != nil {
		t.Fatal(err)
	}
	return run, stored
}

func TestUsageLimitedRunQueuesTaskToContinueAfterReset(t *testing.T) {
	db, run, task, profile := claudeRun(t)
	dir := t.TempDir()
	workspaces := &countingWorkspaces{fakeWorkspaces: fakeWorkspaces{workspace: domain.Workspace{Directory: dir, Branch: "redline/run-1"}}}
	notifier := &fakeNotifier{}
	executor := execution.Executor{
		Store: db, Workspaces: workspaces, Notifier: notifier,
		Harness:         &recordingHarness{results: []harness.Result{usageLimited("sess-1")}},
		OutputDirectory: t.TempDir(), Now: steppedClock(run.StartedAt),
	}
	if err := executor.Execute(t.Context(), run, task, profile); err != nil {
		t.Fatal(err)
	}
	storedRun, _ := db.GetRun(t.Context(), run.ID)
	storedTask, _ := db.GetTask(t.Context(), task.ID)
	if storedRun.State != domain.RunFailed || storedRun.Outcome != domain.RunOutcomeUsageLimited ||
		storedRun.External.SessionID != "sess-1" || storedRun.FinalizeState != domain.FinalizeDeferred ||
		!strings.Contains(storedRun.Summary, "continue this session") {
		t.Fatalf("run = %#v", storedRun)
	}
	wantAfter := resetsAt.Add(2 * time.Minute)
	if storedTask.State != domain.Queued || storedTask.RetryNotBefore == nil || !storedTask.RetryNotBefore.Equal(wantAfter) ||
		storedTask.ResumeRunID != run.ID || storedTask.UsageLimitRetries != 1 {
		t.Fatalf("task = %#v", storedTask)
	}
	// The partial work stays for the next run: no finalize hook, no cleanup.
	if workspaces.finalizes != 0 || workspaces.cleanups != 0 {
		t.Fatalf("finalize=%d cleanup=%d", workspaces.finalizes, workspaces.cleanups)
	}
	paused, _ := db.ProviderPaused(t.Context(), run.ProviderAccountID)
	if paused {
		t.Fatal("a usage limit must not pause the provider")
	}
	last := notifier.events[len(notifier.events)-1]
	if last.Data["outcome"] != domain.RunOutcomeUsageLimited || last.Data["retry_not_before"] != wantAfter.Format(time.RFC3339) {
		t.Fatalf("notification = %#v", last)
	}
}

func TestResumedRunContinuesSessionInSameWorkspaceThenFinishesTask(t *testing.T) {
	db, run, task, profile := claudeRun(t)
	dir := workDir(t, profile)
	workspaces := &countingWorkspaces{fakeWorkspaces: fakeWorkspaces{workspace: domain.Workspace{Directory: dir, Branch: "redline/run-1"}}}
	agent := &recordingHarness{results: []harness.Result{usageLimited("sess-1"), {ExitCode: 0, SessionID: "sess-1"}}}
	executor := execution.Executor{
		Store: db, Workspaces: workspaces, Harness: agent,
		OutputDirectory: t.TempDir(), Now: steppedClock(run.StartedAt),
	}
	if err := executor.Execute(t.Context(), run, task, profile); err != nil {
		t.Fatal(err)
	}
	second, task := admitAgain(t, db, "run-2", task, resetsAt.Add(2*time.Minute))
	if err := executor.Execute(t.Context(), second, task, profile); err != nil {
		t.Fatal(err)
	}
	if workspaces.prepared != 1 {
		t.Fatalf("workspace prepared %d times, want once", workspaces.prepared)
	}
	resumed := agent.requests[1]
	if resumed.ResumeSessionID != "sess-1" || resumed.Workspace.Directory != dir || resumed.Workspace.Branch != "redline/run-1" {
		t.Fatalf("resumed request = %#v", resumed)
	}
	if workspaces.finalizes != 1 || workspaces.cleanups != 1 {
		t.Fatalf("finalize=%d cleanup=%d", workspaces.finalizes, workspaces.cleanups)
	}
	storedRun, _ := db.GetRun(t.Context(), second.ID)
	storedTask, _ := db.GetTask(t.Context(), task.ID)
	if storedRun.State != domain.RunCompleted || storedRun.Workspace.Directory != dir {
		t.Fatalf("run = %#v", storedRun)
	}
	if first, _ := db.GetRun(t.Context(), run.ID); first.FinalizeState != domain.FinalizeContinued {
		t.Fatalf("kept run = %#v", first)
	}
	if storedTask.State != domain.Completed || storedTask.RetryNotBefore != nil || storedTask.ResumeRunID != "" || storedTask.UsageLimitRetries != 0 {
		t.Fatalf("task = %#v", storedTask)
	}
}

func TestResumeStartsAfreshWhenEarlierWorkspaceIsGone(t *testing.T) {
	db, run, task, profile := claudeRun(t)
	gone := filepath.Join(t.TempDir(), "removed")
	fresh := t.TempDir()
	workspaces := &countingWorkspaces{fakeWorkspaces: fakeWorkspaces{workspace: domain.Workspace{Directory: gone}}}
	agent := &recordingHarness{results: []harness.Result{usageLimited("sess-1"), {ExitCode: 0}}}
	executor := execution.Executor{
		Store: db, Workspaces: workspaces, Harness: agent,
		OutputDirectory: t.TempDir(), Now: steppedClock(run.StartedAt),
	}
	if err := executor.Execute(t.Context(), run, task, profile); err != nil {
		t.Fatal(err)
	}
	workspaces.workspace = domain.Workspace{Directory: fresh}
	second, task := admitAgain(t, db, "run-2", task, resetsAt.Add(2*time.Minute))
	if err := executor.Execute(t.Context(), second, task, profile); err != nil {
		t.Fatal(err)
	}
	if workspaces.prepared != 2 || agent.requests[1].ResumeSessionID != "" || agent.requests[1].Workspace.Directory != fresh {
		t.Fatalf("prepared=%d request=%#v", workspaces.prepared, agent.requests[1])
	}
	events, _ := db.ListRunEvents(t.Context(), second.ID, 100)
	found := false
	for _, event := range events {
		found = found || (event.Type == domain.RunEventResumeFallback && strings.Contains(string(event.Payload), "no longer exists"))
	}
	if !found {
		t.Fatalf("fresh-start reason missing from events: %#v", events)
	}
}

type keyedWorkspaces struct {
	countingWorkspaces
	finalized []string
	cleaned   []string
}

func (k *keyedWorkspaces) Finalize(ctx context.Context, request workspace.FinalizeRequest) error {
	k.finalized = append(k.finalized, request.RunID+":"+request.Workspace.Directory)
	return k.countingWorkspaces.Finalize(ctx, request)
}

func (k *keyedWorkspaces) Cleanup(ctx context.Context, request workspace.CleanupRequest) error {
	k.cleaned = append(k.cleaned, request.Workspace.Directory)
	return k.countingWorkspaces.Cleanup(ctx, request)
}

func TestFreshStartAfterEditFinalizesAndCleansKeptWorkspace(t *testing.T) {
	db, run, task, profile := claudeRun(t)
	keptDir, freshDir := workDir(t, profile), workDir(t, profile)
	workspaces := &keyedWorkspaces{countingWorkspaces: countingWorkspaces{fakeWorkspaces: fakeWorkspaces{workspace: domain.Workspace{Directory: keptDir}}}}
	agent := &recordingHarness{results: []harness.Result{usageLimited("sess-1"), {ExitCode: 0}}}
	executor := execution.Executor{
		Store: db, Workspaces: workspaces, Harness: agent,
		OutputDirectory: t.TempDir(), Now: steppedClock(run.StartedAt),
	}
	if err := executor.Execute(t.Context(), run, task, profile); err != nil {
		t.Fatal(err)
	}
	task.Prompt = "different work"
	if err := db.UpdateTask(t.Context(), task, resetsAt); err != nil {
		t.Fatal(err)
	}
	workspaces.workspace = domain.Workspace{Directory: freshDir}
	second, task := admitAgain(t, db, "run-2", task, resetsAt.Add(2*time.Minute))
	if err := executor.Execute(t.Context(), second, task, profile); err != nil {
		t.Fatal(err)
	}
	if agent.requests[1].ResumeSessionID != "" || agent.requests[1].Workspace.Directory != freshDir {
		t.Fatalf("second request = %#v", agent.requests[1])
	}
	wantFinalized := []string{run.ID + ":" + keptDir, second.ID + ":" + freshDir}
	if strings.Join(workspaces.finalized, ",") != strings.Join(wantFinalized, ",") ||
		strings.Join(workspaces.cleaned, ",") != keptDir+","+freshDir {
		t.Fatalf("finalized=%v cleaned=%v", workspaces.finalized, workspaces.cleaned)
	}
	if first, _ := db.GetRun(t.Context(), run.ID); first.FinalizeState != domain.FinalizeContinued {
		t.Fatalf("kept run = %#v", first)
	}
}

// failingKeptWorkspaces fails the lifecycle steps of one workspace only.
type failingKeptWorkspaces struct {
	keyedWorkspaces
	dir                     string
	finalizeErr, cleanupErr error
}

func (f *failingKeptWorkspaces) Finalize(ctx context.Context, request workspace.FinalizeRequest) error {
	if err := f.keyedWorkspaces.Finalize(ctx, request); err != nil || request.Workspace.Directory != f.dir {
		return err
	}
	return f.finalizeErr
}

func (f *failingKeptWorkspaces) Cleanup(ctx context.Context, request workspace.CleanupRequest) error {
	if err := f.keyedWorkspaces.Cleanup(ctx, request); err != nil || request.Workspace.Directory != f.dir {
		return err
	}
	return f.cleanupErr
}

// A kept workspace that could not be finalized or removed may still be on disk
// with unfinished work, so its run must say so rather than read as continued.
// The run that starts afresh is unaffected.
func TestFreshStartRecordsKeptWorkspaceLifecycleFailures(t *testing.T) {
	finalizeErr, cleanupErr := errors.New("finalize hook exited 1"), errors.New("worktree is locked")
	for name, tc := range map[string]struct {
		finalizeErr, cleanupErr error
		want                    string
	}{
		"finalize": {finalizeErr: finalizeErr, want: "finalize hook exited 1"},
		"cleanup":  {cleanupErr: cleanupErr, want: "worktree is locked"},
		"both":     {finalizeErr: finalizeErr, cleanupErr: cleanupErr, want: "finalize hook exited 1; worktree is locked"},
	} {
		t.Run(name, func(t *testing.T) {
			db, run, task, profile := claudeRun(t)
			keptDir, freshDir := workDir(t, profile), workDir(t, profile)
			workspaces := &failingKeptWorkspaces{dir: keptDir, finalizeErr: tc.finalizeErr, cleanupErr: tc.cleanupErr}
			workspaces.workspace = domain.Workspace{Directory: keptDir}
			agent := &recordingHarness{results: []harness.Result{usageLimited("sess-1"), {ExitCode: 0}}}
			executor := execution.Executor{
				Store: db, Workspaces: workspaces, Harness: agent,
				OutputDirectory: t.TempDir(), Now: steppedClock(run.StartedAt),
			}
			if err := executor.Execute(t.Context(), run, task, profile); err != nil {
				t.Fatal(err)
			}
			task.Prompt = "different work"
			if err := db.UpdateTask(t.Context(), task, resetsAt); err != nil {
				t.Fatal(err)
			}
			workspaces.workspace = domain.Workspace{Directory: freshDir}
			second, task := admitAgain(t, db, "run-2", task, resetsAt.Add(2*time.Minute))
			if err := executor.Execute(t.Context(), second, task, profile); err != nil {
				t.Fatal(err)
			}

			// Cleanup is still attempted when the finalize hook fails.
			if got := strings.Join(workspaces.cleaned, ","); got != keptDir+","+freshDir {
				t.Fatalf("cleaned = %v", workspaces.cleaned)
			}
			first, err := db.GetRun(t.Context(), run.ID)
			if err != nil {
				t.Fatal(err)
			}
			if first.FinalizeState != "failed" || first.FinalizeError != tc.want {
				t.Fatalf("kept run finalize = %q %q, want failed %q", first.FinalizeState, first.FinalizeError, tc.want)
			}
			stored, err := db.GetRun(t.Context(), second.ID)
			if err != nil {
				t.Fatal(err)
			}
			if stored.State != domain.RunCompleted || stored.FinalizeState != "completed" || stored.FinalizeError != "" {
				t.Fatalf("fresh run = %#v", stored)
			}
		})
	}
}

func TestEditedProfileStartsFreshAndPreservesKeptWorkspace(t *testing.T) {
	db, run, task, profile := claudeRun(t)
	keptDir := workDir(t, profile)
	workspaces := &keyedWorkspaces{countingWorkspaces: countingWorkspaces{fakeWorkspaces: fakeWorkspaces{workspace: domain.Workspace{Directory: keptDir}}}}
	agent := &recordingHarness{results: []harness.Result{usageLimited("sess-1"), {ExitCode: 0}}}
	executor := execution.Executor{
		Store: db, Workspaces: workspaces, Harness: agent,
		OutputDirectory: t.TempDir(), Now: steppedClock(run.StartedAt),
	}
	if err := executor.Execute(t.Context(), run, task, profile); err != nil {
		t.Fatal(err)
	}
	// Same profile id, new base branch: the kept worktree is on the old one.
	profile.BaseBranch = "release"
	if err := db.UpdateProfile(t.Context(), profile); err != nil {
		t.Fatal(err)
	}
	freshDir := workDir(t, profile)
	workspaces.workspace = domain.Workspace{Directory: freshDir}
	second, task := admitAgain(t, db, "run-2", task, resetsAt.Add(2*time.Minute))
	if err := executor.Execute(t.Context(), second, task, profile); err != nil {
		t.Fatal(err)
	}
	if agent.requests[1].ResumeSessionID != "" || agent.requests[1].Workspace.Directory != freshDir {
		t.Fatalf("second request = %#v", agent.requests[1])
	}
	// The kept workspace is not finalized or cleaned under the new settings.
	if strings.Join(workspaces.cleaned, ",") != freshDir {
		t.Fatalf("cleaned = %v", workspaces.cleaned)
	}
	first, _ := db.GetRun(t.Context(), run.ID)
	if first.FinalizeState != domain.FinalizePreserved || !strings.Contains(first.FinalizeError, "profile changed") {
		t.Fatalf("kept run = %#v", first)
	}
}

func TestContinuedRunRecordsKeptRunsSourceRevision(t *testing.T) {
	db, run, task, profile := claudeRun(t)
	dir := workDir(t, profile)
	executor := execution.Executor{
		Store: db, Workspaces: &countingWorkspaces{fakeWorkspaces: fakeWorkspaces{workspace: domain.Workspace{Directory: dir}}},
		Harness:         &recordingHarness{results: []harness.Result{usageLimited("sess-1"), {ExitCode: 0}}},
		OutputDirectory: t.TempDir(), Now: steppedClock(run.StartedAt),
	}
	if err := executor.Execute(t.Context(), run, task, profile); err != nil {
		t.Fatal(err)
	}
	// The base branch moved on while the task waited.
	second, err := db.AdmitTask(t.Context(), "run-2", task.ID, "claude-main", "def", resetsAt.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := db.GetTask(t.Context(), task.ID)
	if err := executor.Execute(t.Context(), second, stored, profile); err != nil {
		t.Fatal(err)
	}
	stored, _ = db.GetTask(t.Context(), task.ID)
	storedRun, _ := db.GetRun(t.Context(), second.ID)
	if stored.LastSuccessfulSourceRevision != "abc" || storedRun.SourceRevision != "abc" {
		t.Fatalf("task revision=%q run revision=%q", stored.LastSuccessfulSourceRevision, storedRun.SourceRevision)
	}
}

func TestSharedDirectoryProfilesNeverDeferFinalize(t *testing.T) {
	for _, provider := range []string{"existing-directory", "runtime-owned", "command"} {
		t.Run(provider, func(t *testing.T) {
			db, run, task, profile := claudeRun(t)
			profile.WorkspaceProvider = provider
			workspaces := &countingWorkspaces{fakeWorkspaces: fakeWorkspaces{workspace: domain.Workspace{Directory: t.TempDir()}}}
			executor := execution.Executor{
				Store: db, Workspaces: workspaces,
				Harness:         &recordingHarness{results: []harness.Result{usageLimited("sess-1")}},
				OutputDirectory: t.TempDir(), Now: steppedClock(run.StartedAt),
			}
			if err := executor.Execute(t.Context(), run, task, profile); err != nil {
				t.Fatal(err)
			}
			stored, _ := db.GetTask(t.Context(), task.ID)
			if stored.State != domain.Queued || stored.ResumeRunID != "" || workspaces.finalizes != 1 || workspaces.cleanups != 1 {
				t.Fatalf("task=%#v finalize=%d cleanup=%d", stored, workspaces.finalizes, workspaces.cleanups)
			}
		})
	}
}

func TestRejectedResumeRequeuesFreshInsteadOfFailing(t *testing.T) {
	db, run, task, profile := claudeRun(t)
	dir := workDir(t, profile)
	workspaces := &countingWorkspaces{fakeWorkspaces: fakeWorkspaces{workspace: domain.Workspace{Directory: dir}}}
	agent := &recordingHarness{results: []harness.Result{
		usageLimited("sess-1"),
		{ExitCode: 1, ResumeRejected: true, Failure: ""},
	}}
	executor := execution.Executor{
		Store: db, Workspaces: workspaces, Harness: agent,
		OutputDirectory: t.TempDir(), Now: steppedClock(run.StartedAt),
	}
	if err := executor.Execute(t.Context(), run, task, profile); err != nil {
		t.Fatal(err)
	}
	second, task := admitAgain(t, db, "run-2", task, resetsAt.Add(2*time.Minute))
	if err := executor.Execute(t.Context(), second, task, profile); err != nil {
		t.Fatal(err)
	}
	stored, _ := db.GetTask(t.Context(), task.ID)
	if stored.State != domain.Queued || stored.ResumeRunID != "" || stored.RetryNotBefore == nil {
		t.Fatalf("task = %#v", stored)
	}
	// The shared workspace finished its lifecycle on the rejected run.
	if workspaces.finalizes != 1 || workspaces.cleanups != 1 {
		t.Fatalf("finalize=%d cleanup=%d", workspaces.finalizes, workspaces.cleanups)
	}
}

func TestUsageLimitWithoutSessionRequeuesFreshAndCleansUp(t *testing.T) {
	db, run, task, profile := claudeRun(t)
	profile.HarnessArgs = []string{"--no-session-persistence"}
	workspaces := &countingWorkspaces{fakeWorkspaces: fakeWorkspaces{workspace: domain.Workspace{Directory: t.TempDir()}}}
	executor := execution.Executor{
		Store: db, Workspaces: workspaces,
		Harness:         &recordingHarness{results: []harness.Result{usageLimited("sess-1")}},
		OutputDirectory: t.TempDir(), Now: steppedClock(run.StartedAt),
	}
	if err := executor.Execute(t.Context(), run, task, profile); err != nil {
		t.Fatal(err)
	}
	storedTask, _ := db.GetTask(t.Context(), task.ID)
	storedRun, _ := db.GetRun(t.Context(), run.ID)
	if storedTask.State != domain.Queued || storedTask.ResumeRunID != "" || storedTask.RetryNotBefore == nil {
		t.Fatalf("task = %#v", storedTask)
	}
	if storedRun.Outcome != domain.RunOutcomeUsageLimited || !strings.Contains(storedRun.Summary, "start it again") {
		t.Fatalf("run = %#v", storedRun)
	}
	// Nothing will continue this workspace, so its normal lifecycle runs.
	if workspaces.finalizes != 1 || workspaces.cleanups != 1 {
		t.Fatalf("finalize=%d cleanup=%d", workspaces.finalizes, workspaces.cleanups)
	}
}

func TestRepeatedUsageLimitsEventuallyFailTask(t *testing.T) {
	db, run, task, profile := claudeRun(t)
	results := make([]harness.Result, 0, domain.MaxUsageLimitRetries+1)
	for range domain.MaxUsageLimitRetries + 1 {
		results = append(results, usageLimited("sess-1"))
	}
	executor := execution.Executor{
		Store: db, Workspaces: &fakeWorkspaces{workspace: domain.Workspace{Directory: t.TempDir()}},
		Harness:         &recordingHarness{results: results},
		OutputDirectory: t.TempDir(), Now: steppedClock(run.StartedAt),
	}
	at := resetsAt
	for attempt := 0; ; attempt++ {
		if err := executor.Execute(t.Context(), run, task, profile); err != nil {
			t.Fatal(err)
		}
		stored, _ := db.GetTask(t.Context(), task.ID)
		if attempt == domain.MaxUsageLimitRetries {
			if stored.State != domain.Failed || stored.UsageLimitRetries != 0 {
				t.Fatalf("task after %d limits = %#v", attempt+1, stored)
			}
			return
		}
		if stored.State != domain.Queued || stored.UsageLimitRetries != attempt+1 {
			t.Fatalf("task after %d limits = %#v", attempt+1, stored)
		}
		at = at.Add(time.Hour)
		run, task = admitAgain(t, db, "run-"+string(rune('a'+attempt)), task, at)
	}
}

func TestUsageLimitWithoutResetTimeWaitsFallbackInterval(t *testing.T) {
	db, run, task, profile := claudeRun(t)
	result := usageLimited("sess-1")
	result.UsageLimit.ResetsAt = nil
	clock := steppedClock(run.StartedAt)
	executor := execution.Executor{
		Store: db, Workspaces: &fakeWorkspaces{workspace: domain.Workspace{Directory: t.TempDir()}},
		Harness:         &recordingHarness{results: []harness.Result{result}},
		OutputDirectory: t.TempDir(), Now: clock,
	}
	if err := executor.Execute(t.Context(), run, task, profile); err != nil {
		t.Fatal(err)
	}
	stored, _ := db.GetTask(t.Context(), task.ID)
	if stored.RetryNotBefore == nil || !stored.RetryNotBefore.After(run.StartedAt.Add(59*time.Minute)) ||
		stored.RetryNotBefore.After(run.StartedAt.Add(70*time.Minute)) {
		t.Fatalf("resume after = %v", stored.RetryNotBefore)
	}
}

func TestOrdinaryFailureAfterUsageLimitFailsTaskAndClearsResume(t *testing.T) {
	db, run, task, profile := claudeRun(t)
	executor := execution.Executor{
		Store: db, Workspaces: &fakeWorkspaces{workspace: domain.Workspace{Directory: t.TempDir()}},
		Harness:         &recordingHarness{results: []harness.Result{usageLimited("sess-1"), {ExitCode: 1, Failure: "tests failed"}}},
		OutputDirectory: t.TempDir(), Now: steppedClock(run.StartedAt),
	}
	if err := executor.Execute(t.Context(), run, task, profile); err != nil {
		t.Fatal(err)
	}
	second, task := admitAgain(t, db, "run-2", task, resetsAt.Add(2*time.Minute))
	if err := executor.Execute(t.Context(), second, task, profile); err != nil {
		t.Fatal(err)
	}
	stored, _ := db.GetTask(t.Context(), task.ID)
	if stored.State != domain.Failed || stored.ResumeRunID != "" || stored.RetryNotBefore != nil {
		t.Fatalf("task = %#v", stored)
	}
}
