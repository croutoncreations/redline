package store_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store"
)

func TestDisablingARunningTaskIsAConflict(t *testing.T) {
	t.Parallel()
	db := openTaskDB(t)
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	if err := db.CreateProfile(t.Context(), domain.ExecutionProfile{ID: "p", ProviderAccountID: "codex-main", HarnessType: "codex-cli", WorkspaceProvider: "devx"}, now); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateTask(t.Context(), domain.Task{ID: "t", Name: "T", Prompt: "p", Priority: 1, ExecutionProfileID: "p", Type: domain.OneOff}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AdmitTask(t.Context(), "run", "t", "codex-main", "", now); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"disable", "retry"} {
		err := db.SetTaskControl(t.Context(), "t", action, now)
		if !errors.Is(err, store.ErrConflict) || errors.Is(err, store.ErrNotFound) || !strings.Contains(err.Error(), "running") {
			t.Fatalf("%s a running task: got %v, want a conflict naming its state", action, err)
		}
		if err := db.SetTaskControl(t.Context(), "missing", action, now); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("%s a missing task: got %v, want ErrNotFound", action, err)
		}
	}
	task, err := db.GetTask(t.Context(), "t")
	if err != nil || task.State != domain.Running || !task.Enabled {
		t.Fatalf("refused controls changed the task: %#v, err = %v", task, err)
	}
}
