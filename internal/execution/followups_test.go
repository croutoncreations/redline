package execution_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/execution"
	"github.com/croutoncreations/redline/internal/harness"
	"github.com/croutoncreations/redline/internal/store"
)

// writingHarness writes a proposals file where the run was told to, as an
// agent would.
type writingHarness struct {
	body   string
	result harness.Result
}

func (h writingHarness) Run(_ context.Context, request harness.Request) (harness.Result, error) {
	if err := os.WriteFile(harness.FollowupsFilePath(request.OutputDirectory, request.RunID), []byte(h.body), 0o600); err != nil {
		return harness.Result{}, err
	}
	return h.result, nil
}

func TestFinishedRunsProposalsBecomeFollowupsAndNotifyOnce(t *testing.T) {
	db, run, task, profile := admittedRepoRun(t)
	notifier := &fakeNotifier{}
	executor := execution.Executor{
		Store: db, Workspaces: &fakeWorkspaces{workspace: domain.Workspace{Directory: t.TempDir()}},
		Harness: writingHarness{body: `{"version":1,"report_url":"https://example.com/r","followups":[
 {"id":"fix-a","title":"Fix A","finding":{"summary":"A is broken."},"severity":"high","repository":"/repos/redline","prompt":"Fix A."},
 {"id":"fix-b","title":"Fix B","finding":{"summary":"B is slow."},"severity":"low","repository":"/repos/redline","prompt":"Fix B."},
 {"id":"Nope","title":"x","finding":{"summary":"s"},"severity":"low","repository":"/repos/redline","prompt":"p"}]}`},
		Notifier: notifier, OutputDirectory: t.TempDir(), Now: steppedClock(run.StartedAt),
		Followups: execution.FollowupIntake{Store: db},
	}
	if err := executor.Execute(context.Background(), run, task, profile); err != nil {
		t.Fatal(err)
	}
	items, err := db.ListFollowups(context.Background(), store.FollowupFilter{RunID: run.ID})
	if err != nil || len(items) != 2 {
		t.Fatalf("follow-ups = %+v err=%v", items, err)
	}
	if items[0].ReportURL != "https://example.com/r" {
		t.Fatalf("report link = %q", items[0].ReportURL)
	}
	var proposed []domain.NotificationEvent
	for _, event := range notifier.events {
		if event.Type == domain.EventFollowupProposed {
			proposed = append(proposed, event)
		}
	}
	if len(proposed) != 1 {
		t.Fatalf("followup.proposed events = %d", len(proposed))
	}
	event := proposed[0]
	if event.Title != "2 new follow-ups" || event.Message != "Onboarding audit: 1 important. Fix A" {
		t.Fatalf("title=%q message=%q", event.Title, event.Message)
	}
	if event.Data["count"] != "2" || event.Data["high"] != "1" || event.Data["push"] != "true" ||
		!strings.Contains(event.Data["titles"], "Fix A") || event.Data["followup_id"] != "" {
		t.Fatalf("event data = %+v", event.Data)
	}
	events, _ := db.ListRunEvents(context.Background(), run.ID, 100)
	found := false
	for _, e := range events {
		if e.Type == domain.RunEventFollowupsProposed && strings.Contains(string(e.Payload), "lowercase letters") {
			found = true
		}
	}
	if !found {
		t.Fatalf("rejected item should be recorded on the run: %+v", events)
	}
}

func TestRunsWithoutAProposalsFileProposeNothing(t *testing.T) {
	db, run, task, profile := admittedRun(t, domain.OneOff)
	notifier := &fakeNotifier{}
	executor := execution.Executor{
		Store: db, Workspaces: &fakeWorkspaces{workspace: domain.Workspace{Directory: t.TempDir()}},
		Harness: &fakeHarness{result: harness.Result{}}, Notifier: notifier,
		OutputDirectory: t.TempDir(), Now: steppedClock(run.StartedAt),
		Followups: execution.FollowupIntake{Store: db},
	}
	if err := executor.Execute(context.Background(), run, task, profile); err != nil {
		t.Fatal(err)
	}
	for _, event := range notifier.events {
		if event.Type == domain.EventFollowupProposed {
			t.Fatal("no file should mean no follow-up notification")
		}
	}
}

func TestSingleProposalNotificationCarriesItsIDForTheQueueAction(t *testing.T) {
	db, run, task, profile := admittedRepoRun(t)
	notifier := &fakeNotifier{}
	executor := execution.Executor{
		Store: db, Workspaces: &fakeWorkspaces{workspace: domain.Workspace{Directory: t.TempDir()}},
		Harness: writingHarness{body: `{"version":1,"followups":[
 {"id":"fix-a","title":"Fix A","finding":{"summary":"A is broken."},"severity":"critical","repository":"/repos/redline","prompt":"Fix A."}]}`},
		Notifier: notifier, OutputDirectory: t.TempDir(), Now: steppedClock(run.StartedAt),
		Followups: execution.FollowupIntake{Store: db},
	}
	if err := executor.Execute(context.Background(), run, task, profile); err != nil {
		t.Fatal(err)
	}
	items, _ := db.ListFollowups(context.Background(), store.FollowupFilter{RunID: run.ID})
	for _, event := range notifier.events {
		if event.Type == domain.EventFollowupProposed && event.Data["followup_id"] != items[0].ID {
			t.Fatalf("single high item should carry its id: %+v", event.Data)
		}
	}
}

