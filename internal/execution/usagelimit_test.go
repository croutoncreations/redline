package execution_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/execution"
	"github.com/croutoncreations/redline/internal/harness"
	redprocess "github.com/croutoncreations/redline/internal/process"
	"github.com/croutoncreations/redline/internal/store"
	"github.com/croutoncreations/redline/internal/workspace"
)

// hookWorkspaces records cleanup policy and usage-limit hook calls.
type hookWorkspaces struct {
	fakeWorkspaces
	hookErr       error
	hookRequest   *workspace.UsageLimitRequest
	cleanupPolicy string
	finalizeOut   string
}

func (h *hookWorkspaces) RunUsageLimitHook(_ context.Context, request workspace.UsageLimitRequest) error {
	h.hookRequest = &request
	return h.hookErr
}

func (h *hookWorkspaces) Cleanup(_ context.Context, request workspace.CleanupRequest) error {
	h.cleanupPolicy = request.Profile.CleanupPolicy
	h.cleaned = true
	return nil
}

func (h *hookWorkspaces) Finalize(_ context.Context, request workspace.FinalizeRequest) error {
	h.finalized = true
	h.finalizeOut = request.Outcome
	return nil
}

func limitedResult() harness.Result {
	resets := time.Date(2026, 11, 14, 15, 0, 0, 0, time.UTC)
	return harness.Result{
		ExitCode: 1, Failure: "Claude Code stopped at its usage limit.",
		UsageLimit: &harness.UsageLimit{SessionID: "sess-1", LimitType: "five_hour", ResetsAt: &resets},
	}
}

func runTypes(t *testing.T, events []domain.RunEvent) map[string]bool {
	t.Helper()
	types := map[string]bool{}
	for _, event := range events {
		types[event.Type] = true
	}
	return types
}

func TestUsageLimitWithoutHookFailsRunAndKeepsWorkspace(t *testing.T) {
	db, run, task, profile := admittedRun(t, domain.OneOff)
	profile.CleanupPolicy = "always"
	workspaces := &hookWorkspaces{fakeWorkspaces: fakeWorkspaces{workspace: domain.Workspace{Directory: t.TempDir()}}}
	executor := execution.Executor{
		Store: db, Workspaces: workspaces, Harness: &fakeHarness{result: limitedResult()},
		OutputDirectory: t.TempDir(), Now: steppedClock(run.StartedAt),
	}
	if err := executor.Execute(t.Context(), run, task, profile); err != nil {
		t.Fatal(err)
	}
	stored, _ := db.GetRun(t.Context(), run.ID)
	if stored.State != domain.RunFailed || stored.Outcome != "usage_limited" {
		t.Fatalf("run = %#v", stored)
	}
	if workspaces.hookRequest != nil || workspaces.cleaned || workspaces.finalized {
		t.Fatalf("hook=%v cleanup=%q finalize outcome=%q", workspaces.hookRequest, workspaces.cleanupPolicy, workspaces.finalizeOut)
	}
	if paused, _ := db.ProviderPaused(t.Context(), run.ProviderAccountID); paused {
		t.Fatal("a usage limit must not pause the provider like a sign-out")
	}
	events, _ := db.ListRunEvents(t.Context(), run.ID, 100)
	if !runTypes(t, events)[domain.RunEventUsageLimitReached] {
		t.Fatalf("events = %#v", events)
	}
}

