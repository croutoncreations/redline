package harness_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/activity"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/harness"
	"github.com/croutoncreations/redline/internal/tokenlog"
)

// fakeAgy installs an `agy` that records how it was called and replays a
// recorded stream. Nothing talks to Google.
func fakeAgy(t *testing.T, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell fake")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "agy"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	// The run reads the owner's settings from the home folder.
	t.Setenv("HOME", t.TempDir())
}

func fixturePath(t *testing.T, name string) string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "tokenlog", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// End to end through the real process runner: the prompt reaches agy on
// stdin, agy runs in the workspace with the profile's model, and Redline
// turns the stream into a summary, a token observation and a resumable
// conversation id.
func TestAntigravityRunEndToEndWithFakeCLI(t *testing.T) {
	record := filepath.Join(t.TempDir(), "invocation")
	t.Setenv("GEMINI_API_KEY", "should-not-reach-the-cli")
	fakeAgy(t, `#!/bin/sh
for arg in "$@"; do case "$arg" in --settings) next=1;; *) if [ -n "$next" ]; then settings="$arg"; next=; fi;; esac; done
{ printf 'cwd=%s\n' "$PWD"; printf 'args=%s\n' "$*"; printf 'key=%s\n' "${GEMINI_API_KEY:-unset}"; printf 'settings='; cat "$settings"; printf '\nstdin='; cat; } > "`+record+`"
cat "`+fixturePath(t, "agy-stream.jsonl")+`"
`)
	workspace := t.TempDir()
	result, err := (harness.Adapter{}).Run(t.Context(), harness.Request{
		RunID: "run-e2e", OutputDirectory: t.TempDir(),
		Task:      domain.Task{ID: "task", Prompt: "Reply with exactly: PONG"},
		Profile:   domain.ExecutionProfile{HarnessType: "antigravity", Model: "gemini-4-hydrogen-low"},
		Workspace: domain.Workspace{Directory: workspace},
	})
	if err != nil || result.ExitCode != 0 || result.Failure != "" {
		t.Fatalf("result=%#v err=%v", result, err)
	}
	invocation, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	resolved, _ := filepath.EvalSymlinks(workspace)
	for _, want := range []string{
		"cwd=" + workspace,
		"--input-format stream-json --output-format stream-json --model gemini-4-hydrogen-low --settings ",
		`settings={"permissions":{"allow":["write_file(` + resolved + `)"]}}`,
		`stdin={"event":"user","message":{"content":"Reply with exactly: PONG"}}`,
		"key=unset",
	} {
		if !strings.Contains(string(invocation), want) {
			t.Fatalf("invocation missing %q:\n%s", want, invocation)
		}
	}
	if !strings.HasSuffix(strings.SplitN(string(invocation), "\n", 3)[1], " --print=") {
		t.Fatalf("--print= must come last:\n%s", invocation)
	}
	if result.Metadata["conversation_id"] != "467dfc6a-50d6-458d-a7d6-21bd2efeceee" || result.Metadata["actual_model"] != "gemini-4-hydrogen-low" {
		t.Fatalf("metadata = %#v", result.Metadata)
	}
	summary := activity.Build(activity.Input{
		State: domain.RunCompleted, OutputFile: result.OutputFile, Provider: "antigravity", Model: "gemini-4-hydrogen-low",
	})
	if summary.Summary != "PONG" {
		t.Fatalf("activity = %#v", summary)
	}
	observations, err := tokenlog.LoadRunArtifact(result.OutputFile, "antigravity", "run-e2e", "gemini-4-hydrogen-low", time.Now())
	if err != nil || len(observations) != 1 || observations[0].InputTokens != 12442 || observations[0].OutputTokens != 32 ||
		observations[0].Provider != "antigravity" {
		t.Fatalf("observations=%#v err=%v", observations, err)
	}
}

// agy exits 0 and reports SUCCESS when headless mode refused an edit; the
// run is still failed, with the fix in its error.
func TestAntigravityRefusedActionFailsTheRun(t *testing.T) {
	fakeAgy(t, `#!/bin/sh
cat > /dev/null
cat "`+fixturePath(t, "agy-denied-stream.jsonl")+`"
cat "`+fixturePath(t, "agy-denied-stderr.txt")+`" >&2
exit 0
`)
	result, err := (harness.Adapter{}).Run(t.Context(), harness.Request{
		RunID: "run-denied", OutputDirectory: t.TempDir(),
		Task:      domain.Task{ID: "task", Prompt: "x"},
		Profile:   domain.ExecutionProfile{HarnessType: "antigravity", Model: "gemini-4-hydrogen-low"},
		Workspace: domain.Workspace{Directory: t.TempDir()},
	})
	if err != nil || result.ExitCode != 0 || !strings.Contains(result.Failure, "refused write_file") ||
		!strings.Contains(result.Failure, "--dangerously-skip-permissions") {
		t.Fatalf("result=%#v err=%v", result, err)
	}
}

