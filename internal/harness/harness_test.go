package harness_test

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/grokbot"
	"github.com/croutoncreations/redline/internal/harness"
	"github.com/croutoncreations/redline/internal/hermes"
	redprocess "github.com/croutoncreations/redline/internal/process"
)

func TestCodexAdapterBuildsNoninteractiveCommand(t *testing.T) {
	runner := &captureRunner{}
	adapter := harness.Adapter{Runner: runner}
	result, err := adapter.Run(context.Background(), harness.Request{
		RunID: "run-1", OutputDirectory: t.TempDir(),
		Task: domain.Task{ID: "task", Prompt: "add tests"},
		Profile: domain.ExecutionProfile{
			HarnessType: "codex-cli", Model: "gpt-5.3-codex", HarnessArgs: []string{"--strict-config"},
		},
		Workspace: domain.Workspace{Directory: "/tmp/work"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "exec --json --color never -C /tmp/work -m gpt-5.3-codex --strict-config -"
	if runner.command.Name != "codex" || strings.Join(runner.command.Args, " ") != want || runner.stdin != "add tests" {
		t.Fatalf("command=%#v stdin=%q", runner.command, runner.stdin)
	}
	if result.ExitCode != 0 || !strings.HasSuffix(result.OutputFile, "run-1.stdout.jsonl") {
		t.Fatalf("result = %#v", result)
	}
}

func TestClaudeAdapterBuildsNoninteractiveCommand(t *testing.T) {
	runner := &captureRunner{}
	adapter := harness.Adapter{Runner: runner}
	_, err := adapter.Run(context.Background(), harness.Request{
		RunID: "run-2", OutputDirectory: t.TempDir(),
		Task: domain.Task{ID: "task", Prompt: "review auth"},
		Profile: domain.ExecutionProfile{
			HarnessType: "claude-code", Model: "sonnet", HarnessArgs: []string{"--effort", "high"},
		},
		Workspace: domain.Workspace{Directory: "/tmp/work"},
	})
	if err != nil {
		t.Fatal(err)
	}
	wantPrefix := "--print --output-format stream-json --verbose --permission-mode auto --model sonnet --effort high --append-system-prompt"
	if runner.command.Name != "claude" || !strings.HasPrefix(strings.Join(runner.command.Args, " "), wantPrefix) ||
		runner.command.Dir != "/tmp/work" || runner.stdin != "review auth" {
		t.Fatalf("command=%#v stdin=%q", runner.command, runner.stdin)
	}
	systemPrompt := runner.command.Args[len(runner.command.Args)-1]
	if !strings.Contains(systemPrompt, `"/tmp/work"`) ||
		!strings.Contains(systemPrompt, "Do not read or modify a parent checkout") {
		t.Fatalf("workspace system prompt = %q", systemPrompt)
	}
}

func TestClaudeAdapterDiagnosesSignedOutSession(t *testing.T) {
	result, err := (harness.Adapter{Runner: claudeSignedOutRunner{}}).Run(t.Context(), harness.Request{
		RunID: "run-signed-out", OutputDirectory: t.TempDir(),
		Task:      domain.Task{ID: "task", Prompt: "review auth"},
		Profile:   domain.ExecutionProfile{HarnessType: "claude-code", Model: "sonnet"},
		Workspace: domain.Workspace{Directory: "/tmp/work"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 1 ||
		result.Failure != "Claude Code is signed out. Run `claude auth login`, then retry this job." {
		t.Fatalf("result = %#v", result)
	}
}

func TestAuthenticationFailureClassificationOnlyMatchesActionableHarnessFailures(t *testing.T) {
	for _, message := range []string{
		"Claude Code is signed out. Run `claude auth login`, then retry this job.",
		"Codex CLI is signed out. Run `codex login`, then retry this job.",
	} {
		if !harness.IsAuthenticationFailure(message) {
			t.Fatalf("authentication failure was not recognized: %q", message)
		}
	}
	for _, message := range []string{
		"tests failed",
		"authentication service is temporarily unavailable",
		"Claude credentials could not be refreshed for usage monitoring",
	} {
		if harness.IsAuthenticationFailure(message) {
			t.Fatalf("ordinary failure was misclassified: %q", message)
		}
	}
}

func TestPiAdapterBuildsNoninteractiveNamedSession(t *testing.T) {
	runner := &captureRunner{}
	_, err := (harness.Adapter{Runner: runner}).Run(context.Background(), harness.Request{
		RunID: "run-pi", OutputDirectory: t.TempDir(),
		Task:      domain.Task{ID: "task", Prompt: "reply with ok"},
		Profile:   domain.ExecutionProfile{HarnessType: "pi", Model: "openai-codex/gpt-5.6-sol", HarnessArgs: []string{"--thinking", "low"}},
		Workspace: domain.Workspace{Directory: "/tmp/work"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "--print --mode json --name redline-run-pi --model openai-codex/gpt-5.6-sol --thinking low"
	if runner.command.Name != "pi" || strings.Join(runner.command.Args, " ") != want || runner.stdin != "reply with ok" {
		t.Fatalf("command=%#v stdin=%q", runner.command, runner.stdin)
	}
}

func TestAdaptersPassMinimalCustomizationFlags(t *testing.T) {
	tests := []struct {
		name        string
		harnessType string
		args        []string
	}{
		{
			name: "codex", harnessType: "codex-cli",
			args: []string{"--ignore-user-config", "--ignore-rules", "--disable", "plugins", "--disable", "hooks", "--disable", "apps", "--sandbox", "read-only", "--ephemeral"},
		},
		{
			name: "claude", harnessType: "claude-code",
			args: []string{"--safe-mode", "--tools", "", "--no-session-persistence"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runner := &captureRunner{}
			_, err := (harness.Adapter{Runner: runner}).Run(context.Background(), harness.Request{
				RunID: "minimal", OutputDirectory: t.TempDir(),
				Task:      domain.Task{ID: "task", Prompt: "reply ok"},
				Profile:   domain.ExecutionProfile{HarnessType: test.harnessType, HarnessArgs: test.args},
				Workspace: domain.Workspace{Directory: "/tmp/work"},
			})
			if err != nil {
				t.Fatal(err)
			}
			want := append([]string(nil), test.args...)
			if test.harnessType == "codex-cli" {
				want = append(want, "-")
			}
			got := runner.command.Args
			if test.harnessType == "codex-cli" {
				got = got[len(got)-len(want):]
			} else {
				got = got[len(got)-len(want)-2 : len(got)-2]
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("args = %#v", runner.command.Args)
			}
		})
	}
}

func TestHarnessResultUsesAbsoluteArtifactPaths(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	outputDirectory, err := filepath.Rel(cwd, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	result, err := (harness.Adapter{Runner: &captureRunner{}}).Run(context.Background(), harness.Request{
		RunID: "run-relative", OutputDirectory: outputDirectory,
		Task:      domain.Task{ID: "task", Prompt: "do work"},
		Profile:   domain.ExecutionProfile{HarnessType: "command", HarnessCommand: "agent --run"},
		Workspace: domain.Workspace{Directory: "/tmp/work"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(result.OutputFile) || !filepath.IsAbs(result.ErrorFile) {
		t.Fatalf("artifact paths are not absolute: %#v", result)
	}
}

func TestGenericCommandHarnessReceivesPromptAndEnvironment(t *testing.T) {
	runner := &captureRunner{}
	adapter := harness.Adapter{Runner: runner}
	outputDirectory := t.TempDir()
	_, err := adapter.Run(context.Background(), harness.Request{
		RunID: "run-3", OutputDirectory: outputDirectory,
		Task:      domain.Task{ID: "task", Name: "Review", Prompt: "do work"},
		Profile:   domain.ExecutionProfile{HarnessType: "command", HarnessCommand: "agent --run"},
		Workspace: domain.Workspace{Directory: "/tmp/work"},
	})
	if err != nil {
		t.Fatal(err)
	}
	wantName, wantArgs := redprocess.ShellCommand("agent --run")
	if runner.command.Name != wantName || strings.Join(runner.command.Args, " ") != strings.Join(wantArgs, " ") || runner.stdin != "do work" {
		t.Fatalf("command=%#v stdin=%q", runner.command, runner.stdin)
	}
	if !contains(runner.command.Env, "REDLINE_RUN_ID=run-3") ||
		!contains(runner.command.Env, "REDLINE_RESULT_FILE="+harness.ResultFilePath(outputDirectory, "run-3")) {
		t.Fatalf("environment = %#v", runner.command.Env)
	}
}

func TestPromptFileIsReadRelativeToWorkspace(t *testing.T) {
	workspaceDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workspaceDir, "task.md"), []byte("from file"), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := &captureRunner{}
	adapter := harness.Adapter{Runner: runner}
	_, err := adapter.Run(context.Background(), harness.Request{
		RunID: "run-4", OutputDirectory: t.TempDir(),
		Task:      domain.Task{ID: "task", PromptFile: "task.md"},
		Profile:   domain.ExecutionProfile{HarnessType: "codex-cli"},
		Workspace: domain.Workspace{Directory: workspaceDir},
	})
	if err != nil {
		t.Fatal(err)
	}
	if runner.stdin != "from file" {
		t.Fatalf("stdin = %q", runner.stdin)
	}
}

func TestPromptFileRejectsAbsolutePath(t *testing.T) {
	outsideFile := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("do not leak"), 0o600); err != nil {
		t.Fatal(err)
	}
	adapter := harness.Adapter{Runner: &captureRunner{}}
	_, err := adapter.Run(context.Background(), harness.Request{
		RunID: "run-5", OutputDirectory: t.TempDir(),
		Task:      domain.Task{ID: "task", PromptFile: outsideFile},
		Profile:   domain.ExecutionProfile{HarnessType: "codex-cli"},
		Workspace: domain.Workspace{Directory: t.TempDir()},
	})
	if err == nil {
		t.Fatal("expected error for absolute prompt_file path")
	}
	if !strings.Contains(err.Error(), "absolute path") {
		t.Fatalf("error = %v, want mention of absolute path", err)
	}
}

func TestPromptFileRejectsTraversalOutsideWorkspace(t *testing.T) {
	workspaceDir := t.TempDir()
	parentDir := filepath.Dir(workspaceDir)
	outsideFile := filepath.Join(parentDir, "traversal-secret.txt")
	if err := os.WriteFile(outsideFile, []byte("do not leak"), 0o600); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(outsideFile)
	adapter := harness.Adapter{Runner: &captureRunner{}}
	_, err := adapter.Run(context.Background(), harness.Request{
		RunID: "run-6", OutputDirectory: t.TempDir(),
		Task:      domain.Task{ID: "task", PromptFile: "../" + filepath.Base(outsideFile)},
		Profile:   domain.ExecutionProfile{HarnessType: "codex-cli"},
		Workspace: domain.Workspace{Directory: workspaceDir},
	})
	if err == nil {
		t.Fatal("expected error for prompt_file path escaping workspace")
	}
	if !strings.Contains(err.Error(), "escapes workspace") {
		t.Fatalf("error = %v, want mention of escaping workspace", err)
	}
}

// A symlink inside the workspace pointing outside it passes the lexical
// containment check, since filepath.Rel works on strings and never touches
// the filesystem. Without resolution the harness reads the link target —
// credentials, keys, anything readable — straight into the model prompt.
func TestPromptFileRejectsSymlinkEscapingWorkspace(t *testing.T) {
	workspaceDir := t.TempDir()
	outsideFile := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("do not leak"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(workspaceDir, "task.md")); err != nil {
		t.Skipf("symlinks unavailable on this platform: %v", err)
	}
	runner := &captureRunner{}
	adapter := harness.Adapter{Runner: runner}
	_, err := adapter.Run(context.Background(), harness.Request{
		RunID: "run-7", OutputDirectory: t.TempDir(),
		Task:      domain.Task{ID: "task", PromptFile: "task.md"},
		Profile:   domain.ExecutionProfile{HarnessType: "codex-cli"},
		Workspace: domain.Workspace{Directory: workspaceDir},
	})
	if err == nil {
		t.Fatalf("expected error for prompt_file symlink escaping workspace, got stdin %q", runner.stdin)
	}
	if !strings.Contains(err.Error(), "escapes workspace") {
		t.Fatalf("error = %v, want mention of escaping workspace", err)
	}
	if strings.Contains(runner.stdin, "do not leak") {
		t.Fatalf("leaked outside file contents into the prompt: %q", runner.stdin)
	}
}

// A symlink that stays inside the workspace is legitimate and must still work,
// so the fix rejects escapes rather than symlinks in general.
func TestPromptFileAllowsSymlinkInsideWorkspace(t *testing.T) {
	workspaceDir := t.TempDir()
	target := filepath.Join(workspaceDir, "real-prompt.md")
	if err := os.WriteFile(target, []byte("from linked file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(workspaceDir, "task.md")); err != nil {
		t.Skipf("symlinks unavailable on this platform: %v", err)
	}
	runner := &captureRunner{}
	adapter := harness.Adapter{Runner: runner}
	if _, err := adapter.Run(context.Background(), harness.Request{
		RunID: "run-8", OutputDirectory: t.TempDir(),
		Task:      domain.Task{ID: "task", PromptFile: "task.md"},
		Profile:   domain.ExecutionProfile{HarnessType: "codex-cli"},
		Workspace: domain.Workspace{Directory: workspaceDir},
	}); err != nil {
		t.Fatal(err)
	}
	if runner.stdin != "from linked file" {
		t.Fatalf("stdin = %q, want the in-workspace symlink to resolve", runner.stdin)
	}
}

// A missing prompt_file must still surface as a read failure, not as a
// symlink-resolution error.
func TestPromptFileMissingReportsReadFailure(t *testing.T) {
	adapter := harness.Adapter{Runner: &captureRunner{}}
	_, err := adapter.Run(context.Background(), harness.Request{
		RunID: "run-9", OutputDirectory: t.TempDir(),
		Task:      domain.Task{ID: "task", PromptFile: "absent.md"},
		Profile:   domain.ExecutionProfile{HarnessType: "codex-cli"},
		Workspace: domain.Workspace{Directory: t.TempDir()},
	})
	if err == nil {
		t.Fatal("expected error for missing prompt_file")
	}
	if !strings.Contains(err.Error(), "read task prompt") {
		t.Fatalf("error = %v, want it reported as a read failure", err)
	}
}

func TestGrokBotHarnessDispatchesAndRecordsResult(t *testing.T) {
	contexts := fakeContexts{
		context: domain.AgentContext{
			ID: "grok-default", RuntimeConnectionID: "grok-main",
		},
		connection: domain.RuntimeConnection{
			ID: "grok-main", Runtime: "grok-bot", Transport: "webhook",
			URL: "https://webhook.example", CallbackBaseURL: "https://tunnel.example",
		},
	}
	runner := &fakeGrokBotRunner{result: grokbot.RunResult{
		RunUUID: "remote-1", Status: grokbot.StatusCompleted, Summary: "done",
	}}
	var external domain.ExternalRun
	result, err := (harness.Adapter{Contexts: contexts, GrokBot: runner}).Run(t.Context(), harness.Request{
		RunID: "run-grok", OutputDirectory: t.TempDir(),
		Task: domain.Task{ID: "task", Prompt: "Reply OK."},
		Profile: domain.ExecutionProfile{
			AgentContextID: contexts.context.ID, HarnessType: "grok-bot",
			WorkspaceProvider: "runtime-owned",
		},
		Workspace: domain.Workspace{Directory: t.TempDir()},
		OnExternalStarted: func(value domain.ExternalRun) error {
			external = value
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 || result.Metadata["external_session_id"] != "remote-1" {
		t.Fatalf("result = %#v", result)
	}
	if external.SessionID != "remote-1" || runner.request.Prompt != "Reply OK." {
		t.Fatalf("external=%#v request=%#v", external, runner.request)
	}
	data, err := os.ReadFile(result.OutputFile)
	if err != nil || !strings.Contains(string(data), `"type":"grok-bot.result"`) ||
		!strings.Contains(string(data), `"summary":"done"`) {
		t.Fatalf("artifact=%s err=%v", data, err)
	}
}

func TestGrokBotHarnessRejectsReboundConnection(t *testing.T) {
	contexts := fakeContexts{
		context:    domain.AgentContext{ID: "grok-default", RuntimeConnectionID: "grok-other"},
		connection: domain.RuntimeConnection{ID: "grok-other", Runtime: "grok-bot", Transport: "webhook", URL: "https://w"},
	}
	runner := &fakeGrokBotRunner{result: grokbot.RunResult{RunUUID: "r", Status: grokbot.StatusCompleted}}
	_, err := (harness.Adapter{Contexts: contexts, GrokBot: runner}).Run(t.Context(), harness.Request{
		RunID: "run-rebind", OutputDirectory: t.TempDir(),
		Task:                domain.Task{ID: "task", Prompt: "x"},
		Profile:             domain.ExecutionProfile{AgentContextID: "grok-default", HarnessType: "grok-bot"},
		Workspace:           domain.Workspace{Directory: t.TempDir()},
		RuntimeConnectionID: "grok-main",
	})
	if err == nil || !strings.Contains(err.Error(), "no longer bound") {
		t.Fatalf("err = %v", err)
	}
	if runner.request.RunID != "" {
		t.Fatal("rebound connection was dispatched")
	}
}

func TestGrokBotHarnessMapsBlockedToFailure(t *testing.T) {
	contexts := fakeContexts{
		context:    domain.AgentContext{ID: "grok-default", RuntimeConnectionID: "grok-main"},
		connection: domain.RuntimeConnection{ID: "grok-main", Runtime: "grok-bot", Transport: "webhook", URL: "https://w"},
	}
	runner := &fakeGrokBotRunner{
		result: grokbot.RunResult{RunUUID: "r", Status: grokbot.StatusBlocked, Summary: "needs login"},
		err:    fmt.Errorf("grok-bot run blocked: needs login"),
	}
	result, err := (harness.Adapter{Contexts: contexts, GrokBot: runner}).Run(t.Context(), harness.Request{
		RunID: "run-blocked", OutputDirectory: t.TempDir(),
		Task:      domain.Task{ID: "task", Prompt: "x"},
		Profile:   domain.ExecutionProfile{AgentContextID: "grok-default", HarnessType: "grok-bot"},
		Workspace: domain.Workspace{Directory: t.TempDir()},
	})
	if err == nil || result.ExitCode != 1 || !strings.Contains(result.Failure, "blocked") {
		t.Fatalf("result=%#v err=%v", result, err)
	}
}

func TestHermesHarnessUsesAgentContextAndPersistsExternalSession(t *testing.T) {
	contexts := fakeContexts{
		context: domain.AgentContext{
			ID: "hermes-default", RuntimeConnectionID: "hermes-pi",
			Profile: "default", WorkingDirectory: "/srv/redline",
		},
		connection: domain.RuntimeConnection{
			ID: "hermes-pi", Runtime: "hermes", Transport: "gateway", URL: "http://gateway.test",
		},
	}
	runner := &fakeHermesRunner{result: hermes.RunResult{
		SessionID: "session-1", Output: "OK", Model: "gpt-5.5", Provider: "openai-codex",
		Usage: map[string]any{"input": 8, "output": 1},
	}}
	var external domain.ExternalRun
	result, err := (harness.Adapter{Contexts: contexts, Hermes: runner}).Run(t.Context(), harness.Request{
		RunID: "run-hermes", OutputDirectory: t.TempDir(),
		Task: domain.Task{ID: "task", Prompt: "Reply OK."},
		Profile: domain.ExecutionProfile{
			AgentContextID: contexts.context.ID, HarnessType: "hermes",
			Model: "openai-codex/gpt-5.5",
		},
		Workspace: domain.Workspace{Directory: "/srv/redline"},
		OnExternalStarted: func(value domain.ExternalRun) error {
			external = value
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if runner.request.Connection.ID != "hermes-pi" || runner.request.Context.Profile != "default" ||
		runner.request.Provider != "openai-codex" || runner.request.Model != "gpt-5.5" {
		t.Fatalf("request = %#v", runner.request)
	}
	if result.ExitCode != 0 || result.Metadata["external_session_id"] != "session-1" {
		t.Fatalf("result = %#v", result)
	}
	if external.SessionID != "session-1" {
		t.Fatalf("external = %#v", external)
	}
	data, err := os.ReadFile(result.OutputFile)
	if err != nil || !strings.Contains(string(data), `"output":"OK"`) {
		t.Fatalf("artifact=%s err=%v", data, err)
	}
}

func TestHermesHarnessCanTriggerExistingRuntimeJobWithoutPrompt(t *testing.T) {
	contexts := fakeContexts{
		context: domain.AgentContext{
			ID: "hermes-default", RuntimeConnectionID: "hermes-pi",
			Profile: "default", WorkingDirectory: "/srv/redline",
		},
		connection: domain.RuntimeConnection{
			ID: "hermes-pi", Runtime: "hermes", Transport: "gateway", URL: "http://gateway.test",
		},
	}
	runner := &fakeHermesRunner{jobResult: hermes.JobRunResult{
		Job: hermes.Job{
			ID: "job-seo-planner", Name: "Weekly SEO content planner",
			Provider: "custom:cliproxyapi-plus", Model: "claude-fable-5-medium", Enabled: true,
		},
		Run: hermes.JobRun{
			ID: "cron_job-seo-planner_20260728_100214", EndReason: "cron_complete",
			Model: "claude-fable-5-medium", BillingProvider: "custom:cliproxyapi-plus",
			InputTokens: 120, OutputTokens: 8, CacheReadTokens: 400,
		},
		Output: "Finished the content plan.",
	}}
	var external domain.ExternalRun
	result, err := (harness.Adapter{Contexts: contexts, Hermes: runner}).Run(t.Context(), harness.Request{
		RunID: "run-hermes-job", OutputDirectory: t.TempDir(),
		Task: domain.Task{ID: "task", RuntimeJobID: runner.jobResult.Job.ID},
		Profile: domain.ExecutionProfile{
			AgentContextID: contexts.context.ID, HarnessType: "hermes",
			Model: "custom:cliproxyapi-plus/claude-fable-5-medium",
		},
		Workspace: domain.Workspace{Directory: "/srv/redline"},
		OnExternalStarted: func(value domain.ExternalRun) error {
			external = value
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if runner.jobRequest.Connection.ID != "hermes-pi" || runner.jobRequest.JobID != runner.jobResult.Job.ID {
		t.Fatalf("connection=%#v job=%q", runner.triggeredConnection, runner.triggeredJobID)
	}
	if external.RuntimeConnectionID != "hermes-pi" || external.RunID != runner.jobResult.Job.ID ||
		external.SessionID != runner.jobResult.Run.ID {
		t.Fatalf("external = %#v", external)
	}
	if result.ExitCode != 0 || result.Metadata["external_job_id"] != runner.jobResult.Job.ID ||
		result.Metadata["external_session_id"] != runner.jobResult.Run.ID {
		t.Fatalf("result = %#v", result)
	}
	data, err := os.ReadFile(result.OutputFile)
	if err != nil || !strings.Contains(string(data), `"job_id":"job-seo-planner"`) ||
		!strings.Contains(string(data), `"output":"Finished the content plan."`) {
		t.Fatalf("artifact=%s err=%v", data, err)
	}
}

func TestHermesHarnessPersistsFailedRuntimeJobUsage(t *testing.T) {
	contexts := fakeContexts{
		context:    domain.AgentContext{ID: "hermes-default", RuntimeConnectionID: "hermes-pi"},
		connection: domain.RuntimeConnection{ID: "hermes-pi", Runtime: "hermes", Transport: "gateway"},
	}
	runner := &fakeHermesRunner{
		jobResult: hermes.JobRunResult{
			Job: hermes.Job{ID: "broken"},
			Run: hermes.JobRun{
				ID: "cron_broken_new", EndReason: "cron_complete",
				Model: "claude-fable-5-medium", BillingProvider: "custom:cliproxyapi-plus",
				InputTokens: 90, OutputTokens: 3,
			},
		},
		jobErr: fmt.Errorf("provider rejected request"),
	}
	result, err := (harness.Adapter{Contexts: contexts, Hermes: runner}).Run(t.Context(), harness.Request{
		RunID: "run-hermes-failed", OutputDirectory: t.TempDir(),
		Task:      domain.Task{ID: "task", RuntimeJobID: "broken"},
		Profile:   domain.ExecutionProfile{AgentContextID: contexts.context.ID, HarnessType: "hermes"},
		Workspace: domain.Workspace{Directory: "/srv/redline"},
	})
	if err == nil || !strings.Contains(err.Error(), "provider rejected request") || result.ExitCode != 1 {
		t.Fatalf("result=%#v err=%v", result, err)
	}
	data, readErr := os.ReadFile(result.OutputFile)
	if readErr != nil || !strings.Contains(string(data), `"input":90`) ||
		!strings.Contains(string(data), `"error":"provider rejected request"`) {
		t.Fatalf("artifact=%s err=%v", data, readErr)
	}
}

type captureRunner struct {
	command redprocess.Command
	stdin   string
}

type claudeSignedOutRunner struct{}

func (claudeSignedOutRunner) Run(_ context.Context, command redprocess.Command) (int, error) {
	_, _ = io.WriteString(command.Stdout, `{"type":"assistant","error":"authentication_failed","result":"Not logged in · Please run /login"}`)
	return 1, nil
}

type fakeContexts struct {
	context    domain.AgentContext
	connection domain.RuntimeConnection
}

func (f fakeContexts) GetAgentContext(context.Context, string) (domain.AgentContext, error) {
	return f.context, nil
}

func (f fakeContexts) GetRuntimeConnection(context.Context, string) (domain.RuntimeConnection, error) {
	return f.connection, nil
}

func (f fakeContexts) MarkRunRemoteTextOwnerOnly(context.Context, string) error {
	return nil
}

type fakeGrokBotRunner struct {
	request grokbot.RunRequest
	result  grokbot.RunResult
	err     error
}

func (f *fakeGrokBotRunner) Run(_ context.Context, request grokbot.RunRequest) (grokbot.RunResult, error) {
	f.request = request
	if request.OnExternalStarted != nil {
		_ = request.OnExternalStarted(domain.ExternalRun{
			RuntimeConnectionID: request.Connection.ID, RunID: request.RunID, SessionID: f.result.RunUUID,
		})
	}
	return f.result, f.err
}

type fakeHermesRunner struct {
	request             hermes.RunRequest
	result              hermes.RunResult
	jobResult           hermes.JobRunResult
	jobErr              error
	jobRequest          hermes.JobRunRequest
	triggeredConnection domain.RuntimeConnection
	triggeredJobID      string
}

func (f *fakeHermesRunner) Run(_ context.Context, request hermes.RunRequest) (hermes.RunResult, error) {
	f.request = request
	if request.OnExternalStarted != nil {
		_ = request.OnExternalStarted(domain.ExternalRun{
			RuntimeConnectionID: request.Connection.ID, RunID: request.RunID, SessionID: f.result.SessionID,
		})
	}
	return f.result, nil
}

func (f *fakeHermesRunner) TriggerJob(_ context.Context, connection domain.RuntimeConnection, jobID string) (hermes.Job, error) {
	f.triggeredConnection = connection
	f.triggeredJobID = jobID
	return f.jobResult.Job, nil
}

func (f *fakeHermesRunner) RunJob(_ context.Context, request hermes.JobRunRequest) (hermes.JobRunResult, error) {
	f.jobRequest = request
	if request.OnExternalStarted != nil {
		_ = request.OnExternalStarted(domain.ExternalRun{
			RuntimeConnectionID: request.Connection.ID,
			RunID:               f.jobResult.Job.ID,
			SessionID:           f.jobResult.Run.ID,
		})
	}
	return f.jobResult, f.jobErr
}

func (r *captureRunner) Run(_ context.Context, command redprocess.Command) (int, error) {
	r.command = command
	if command.Stdin != nil {
		data, _ := io.ReadAll(command.Stdin)
		r.stdin = string(data)
	}
	if command.Stdout != nil {
		_, _ = io.WriteString(command.Stdout, `{"type":"result"}`)
	}
	return 0, nil
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestCursorAdapterBuildsHeadlessCommandWithPromptOnStdin(t *testing.T) {
	runner := &captureRunner{}
	_, err := (harness.Adapter{Runner: runner}).Run(t.Context(), harness.Request{
		RunID: "run-cursor", OutputDirectory: t.TempDir(),
		Task: domain.Task{ID: "task", Prompt: "fix the flaky test"},
		Profile: domain.ExecutionProfile{
			HarnessType: "cursor-agent", Model: "composer-2.5", HarnessArgs: []string{"--mode", "plan"},
		},
		Workspace: domain.Workspace{Directory: "/tmp/work"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Sandboxed and without --force: --force overrides the sandbox.
	want := "--print --output-format stream-json --trust --sandbox enabled --workspace /tmp/work --model composer-2.5 --mode plan"
	if runner.command.Name != "cursor-agent" || strings.Join(runner.command.Args, " ") != want ||
		runner.command.Dir != "/tmp/work" || runner.stdin != "fix the flaky test" {
		t.Fatalf("command=%#v stdin=%q", runner.command, runner.stdin)
	}
	for _, arg := range runner.command.Args {
		if strings.Contains(arg, "fix the flaky test") {
			t.Fatal("the prompt must not appear in the process arguments")
		}
	}
}

// "default" would follow the CLI's own setting, which can be a model in the
// other pool, so the run is pinned to the model it was scheduled against.
func TestCursorAdapterPinsDefaultModelToAuto(t *testing.T) {
	runner := &captureRunner{}
	_, err := (harness.Adapter{Runner: runner}).Run(t.Context(), harness.Request{
		RunID: "run-cursor-default", OutputDirectory: t.TempDir(),
		Task:      domain.Task{ID: "task", Prompt: "x"},
		Profile:   domain.ExecutionProfile{HarnessType: "cursor-agent", Model: "default"},
		Workspace: domain.Workspace{Directory: "/tmp/work"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(runner.command.Args, " "), "--model auto") {
		t.Fatalf("args = %v", runner.command.Args)
	}
}

type cursorSignedOutRunner struct{}

// Recorded stderr of the Cursor CLI when its login is missing.
func (cursorSignedOutRunner) Run(_ context.Context, command redprocess.Command) (int, error) {
	_, _ = io.WriteString(command.Stderr, "Error: Authentication required. Please run 'agent login' first, or set CURSOR_API_KEY environment variable.\n")
	return 1, nil
}

type cursorTaskAuthErrorRunner struct{}

// A task whose own tool call hit an auth error: the transcript on stdout
// carries it, and the CLI itself is signed in.
func (cursorTaskAuthErrorRunner) Run(_ context.Context, command redprocess.Command) (int, error) {
	_, _ = io.WriteString(command.Stdout, `{"type":"tool_call","output":"remote: Authentication required. fatal: not authenticated; run 'agent login'"}`+"\n")
	_, _ = io.WriteString(command.Stderr, "task failed\n")
	return 1, nil
}

func TestCursorAdapterIgnoresAuthErrorsInTaskOutput(t *testing.T) {
	result, err := (harness.Adapter{Runner: cursorTaskAuthErrorRunner{}}).Run(t.Context(), harness.Request{
		RunID: "run-cursor-task-401", OutputDirectory: t.TempDir(),
		Task:      domain.Task{ID: "task", Prompt: "x"},
		Profile:   domain.ExecutionProfile{HarnessType: "cursor-agent", Model: "auto"},
		Workspace: domain.Workspace{Directory: "/tmp/work"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Failure != "" || harness.IsAuthenticationFailure(result.Failure) {
		t.Fatalf("task output misread as sign-out: %#v", result)
	}
}

func TestCursorAdapterDiagnosesSignedOutSessionAndPausesAsAuthFailure(t *testing.T) {
	result, err := (harness.Adapter{Runner: cursorSignedOutRunner{}}).Run(t.Context(), harness.Request{
		RunID: "run-cursor-signed-out", OutputDirectory: t.TempDir(),
		Task:      domain.Task{ID: "task", Prompt: "x"},
		Profile:   domain.ExecutionProfile{HarnessType: "cursor-agent", Model: "auto"},
		Workspace: domain.Workspace{Directory: "/tmp/work"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Failure != "Cursor CLI is signed out. Run `agent login`, then retry this job." ||
		!harness.IsAuthenticationFailure(result.Failure) {
		t.Fatalf("result = %#v", result)
	}
}

func TestCursorHarnessArgsCannotMoveTheRunOrItsLogin(t *testing.T) {
	for _, args := range [][]string{
		{"--api-key", "k"}, {"--api-key=k"}, {"--workspace", "/"}, {"--add-dir", "/Users"}, {"-e", "https://x"}, {"--endpoint=https://x"},
	} {
		if err := harness.ValidateHarnessArgs("cursor-agent", args); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
	if err := harness.ValidateHarnessArgs("cursor-agent", []string{"--mode", "ask", "--force"}); err != nil {
		t.Fatalf("ordinary flags rejected: %v", err)
	}
	if err := harness.ValidateHarnessArgs("codex-cli", []string{"--workspace", "/"}); err != nil {
		t.Fatalf("other harnesses are not restricted: %v", err)
	}
}

type claudeToolOutputRunner struct{}

func (claudeToolOutputRunner) Run(_ context.Context, command redprocess.Command) (int, error) {
	_, _ = io.WriteString(command.Stdout, `{"type":"user","message":{"content":[{"type":"tool_result","content":"You are not logged into any GitHub hosts. Run gh auth login"}]}}`+"\n")
	return 1, nil
}

func TestClaudeAdapterIgnoresNotLoggedInTextInToolOutput(t *testing.T) {
	result, err := (harness.Adapter{Runner: claudeToolOutputRunner{}}).Run(t.Context(), harness.Request{
		RunID: "run-tool-output", OutputDirectory: t.TempDir(),
		Task:      domain.Task{ID: "task", Prompt: "open a pr"},
		Profile:   domain.ExecutionProfile{HarnessType: "claude-code", Model: "sonnet"},
		Workspace: domain.Workspace{Directory: "/tmp/work"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Failure != "" {
		t.Fatalf("a task's own tool output was read as a signed-out session: %q", result.Failure)
	}
}

type codexOutputRunner struct{ stdout, stderr string }

func (r codexOutputRunner) Run(_ context.Context, command redprocess.Command) (int, error) {
	_, _ = io.WriteString(command.Stdout, r.stdout)
	_, _ = io.WriteString(command.Stderr, r.stderr)
	return 1, nil
}

func TestCodexAdapterReadsSignOutOnlyFromCodexItself(t *testing.T) {
	const signedOut = "Codex CLI is signed out. Run `codex login`, then retry this job."
	const toolOutput = `{"type":"item.completed","item":{"type":"command_execution","command":"gh auth status","aggregated_output":"You are not logged into any GitHub hosts. To log in, run: gh auth login","exit_code":1}}` + "\n"
	for _, test := range []struct {
		name, stdout, stderr, want string
	}{
		{name: "task command output", stdout: toolOutput +
			`{"type":"turn.failed","error":{"message":"stream disconnected before completion"}}` + "\n"},
		{name: "agent message", stdout: `{"type":"item.completed","item":{"type":"agent_message","text":"The API returns \"login required\" for anonymous users."}}` + "\n"},
		{name: "stderr", stderr: "Error: Not logged in. Run `codex login` or set CODEX_API_KEY.\n", want: signedOut},
		{name: "error event", stdout: `{"type":"error","message":"Not logged in"}` + "\n", want: signedOut},
		{name: "failed turn", stdout: `{"type":"turn.failed","error":{"message":"Login required"}}` + "\n", want: signedOut},
	} {
		t.Run(test.name, func(t *testing.T) {
			result, err := (harness.Adapter{Runner: codexOutputRunner{test.stdout, test.stderr}}).Run(t.Context(), harness.Request{
				RunID: "run-codex", OutputDirectory: t.TempDir(),
				Task:      domain.Task{ID: "task", Prompt: "open a pr"},
				Profile:   domain.ExecutionProfile{HarnessType: "codex-cli"},
				Workspace: domain.Workspace{Directory: "/tmp/work"},
			})
			if err != nil {
				t.Fatal(err)
			}
			if result.Failure != test.want {
				t.Fatalf("failure = %q, want %q", result.Failure, test.want)
			}
		})
	}
}
