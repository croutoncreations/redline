package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store"
)

func usageLimitedTask(t *testing.T) (*store.DB, domain.Task, domain.Run, time.Time) {
	t.Helper()
	db := openTaskDB(t)
	now := time.Date(2026, 7, 16, 18, 0, 0, 0, time.UTC)
	profile := domain.ExecutionProfile{ID: "profile", ProviderAccountID: "claude-main", HarnessType: "claude-code", WorkspaceProvider: "git-worktree"}
	if err := db.CreateProfile(t.Context(), profile, now); err != nil {
		t.Fatal(err)
	}
	task := domain.Task{ID: "task", Name: "Task", Prompt: "work", Priority: 50, ExecutionProfileID: profile.ID, Type: domain.OneOff}
	if err := db.CreateTask(t.Context(), task, now); err != nil {
		t.Fatal(err)
	}
	run, err := db.AdmitTask(t.Context(), "run-1", task.ID, profile.ProviderAccountID, "abc", now)
	if err != nil {
		t.Fatal(err)
	}
	after := now.Add(3 * time.Hour)
	if err := db.CompleteRun(t.Context(), run.ID, domain.RunCompletion{
		State: domain.RunFailed, ExitCode: 1, Outcome: domain.RunOutcomeUsageLimited,
		ExternalSessionID: "sess-1", FinalizeState: "deferred",
		Resume: &domain.ResumePlan{After: after, KeepWorkspace: true},
	}, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	stored, err := db.GetTask(t.Context(), task.ID)
	if err != nil {
		t.Fatal(err)
	}
	return db, stored, run, after
}

func TestUsageLimitedCompletionKeepsTaskQueuedWithResumePlan(t *testing.T) {
	db, task, run, after := usageLimitedTask(t)
	if task.State != domain.Queued || task.RetryNotBefore == nil || !task.RetryNotBefore.Equal(after) ||
		task.ResumeRunID != run.ID || task.UsageLimitRetries != 1 {
		t.Fatalf("task = %#v", task)
	}
	storedRun, err := db.GetRun(t.Context(), run.ID)
	if err != nil || storedRun.External.SessionID != "sess-1" || storedRun.Outcome != domain.RunOutcomeUsageLimited {
		t.Fatalf("run = %#v err=%v", storedRun, err)
	}
	candidates, err := db.DispatchCandidates(t.Context(), "claude-main")
	if err != nil || len(candidates) != 1 || candidates[0].ID != task.ID {
		t.Fatalf("candidates = %#v err=%v", candidates, err)
	}
}

func TestResumeOnlyAllowedForFailedRuns(t *testing.T) {
	db := openTaskDB(t)
	now := time.Date(2026, 7, 16, 18, 0, 0, 0, time.UTC)
	profile := domain.ExecutionProfile{ID: "profile", ProviderAccountID: "claude-main", HarnessType: "claude-code", WorkspaceProvider: "devx"}
	if err := db.CreateProfile(t.Context(), profile, now); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateTask(t.Context(), domain.Task{ID: "task", Name: "Task", Prompt: "p", ExecutionProfileID: profile.ID, Type: domain.OneOff}, now); err != nil {
		t.Fatal(err)
	}
	run, err := db.AdmitTask(t.Context(), "run", "task", "claude-main", "", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteRun(t.Context(), run.ID, domain.RunCompletion{
		State: domain.RunCompleted, Resume: &domain.ResumePlan{After: now},
	}, now); err == nil {
		t.Fatal("completed run scheduled a resume")
	}
}

func TestEditingPromptOrProfileMarksResumeFresh(t *testing.T) {
	for name, edit := range map[string]func(*domain.Task){
		"prompt":      func(task *domain.Task) { task.Prompt = "different work" },
		"prompt file": func(task *domain.Task) { task.Prompt = ""; task.PromptFile = "TASK.md" },
	} {
		t.Run(name, func(t *testing.T) {
			db, task, run, after := usageLimitedTask(t)
			edit(&task)
			if err := db.UpdateTask(t.Context(), task, after); err != nil {
				t.Fatal(err)
			}
			stored, _ := db.GetTask(t.Context(), task.ID)
			// The kept run stays linked so the next run can clean it up.
			if stored.ResumeFresh != domain.ResumeFreshPrompt || stored.ResumeRunID != run.ID || stored.RetryNotBefore == nil || stored.State != domain.Queued {
				t.Fatalf("task = %#v", stored)
			}
		})
	}
	t.Run("priority only", func(t *testing.T) {
		db, task, run, after := usageLimitedTask(t)
		task.Priority = 90
		if err := db.UpdateTask(t.Context(), task, after); err != nil {
			t.Fatal(err)
		}
		stored, _ := db.GetTask(t.Context(), task.ID)
		if stored.ResumeFresh != "" || stored.ResumeRunID != run.ID {
			t.Fatalf("task = %#v", stored)
		}
	})
	t.Run("profile edited in place", func(t *testing.T) {
		db, task, _, _ := usageLimitedTask(t)
		profile, err := db.GetProfile(t.Context(), task.ExecutionProfileID)
		if err != nil {
			t.Fatal(err)
		}
		profile.PrepareCommand = "make setup"
		if err := db.UpdateProfile(t.Context(), profile); err != nil {
			t.Fatal(err)
		}
		// A later prompt edit must not downgrade the profile reason.
		task.Prompt = "other"
		if err := db.UpdateTask(t.Context(), task, time.Now()); err != nil {
			t.Fatal(err)
		}
		stored, _ := db.GetTask(t.Context(), task.ID)
		if stored.ResumeFresh != domain.ResumeFreshProfile {
			t.Fatalf("task = %#v", stored)
		}
	})
}

func TestNextRunCompletionReleasesKeptWorkspace(t *testing.T) {
	db, task, kept, after := usageLimitedTask(t)
	next, err := db.AdmitTask(t.Context(), "run-2", task.ID, "claude-main", "abc", after)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteRun(t.Context(), next.ID, domain.RunCompletion{ContinuedRunID: kept.ID, State: domain.RunCompleted, FinalizeState: "completed"}, after.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	storedKept, _ := db.GetRun(t.Context(), kept.ID)
	if storedKept.FinalizeState != domain.FinalizeContinued {
		t.Fatalf("kept run = %#v", storedKept)
	}
}

func TestDisablingWaitingTaskPreservesKeptWorkspace(t *testing.T) {
	db, task, kept, after := usageLimitedTask(t)
	if err := db.SetTaskControl(t.Context(), task.ID, "disable", after); err != nil {
		t.Fatal(err)
	}
	stored, _ := db.GetTask(t.Context(), task.ID)
	storedKept, _ := db.GetRun(t.Context(), kept.ID)
	if stored.State != domain.Disabled || stored.ResumeRunID != "" || stored.RetryNotBefore != nil {
		t.Fatalf("task = %#v", stored)
	}
	if storedKept.FinalizeState != domain.FinalizePreserved || storedKept.FinalizeError == "" {
		t.Fatalf("kept run = %#v", storedKept)
	}
}

func TestServiceRestartRecoveryClearsResumePlan(t *testing.T) {
	db, task, kept, after := usageLimitedTask(t)
	if _, err := db.AdmitTask(t.Context(), "run-2", task.ID, "claude-main", "abc", after); err != nil {
		t.Fatal(err)
	}
	if err := db.RecoverInterruptedRuns(t.Context(), after.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	stored, _ := db.GetTask(t.Context(), task.ID)
	if stored.State != domain.Failed || stored.RetryNotBefore != nil || stored.ResumeRunID != "" || stored.UsageLimitRetries != 0 {
		t.Fatalf("task = %#v", stored)
	}
	// The interrupted run may have been mid-way through the kept workspace.
	if storedKept, _ := db.GetRun(t.Context(), kept.ID); storedKept.FinalizeState != domain.FinalizePreserved {
		t.Fatalf("kept run = %#v", storedKept)
	}
	if err := db.SetTaskControl(t.Context(), task.ID, "retry", after.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	stored, _ = db.GetTask(t.Context(), task.ID)
	if stored.State != domain.Queued || stored.RetryNotBefore != nil {
		t.Fatalf("retried task = %#v", stored)
	}
}

func TestResumeAdmissionRejectsProfileEditAfterSelection(t *testing.T) {
	db, task, _, after := usageLimitedTask(t)
	p, err := db.GetProfile(t.Context(), task.ExecutionProfileID)
	if err != nil {
		t.Fatal(err)
	}
	p.BaseBranch = "different"
	if err := db.UpdateProfile(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	_, err = db.AdmitTaskWithLimits(t.Context(), "next", task.ID, "claude-main", "abc", nil, store.AdmissionLimits{SelectedTask: &task}, after)
	if !errors.Is(err, store.ErrConflict) {
		t.Fatalf("stale admission: %v", err)
	}
}

func TestResumeWithoutTakeoverPreservesKeptWorkspace(t *testing.T) {
	db, task, kept, after := usageLimitedTask(t)
	next, err := db.AdmitTask(t.Context(), "next", task.ID, "claude-main", "abc", after)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteRun(t.Context(), next.ID, domain.RunCompletion{State: domain.RunCompleted}, after.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	got, err := db.GetRun(t.Context(), kept.ID)
	if err != nil || got.FinalizeState != domain.FinalizePreserved {
		t.Fatalf("state %q err %v", got.FinalizeState, err)
	}
}

func TestSettleKeptWorkspaceRecordsOutcomeOnlyWhileDeferred(t *testing.T) {
	db, _, run, _ := usageLimitedTask(t)

	if err := db.SettleKeptWorkspace(t.Context(), run.ID, "removed", ""); err != nil {
		t.Fatal(err)
	}
	stored, err := db.GetRun(t.Context(), run.ID)
	if err != nil || stored.FinalizeState != "removed" || stored.FinalizeError != "" {
		t.Fatalf("settled run = %#v err=%v", stored, err)
	}

	// A workspace that is already settled must keep its recorded outcome: a
	// late or repeated settle cannot overwrite what really happened to it.
	if err := db.SettleKeptWorkspace(t.Context(), run.ID, "failed", "boom"); err != nil {
		t.Fatal(err)
	}
	stored, err = db.GetRun(t.Context(), run.ID)
	if err != nil || stored.FinalizeState != "removed" || stored.FinalizeError != "" {
		t.Fatalf("settled run was overwritten: %#v err=%v", stored, err)
	}

	// Settling an unknown run is a no-op, not an error or a stray write.
	if err := db.SettleKeptWorkspace(t.Context(), "missing-run", "removed", ""); err != nil {
		t.Fatalf("unknown run: %v", err)
	}
}

func TestSettleKeptWorkspaceRecordsFinalizeError(t *testing.T) {
	db, _, run, _ := usageLimitedTask(t)
	if err := db.SettleKeptWorkspace(t.Context(), run.ID, "failed", "remove worktree: busy"); err != nil {
		t.Fatal(err)
	}
	stored, err := db.GetRun(t.Context(), run.ID)
	if err != nil || stored.FinalizeState != "failed" || stored.FinalizeError != "remove worktree: busy" {
		t.Fatalf("run = %#v err=%v", stored, err)
	}
}

// Saving a profile without changing it (the dashboard sends every field on
// each save) must not abandon the workspaces its waiting jobs kept.
func TestUnchangedProfileSaveKeepsResume(t *testing.T) {
	for name, resave := range map[string]func(*domain.ExecutionProfile){
		"same values":                func(*domain.ExecutionProfile) {},
		"empty lists for none":       func(p *domain.ExecutionProfile) { p.HarnessArgs, p.WorkspaceArgs = []string{}, []string{} },
		"default for an unset model": func(p *domain.ExecutionProfile) { p.Model = "default" },
	} {
		t.Run(name, func(t *testing.T) {
			db, task, run, _ := usageLimitedTask(t)
			profile, err := db.GetProfile(t.Context(), task.ExecutionProfileID)
			if err != nil {
				t.Fatal(err)
			}
			resave(&profile)
			if err := db.UpdateProfile(t.Context(), profile); err != nil {
				t.Fatal(err)
			}
			stored, err := db.GetTask(t.Context(), task.ID)
			if err != nil {
				t.Fatal(err)
			}
			if stored.ResumeFresh != "" || stored.ResumeRunID != run.ID {
				t.Fatalf("resume_fresh = %q, resume_run_id = %q", stored.ResumeFresh, stored.ResumeRunID)
			}
		})
	}
}

// Every stored profile setting still counts as a change.
func TestEachProfileSettingChangeStartsAfresh(t *testing.T) {
	for name, change := range map[string]func(*domain.ExecutionProfile){
		"provider_account_id":     func(p *domain.ExecutionProfile) { p.ProviderAccountID = "other" },
		"agent_context_id":        func(p *domain.ExecutionProfile) { p.AgentContextID = "other" },
		"harness_type":            func(p *domain.ExecutionProfile) { p.HarnessType = "other" },
		"model":                   func(p *domain.ExecutionProfile) { p.Model = "other" },
		"budget_model_group":      func(p *domain.ExecutionProfile) { p.BudgetModelGroup = "other" },
		"harness_command":         func(p *domain.ExecutionProfile) { p.HarnessCommand = "other" },
		"harness_args":            func(p *domain.ExecutionProfile) { p.HarnessArgs = []string{"other"} },
		"workspace_provider":      func(p *domain.ExecutionProfile) { p.WorkspaceProvider = "other" },
		"workspace_args":          func(p *domain.ExecutionProfile) { p.WorkspaceArgs = []string{"other"} },
		"repository":              func(p *domain.ExecutionProfile) { p.Repository = "other" },
		"base_branch":             func(p *domain.ExecutionProfile) { p.BaseBranch = "other" },
		"require_clean":           func(p *domain.ExecutionProfile) { p.RequireClean = !p.RequireClean },
		"cleanup_policy":          func(p *domain.ExecutionProfile) { p.CleanupPolicy = "other" },
		"prepare_command":         func(p *domain.ExecutionProfile) { p.PrepareCommand = "other" },
		"finalize_command":        func(p *domain.ExecutionProfile) { p.FinalizeCommand = "other" },
		"on_usage_limit_command":  func(p *domain.ExecutionProfile) { p.OnUsageLimitCommand = "other" },
		"retry_after_usage_limit": func(p *domain.ExecutionProfile) { p.RetryAfterUsageLimit = !p.RetryAfterUsageLimit },
	} {
		t.Run(name, func(t *testing.T) {
			db, task, _, _ := usageLimitedTask(t)
			profile, err := db.GetProfile(t.Context(), task.ExecutionProfileID)
			if err != nil {
				t.Fatal(err)
			}
			change(&profile)
			if err := db.UpdateProfile(t.Context(), profile); err != nil {
				t.Fatal(err)
			}
			stored, err := db.GetTask(t.Context(), task.ID)
			if err != nil {
				t.Fatal(err)
			}
			if stored.ResumeFresh != domain.ResumeFreshProfile {
				t.Fatalf("resume_fresh = %q", stored.ResumeFresh)
			}
		})
	}
}