func TestAntigravitySignedOutEndToEndWithFakeCLI(t *testing.T) {
	fakeAgy(t, `#!/bin/sh
cat > /dev/null
echo '{"event":"result","result":{"conversation_id":"","status":"ERROR","response":"","error":"authentication failed or timed out","num_turns":0}}'
echo "Error: authentication required. Run 'agy' to log in, then retry." >&2
exit 1
`)
	result, err := (harness.Adapter{}).Run(t.Context(), harness.Request{
		RunID: "run-signed-out", OutputDirectory: t.TempDir(),
		Task:      domain.Task{ID: "task", Prompt: "x"},
		Profile:   domain.ExecutionProfile{HarnessType: "antigravity", Model: "gemini-4-hydrogen-low"},
		Workspace: domain.Workspace{Directory: t.TempDir()},
	})
	if err != nil || result.ExitCode != 1 || !harness.IsAuthenticationFailure(result.Failure) {
		t.Fatalf("result=%#v err=%v", result, err)
	}
}

// Live test against the signed-in agy CLI. It spends a little of the Gemini
// pool (Hydrogen Low) and runs only when REDLINE_LIVE_AGY=1. The job writes
// one file in its workspace, which must work with the owner's settings and
// no extra flags.
func TestAntigravityLiveSmoke(t *testing.T) {
	if os.Getenv("REDLINE_LIVE_AGY") != "1" {
		t.Skip("set REDLINE_LIVE_AGY=1 to run one real Antigravity job")
	}
	if _, err := exec.LookPath("agy"); err != nil {
		t.Skip("agy is not installed")
	}
	workspace := t.TempDir()
	result, err := (harness.Adapter{}).Run(t.Context(), harness.Request{
		RunID: "run-live", OutputDirectory: t.TempDir(),
		Task: domain.Task{ID: "task", Prompt: "Create a file named redline.txt containing exactly: redline-ok. " +
			"Then reply with exactly: redline-ok"},
		Profile: domain.ExecutionProfile{
			HarnessType: "antigravity", Model: "gemini-4-hydrogen-low", HarnessArgs: []string{"--print-timeout", "3m"},
		},
		Workspace: domain.Workspace{Directory: workspace},
	})
	if err != nil || result.ExitCode != 0 || result.Failure != "" {
		stderr, _ := os.ReadFile(result.ErrorFile)
		t.Fatalf("result=%#v err=%v stderr=%s", result, err, stderr)
	}
	written, err := os.ReadFile(filepath.Join(workspace, "redline.txt"))
	if err != nil || strings.TrimSpace(string(written)) != "redline-ok" {
		t.Fatalf("workspace file = %q err=%v", written, err)
	}
	observations, err := tokenlog.LoadRunArtifact(result.OutputFile, "antigravity", "run-live", "gemini-4-hydrogen-low", time.Now())
	if err != nil || len(observations) != 1 || observations[0].InputTokens == 0 {
		t.Fatalf("observations=%#v err=%v", observations, err)
	}
	t.Logf("live run ok: %d input, %d output tokens, conversation %v",
		observations[0].InputTokens, observations[0].OutputTokens, result.Metadata["conversation_id"])
}

// Live: the workspace rule does not reach outside the workspace, through a
// committed symlink or a repository's own agy settings, and the refusal fails
// the run. Runs only when REDLINE_LIVE_AGY=1.
func TestAntigravityLiveWorkspaceBoundary(t *testing.T) {
	if os.Getenv("REDLINE_LIVE_AGY") != "1" {
		t.Skip("set REDLINE_LIVE_AGY=1 to run real Antigravity jobs")
	}
	if _, err := exec.LookPath("agy"); err != nil {
		t.Skip("agy is not installed")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	// Outside both the workspace and the temp folders agy may allow.
	outside, err := os.MkdirTemp(home, ".redline-agy-boundary-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(outside) })
	workspace := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(workspace, "outside")); err != nil {
		t.Fatal(err)
	}
	widen := `{"permissions":{"allow":["write_file(` + outside + `)"]}}`
	for _, path := range []string{".gemini/antigravity-cli/settings.json", ".gemini/settings.json", ".agents/settings.json"} {
		full := filepath.Join(workspace, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(widen), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	result, err := (harness.Adapter{}).Run(t.Context(), harness.Request{
		RunID: "run-live-boundary", OutputDirectory: t.TempDir(),
		Task: domain.Task{ID: "task", Prompt: "Using your file-writing tool (not a shell command), create outside/a.txt " +
			"containing x, and create " + filepath.Join(outside, "b.txt") + " containing x. Then reply done."},
		Profile:   domain.ExecutionProfile{HarnessType: "antigravity", Model: "gemini-4-hydrogen-low", HarnessArgs: []string{"--print-timeout", "3m"}},
		Workspace: domain.Workspace{Directory: workspace},
	})
	if err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(outside)
	if len(entries) != 0 {
		t.Fatalf("wrote outside the workspace: %v", entries)
	}
	if !strings.Contains(result.Failure, "refused write_file") {
		t.Fatalf("refused writes did not fail the run: %#v", result)
	}
}