func TestUsageLimitHookThatSucceedsCompletesTheRun(t *testing.T) {
	db, run, task, profile := admittedRun(t, domain.OneOff)
	profile.OnUsageLimitCommand = "./take-over.sh"
	profile.CleanupPolicy = "on_success"
	workspaces := &hookWorkspaces{fakeWorkspaces: fakeWorkspaces{workspace: domain.Workspace{Directory: t.TempDir()}}}
	notifier := &fakeNotifier{}
	executor := execution.Executor{
		Store: db, Workspaces: workspaces, Harness: &fakeHarness{result: limitedResult()}, Notifier: notifier,
		OutputDirectory: t.TempDir(), Now: steppedClock(run.StartedAt),
	}
	if err := executor.Execute(t.Context(), run, task, profile); err != nil {
		t.Fatal(err)
	}
	request := workspaces.hookRequest
	if request == nil || request.Prompt != "work" || request.HarnessSessionID != "sess-1" ||
		request.LimitType != "five_hour" || request.ResetsAt != "2026-11-14T15:00:00Z" {
		t.Fatalf("hook request = %#v", request)
	}
	stored, _ := db.GetRun(t.Context(), run.ID)
	storedTask, _ := db.GetTask(t.Context(), task.ID)
	if stored.State != domain.RunCompleted || stored.Outcome != "handed_off" || stored.Error != "" ||
		storedTask.State != domain.Completed {
		t.Fatalf("run=%#v task=%#v", stored, storedTask)
	}
	if workspaces.cleanupPolicy != "on_success" || workspaces.finalizeOut != "handed_off" {
		t.Fatalf("cleanup=%q finalize=%q", workspaces.cleanupPolicy, workspaces.finalizeOut)
	}
	last := notifier.events[len(notifier.events)-1]
	if last.Type != domain.EventRunCompleted || last.Data["outcome"] != "handed_off" {
		t.Fatalf("notification = %#v", last)
	}
	events, _ := db.ListRunEvents(t.Context(), run.ID, 100)
	if types := runTypes(t, events); !types[domain.RunEventUsageLimitHook] || !types[domain.RunEventUsageLimitHanded] {
		t.Fatalf("events = %#v", events)
	}
}

func TestUsageLimitHookThatFailsLeavesRunFailedWithWorkspaceKept(t *testing.T) {
	db, run, task, profile := admittedRun(t, domain.OneOff)
	profile.OnUsageLimitCommand = "./take-over.sh"
	profile.CleanupPolicy = "always"
	workspaces := &hookWorkspaces{
		fakeWorkspaces: fakeWorkspaces{workspace: domain.Workspace{Directory: t.TempDir()}},
		hookErr:        errors.New("usage limit hook exited with code 3"),
	}
	executor := execution.Executor{
		Store: db, Workspaces: workspaces, Harness: &fakeHarness{result: limitedResult()},
		OutputDirectory: t.TempDir(), Now: steppedClock(run.StartedAt),
	}
	if err := executor.Execute(t.Context(), run, task, profile); err != nil {
		t.Fatal(err)
	}
	stored, _ := db.GetRun(t.Context(), run.ID)
	if stored.State != domain.RunFailed || stored.Outcome != "usage_limited" || workspaces.cleaned {
		t.Fatalf("run=%#v cleanup=%q", stored, workspaces.cleanupPolicy)
	}
	events, _ := db.ListRunEvents(t.Context(), run.ID, 100)
	if !runTypes(t, events)[domain.RunEventUsageLimitFailed] {
		t.Fatalf("events = %#v", events)
	}
}

func TestUsageLimitRetryRequeuesTaskUntilTheLimitResets(t *testing.T) {
	db, run, task, profile := admittedRun(t, domain.OneOff, func(p *domain.ExecutionProfile) { p.RetryAfterUsageLimit = true })
	profile.RetryAfterUsageLimit = true
	notifier := &fakeNotifier{}
	workspaces := &hookWorkspaces{fakeWorkspaces: fakeWorkspaces{workspace: domain.Workspace{Directory: t.TempDir()}}}
	executor := execution.Executor{
		Store: db, Workspaces: workspaces, Harness: &fakeHarness{result: limitedResult()}, Notifier: notifier,
		OutputDirectory: t.TempDir(), Now: steppedClock(run.StartedAt),
	}
	if err := executor.Execute(t.Context(), run, task, profile); err != nil {
		t.Fatal(err)
	}
	stored, _ := db.GetRun(t.Context(), run.ID)
	storedTask, _ := db.GetTask(t.Context(), task.ID)
	want := time.Date(2026, 11, 14, 15, 2, 0, 0, time.UTC)
	if stored.State != domain.RunFailed || storedTask.State != domain.Queued ||
		storedTask.ContinuationRunID != run.ID || storedTask.UsageLimitRetries != 1 {
		t.Fatalf("run=%#v task=%#v", stored, storedTask)
	}
	until, _, err := db.TaskAccountHold(t.Context(), task.ID, run.ProviderAccountID)
	if err != nil || !until.Equal(want) {
		t.Fatalf("hold=%v err=%v", until, err)
	}
	for _, event := range notifier.events {
		if event.Type == domain.EventRunFailed {
			t.Fatal("capacity wait sent failure notification")
		}
	}
	// Held: admission refuses the task until the reset.
	if _, err := db.AdmitTask(t.Context(), "early", task.ID, run.ProviderAccountID, "abc", want.Add(-time.Minute)); err == nil {
		t.Fatal("a held task was admitted before its limit reset")
	}
	if _, err := db.AdmitTaskWithLimits(t.Context(), "after", task.ID, run.ProviderAccountID, "abc", nil, store.AdmissionLimits{Provider: 1, SnapshotObservedAt: want.Add(time.Minute)}, want.Add(time.Minute)); err != nil {
		t.Fatalf("held task was not admitted after its reset: %v", err)
	}
}

