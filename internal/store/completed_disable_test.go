package store_test

import (
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
)

// A one-off task never runs again after it succeeds. Disabling and enabling it
// must not put it back in the queue.
func TestDisableThenEnableDoesNotRequeueASucceededOneOff(t *testing.T) {
	t.Parallel()
	db := openTaskDB(t)
	now := time.Date(2026, 7, 16, 18, 0, 0, 0, time.UTC)
	if err := db.CreateProfile(t.Context(), domain.ExecutionProfile{
		ID: "p", ProviderAccountID: "codex-main", HarnessType: "codex-cli", WorkspaceProvider: "devx",
	}, now); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateTask(t.Context(), domain.Task{ID: "t", Name: "T", Prompt: "p", ExecutionProfileID: "p", Type: domain.OneOff}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AdmitTask(t.Context(), "r1", "t", "codex-main", "", now); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteRun(t.Context(), "r1", domain.RunCompletion{State: domain.RunCompleted}, now); err != nil {
		t.Fatal(err)
	}
	control := func(action string, enabled bool, state domain.TaskState) {
		t.Helper()
		if err := db.SetTaskControl(t.Context(), "t", action, now); err != nil {
			t.Fatal(err)
		}
		task, err := db.GetTask(t.Context(), "t")
		if err != nil {
			t.Fatal(err)
		}
		if task.Enabled != enabled || task.State != state {
			t.Fatalf("after %s: enabled=%v state=%s, want enabled=%v state=%s", action, task.Enabled, task.State, enabled, state)
		}
	}
	control("disable", false, domain.Completed)
	control("enable", true, domain.Completed)
	candidates, err := db.DispatchCandidates(t.Context(), "codex-main")
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 0 {
		t.Fatalf("succeeded one-off is a dispatch candidate again: %#v", candidates)
	}

	// Made recurring, the job can still be brought back to the queue.
	task, err := db.GetTask(t.Context(), "t")
	if err != nil {
		t.Fatal(err)
	}
	task.Type = domain.Recurring
	if err := db.UpdateTask(t.Context(), task, now); err != nil {
		t.Fatal(err)
	}
	control("disable", false, domain.Disabled)
	control("enable", true, domain.Queued)
}

// Disabling a succeeded one-off keeps it completed, so the job may be made
// recurring while disabled. Enabling it must then queue it: a recurring task
// that is left completed never runs.
func TestEnableQueuesACompletedJobMadeRecurringWhileDisabled(t *testing.T) {
	t.Parallel()
	db := openTaskDB(t)
	now := time.Date(2026, 7, 16, 18, 0, 0, 0, time.UTC)
	if err := db.CreateProfile(t.Context(), domain.ExecutionProfile{
		ID: "p", ProviderAccountID: "codex-main", HarnessType: "codex-cli", WorkspaceProvider: "devx",
	}, now); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateTask(t.Context(), domain.Task{ID: "t", Name: "T", Prompt: "p", ExecutionProfileID: "p", Type: domain.OneOff}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AdmitTask(t.Context(), "r1", "t", "codex-main", "", now); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteRun(t.Context(), "r1", domain.RunCompletion{State: domain.RunCompleted}, now); err != nil {
		t.Fatal(err)
	}
	if err := db.SetTaskControl(t.Context(), "t", "disable", now); err != nil {
		t.Fatal(err)
	}
	task, err := db.GetTask(t.Context(), "t")
	if err != nil {
		t.Fatal(err)
	}
	task.Type = domain.Recurring
	if err := db.UpdateTask(t.Context(), task, now); err != nil {
		t.Fatal(err)
	}
	if err := db.SetTaskControl(t.Context(), "t", "enable", now); err != nil {
		t.Fatal(err)
	}
	task, err = db.GetTask(t.Context(), "t")
	if err != nil {
		t.Fatal(err)
	}
	if !task.Enabled || task.State != domain.Queued {
		t.Fatalf("after enable: enabled=%v state=%s, want enabled=true state=queued", task.Enabled, task.State)
	}
	candidates, err := db.DispatchCandidates(t.Context(), "codex-main")
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 1 {
		t.Fatalf("enabled recurring job is not a dispatch candidate: %#v", candidates)
	}
}

// Editing a succeeded one-off into a recurring job must queue it. It is already
// enabled, so nothing else would: a recurring task left completed never runs. A
// disabled one stays completed until enable queues it, so that changing the
// type back still cannot run a succeeded one-off again.
func TestMakingACompletedJobRecurringQueuesItOnlyWhenEnabled(t *testing.T) {
	t.Parallel()
	for _, enabled := range []bool{true, false} {
		db := openTaskDB(t)
		now := time.Date(2026, 7, 16, 18, 0, 0, 0, time.UTC)
		if err := db.CreateProfile(t.Context(), domain.ExecutionProfile{
			ID: "p", ProviderAccountID: "codex-main", HarnessType: "codex-cli", WorkspaceProvider: "devx",
		}, now); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateTask(t.Context(), domain.Task{ID: "t", Name: "T", Prompt: "p", ExecutionProfileID: "p", Type: domain.OneOff}, now); err != nil {
			t.Fatal(err)
		}
		if _, err := db.AdmitTask(t.Context(), "r1", "t", "codex-main", "", now); err != nil {
			t.Fatal(err)
		}
		if err := db.CompleteRun(t.Context(), "r1", domain.RunCompletion{State: domain.RunCompleted}, now); err != nil {
			t.Fatal(err)
		}
		if !enabled {
			if err := db.SetTaskControl(t.Context(), "t", "disable", now); err != nil {
				t.Fatal(err)
			}
		}
		task, err := db.GetTask(t.Context(), "t")
		if err != nil {
			t.Fatal(err)
		}
		task.Type = domain.Recurring
		if err := db.UpdateTask(t.Context(), task, now); err != nil {
			t.Fatal(err)
		}
		task, err = db.GetTask(t.Context(), "t")
		if err != nil {
			t.Fatal(err)
		}
		want, wantCandidates := domain.Completed, 0
		if enabled {
			want, wantCandidates = domain.Queued, 1
		}
		candidates, err := db.DispatchCandidates(t.Context(), "codex-main")
		if err != nil {
			t.Fatal(err)
		}
		if task.State != want || task.Enabled != enabled || len(candidates) != wantCandidates {
			t.Errorf("enabled=%t: state=%s enabled=%t candidates=%d, want state=%s candidates=%d",
				enabled, task.State, task.Enabled, len(candidates), want, wantCandidates)
		}
	}
}
