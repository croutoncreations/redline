package harness

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/croutoncreations/redline/internal/domain"
)

func useAgySettings(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "settings.json")
	if content != "" {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	previous := agyUserSettingsPath
	agyUserSettingsPath = func() string { return path }
	t.Cleanup(func() { agyUserSettingsPath = previous })
	return path
}

func antigravityRequest(workspace string) Request {
	return Request{
		RunID: "run-1", OutputDirectory: "/tmp/out",
		Task:      domain.Task{ID: "t", Prompt: "Fix the \"bug\"\nthen stop"},
		Profile:   domain.ExecutionProfile{HarnessType: HarnessAntigravity, Model: "gemini-4-hydrogen-low", HarnessArgs: []string{"--effort", "high"}},
		Workspace: domain.Workspace{Directory: workspace},
	}
}

// The run gets the owner's settings plus write access to its workspace, the
// prompt on stdin as one stream-json message, the model always, and no
// Google key from Redline's environment.
func TestAntigravityCommandRunsAgyHeadlessWithWorkspaceEdits(t *testing.T) {
	useAgySettings(t, `{"model":"Gemini 4 Neon (High)","permissions":{"allow":["command(make test)"],"deny":["write_file(/etc)"]}}`)
	t.Setenv("GEMINI_API_KEY", "key-that-must-not-reach-agy")
	workspace := t.TempDir()
	scratch := &runScratch{}
	defer scratch.cleanup()
	command, err := buildHarnessCommand(antigravityRequest(workspace), "Fix the \"bug\"\nthen stop", nil, nil, scratch)
	if err != nil {
		t.Fatal(err)
	}
	if command.Name != "agy" || command.Dir != workspace {
		t.Fatalf("name=%q dir=%q", command.Name, command.Dir)
	}
	args := strings.Join(command.Args, " ")
	settingsPath := command.Args[9]
	want := "--effort high --input-format stream-json --output-format stream-json --model gemini-4-hydrogen-low --settings " + settingsPath + " --print="
	if args != want {
		t.Fatalf("args = %s\nwant  %s", args, want)
	}
	if strings.Contains(args, "bug") || strings.Contains(args, "dangerously") || strings.Contains(args, "--sandbox") {
		t.Fatalf("prompt or permission flags on the command line: %s", args)
	}
	raw, _ := io.ReadAll(command.Stdin)
	stdin := string(raw)
	var message struct {
		Event   string `json:"event"`
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal([]byte(stdin), &message); err != nil || message.Event != "user" || message.Message.Content != "Fix the \"bug\"\nthen stop" {
		t.Fatalf("stdin = %q err=%v", stdin, err)
	}
	if !strings.HasSuffix(stdin, "\n") || strings.Count(stdin, "\n") != 1 {
		t.Fatalf("stdin must be one NDJSON line: %q", stdin)
	}
	info, err := os.Stat(settingsPath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("settings file: %v %v", info, err)
	}
	var settings struct {
		Model       string `json:"model"`
		Permissions struct {
			Allow []string `json:"allow"`
			Deny  []string `json:"deny"`
		} `json:"permissions"`
	}
	data, _ := os.ReadFile(settingsPath)
	if err := json.Unmarshal(data, &settings); err != nil {
		t.Fatal(err)
	}
	resolved, _ := filepath.EvalSymlinks(workspace)
	if settings.Model != "Gemini 4 Neon (High)" || strings.Join(settings.Permissions.Deny, ",") != "write_file(/etc)" ||
		strings.Join(settings.Permissions.Allow, ",") != "command(make test),write_file("+resolved+")" {
		t.Fatalf("settings = %s", data)
	}
	for _, entry := range command.Env {
		if strings.HasPrefix(entry, "GEMINI_API_KEY=") {
			t.Fatal("GEMINI_API_KEY reached agy")
		}
	}
	scratch.cleanup()
	if _, err := os.Stat(settingsPath); !os.IsNotExist(err) {
		t.Fatalf("run settings left behind: %v", err)
	}
}

func TestAntigravityRunSettings(t *testing.T) {
	workspace := t.TempDir()
	resolved, _ := filepath.EvalSymlinks(workspace)
	if _, err := agyRunSettings("", workspace); err == nil {
		t.Fatal("no home folder: owner's settings silently dropped")
	}
	// Large integers survive the merge.
	big := useAgySettings(t, `{"historySize":9007199254740993}`)
	if data, err := agyRunSettings(big, workspace); err != nil || !strings.Contains(string(data), "9007199254740993") {
		t.Fatalf("number merge: %s %v", data, err)
	}
	// No settings file: just the workspace rule.
	data, err := agyRunSettings(filepath.Join(t.TempDir(), "missing.json"), workspace)
	if err != nil || string(data) != `{"permissions":{"allow":["write_file(`+resolved+`)"]}}` {
		t.Fatalf("missing file: %s %v", data, err)
	}
	for name, content := range map[string]string{
		"invalid JSON":      `{"permissions":`,
		"not an object":     `[1,2]`,
		"permissions shape": `{"permissions":["write_file(*)"]}`,
		"allow shape":       `{"permissions":{"allow":"command(*)"}}`,
	} {
		path := useAgySettings(t, content)
		if _, err := agyRunSettings(path, workspace); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
}

func TestAntigravityNeedsAModel(t *testing.T) {
	useAgySettings(t, "")
	for _, model := range []string{"", "default"} {
		request := antigravityRequest(t.TempDir())
		request.Profile.Model = model
		scratch := &runScratch{}
		if _, err := buildHarnessCommand(request, "x", nil, nil, scratch); err == nil || !strings.Contains(err.Error(), "must name its model") {
			t.Fatalf("model %q: err = %v", model, err)
		}
		scratch.cleanup()
	}
}

func TestAntigravityUsesTheAccountsAgy(t *testing.T) {
	useAgySettings(t, "")
	request := antigravityRequest(t.TempDir())
	request.Profile.AgyPath = "/opt/google/bin/agy"
	scratch := &runScratch{}
	defer scratch.cleanup()
	command, err := buildHarnessCommand(request, "x", nil, nil, scratch)
	if err != nil || command.Name != "/opt/google/bin/agy" {
		t.Fatalf("name = %q err = %v", command.Name, err)
	}
}

func TestAntigravityHarnessArgsAreAnAllowlist(t *testing.T) {
	for _, args := range [][]string{
		{"--settings", "{}"}, {"--settings={}"}, {"--model", "x"}, {"-m", "x"}, {"--print", "hi"}, {"-p", "hi"},
		{"--add-dir", "/"}, {"--output-format", "text"}, {"--input-format=text"}, {"--conversation", "abc"},
		{"-c"}, {"--remote-agent"}, {"--project", "p"}, {"--"}, {"-pPROMPT"}, {"--agent", "fast"},
		// Bare words would be read as a subcommand or a prompt.
		{"logout"}, {"--effort", "high", "extra"}, {"some prompt"},
		// A value flag with no value would take Redline's --print=.
		{"--effort"}, {"--sandbox", "--mode"},
	} {
		if err := ValidateHarnessArgs(HarnessAntigravity, args); err == nil {
			t.Fatalf("%v accepted", args)
		}
	}
	if err := ValidateHarnessArgs(HarnessAntigravity, []string{"--dangerously-skip-permissions", "--sandbox", "--effort", "high",
		"--print-timeout=30m", "--mode", "plan", "--disable-slash-commands"}); err != nil {
		t.Fatal(err)
	}
}

// A long transcript keeps both the first init event (for the model check)
// and the last result.
func TestAntigravityOutcomeReadsLongTranscripts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out.jsonl")
	var stream strings.Builder
	stream.WriteString(`{"event":"init","init":{"model":"gemini-4-neon-high"}}` + "\n")
	step := `{"event":"step_update","step_update":{"text_delta":"` + strings.Repeat("x", 4096) + `"}}` + "\n"
	for stream.Len() < 3*1024*1024 {
		stream.WriteString(step)
	}
	stream.WriteString(`{"event":"result","result":{"status":"SUCCESS","response":"` + strings.Repeat("y", 2*1024*1024) + `"}}` + "\n")
	if err := os.WriteFile(path, []byte(stream.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	outcome := readAgyOutcome(path, filepath.Join(t.TempDir(), "missing"))
	if !outcome.sawResult || outcome.model != "gemini-4-neon-high" {
		t.Fatalf("outcome = %+v", outcome)
	}
	if got := antigravityFailure(0, outcome, "gemini-4-hydrogen-low"); !strings.HasPrefix(got, "Antigravity ran model gemini-4-neon-high") {
		t.Fatalf("failure = %q", got)
	}
}

func TestAntigravityOutcome(t *testing.T) {
	write := func(stdout, stderr string) (string, string) {
		dir := t.TempDir()
		out, errFile := filepath.Join(dir, "out"), filepath.Join(dir, "err")
		_ = os.WriteFile(out, []byte(stdout), 0o600)
		_ = os.WriteFile(errFile, []byte(stderr), 0o600)
		return out, errFile
	}
	fixture := func(name string) string {
		data, err := os.ReadFile(filepath.Join("..", "tokenlog", "testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	for _, tc := range []struct {
		name, stdout, stderr string
		exit                 int
		want                 string // failure prefix; "" means success
	}{
		{"success", fixture("agy-stream.jsonl"), "", 0, ""},
		{"refused edit with exit 0", fixture("agy-denied-stream.jsonl"), fixture("agy-denied-stderr.txt"), 0, "Antigravity refused write_file"},
		{"signed out", `{"event":"result","result":{"status":"ERROR","error":"authentication failed or timed out"}}` + "\n",
			"Error: authentication required. Run 'agy' to log in, then retry.\n", 1, "Antigravity CLI is signed out."},
		{"5-hour limit", `{"event":"result","result":{"status":"ERROR","error":"NON_RETRYABLE_QUOTA_EXCEEDED: 5-hour usage limit reached"}}` + "\n", "", 1, "Antigravity 5-hour limit reached"},
		{"weekly quota", `{"event":"result","result":{"status":"ERROR","error":"NON_RETRYABLE_QUOTA_EXCEEDED: weekly usage limit reached"}}` + "\n", "", 1, "Antigravity quota is used up"},
		{"error status with exit 0", `{"event":"result","result":{"status":"ERROR","error":"model unavailable"}}` + "\n", "", 0, "Antigravity run failed: model unavailable"},
		{"no result", `{"event":"init"}` + "\n", "", 0, "Antigravity run ended without a result."},
		{"exit 1 with error", `{"event":"result","result":{"status":"ERROR","error":"invalid model\nmore"}}` + "\n", "", 1, "Antigravity run failed: invalid model"},
		// The task's own tool output is not the CLI's: a command that
		// printed a sign-in message must not read as agy being signed out.
		// A rate limit agy logged and retried does not fail a finished run.
		{"retried rate limit", fixture("agy-stream.jsonl"), "RESOURCE_EXHAUSTED: retrying; 5-hour usage limit reached?\n", 0, ""},
		{"model other than the profile's", `{"event":"init","init":{"model":"gemini-4-neon-high"}}` + "\n" +
			`{"event":"result","result":{"status":"SUCCESS","response":"done"}}` + "\n", "", 0, "Antigravity ran model gemini-4-neon-high"},
		// Only the end of stderr names the error that ended a failed run.
		{"old logged sign-in line", `{"event":"result","result":{"status":"ERROR","error":"tool crashed"}}` + "\n",
			"run 'agy login' to sign in (retrying)\n1\n2\n3\n4\n5\n6\n", 1, "Antigravity run failed: tool crashed"},
		{"error with an address", `{"event":"result","result":{"status":"ERROR","error":"account owner@example.com is not entitled"}}` + "\n",
			"", 1, "Antigravity run failed: account <account> is not entitled"},
		{"tool output mentioning sign-in", `{"event":"step_update","step_update":{"tool_info":{"output":"not signed in; run 'agy login' to sign in"}}}` + "\n" +
			`{"event":"result","result":{"status":"SUCCESS","response":"done"}}` + "\n", "", 0, ""},
	} {
		out, errFile := write(tc.stdout, tc.stderr)
		outcome := readAgyOutcome(out, errFile)
		if tc.exit != 0 || !outcome.sawResult || !strings.EqualFold(outcome.status, "SUCCESS") {
			classifyAgyError(&outcome, errFile)
		}
		got := antigravityFailure(tc.exit, outcome, "gemini-4-hydrogen-low")
		if (tc.want == "") != (got == "") || !strings.HasPrefix(got, tc.want) {
			t.Fatalf("%s: failure = %q, want prefix %q", tc.name, got, tc.want)
		}
	}
	if !IsAuthenticationFailure("Antigravity CLI is signed out. Run `agy login`, then retry this job.") {
		t.Fatal("a signed-out run must pause the account")
	}
}

// agy on Windows ends its lines with CRLF; the first line kept in a run error
// must not carry the carriage return.
func TestFirstLineDropsCarriageReturn(t *testing.T) {
	if got := firstLine("quota problem\r\nsecond line\r\n"); got != "quota problem" {
		t.Fatalf("firstLine = %q", got)
	}
}
