package harness

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/croutoncreations/redline/internal/artifacts"
	redprocess "github.com/croutoncreations/redline/internal/process"
)

// HarnessAntigravity runs a job through Google's Antigravity CLI (`agy`).
const HarnessAntigravity = "antigravity"

// antigravityScratchPrefix names the private directory holding a run's
// --settings file, under os.TempDir().
const antigravityScratchPrefix = "redline-agy-"

// agyUserSettingsPath is where the Antigravity CLI keeps its own settings.
// A variable so tests can point it elsewhere.
var agyUserSettingsPath = func() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
}

// buildAntigravityCommand runs `agy` headless the way it runs for its owner:
// the CLI's own settings.json decides what the agent may do, plus one
// per-run rule that lets it create and edit files in the job's workspace.
// Without that rule a headless run cannot edit anything (it is refused, and
// agy still reports success). Commands, network access and everything else
// follow the owner's settings; a profile can widen them through harness_args,
// for example with --dangerously-skip-permissions.
//
// The prompt goes in on stdin as one stream-json message, so it never
// appears in the process list. The model is always passed, so the run draws
// on the pool it was scheduled against.
func buildAntigravityCommand(base redprocess.Command, request Request, prompt string, scratch *runScratch) (redprocess.Command, error) {
	model := strings.TrimSpace(request.Profile.Model)
	if model == "" || model == "default" {
		return redprocess.Command{}, fmt.Errorf("an antigravity profile must name its model, so the run uses the pool it was scheduled against")
	}
	settings, err := agyRunSettings(agyUserSettingsPath(), request.Workspace.Directory)
	if err != nil {
		return redprocess.Command{}, err
	}
	dir, err := scratch.dir(antigravityScratchPrefix)
	if err != nil {
		return redprocess.Command{}, fmt.Errorf("create Antigravity settings directory: %w", err)
	}
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, settings, 0o600); err != nil {
		return redprocess.Command{}, fmt.Errorf("write Antigravity run settings: %w", err)
	}
	message, err := json.Marshal(map[string]any{"event": "user", "message": map[string]string{"content": prompt}})
	if err != nil {
		return redprocess.Command{}, fmt.Errorf("encode Antigravity prompt: %w", err)
	}
	base.Name = "agy"
	if request.Profile.AgyPath != "" {
		base.Name = request.Profile.AgyPath
	}
	base.Env = redprocess.WithoutGoogleCredentials(base.Env)
	// The profile's flags come first, so Redline's own follow and win if a
	// flag is ever given twice.
	base.Args = append([]string{}, request.Profile.HarnessArgs...)
	base.Args = append(base.Args, "--input-format", "stream-json", "--output-format", "stream-json",
		"--model", model, "--settings", path)
	// --print takes the next argument as its prompt; an empty value placed
	// last makes it read the stream-json message from stdin instead.
	base.Args = append(base.Args, "--print=")
	base.Stdin = strings.NewReader(string(message) + "\n")
	return base, nil
}

// agyRunSettings is the owner's settings.json with one rule added: write
// access to the workspace. --settings replaces the CLI's settings for the
// session, so the owner's own keys are carried over rather than dropped.
// A missing file is fine; an unreadable or invalid one stops the run, since
// running without the owner's deny rules would be quietly less safe.
func agyRunSettings(userSettings, workspace string) ([]byte, error) {
	if userSettings == "" {
		return nil, fmt.Errorf("cannot find the home folder, so the Antigravity CLI's own settings (and their deny rules) cannot be carried over to the run")
	}
	settings := map[string]any{}
	{
		data, err := os.ReadFile(userSettings)
		switch {
		case err == nil:
			decoder := json.NewDecoder(strings.NewReader(string(data)))
			decoder.UseNumber()
			if err := decoder.Decode(&settings); err != nil || settings == nil {
				return nil, fmt.Errorf("read %s: it is not a JSON object; fix it (or run `agy` once to repair it), then retry this job", displayHome(userSettings))
			}
		case !os.IsNotExist(err):
			return nil, fmt.Errorf("read %s: %w", displayHome(userSettings), err)
		}
	}
	root := workspace
	if resolved, err := filepath.EvalSymlinks(workspace); err == nil {
		root = resolved
	}
	permissions, _ := settings["permissions"].(map[string]any)
	if permissions == nil {
		if _, present := settings["permissions"]; present {
			return nil, fmt.Errorf("read %s: permissions is not an object", displayHome(userSettings))
		}
		permissions = map[string]any{}
	}
	allow, _ := permissions["allow"].([]any)
	if allow == nil {
		if _, present := permissions["allow"]; present {
			return nil, fmt.Errorf("read %s: permissions.allow is not a list", displayHome(userSettings))
		}
	}
	permissions["allow"] = append(allow, "write_file("+root+")")
	settings["permissions"] = permissions
	return json.Marshal(settings)
}

