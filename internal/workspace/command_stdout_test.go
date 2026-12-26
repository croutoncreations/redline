package workspace_test

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"testing"

	"github.com/croutoncreations/redline/internal/domain"
	redprocess "github.com/croutoncreations/redline/internal/process"
	"github.com/croutoncreations/redline/internal/workspace"
)

// The command provider parses prepare_command's stdout, but must also keep it
// in the log its failure message (and the prepare_stdout stream) points at.
func TestCommandWorkspaceKeepsPrepareStdoutLog(t *testing.T) {
	for _, test := range []struct {
		name, printed string
		exit          int
	}{
		{name: "non-zero exit", printed: "fatal: branch already checked out\n", exit: 3},
		{name: "output that is not JSON", printed: "Cloning into 'x'...\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			output := t.TempDir()
			runner := &fakeRunner{run: func(command redprocess.Command) (int, error) {
				_, _ = io.WriteString(command.Stdout, test.printed)
				return test.exit, nil
			}}
			_, err := workspace.Manager{Runner: runner, OutputDirectory: output}.Prepare(context.Background(), "run-1", "Task", domain.ExecutionProfile{
				WorkspaceProvider: "command", Repository: t.TempDir(), PrepareCommand: "prepare-workspace",
			})
			if err == nil {
				t.Fatal("Prepare succeeded, want an error")
			}
			got, err := os.ReadFile(workspace.ArtifactPath(output, "run-1", "prepare", "stdout"))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != test.printed {
				t.Errorf("prepare stdout log = %q, want %q", got, test.printed)
			}
		})
	}
}

func TestPrepareStdoutOmitsWorkspaceMetadata(t *testing.T) {
	output, repo := t.TempDir(), t.TempDir()
	runner := &fakeRunner{run: func(command redprocess.Command) (int, error) {
		return 0, json.NewEncoder(command.Stdout).Encode(map[string]any{"working_directory": repo, "metadata": map[string]string{"private": "do-not-log"}})
	}}
	got, err := workspace.Manager{Runner: runner, OutputDirectory: output}.Prepare(t.Context(), "run-1", "Task", domain.ExecutionProfile{WorkspaceProvider: "command", Repository: repo, PrepareCommand: "prepare-workspace"})
	if err != nil || got.Metadata["private"] != "do-not-log" {
		t.Fatalf("workspace metadata not returned: %v", err)
	}
	data, err := os.ReadFile(workspace.ArtifactPath(output, "run-1", "prepare", "stdout"))
	if err != nil || len(data) != 0 {
		t.Fatalf("prepare log contains %d bytes, err=%v", len(data), err)
	}
}
