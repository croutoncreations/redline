package store_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store"
)

// runningJob admits one job, so that "job" is running as run "run".
func runningJob(t *testing.T) (*store.DB, time.Time) {
	t.Helper()
	db := openTaskDB(t)
	now := time.Date(2026, 7, 16, 18, 0, 0, 0, time.UTC)
	profile := domain.ExecutionProfile{ID: "profile", ProviderAccountID: "codex-main", HarnessType: "codex-cli", WorkspaceProvider: "devx"}
	if err := db.CreateProfile(t.Context(), profile, now); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateTask(t.Context(), domain.Task{ID: "job", Name: "Job", Prompt: "before", ExecutionProfileID: profile.ID, Type: domain.OneOff}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AdmitTask(t.Context(), "run", "job", "codex-main", "", now); err != nil {
		t.Fatal(err)
	}
	return db, now
}

// A run reads its job and profile again as it goes (hooks, cleanup), so neither
// may change under it.
func TestRunningJobAndItsProfileCannotBeEdited(t *testing.T) {
	t.Parallel()
	db, now := runningJob(t)
	task, err := db.GetTask(t.Context(), "job")
	if err != nil {
		t.Fatal(err)
	}
	profile, err := db.GetProfile(t.Context(), "profile")
	if err != nil {
		t.Fatal(err)
	}
	editedTask := task
	editedTask.Prompt = "after"
	editedProfile := profile
	editedProfile.FinalizeCommand = "./publish.sh"

	if err := db.UpdateTask(t.Context(), editedTask, now.Add(time.Minute)); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("edit running job: got %v, want ErrConflict", err)
	}
	if err := db.UpdateProfile(t.Context(), editedProfile); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("edit running job's profile: got %v, want ErrConflict", err)
	}
	if got, err := db.GetTask(t.Context(), "job"); err != nil || !reflect.DeepEqual(got, task) {
		t.Fatalf("refused edit changed the job: %#v, err = %v", got, err)
	}
	if got, err := db.GetProfile(t.Context(), "profile"); err != nil || !reflect.DeepEqual(got, profile) {
		t.Fatalf("refused edit changed the profile: %#v, err = %v", got, err)
	}

	// The same edits are accepted once the run ends.
	if err := db.CompleteRun(t.Context(), "run", domain.RunCompletion{State: domain.RunFailed}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateTask(t.Context(), editedTask, now.Add(2*time.Minute)); err != nil {
		t.Fatalf("edit job after its run: %v", err)
	}
	if err := db.UpdateProfile(t.Context(), editedProfile); err != nil {
		t.Fatalf("edit profile after the run: %v", err)
	}
}

// A monitor can report back after restart recovery has already failed its run.
// That late result must not rewrite the run or move the job.
func TestLateCompletionCannotOverwriteAFinishedRun(t *testing.T) {
	t.Parallel()
	db, now := runningJob(t)
	if err := db.RecoverInterruptedRuns(t.Context(), now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	run, err := db.GetRun(t.Context(), "run")
	if err != nil || run.State != domain.RunFailed {
		t.Fatalf("recovered run = %#v, err = %v", run, err)
	}
	task, err := db.GetTask(t.Context(), "job")
	if err != nil || task.State != domain.Failed {
		t.Fatalf("recovered job = %#v, err = %v", task, err)
	}

	for _, completion := range []domain.RunCompletion{
		{State: domain.RunCompleted},
		{State: domain.RunFailed, Resume: &domain.ResumePlan{After: now.Add(time.Hour)}},
	} {
		if err := db.CompleteRun(t.Context(), "run", completion, now.Add(2*time.Minute)); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("late %s completion: got %v, want ErrNotFound", completion.State, err)
		}
	}
	if got, err := db.GetRun(t.Context(), "run"); err != nil || !reflect.DeepEqual(got, run) {
		t.Fatalf("late completion changed the run: %#v, err = %v", got, err)
	}
	if got, err := db.GetTask(t.Context(), "job"); err != nil || !reflect.DeepEqual(got, task) {
		t.Fatalf("late completion changed the job: %#v, err = %v", got, err)
	}
}

// A non-terminal "completion" would stamp completed_at on a run that still holds
// its concurrency slot, and fail its job.
func TestCompleteRunRejectsANonTerminalState(t *testing.T) {
	t.Parallel()
	db, now := runningJob(t)
	for _, state := range []domain.RunState{"", domain.RunPreparing, domain.RunRunning} {
		if err := db.CompleteRun(t.Context(), "run", domain.RunCompletion{State: state}, now.Add(time.Minute)); err == nil {
			t.Fatalf("completion with state %q was accepted", state)
		}
	}
	if run, err := db.GetRun(t.Context(), "run"); err != nil || run.State != domain.RunPreparing || run.CompletedAt != nil {
		t.Fatalf("run = %#v, err = %v", run, err)
	}
	if task, err := db.GetTask(t.Context(), "job"); err != nil || task.State != domain.Running {
		t.Fatalf("job = %#v, err = %v", task, err)
	}
}