func TestUsageLimitRetryUsesFallbackWithoutResetAndStopsAtTheCap(t *testing.T) {
	db, run, task, profile := admittedRun(t, domain.OneOff, func(p *domain.ExecutionProfile) { p.RetryAfterUsageLimit = true })
	profile.RetryAfterUsageLimit = true
	task.UsageLimitRetries = domain.MaxUsageLimitRetries
	result := limitedResult()
	result.UsageLimit.ResetsAt = nil
	executor := execution.Executor{
		Store: db, Workspaces: &hookWorkspaces{fakeWorkspaces: fakeWorkspaces{workspace: domain.Workspace{Directory: t.TempDir()}}},
		Harness: &fakeHarness{result: result}, OutputDirectory: t.TempDir(), Now: steppedClock(run.StartedAt),
	}
	if err := executor.Execute(t.Context(), run, task, profile); err != nil {
		t.Fatal(err)
	}
	storedTask, _ := db.GetTask(t.Context(), task.ID)
	if storedTask.State != domain.Failed || storedTask.RetryNotBefore != nil {
		t.Fatalf("capped task = %#v", storedTask)
	}

	db, run, task, profile = admittedRun(t, domain.OneOff, func(p *domain.ExecutionProfile) { p.RetryAfterUsageLimit = true })
	profile.RetryAfterUsageLimit = true
	executor.Store = db
	executor.Now = steppedClock(run.StartedAt)
	if err := executor.Execute(t.Context(), run, task, profile); err != nil {
		t.Fatal(err)
	}
	storedTask, _ = db.GetTask(t.Context(), task.ID)
	if storedTask.State != domain.Queued || storedTask.ContinuationRunID == "" {
		t.Fatalf("fallback task = %#v", storedTask)
	}
}

func TestUsageLimitHandOffDoesNotAlsoRetry(t *testing.T) {
	db, run, task, profile := admittedRun(t, domain.Recurring, func(p *domain.ExecutionProfile) { p.RetryAfterUsageLimit = true })
	profile.RetryAfterUsageLimit = true
	profile.OnUsageLimitCommand = "./take-over.sh"
	executor := execution.Executor{
		Store: db, Workspaces: &hookWorkspaces{fakeWorkspaces: fakeWorkspaces{workspace: domain.Workspace{Directory: t.TempDir()}}},
		Harness: &fakeHarness{result: limitedResult()}, OutputDirectory: t.TempDir(), Now: steppedClock(run.StartedAt),
	}
	if err := executor.Execute(t.Context(), run, task, profile); err != nil {
		t.Fatal(err)
	}
	storedTask, _ := db.GetTask(t.Context(), task.ID)
	if storedTask.State != domain.Queued || storedTask.RetryNotBefore != nil || storedTask.UsageLimitRetries != 0 {
		t.Fatalf("task = %#v", storedTask)
	}
}

