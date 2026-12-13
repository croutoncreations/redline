package harness

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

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

// agyReservedArgs are flags Redline sets for an Antigravity run. A profile
// that set them could feed the run a different prompt or output format,
// replace the settings that let it edit its workspace, add folders outside
// the workspace, resume another conversation, or move the run off this
// machine onto quota Redline does not schedule. The model is the profile's
// model field, which is checked against the account's pool.
var agyReservedArgs = []string{
	"-p", "--print", "--prompt", "-i", "--prompt-interactive",
	"--input-format", "--output-format", "--settings", "--model", "--add-dir",
	"-c", "--continue", "-r", "--conversation", "--resume",
	"--project", "--new-project", "--remote-agent", "--remote-control",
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
	base.Args = []string{"--input-format", "stream-json", "--output-format", "stream-json",
		"--model", model, "--settings", path}
	base.Args = append(base.Args, request.Profile.HarnessArgs...)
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
	status        string
	err           string
	denied        []string
	conversation  string
	signedOut     bool
	quotaExceeded bool
}

// readAgyOutcome reads the run's result event and stderr. Only the CLI's own
// result event and stderr are consulted, never tool output in the
// transcript: a task whose own command printed "not signed in" must not
// read as Antigravity being signed out.
func readAgyOutcome(outputFile, errorFile string) agyOutcome {
	var outcome agyOutcome
	if data, err := artifacts.ReadFileTail(outputFile, 1024*1024); err == nil {
		scanner := bufio.NewScanner(strings.NewReader(string(data)))
		scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
		for scanner.Scan() {
			var event struct {
				Event  string `json:"event"`
				Result *struct {
					ConversationID string `json:"conversation_id"`
					Status         string `json:"status"`
					Error          string `json:"error"`
					DeniedActions  []struct {
						Action string `json:"action"`
					} `json:"denied_actions"`
				} `json:"result"`
			}
			if json.Unmarshal(scanner.Bytes(), &event) != nil || event.Event != "result" || event.Result == nil {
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

// classifyAgyError reads a failed run's result error and stderr for a
// sign-out or a used-up quota. It is only called for runs that did not
// succeed: agy logs and retries transient errors in runs that then finish.
func classifyAgyError(outcome *agyOutcome, errorFile string) {
	evidence := strings.ToLower(outcome.err)
	if data, err := artifacts.ReadFileTail(errorFile, 64*1024); err == nil {
		evidence += "\n" + strings.ToLower(string(data))
	}
	outcome.signedOut = strings.Contains(evidence, "authentication required. run 'agy'") ||
		strings.Contains(evidence, "not signed in; run 'agy login'") ||
		strings.Contains(evidence, "not signed in; run `agy") ||
		strings.Contains(evidence, "run 'agy login' to sign in")
	outcome.quotaExceeded = strings.Contains(evidence, "non_retryable_quota_exceeded") ||
		strings.Contains(evidence, "usage limit reached")
}

// antigravityFailure explains why a finished agy run failed, or returns "".
// agy exits 0 with status SUCCESS even when headless mode refused an action
// the job needed, so a refusal fails the run here.
func antigravityFailure(exitCode int, outcome agyOutcome) string {
	switch {
	case outcome.signedOut:
		return "Antigravity CLI is signed out. Run `agy login`, then retry this job."
	case outcome.quotaExceeded:
		return "Antigravity quota is used up for this model group; retry this job after the group's limit resets."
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

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return line
}

// ValidateAntigravityHarnessArgs rejects arguments Redline sets itself.
func validateAntigravityHarnessArgs(args []string) error {
	unsupported := func(name string) error {
		return fmt.Errorf("harness_args %s is unsupported for antigravity: Redline sends the prompt, chooses the model from the profile, and gives the run its settings and workspace", name)
	}
	for index, arg := range args {
		name, _, _ := strings.Cut(arg, "=")
		// "--" would turn Redline's trailing --print= into a positional.
		if name == "--" || slices.Contains(agyReservedArgs, name) {
			return unsupported(name)
		}
		// Joined short forms such as -pPROMPT or -rID.
		if len(arg) > 2 && arg[0] == '-' && arg[1] != '-' && slices.Contains(agyReservedArgs, arg[:2]) {
			return unsupported(arg[:2])
		}
		// A value flag with nothing after it would take Redline's --print=
		// as its value.
		if index == len(args)-1 && slices.Contains(agyValueFlags, arg) {
			return fmt.Errorf("harness_args %s needs a value", arg)
		}
	}
	return nil
}

// agyValueFlags take the next argument as their value (from `agy --help`).
var agyValueFlags = []string{"--agent", "--effort", "--json-schema", "--log-file", "--mode", "--print-timeout"}