// agyOutcome is what a finished agy run's stream says about it.
type agyOutcome struct {
	sawResult     bool
	model         string // the model agy's init event says it started with
	status        string
	err           string
	denied        []string
	conversation  string
	signedOut     bool
	quotaExceeded bool
	// shortLimit: the quota error named the 5-hour window, not the week.
	shortLimit bool
}

// readAgyOutcome reads the run's result event and stderr. Only the CLI's own
// result event and stderr are consulted, never tool output in the
// transcript: a task whose own command printed "not signed in" must not
// read as Antigravity being signed out.
// agyMaxEventBytes bounds one stream-json line when reading a run's outcome.
const agyMaxEventBytes = 64 * 1024 * 1024

func readAgyOutcome(outputFile, errorFile string) agyOutcome {
	var outcome agyOutcome
	// The whole stream is scanned line by line, so the first init event and
	// the last result are both seen however long the transcript is. A line
	// longer than the buffer (a huge response) ends the scan; if that line
	// was the result, the run reads as ending without one, failing closed.
	if file, err := os.Open(outputFile); err == nil {
		defer file.Close()
		scanner := bufio.NewScanner(file)
		scanner.Buffer(make([]byte, 64*1024), agyMaxEventBytes)
		for scanner.Scan() {
			// Only the init and result events matter; skip the rest
			// without decoding them.
			line := scanner.Bytes()
			if !bytes.Contains(line, []byte(`"event":"init"`)) && !bytes.Contains(line, []byte(`"event":"result"`)) {
				continue
			}
			var event struct {
				Event string `json:"event"`
				Init  *struct {
					Model string `json:"model"`
				} `json:"init"`
				Result *struct {
					ConversationID string `json:"conversation_id"`
					Status         string `json:"status"`
					Error          string `json:"error"`
					DeniedActions  []struct {
						Action string `json:"action"`
					} `json:"denied_actions"`
				} `json:"result"`
			}
			if json.Unmarshal(line, &event) != nil {
				continue
			}
			if event.Event == "init" && event.Init != nil && outcome.model == "" {
				outcome.model = event.Init.Model
			}
			if event.Event != "result" || event.Result == nil {
				continue
			}
			outcome.sawResult = true
			outcome.status = event.Result.Status
			outcome.err = event.Result.Error
			outcome.conversation = event.Result.ConversationID
			outcome.denied = outcome.denied[:0]
			for _, action := range event.Result.DeniedActions {
				if action.Action != "" && !slices.Contains(outcome.denied, action.Action) {
					outcome.denied = append(outcome.denied, action.Action)
				}
			}
		}
	}
	return outcome
}

// agyStderrEvidenceLines is how much of the end of stderr names the error
// that ended a failed run.
const agyStderrEvidenceLines = 5

// classifyAgyError reads a failed run's result error and stderr for a
// sign-out or a used-up quota. It is only called for runs that did not
// succeed: agy logs and retries transient errors in runs that then finish.
func classifyAgyError(outcome *agyOutcome, errorFile string) {
	// The result error, then only the last lines of stderr: where agy puts
	// the error that ended the run, not ones it logged and retried earlier.
	evidence := strings.ToLower(outcome.err)
	if data, err := artifacts.ReadFileTail(errorFile, 64*1024); err == nil {
		lines := strings.Split(strings.TrimSpace(string(data)), "\n")
		evidence += "\n" + strings.ToLower(strings.Join(lines[max(0, len(lines)-agyStderrEvidenceLines):], "\n"))
	}
	outcome.signedOut = strings.Contains(evidence, "authentication required. run 'agy'") ||
		strings.Contains(evidence, "not signed in; run 'agy login'") ||
		strings.Contains(evidence, "not signed in; run `agy") ||
		strings.Contains(evidence, "run 'agy login' to sign in")
	outcome.quotaExceeded = strings.Contains(evidence, "non_retryable_quota_exceeded") ||
		strings.Contains(evidence, "usage limit reached")
	outcome.shortLimit = outcome.quotaExceeded && strings.Contains(evidence, "5-hour usage limit")
}

