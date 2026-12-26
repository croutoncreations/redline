package store_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store"
)

// Dispatch selects a task before it claims it, so admission re-checks the
// task's eligibility in its own transaction. These tests call admission
// directly, as a dispatch holding an out-of-date selection would.
func TestAdmissionRechecksTaskEligibility(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 7, 16, 18, 0, 0, 0, time.UTC)
	completedAgo := func(d time.Duration) *time.Time {
		at := now.Add(-d)
		return &at
	}
	tests := []struct {
		name     string
		task     domain.Task // ID, name, profile and type are filled in below
		control  string      // applied after creation, as if after selection
		account  string      // defaults to the account of the task's profile
		revision string
		limits   store.AdmissionLimits
		refusal  string // empty means the task is admitted
		is       error
	}{
		{name: "disabled", control: "disable", refusal: "is not queued and enabled"},
		{name: "another account's task", account: "claude-main", refusal: "not found", is: store.ErrNotFound},
		{
			name:    "inside the minimum interval",
			task:    domain.Task{MinInterval: time.Hour, LastCompletedAt: completedAgo(time.Hour - time.Second)},
			refusal: "minimum interval has not elapsed",
		},
		{
			name: "minimum interval exactly elapsed",
			task: domain.Task{MinInterval: time.Hour, LastCompletedAt: completedAgo(time.Hour)},
		},
		{
			name: "firesale interval ignored outside a firesale",
			task: domain.Task{MinInterval: time.Hour, FiresaleMinInterval: time.Minute,
				LastCompletedAt: completedAgo(10 * time.Minute)},
			refusal: "minimum interval has not elapsed",
		},
		{
			name: "firesale interval shortens the wait",
			task: domain.Task{MinInterval: time.Hour, FiresaleMinInterval: time.Minute,
				LastCompletedAt: completedAgo(10 * time.Minute)},
			limits: store.AdmissionLimits{ProviderFiresale: true},
		},
		{
			name: "inside the firesale interval",
			task: domain.Task{MinInterval: time.Hour, FiresaleMinInterval: time.Minute,
				LastCompletedAt: completedAgo(30 * time.Second)},
			limits:  store.AdmissionLimits{ProviderFiresale: true},
			refusal: "minimum interval has not elapsed",
		},
		{
			name:    "firesale without its own interval keeps the normal one",
			task:    domain.Task{MinInterval: time.Hour, LastCompletedAt: completedAgo(10 * time.Minute)},
			limits:  store.AdmissionLimits{ProviderFiresale: true},
			refusal: "minimum interval has not elapsed",
		},
		{
			name:     "repository unchanged since the last success",
			task:     domain.Task{RequireRepoChange: true, LastSuccessfulSourceRevision: "abc"},
			revision: "abc",
			refusal:  "requires a changed repository revision",
		},
		{
			name:    "revision unknown",
			task:    domain.Task{RequireRepoChange: true},
			refusal: "requires a changed repository revision",
		},
		{
			name:     "repository changed",
			task:     domain.Task{RequireRepoChange: true, LastSuccessfulSourceRevision: "abc"},
			revision: "def",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			db := openTaskDB(t)
			if err := db.CreateProfile(t.Context(), domain.ExecutionProfile{
				ID: "profile", ProviderAccountID: "codex-main", HarnessType: "codex-cli", WorkspaceProvider: "devx",
			}, now); err != nil {
				t.Fatal(err)
			}
			task := test.task
			task.ID, task.Name, task.ExecutionProfileID, task.Type = "task", "task", "profile", domain.Recurring
			if err := db.CreateTask(t.Context(), task, now); err != nil {
				t.Fatal(err)
			}
			if test.control != "" {
				if err := db.SetTaskControl(t.Context(), task.ID, test.control, now); err != nil {
					t.Fatal(err)
				}
			}
			before, err := db.GetTask(t.Context(), task.ID)
			if err != nil {
				t.Fatal(err)
			}
			account := test.account
			if account == "" {
				account = "codex-main"
			}

			_, admitErr := db.AdmitTaskWithLimits(t.Context(), "run", task.ID, account, test.revision,
				nil, test.limits, now)

			after, err := db.GetTask(t.Context(), task.ID)
			if err != nil {
				t.Fatal(err)
			}
			if test.refusal == "" {
				if admitErr != nil || after.State != domain.Running {
					t.Fatalf("admission err=%v task state=%s, want admitted", admitErr, after.State)
				}
				return
			}
			if admitErr == nil || !strings.Contains(admitErr.Error(), test.refusal) {
				t.Fatalf("admission err=%v, want %q", admitErr, test.refusal)
			}
			if test.is != nil && !errors.Is(admitErr, test.is) {
				t.Fatalf("admission err=%v, want errors.Is %v", admitErr, test.is)
			}
			// A refusal must not claim the task or leave a run behind.
			if after.State != before.State || after.LastStartedAt != nil {
				t.Fatalf("refused task changed: before=%#v after=%#v", before, after)
			}
			if _, err := db.GetRun(t.Context(), "run"); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("refused admission left a run: %v", err)
			}
		})
	}
}