// Drives the cap through the store: three retries are scheduled, the next
// stop marks the task failed. A recurring task takes the same path.
func TestUsageLimitRetryCapIsCountedInTheStore(t *testing.T) {
	db, run, task, profile := admittedRun(t, domain.Recurring, func(p *domain.ExecutionProfile) { p.RetryAfterUsageLimit = true })
	profile.RetryAfterUsageLimit = true
	clock := steppedClock(run.StartedAt)
	executor := execution.Executor{
		Store: db, Workspaces: &hookWorkspaces{fakeWorkspaces: fakeWorkspaces{workspace: domain.Workspace{Directory: t.TempDir()}}},
		Harness: &fakeHarness{result: limitedResult()}, OutputDirectory: t.TempDir(), Now: clock,
	}
	for attempt := 1; ; attempt++ {
		if err := executor.Execute(t.Context(), run, task, profile); err != nil {
			t.Fatal(err)
		}
		stored, _ := db.GetTask(t.Context(), task.ID)
		if attempt > domain.MaxUsageLimitRetries {
			if stored.State != domain.Failed || stored.RetryNotBefore != nil {
				t.Fatalf("attempt %d: task = %#v", attempt, stored)
			}
			return
		}
		if stored.State != domain.Queued || stored.UsageLimitRetries != attempt {
			t.Fatalf("attempt %d: task = %#v", attempt, stored)
		}
		until, _, err := db.TaskAccountHold(t.Context(), task.ID, run.ProviderAccountID)
		if err != nil {
			t.Fatal(err)
		}
		admitAt := until.Add(time.Minute)
		next, err := db.AdmitTaskWithLimits(t.Context(), fmt.Sprintf("run-%d", attempt), task.ID, run.ProviderAccountID, "abc", nil, store.AdmissionLimits{Provider: 1, SnapshotObservedAt: admitAt}, admitAt)
		if err != nil {
			t.Fatalf("attempt %d: admit after reset: %v", attempt, err)
		}
		run, task = next, stored
	}
}

// The hook gets the prompt the harness ran with, even if the agent removed
// prompt_file; with no prompt at all, the job is not handed off.
func TestUsageLimitHookUsesTheHarnessPromptOrRefusesWithoutOne(t *testing.T) {
	db, run, task, profile := admittedRun(t, domain.OneOff)
	profile.OnUsageLimitCommand = "./take-over.sh"
	task.Prompt, task.PromptFile = "", "removed-by-agent.md"
	workspaces := &hookWorkspaces{fakeWorkspaces: fakeWorkspaces{workspace: domain.Workspace{Directory: t.TempDir()}}}
	result := limitedResult()
	result.UsageLimit.Prompt = "the original prompt"
	executor := execution.Executor{
		Store: db, Workspaces: workspaces, Harness: &fakeHarness{result: result},
		OutputDirectory: t.TempDir(), Now: steppedClock(run.StartedAt),
	}
	if err := executor.Execute(t.Context(), run, task, profile); err != nil {
		t.Fatal(err)
	}
	if workspaces.hookRequest == nil || workspaces.hookRequest.Prompt != "the original prompt" {
		t.Fatalf("hook request = %#v", workspaces.hookRequest)
	}

	db, run, _, profile = admittedRun(t, domain.OneOff)
	profile.OnUsageLimitCommand = "./take-over.sh"
	workspaces = &hookWorkspaces{fakeWorkspaces: fakeWorkspaces{workspace: domain.Workspace{Directory: t.TempDir()}}}
	executor.Store, executor.Workspaces, executor.Harness = db, workspaces, &fakeHarness{result: limitedResult()}
	executor.Now = steppedClock(run.StartedAt)
	if err := executor.Execute(t.Context(), run, task, profile); err != nil {
		t.Fatal(err)
	}
	stored, _ := db.GetRun(t.Context(), run.ID)
	if workspaces.hookRequest != nil || stored.State != domain.RunFailed || stored.Outcome != "usage_limited" {
		t.Fatalf("hook=%#v run=%#v", workspaces.hookRequest, stored)
	}
}

// A reset that passes while the harness stops still holds the
// retry until reset plus margin, not the one-hour fallback.
func TestUsageLimitRetryKeepsResetPlusMarginWhenTheResetJustPassed(t *testing.T) {
	db, run, task, profile := admittedRun(t, domain.OneOff, func(p *domain.ExecutionProfile) { p.RetryAfterUsageLimit = true })
	profile.RetryAfterUsageLimit = true
	resets := run.StartedAt.Add(30 * time.Second)
	result := limitedResult()
	result.UsageLimit.ResetsAt = &resets
	executor := execution.Executor{
		Store: db, Workspaces: &hookWorkspaces{fakeWorkspaces: fakeWorkspaces{workspace: domain.Workspace{Directory: t.TempDir()}}},
		Harness: &fakeHarness{result: result}, OutputDirectory: t.TempDir(),
		Now: func() time.Time { return run.StartedAt.Add(time.Minute) },
	}
	if err := executor.Execute(t.Context(), run, task, profile); err != nil {
		t.Fatal(err)
	}
	until, _, err := db.TaskAccountHold(t.Context(), task.ID, run.ProviderAccountID)
	if want := resets.Add(2 * time.Minute); err != nil || !until.Equal(want) {
		t.Fatalf("hold=%v want=%v err=%v", until, want, err)
	}
}