// The run errors for a used-up Antigravity quota. The 5-hour one is told
// apart so the launch metrics can count runs the shared 5-hour window cut
// off (AntigravityShortLimitFailure).
const (
	agyQuotaFailure      = "Antigravity quota is used up for this model group; retry this job after the group's limit resets."
	agyShortLimitFailure = "Antigravity 5-hour limit reached for this model group; retry this job after the window resets."
)

// IsAntigravityShortLimitFailure reports a run error saying Antigravity's
// 5-hour window cut the run off.
func IsAntigravityShortLimitFailure(failure string) bool {
	return failure == agyShortLimitFailure
}

// antigravityFailure explains why a finished agy run failed, or returns "".
// agy exits 0 with status SUCCESS even when headless mode refused an action
// the job needed, so a refusal fails the run here.
func antigravityFailure(exitCode int, outcome agyOutcome, model string) string {
	switch {
	case outcome.model != "" && !strings.EqualFold(outcome.model, model):
		// The quota spent was not the one the run was scheduled against.
		return "Antigravity ran model " + firstLine(outcome.model) + " instead of the profile's " + model +
			"; check the agy settings and the profile's harness args, then retry this job."
	case outcome.signedOut:
		return "Antigravity CLI is signed out. Run `agy login`, then retry this job."
	case outcome.shortLimit:
		return agyShortLimitFailure
	case outcome.quotaExceeded:
		return agyQuotaFailure
	case len(outcome.denied) > 0:
		return "Antigravity refused " + strings.Join(outcome.denied, ", ") + " in headless mode, so the job did not finish. " +
			"Allow it in ~/.gemini/antigravity-cli/settings.json (permissions.allow), or add " +
			"--dangerously-skip-permissions to the profile's harness args, then retry this job."
	case exitCode != 0 && outcome.err != "":
		return "Antigravity run failed: " + firstLine(outcome.err)
	case exitCode == 0 && !outcome.sawResult:
		return "Antigravity run ended without a result."
	case exitCode == 0 && !strings.EqualFold(outcome.status, "SUCCESS"):
		detail := outcome.err
		if detail == "" {
			detail = "status " + outcome.status
		}
		return "Antigravity run failed: " + firstLine(detail)
	}
	return ""
}

// firstLine is the first line of agy's error, at most 200 bytes, with
// anything that looks like an email address removed: it is stored on the
// run and can reach notifications.
func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	line = strings.TrimSpace(line) // drops the \r of a CRLF line ending
	line = emailLike.ReplaceAllString(line, "<account>")
	if len(line) > 200 {
		cut := 200
		for cut > 0 && !utf8.RuneStart(line[cut]) {
			cut--
		}
		line = line[:cut] + "…"
	}
	return line
}

var emailLike = regexp.MustCompile(`[^\s@<>"'()]+@[^\s@<>"'()]+\.[A-Za-z]{2,}`)

// agyProfileFlags are the agy flags a profile may add (from `agy --help`,
// 1.5.30), and whether each takes a value. Anything else is refused: a bare
// word would be read as a subcommand (`logout`) or a prompt, and the flags
// Redline sets (prompt, input and output, model, settings, folders,
// conversations, remote agents and projects) must not be overridden. --agent
// is left out because an agent definition can choose its own model.
var agyProfileFlags = map[string]bool{
	"--dangerously-skip-permissions": false,
	"--disable-slash-commands":       false,
	"--sandbox":                      false,
	"--effort":                       true,
	"--json-schema":                  true,
	"--log-file":                     true,
	"--mode":                         true,
	"--print-timeout":                true,
}

// validateAntigravityHarnessArgs accepts only the flags in agyProfileFlags,
// each with its value as the next argument or after "=".
func validateAntigravityHarnessArgs(args []string) error {
	for index := 0; index < len(args); index++ {
		arg := args[index]
		name, _, joined := strings.Cut(arg, "=")
		takesValue, known := agyProfileFlags[name]
		if !known {
			return fmt.Errorf("harness_args %q is unsupported for antigravity: a profile may add only %s; Redline sends the prompt, chooses the model from the profile, and gives the run its settings and workspace",
				arg, strings.Join(sortedAgyProfileFlags(), ", "))
		}
		if takesValue && !joined {
			if index+1 >= len(args) {
				return fmt.Errorf("harness_args %s is unsupported without a value", arg)
			}
			index++
		}
	}
	return nil
}

func sortedAgyProfileFlags() []string {
	names := make([]string, 0, len(agyProfileFlags))
	for name := range agyProfileFlags {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}
