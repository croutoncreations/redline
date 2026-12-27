package execution_test

import (
	"context"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/execution"
	"github.com/croutoncreations/redline/internal/harness"
	"github.com/croutoncreations/redline/internal/workspace"
)

// run_artifacts_dir is relative in the shipped config, while the agent and the
// finalize hook run in the workspace, not the service's directory.
func TestResultFileReachesRunWithRelativeArtifactsDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell commands")
	}
	const report = `printf '{"outcome":"changes_proposed","summary":"agent report"}' > "$REDLINE_RESULT_FILE"`
	for name, profile := range map[string]domain.ExecutionProfile{
		"written by the agent": {HarnessCommand: report},
		"written by finalize":  {HarnessCommand: "true", FinalizeCommand: report},
	} {
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			profile.HarnessType = "command"
			profile.WorkspaceProvider = "existing-directory"
			profile.Repository = t.TempDir()
			store := &completionStore{}
			executor := execution.Executor{
				Store: store, Workspaces: workspace.Manager{OutputDirectory: ".redline/runs"},
				Harness: harness.Adapter{}, OutputDirectory: ".redline/runs",
			}
			task := domain.Task{ID: "task-1", Name: "report", Prompt: "report"}
			if err := executor.Execute(context.Background(), domain.Run{ID: "run-1"}, task, profile); err != nil {
				t.Fatal(err)
			}
			got := store.completion
			if got.State != domain.RunCompleted || got.Outcome != "changes_proposed" || got.Summary != "agent report" {
				t.Fatalf("state=%q outcome=%q summary=%q error=%q finalize=%q %q",
					got.State, got.Outcome, got.Summary, got.Error, got.FinalizeState, got.FinalizeError)
			}
			if _, err := os.Stat(".redline/runs/run-1.result.json"); err != nil {
				t.Fatalf("result file is not in the artifacts directory: %v", err)
			}
		})
	}
}

type completionStore struct{ completion domain.RunCompletion }

func (*completionStore) MarkRunRunning(context.Context, string, domain.Workspace) error {
	return nil
}

func (s *completionStore) CompleteRun(_ context.Context, _ string, completion domain.RunCompletion, _ time.Time) error {
	s.completion = completion
	return nil
}

func (*completionStore) RecordRunEvent(_ context.Context, event domain.RunEvent) (domain.RunEvent, error) {
	return event, nil
}