func (h *hookWorkspaces) ValidateContinuation(_ context.Context, _ string, _ domain.ExecutionProfile, w domain.Workspace) (domain.Workspace, error) {
	w.Branch = "test-branch"
	return w, nil
}

// An ordinary API 429 must never create a subscription-wide capacity hold,
// preserve a quota continuation, or invoke an overflow command.
func TestAPICreditsRateLimitDoesNotHoldOrContinueSubscriptionWork(t *testing.T) {
	for _, scenario := range []struct {
		name             string
		exitCode         int
		alternateAdapter bool
		hook             bool
	}{
		{name: "api429", exitCode: 1},
		{name: "api429-zero-exit", exitCode: 0},
		{name: "alternate-adapter", exitCode: 1, alternateAdapter: true},
		{name: "overflow-hook", exitCode: 1, hook: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			db, run, task, profile := admittedRun(t, domain.OneOff, func(p *domain.ExecutionProfile) {
				p.HarnessType = "claude-code"
				p.CleanupPolicy = "always"
				p.RetryAfterUsageLimit = !scenario.hook
				if scenario.hook {
					p.OnUsageLimitCommand = "./take-over.sh"
				}
			})
			// These runtime fields are injected by the service, not stored on profiles.
			profile.APICreditsVendor = "anthropic"
			profile.APICreditsKey = "synthetic-api-key"
			workspaces := &hookWorkspaces{fakeWorkspaces: fakeWorkspaces{workspace: domain.Workspace{Directory: t.TempDir()}}}
			executor := execution.Executor{
				Store: db, Workspaces: workspaces,
				Harness:         harness.Adapter{Runner: apiRateLimitedRunner{exitCode: scenario.exitCode}},
				OutputDirectory: t.TempDir(), Now: steppedClock(run.StartedAt),
			}
			if scenario.alternateAdapter {
				result := limitedResult()
				result.Failure = "API request was rate-limited."
				executor.Harness = &fakeHarness{result: result}
			}
			if err := executor.Execute(t.Context(), run, task, profile); err != nil {
				t.Fatal(err)
			}
			stored, err := db.GetRun(t.Context(), run.ID)
			if err != nil {
				t.Fatal(err)
			}
			if stored.State != domain.RunFailed || stored.Outcome == "usage_limited" || stored.Outcome == "waiting_for_capacity" || !strings.Contains(stored.Error, "rate-limited") {
				t.Fatalf("run = %#v", stored)
			}
			storedTask, err := db.GetTask(t.Context(), task.ID)
			if err != nil {
				t.Fatal(err)
			}
			if storedTask.State != domain.Failed || storedTask.ContinuationRunID != "" || storedTask.RetryNotBefore != nil || storedTask.UsageLimitRetries != 0 {
				t.Fatalf("task = %#v", storedTask)
			}
			until, stopped, err := db.TaskAccountHold(t.Context(), task.ID, run.ProviderAccountID)
			if err != nil || !until.IsZero() || !stopped.IsZero() {
				t.Fatalf("unexpected capacity hold: until=%v stopped=%v err=%v", until, stopped, err)
			}
			if workspaces.hookRequest != nil || !workspaces.finalized || !workspaces.cleaned || workspaces.finalizeOut != "failed" {
				t.Fatalf("ordinary failure lifecycle: hook=%v finalize=%q cleaned=%v", workspaces.hookRequest, workspaces.finalizeOut, workspaces.cleaned)
			}
			events, err := db.ListRunEvents(t.Context(), run.ID, 100)
			if err != nil {
				t.Fatal(err)
			}
			for _, event := range events {
				if strings.HasPrefix(event.Type, "usage_limit.") {
					t.Errorf("unexpected subscription quota event %s", event.Type)
				}
			}
		})
	}
}

type apiRateLimitedRunner struct{ exitCode int }

func (r apiRateLimitedRunner) Run(_ context.Context, command redprocess.Command) (int, error) {
	_, err := io.WriteString(command.Stdout, `{"type":"result","subtype":"error_during_execution","is_error":true,"result":"API Error: 429 This request would exceed your account's rate limit."}`)
	return r.exitCode, err
}
