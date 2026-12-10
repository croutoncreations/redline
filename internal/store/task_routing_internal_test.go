package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
)

func TestMalformedProviderHoldFailsClosed(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now()
	p := domain.ExecutionProfile{ID: "p", ProviderAccountID: "a", HarnessType: "codex-cli", WorkspaceProvider: "git-worktree"}
	if err := db.CreateProfile(t.Context(), p, now); err != nil {
		t.Fatal(err)
	}
	task := domain.Task{ID: "t", Name: "Task", ExecutionProfileID: p.ID, Type: domain.OneOff}
	if err := db.CreateTask(t.Context(), task, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec(`INSERT INTO provider_capacity_holds VALUES('a','bad-time','bad-time')`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.TaskAccountHold(t.Context(), task.ID, "a"); err == nil {
		t.Fatal("malformed hold was ignored")
	}
	if _, err := db.AdmitTaskWithLimits(t.Context(), "r", task.ID, "a", "", nil, AdmissionLimits{Provider: 1, SnapshotObservedAt: now}, now); err == nil {
		t.Fatal("malformed hold admitted a run")
	}
	saved, err := db.GetTask(t.Context(), task.ID)
	if err != nil || saved.State != domain.Queued {
		t.Fatalf("task=%+v err=%v", saved, err)
	}
}