func admittedRepoRun(t *testing.T) (*store.DB, domain.Run, domain.Task, domain.ExecutionProfile) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	now := time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC)
	profile := domain.ExecutionProfile{ID: "profile", ProviderAccountID: "claude-katie",
		HarnessType: "claude-code", WorkspaceProvider: "git-worktree", Repository: "/repos/redline"}
	task := domain.Task{ID: "audit", Name: "Onboarding audit", Prompt: "audit", Priority: 50,
		ExecutionProfileID: profile.ID, Type: domain.Recurring}
	if err := db.CreateProfile(context.Background(), profile, now); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateTask(context.Background(), task, now); err != nil {
		t.Fatal(err)
	}
	run, err := db.AdmitTask(context.Background(), "run-audit", task.ID, profile.ProviderAccountID, "", now)
	if err != nil {
		t.Fatal(err)
	}
	return db, run, task, profile
}

func TestAFindingSeenAgainIsRefreshedQuietly(t *testing.T) {
	db, run, task, profile := admittedRepoRun(t)
	body := `{"version":1,"followups":[{"id":"fix-a","title":"Fix A","finding":{"summary":"A is broken."},"severity":"high","prompt":"Fix A."}]}`
	notifier := &fakeNotifier{}
	executor := execution.Executor{
		Store: db, Workspaces: &fakeWorkspaces{workspace: domain.Workspace{Directory: t.TempDir()}},
		Harness: writingHarness{body: body}, Notifier: notifier, OutputDirectory: t.TempDir(), Now: steppedClock(run.StartedAt),
		Followups: execution.FollowupIntake{Store: db},
	}
	if err := executor.Execute(context.Background(), run, task, profile); err != nil {
		t.Fatal(err)
	}
	second, err := db.AdmitTask(context.Background(), "run-audit-2", task.ID, profile.ProviderAccountID, "", run.StartedAt.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	executor.Now = steppedClock(second.StartedAt)
	if err := executor.Execute(context.Background(), second, task, profile); err != nil {
		t.Fatal(err)
	}
	var proposed []domain.NotificationEvent
	for _, event := range notifier.events {
		if event.Type == domain.EventFollowupProposed {
			proposed = append(proposed, event)
		}
	}
	if len(proposed) != 2 {
		t.Fatalf("events = %d", len(proposed))
	}
	again := proposed[1]
	if again.Data["push"] != "false" || again.Data["count"] != "0" || again.Data["seen_again"] != "1" || again.Data["followup_id"] != "" {
		t.Fatalf("seen-again event = %+v", again.Data)
	}
}

func TestRequireReviewTakesTheOneTapQueueOffTheNotification(t *testing.T) {
	db, run, task, profile := admittedRepoRun(t)
	if err := db.SaveFollowupSettings(context.Background(), []byte(`{"default_target":"any","ttl_days":30,"push":"high","require_review":true}`), run.StartedAt); err != nil {
		t.Fatal(err)
	}
	notifier := &fakeNotifier{}
	executor := execution.Executor{
		Store: db, Workspaces: &fakeWorkspaces{workspace: domain.Workspace{Directory: t.TempDir()}},
		Harness:  writingHarness{body: `{"version":1,"followups":[{"id":"fix-a","title":"Fix A","finding":{"summary":"s"},"severity":"critical","prompt":"p"}]}`},
		Notifier: notifier, OutputDirectory: t.TempDir(), Now: steppedClock(run.StartedAt),
		Followups: execution.FollowupIntake{Store: db},
	}
	if err := executor.Execute(context.Background(), run, task, profile); err != nil {
		t.Fatal(err)
	}
	for _, event := range notifier.events {
		if event.Type == domain.EventFollowupProposed && (event.Data["followup_id"] != "" || event.Data["push"] != "true") {
			t.Fatalf("data = %+v", event.Data)
		}
	}
}

func TestAllowanceStopRetainsFollowupsBeforeContinuation(t *testing.T) {
	for _, retry := range []bool{true, false} {
		t.Run(map[bool]string{true: "automatic continuation", false: "manual recovery"}[retry], func(t *testing.T) {
			db, run, task, profile := admittedRun(t, domain.OneOff, func(p *domain.ExecutionProfile) {
				p.RetryAfterUsageLimit = retry
				p.Repository = "/repos/redline"
			})
			workspaces := &hookWorkspaces{fakeWorkspaces: fakeWorkspaces{workspace: domain.Workspace{Directory: t.TempDir()}}}
			notifier := &fakeNotifier{}
			executor := execution.Executor{
				Store: db, Workspaces: workspaces,
				Harness:  writingHarness{body: `{"version":1,"followups":[{"id":"unfinished-research","title":"Investigate retry timing","finding":{"summary":"The timeout behavior needs verification."},"severity":"medium","prompt":"Investigate and report the timeout behavior."}]}`, result: limitedResult()},
				Notifier: notifier, OutputDirectory: t.TempDir(), Now: steppedClock(run.StartedAt),
				Followups: execution.FollowupIntake{Store: db},
			}
			if err := executor.Execute(t.Context(), run, task, profile); err != nil {
				t.Fatal(err)
			}
			items, err := db.ListFollowups(t.Context(), store.FollowupFilter{RunID: run.ID})
			if err != nil || len(items) != 1 || items[0].State != domain.FollowupProposed {
				t.Fatalf("allowance stop lost proposal: %+v, %v", items, err)
			}
			stored, err := db.GetTask(t.Context(), task.ID)
			if err != nil {
				t.Fatal(err)
			}
			if retry && (stored.State != domain.Queued || stored.Continuation == nil) {
				t.Fatalf("proposal intake prevented continuation: %+v", stored)
			}
			count := 0
			for _, event := range notifier.events {
				if event.Type == domain.EventFollowupProposed {
					count++
				}
			}
			if count != 1 {
				t.Fatalf("proposal notifications=%d, want one", count)
			}
			if workspaces.cleaned || workspaces.finalized {
				t.Fatal("partial workspace finalized or cleaned")
			}
		})
	}
}

func TestFollowupProvenanceUsesTheActualExecutionRoute(t *testing.T) {
	db, initial, task, primary := admittedRepoRun(t)
	if err := db.CompleteRun(t.Context(), initial.ID, domain.RunCompletion{State: domain.RunCompleted}, initial.StartedAt.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	alternative := primary
	alternative.ID, alternative.ProviderAccountID, alternative.HarnessType = "codex-alternative", "codex-main", "codex-cli"
	if err := db.CreateProfile(t.Context(), alternative, initial.StartedAt); err != nil {
		t.Fatal(err)
	}
	task.FallbackExecutionProfileIDs = []string{alternative.ID}
	if err := db.UpdateTask(t.Context(), task, initial.StartedAt); err != nil {
		t.Fatal(err)
	}
	run, err := db.AdmitTaskWithLimits(t.Context(), "run-alternative", task.ID, alternative.ProviderAccountID, "", nil, store.AdmissionLimits{ExecutionProfileID: alternative.ID}, initial.StartedAt.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	executor := execution.Executor{
		Store: db, Workspaces: &fakeWorkspaces{workspace: domain.Workspace{Directory: t.TempDir()}},
		Harness:         writingHarness{body: `{"version":1,"followups":[{"id":"route-finding","title":"A finding","finding":{"summary":"Observed during the alternate attempt."},"severity":"low","prompt":"Verify the finding."}]}`},
		OutputDirectory: t.TempDir(), Now: steppedClock(run.StartedAt), Followups: execution.FollowupIntake{Store: db},
	}
	if err := executor.Execute(t.Context(), run, task, alternative); err != nil {
		t.Fatal(err)
	}
	items, err := db.ListFollowups(t.Context(), store.FollowupFilter{RunID: run.ID})
	if err != nil || len(items) != 1 {
		t.Fatalf("items=%+v, err=%v", items, err)
	}
	if items[0].SourceProfile != alternative.ID || items[0].SourceAccount != alternative.ProviderAccountID || items[0].Repository != alternative.Repository {
		t.Fatalf("follow-up inherited logical primary rather than actual route: %+v", items[0])
	}
}

func TestDiscoveryRejectsCrossRepositoryProposalsAndExplainsFailure(t *testing.T) {
	db, run, task, profile := admittedRepoRun(t)
	task.SuggestionSchedule = "once"
	other := profile
	other.ID = "other"
	other.Repository = "/repos/other"
	if err := db.CreateProfile(t.Context(), other, run.StartedAt); err != nil {
		t.Fatal(err)
	}
	executor := execution.Executor{Store: db, Workspaces: &fakeWorkspaces{workspace: domain.Workspace{Directory: t.TempDir()}},
		Harness:         writingHarness{body: `{"version":1,"followups":[{"id":"outside","title":"Outside","finding":{"summary":"Outside scope"},"severity":"low","repository":"/repos/other","prompt":"Change another repository"}]}`},
		OutputDirectory: t.TempDir(), Now: steppedClock(run.StartedAt), Followups: execution.FollowupIntake{Store: db}}
	if err := executor.Execute(t.Context(), run, task, profile); err != nil {
		t.Fatal(err)
	}
	items, err := db.ListFollowups(t.Context(), store.FollowupFilter{RunID: run.ID})
	if err != nil || len(items) != 0 {
		t.Fatalf("crossrepo import: %v %v", items, err)
	}
	finished, err := db.GetRun(t.Context(), run.ID)
	if err != nil || !strings.Contains(finished.Summary, "Suggestions were not imported") || len(finished.Warnings) == 0 {
		t.Fatalf("missing intake warning: %+v %v", finished, err)
	}
}
