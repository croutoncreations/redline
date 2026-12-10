package store_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store"
)

func routingFixture(t *testing.T) (*store.DB, domain.Task, domain.ExecutionProfile, domain.ExecutionProfile, time.Time) {
	t.Helper()
	db := openTaskDB(t)
	now := time.Date(2026, 12, 10, 1, 0, 0, 0, time.UTC)
	a := domain.ExecutionProfile{ID: "a", ProviderAccountID: "account-a", HarnessType: "codex-cli", WorkspaceProvider: "git-worktree", Repository: t.TempDir(), RetryAfterUsageLimit: true}
	b := a
	b.ID = "b"
	b.ProviderAccountID = "account-b"
	b.HarnessType = "claude-code"
	for _, p := range []domain.ExecutionProfile{a, b} {
		if err := db.CreateProfile(t.Context(), p, now); err != nil {
			t.Fatal(err)
		}
	}
	task := domain.Task{ID: "job", Name: "Job", Prompt: "Do work", Type: domain.OneOff, ExecutionProfileID: a.ID, FallbackExecutionProfileIDs: []string{b.ID}}
	if err := db.CreateTask(t.Context(), task, now); err != nil {
		t.Fatal(err)
	}
	return db, task, a, b, now
}

func TestExplicitRoutesAreEligibleFromFirstDispatchAndClaimExactlyOnce(t *testing.T) {
	db, task, a, b, now := routingFixture(t)
	for _, p := range []domain.ExecutionProfile{a, b} {
		tasks, err := db.DispatchCandidates(t.Context(), p.ProviderAccountID)
		if err != nil || len(tasks) != 1 || tasks[0].ID != task.ID {
			t.Fatalf("%s: tasks=%v err=%v", p.ID, tasks, err)
		}
	}
	if err := db.DeleteProfile(t.Context(), b.ID); err == nil {
		t.Fatal("deleted referenced fallback")
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	runs := make(chan domain.Run, 2)
	for _, p := range []domain.ExecutionProfile{a, b} {
		wg.Add(1)
		go func(p domain.ExecutionProfile) {
			defer wg.Done()
			r, err := db.AdmitTaskWithLimits(context.Background(), "run-"+p.ID, task.ID, p.ProviderAccountID, "revision", nil, store.AdmissionLimits{Provider: 1, ExecutionProfileID: p.ID}, now)
			results <- err
			if err == nil {
				runs <- r
			}
		}(p)
	}
	wg.Wait()
	close(results)
	close(runs)
	success := 0
	for err := range results {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatalf("admitted %d attempts", success)
	}
	for run := range runs {
		if run.ExecutionProfileID == "" {
			t.Fatal("actual profile not recorded")
		}
		saved, err := db.GetRun(t.Context(), run.ID)
		if err != nil || saved.ExecutionProfileID != run.ExecutionProfileID {
			t.Fatalf("saved=%+v err=%v", saved, err)
		}
	}
}

func TestRoutingValidationAndProfileEditsAreAtomic(t *testing.T) {
	db, task, _, b, now := routingFixture(t)
	for _, ids := range [][]string{{"missing"}, {"a"}, {"b", "b"}} {
		bad := task
		bad.FallbackExecutionProfileIDs = ids
		if err := db.UpdateTask(t.Context(), bad, now); err == nil {
			t.Fatalf("accepted %v", ids)
		}
	}
	b.FinalizeCommand = "publish"
	if err := db.UpdateProfile(t.Context(), b); err == nil {
		t.Fatal("incompatible profile edit accepted")
	}
	saved, err := db.GetProfile(t.Context(), b.ID)
	if err != nil || saved.FinalizeCommand != "" {
		t.Fatalf("edit wasn't rolled back: %+v %v", saved, err)
	}
}

func TestContinuationHoldsExhaustedAccountButAllowsFreshFallback(t *testing.T) {
	db, task, a, b, now := routingFixture(t)
	run, err := db.AdmitTask(t.Context(), "first", task.ID, a.ProviderAccountID, "rev", now)
	if err != nil {
		t.Fatal(err)
	}
	workspace := domain.Workspace{Directory: "/kept/worktree", Branch: "redline/first"}
	if err := db.MarkRunRunning(t.Context(), run.ID, workspace); err != nil {
		t.Fatal(err)
	}
	stop := now.Add(time.Minute)
	until := stop.Add(time.Hour)
	c := &domain.Continuation{OriginRunID: run.ID, RunID: run.ID, Workspace: workspace, Profile: a, StoppedAt: stop}
	if err := db.CompleteRun(t.Context(), run.ID, domain.RunCompletion{State: domain.RunFailed, Outcome: "waiting_for_capacity", RetryAt: &until, Continuation: c}, stop); err != nil {
		t.Fatal(err)
	}
	for i, tc := range []struct {
		p            domain.ExecutionProfile
		at, snapshot time.Time
	}{{a, stop.Add(time.Minute), stop.Add(time.Minute)}, {a, until.Add(time.Minute), now}, {b, stop.Add(time.Minute), now}} {
		if _, err := db.AdmitTaskWithLimits(t.Context(), fmt.Sprint("bad", i), task.ID, tc.p.ProviderAccountID, "rev", nil, store.AdmissionLimits{Provider: 1, ExecutionProfileID: tc.p.ID, SnapshotObservedAt: tc.snapshot}, tc.at); err == nil {
			t.Fatalf("accepted held/stale attempt %+v", tc)
		}
	}
	// The provider hold protects other queued jobs too.
	other := task
	other.ID = "other"
	other.FallbackExecutionProfileIDs = nil
	if err := db.CreateTask(t.Context(), other, stop); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AdmitTaskWithLimits(t.Context(), "other-run", other.ID, a.ProviderAccountID, "rev", nil, store.AdmissionLimits{Provider: 1, SnapshotObservedAt: stop.Add(time.Second)}, stop.Add(time.Minute)); err == nil {
		t.Fatal("another job spent exhausted account")
	}
	next, err := db.AdmitTaskWithLimits(t.Context(), "second", task.ID, b.ProviderAccountID, "rev", nil, store.AdmissionLimits{Provider: 1, ExecutionProfileID: b.ID, SnapshotObservedAt: stop.Add(time.Second)}, stop.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if next.ResumedFromRunID != run.ID || next.ExecutionProfileID != b.ID {
		t.Fatalf("lineage=%+v", next)
	}
	if err := db.CompleteRun(t.Context(), next.ID, domain.RunCompletion{State: domain.RunCompleted}, stop.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	done, err := db.GetTask(t.Context(), task.ID)
	if err != nil || done.Continuation != nil || done.State != domain.Completed {
		t.Fatalf("done=%+v err=%v", done, err)
	}
}

func TestAdmissionRejectsChangedProfileSnapshot(t *testing.T) {
	db, task, a, _, now := routingFixture(t)
	old := a
	a.Model = "changed-model"
	if err := db.UpdateProfile(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AdmitTaskWithLimits(t.Context(), "race", task.ID, a.ProviderAccountID, "", nil, store.AdmissionLimits{Provider: 1, ExecutionProfileID: a.ID, ProfileSnapshot: &old}, now); err == nil {
		t.Fatal("admitted using stale evaluated model")
	}
}

func TestContinuationRecoveryCannotBeRequestedByOutcomeTextAlone(t *testing.T) {
	db, task, a, b, now := routingFixture(t)
	first, err := db.AdmitTask(t.Context(), "first", task.ID, a.ProviderAccountID, "rev", now)
	if err != nil {
		t.Fatal(err)
	}
	stop := now.Add(time.Minute)
	until := stop.Add(time.Hour)
	continuation := &domain.Continuation{OriginRunID: first.ID, RunID: first.ID, Profile: a, StoppedAt: stop, Workspace: domain.Workspace{Directory: "/preserved", Branch: "branch"}}
	if err := db.CompleteRun(t.Context(), first.ID, domain.RunCompletion{State: domain.RunFailed, RetryAt: &until, Continuation: continuation}, stop); err != nil {
		t.Fatal(err)
	}
	admit := func(id string) domain.Run {
		t.Helper()
		r, err := db.AdmitTaskWithLimits(t.Context(), id, task.ID, b.ProviderAccountID, "rev", nil, store.AdmissionLimits{Provider: 1, ExecutionProfileID: b.ID, SnapshotObservedAt: stop.Add(time.Minute)}, stop.Add(time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	next := admit("second")
	if err := db.CompleteRun(t.Context(), next.ID, domain.RunCompletion{State: domain.RunFailed, Outcome: "continuation_unavailable"}, stop.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	kept, err := db.GetTask(t.Context(), task.ID)
	if err != nil || kept.Continuation == nil {
		t.Fatal("outcome text cleared protected continuation")
	}
	if err := db.SetTaskControl(t.Context(), task.ID, "retry", stop.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	recovery := admit("third")
	if err := db.CompleteRun(t.Context(), recovery.ID, domain.RunCompletion{State: domain.RunCompleted, ClearContinuation: true}, stop.Add(time.Minute)); err == nil {
		t.Fatal("accepted recovery with successful completion")
	}
	if err := db.CompleteRun(t.Context(), recovery.ID, domain.RunCompletion{State: domain.RunFailed, Outcome: "continuation_unavailable", ClearContinuation: true}, stop.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	cleared, err := db.GetTask(t.Context(), task.ID)
	if err != nil || cleared.Continuation != nil || cleared.State != domain.Failed {
		t.Fatalf("recovery=%+v %v", cleared, err)
	}
}
