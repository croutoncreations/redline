package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/croutoncreations/redline/internal/apiclient"
	"github.com/croutoncreations/redline/internal/domain"
	redprocess "github.com/croutoncreations/redline/internal/process"
)

// maxInlinePromptBytes bounds prompts read from flags or stdin so a runaway
// pipe cannot queue an unbounded task body.
const maxInlinePromptBytes = 256 * 1024

// taskFlagValues holds the flag-based task definition shared by `task add`
// (without --file) and `later`.
type taskFlagValues struct {
	name             string
	prompt           string
	promptFile       string
	profile          string
	defaultPro       string
	harness          string
	cwd              string
	taskType         string
	tier             string
	priority         int
	interval         string
	firesaleInterval string
	disabled         bool
	jsonOutput       bool
	allowDefault     bool
}

type laterResult struct {
	Task              domain.Task `json:"task"`
	ProfileResolution string      `json:"profile_resolution"`
	Repository        string      `json:"repository,omitempty"`
}

// runTaskAddFlags creates a task from flags instead of a YAML file so hooks and
// scripts can queue work without writing temporary definitions.
func runTaskAddFlags(client apiclient.Client, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("task add", flag.ContinueOnError)
	flags.SetOutput(stderr)
	values := taskFlagValues{}
	file := flags.String("file", "", "YAML definition (exclusive with task flags)")
	flags.StringVar(&values.name, "name", "", "task name")
	flags.StringVar(&values.prompt, "prompt", "", "inline agent instructions; '-' reads them from stdin")
	flags.StringVar(&values.promptFile, "prompt-file", "", "workspace-relative prompt file read when the task runs")
	flags.StringVar(&values.profile, "profile", "", "execution profile ID, or 'auto' to match the current repository")
	flags.StringVar(&values.defaultPro, "default-profile", "", "profile used when --profile auto finds no repository match (requires --allow-default-profile)")
	flags.BoolVar(&values.allowDefault, "allow-default-profile", false, "acknowledge routing to a possibly unrelated repository")
	flags.StringVar(&values.harness, "harness", "claude-code", "harness type matched by --profile auto")
	flags.StringVar(&values.cwd, "cwd", "", "directory used by --profile auto (default: current directory)")
	flags.StringVar(&values.taskType, "type", string(domain.OneOff), "one_off or recurring")
	flags.StringVar(&values.tier, "tier", string(domain.DispatchBehind), "behind, well_behind, expiring, or firesale")
	flags.StringVar(&values.firesaleInterval, "firesale-interval", "", "override the minimum interval during provider firesale, such as 10m")
	flags.IntVar(&values.priority, "priority", 50, "priority within the unlocked tier")
	flags.StringVar(&values.interval, "min-interval", "", "minimum interval between recurring runs, such as 6h or 7d")
	flags.BoolVar(&values.disabled, "disabled", false, "create the task disabled as a draft")
	flags.BoolVar(&values.jsonOutput, "json", false, "emit JSON")
	if err := flags.Parse(args); err != nil {
		return 1
	}
	if flags.NArg() != 0 {
		fmt.Fprintf(stderr, "unexpected argument %q; quote the prompt and pass it with --prompt\n", flags.Arg(0))
		return 1
	}
	if *file != "" {
		var mixed string
		flags.Visit(func(f *flag.Flag) {
			if f.Name != "file" && f.Name != "json" {
				mixed = f.Name
			}
		})
		if mixed != "" {
			fmt.Fprintf(stderr, "--file cannot be combined with --%s\n", mixed)
			return 1
		}
		request, err := readYAML(*file)
		if err != nil {
			fmt.Fprintf(stderr, "load task definition %q: %v\n", *file, err)
			return 1
		}
		var task domain.Task
		if err := client.Do(context.Background(), http.MethodPost, "/v1/tasks", request, &task); err != nil {
			fmt.Fprintf(stderr, "create task from definition %q: %v\n", *file, err)
			return 1
		}
		if values.jsonOutput {
			writeJSON(stdout, task)
		} else {
			fmt.Fprintln(stdout, "created task")
		}
		return 0
	}
	if strings.TrimSpace(values.name) == "" {
		fmt.Fprintln(stderr, "--name is required (or use --file)")
		return 1
	}
	if values.profile == "" {
		fmt.Fprintln(stderr, "--profile is required; pass a profile ID or 'auto'")
		return 1
	}
	if values.prompt == "-" {
		prompt, err := readBoundedPrompt(stdin)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		values.prompt = prompt
	}
	if len(values.prompt) > maxInlinePromptBytes {
		fmt.Fprintf(stderr, "prompt exceeds %d bytes\n", maxInlinePromptBytes)
		return 1
	}
	if strings.TrimSpace(values.prompt) == "" && strings.TrimSpace(values.promptFile) == "" {
		fmt.Fprintln(stderr, "--prompt or --prompt-file is required")
		return 1
	}
	result, err := createTaskFromFlags(context.Background(), client, values)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if values.jsonOutput {
		writeJSON(stdout, result.Task)
	} else {
		fmt.Fprintf(stdout, "created task %s (profile %s, tier %s)\n",
			result.Task.ID, result.Task.ExecutionProfileID, result.Task.DispatchTier)
	}
	return 0
}

// runLater queues free text as a one-off task for the repository in the
// current directory. It never dispatches: the scheduler admits the task only
// when the provider is behind pace and above its reserve, or its week is about to reset.
func runLater(client apiclient.Client, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("later", flag.ContinueOnError)
	flags.SetOutput(stderr)
	values := taskFlagValues{taskType: string(domain.OneOff)}
	flags.StringVar(&values.name, "name", "", "task name (default: derived from the text)")
	flags.StringVar(&values.prompt, "prompt", "", "task text; '-' reads from stdin (recommended for hooks)")
	flags.StringVar(&values.profile, "profile", "auto", "execution profile ID, or 'auto' to match the current repository")
	flags.StringVar(&values.defaultPro, "default-profile", "", "profile used when no profile matches the current repository (requires --allow-default-profile)")
	flags.BoolVar(&values.allowDefault, "allow-default-profile", false, "acknowledge routing to a possibly unrelated repository")
	flags.StringVar(&values.harness, "harness", "claude-code", "harness type matched by --profile auto")
	flags.StringVar(&values.cwd, "cwd", "", "directory used to find the repository (default: current directory)")
	flags.StringVar(&values.tier, "tier", string(domain.DispatchBehind), "behind, well_behind, expiring, or firesale")
	flags.StringVar(&values.firesaleInterval, "firesale-interval", "", "override the minimum interval during provider firesale, such as 10m")
	flags.IntVar(&values.priority, "priority", 50, "priority within the unlocked tier")
	flags.BoolVar(&values.jsonOutput, "json", false, "emit JSON")
	flags.Usage = func() {
		fmt.Fprintln(stderr, `usage: redline later [flags] "<what to do>"   (or "-" to read the text from stdin)`)
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return 1
	}
	if values.prompt != "" && flags.NArg() != 0 {
		fmt.Fprintln(stderr, "--prompt cannot be combined with positional text")
		return 1
	}
	// Flag parsing stops at "-", so anything after it would be queued as the
	// task text, "-" included, and stdin would never be read.
	if values.prompt == "" && flags.NArg() > 1 && flags.Arg(0) == "-" {
		fmt.Fprintf(stderr, "unexpected argument %q after \"-\"; put flags before it\n", flags.Arg(1))
		return 1
	}
	if values.prompt == "" {
		if flagName := flagAfterQuotedText(flags, args); flagName != "" {
			fmt.Fprintf(stderr, "unexpected flag %q after the task text; put flags before it, or use -- before the text to keep it\n", flagName)
			return 1
		}
	}
	text := values.prompt
	if text == "" {
		text = strings.Join(flags.Args(), " ")
	}
	if text == "-" {
		prompt, err := readBoundedPrompt(stdin)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		text = prompt
	}
	text = strings.TrimSpace(text)
	if text == "" {
		flags.Usage()
		return 1
	}
	if len(text) > maxInlinePromptBytes {
		fmt.Fprintf(stderr, "task text exceeds %d bytes\n", maxInlinePromptBytes)
		return 1
	}
	values.prompt = text
	if strings.TrimSpace(values.name) == "" {
		values.name = laterTaskName(text)
	}
	result, err := createTaskFromFlags(context.Background(), client, values)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if values.jsonOutput {
		writeJSON(stdout, result)
		return 0
	}
	if result.ProfileResolution == "default" {
		fmt.Fprintf(stdout, "WARNING: no matching repository profile; using default profile %s, which may target a different repository.\n", result.Task.ExecutionProfileID)
	}
	fmt.Fprintf(stdout, "Queued Redline task %s (tier %s, profile %s).\n",
		result.Task.ID, result.Task.DispatchTier, result.Task.ExecutionProfileID)
	fmt.Fprintln(stdout, "It runs only when usage is behind pace and above your reserve (released shortly before a reset),\nor just before the weekly reset when something is left. It is never forced.")
	return 0
}

// flagAfterQuotedText returns the first of this command's flags typed after
// quoted task text, where flag parsing has already stopped and would queue it
// as part of the task. Unquoted words and text after "--" are left alone.
func flagAfterQuotedText(flags *flag.FlagSet, args []string) string {
	if flags.NArg() < 2 || !strings.ContainsFunc(flags.Arg(0), unicode.IsSpace) {
		return ""
	}
	if parsed := len(args) - flags.NArg(); parsed > 0 && args[parsed-1] == "--" {
		return ""
	}
	for _, arg := range flags.Args()[1:] {
		name, found := strings.CutPrefix(arg, "-")
		name, _, _ = strings.Cut(strings.TrimPrefix(name, "-"), "=")
		if found && flags.Lookup(name) != nil {
			return arg
		}
	}
	return ""
}

func createTaskFromFlags(ctx context.Context, client apiclient.Client, values taskFlagValues) (laterResult, error) {
	profileID, resolution, repository, err := resolveTaskProfile(ctx, client, values)
	if err != nil {
		return laterResult{}, err
	}
	body := map[string]any{
		"name":                 strings.TrimSpace(values.name),
		"priority":             values.priority,
		"execution_profile_id": profileID,
		"type":                 values.taskType,
		"dispatch_tier":        values.tier,
	}
	if values.prompt != "" {
		body["prompt"] = values.prompt
	}
	if values.promptFile != "" {
		body["prompt_file"] = values.promptFile
	}
	if values.interval != "" {
		body["min_interval"] = values.interval
	}
	if values.firesaleInterval != "" {
		body["firesale_min_interval"] = values.firesaleInterval
	}
	if values.disabled {
		body["enabled"] = false
	}
	var task domain.Task
	if err := client.Do(ctx, http.MethodPost, "/v1/tasks", body, &task); err != nil {
		return laterResult{}, fmt.Errorf("create task: %w", err)
	}
	return laterResult{Task: task, ProfileResolution: resolution, Repository: repository}, nil
}

// resolveTaskProfile returns the profile ID and how it was chosen. An explicit
// ID wins. "auto" matches the git top level of cwd against profile
// repositories for the requested harness, then falls back to the default.
func resolveTaskProfile(ctx context.Context, client apiclient.Client, values taskFlagValues) (string, string, string, error) {
	if values.profile != "" && values.profile != "auto" {
		return values.profile, "explicit", "", nil
	}
	directory := values.cwd
	if directory == "" {
		var err error
		if directory, err = os.Getwd(); err != nil {
			return "", "", "", fmt.Errorf("resolve profile: %w", err)
		}
	}
	// A default is used only with its opt-in; when that is why one was ignored,
	// the failure names the missing flag.
	optIn := fmt.Sprintf("add --allow-default-profile to use --default-profile %s", values.defaultPro)
	repository, repoErr := gitTopLevel(ctx, directory)
	if repoErr == nil {
		var profiles []domain.ExecutionProfile
		if err := client.Do(ctx, http.MethodGet, "/v1/profiles", nil, &profiles); err != nil {
			return "", "", "", fmt.Errorf("list profiles: %w", err)
		}
		matches := matchRepositoryProfiles(profiles, repository, values.harness)
		switch len(matches) {
		case 1:
			return matches[0], "repository", repository, nil
		case 0:
		default:
			if values.allowDefault && values.defaultPro != "" && contains(matches, values.defaultPro) {
				// The default only breaks the tie: it uses this repository.
				return values.defaultPro, "repository", repository, nil
			}
			advice := "pass --profile or set a default profile"
			if !values.allowDefault && contains(matches, values.defaultPro) {
				advice = "pass --profile, or " + optIn
			}
			return "", "", repository, fmt.Errorf(
				"several %s profiles use %s (%s); %s",
				values.harness, repository, strings.Join(matches, ", "), advice)
		}
	}
	if values.defaultPro != "" && values.allowDefault {
		return values.defaultPro, "default", repository, nil
	}
	if repoErr != nil {
		if values.defaultPro != "" {
			return "", "", "", fmt.Errorf("%s is not inside a git repository; pass --profile, or %s", directory, optIn)
		}
		return "", "", "", fmt.Errorf("%s is not inside a git repository and no default profile is set; pass --profile or --default-profile", directory)
	}
	advice := "create one in Redline (or run /redline:setup), or pass --profile"
	if values.defaultPro != "" {
		advice += ", or " + optIn
	}
	return "", "", repository, fmt.Errorf(
		"no %s execution profile uses repository %s; %s",
		values.harness, repository, advice)
}

func matchRepositoryProfiles(profiles []domain.ExecutionProfile, repository, harness string) []string {
	want := canonicalPath(repository)
	matches := make([]string, 0)
	for _, profile := range profiles {
		if profile.HarnessType != harness || strings.TrimSpace(profile.Repository) == "" {
			continue
		}
		if samePath(canonicalPath(expandHome(profile.Repository)), want) {
			matches = append(matches, profile.ID)
		}
	}
	sort.Strings(matches)
	return matches
}

func gitTopLevel(ctx context.Context, directory string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "git", "-C", directory, "rev-parse", "--show-toplevel")
	// Inherited GIT_DIR or GIT_WORK_TREE, as in a Git hook, outrank -C.
	command.Env = redprocess.ServiceEnvironment()
	output, err := command.Output()
	if err != nil {
		return "", fmt.Errorf("find git repository for %s: %w", directory, err)
	}
	top := strings.TrimSpace(string(output))
	if top == "" {
		return "", errors.New("git returned an empty repository path")
	}
	return filepath.FromSlash(top), nil
}

func canonicalPath(path string) string {
	cleaned := filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		cleaned = resolved
	}
	return cleaned
}

// samePath compares canonical paths, case-insensitively on Windows where the
// filesystem is case-insensitive and git may report a different drive case.
// Otherwise two spellings match when they name the same directory, as paths
// differing in case do on the default macOS filesystem.
func samePath(left, right string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(left, right)
	}
	return left == right || sameFile(left, right)
}

func expandHome(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return filepath.Join(home, strings.TrimPrefix(path, "~"))
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// laterTaskName derives a short, single-line task name from free text.
func laterTaskName(text string) string {
	line := strings.TrimSpace(strings.SplitN(text, "\n", 2)[0])
	line = strings.Join(strings.Fields(line), " ")
	const limit = 60
	if utf8.RuneCountInString(line) > limit {
		runes := []rune(line)
		line = strings.TrimSpace(string(runes[:limit-3])) + "..."
	}
	return "Later: " + line
}

func readBoundedPrompt(stdin io.Reader) (string, error) {
	if stdin == nil {
		return "", errors.New("no stdin available for '-'")
	}
	data, err := io.ReadAll(io.LimitReader(stdin, maxInlinePromptBytes+1))
	if err != nil {
		return "", fmt.Errorf("read prompt from stdin: %w", err)
	}
	if len(data) > maxInlinePromptBytes {
		return "", fmt.Errorf("prompt from stdin exceeds %d bytes", maxInlinePromptBytes)
	}
	return string(data), nil
}

// runWatchEvent is one finished run, printed as a single JSON line.
type runWatchEvent struct {
	TaskID      string     `json:"task_id"`
	Task        string     `json:"task,omitempty"`
	RunID       string     `json:"run_id"`
	Status      string     `json:"status"`
	Summary     string     `json:"summary,omitempty"`
	PRURL       string     `json:"pr_url,omitempty"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
}

// runWatch prints one JSON line per run that finishes after the watch starts.
// It polls the loopback API at a modest interval; runs already finished when
// the watch starts are never reported.
func runWatch(ctx context.Context, client apiclient.Client, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("run watch", flag.ContinueOnError)
	flags.SetOutput(stderr)
	jsonl := flags.Bool("jsonl", false, "emit one JSON object per line (required)")
	interval := flags.Duration("interval", 10*time.Second, "poll interval (minimum 100ms)")
	count := flags.Int("count", 0, "exit after this many finished runs; 0 watches until interrupted")
	if err := flags.Parse(args); err != nil {
		return 1
	}
	if rejectStrayArguments(flags, stderr) {
		return 1
	}
	if !*jsonl {
		fmt.Fprintln(stderr, "usage: redline run watch --jsonl [--interval 10s] [--count N]")
		return 1
	}
	if *interval < 100*time.Millisecond || *count < 0 {
		fmt.Fprintln(stderr, "--interval must be at least 100ms and --count must not be negative")
		return 1
	}
	const pageSize = 100
	const endpoint = "/v1/runs/completions"
	var page struct {
		Cursor int64        `json:"cursor"`
		Runs   []domain.Run `json:"runs"`
	}
	if err := client.Do(ctx, http.MethodGet, endpoint+"?baseline=true", nil, &page); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	cursor := page.Cursor
	emitted := 0
	failing := false
	ticker := time.NewTicker(*interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return 0
		case <-ticker.C:
		}
		for {
			query := url.Values{"limit": {fmt.Sprint(pageSize)}, "after": {fmt.Sprint(cursor)}}
			page = struct {
				Cursor int64        `json:"cursor"`
				Runs   []domain.Run `json:"runs"`
			}{}
			if err := client.Do(ctx, http.MethodGet, endpoint+"?"+query.Encode(), nil, &page); err != nil {
				if ctx.Err() != nil {
					return 0
				}
				if !failing {
					fmt.Fprintf(stderr, "redline run watch: %v (retrying)\n", err)
					failing = true
				}
				break
			}
			failing = false
			for _, run := range page.Runs {
				writeJSONLine(stdout, runWatchEvent{
					TaskID: run.TaskID, Task: lookupTaskName(ctx, client, run.TaskID), RunID: run.ID,
					Status: string(run.State), Summary: truncateRunes(run.Summary, 200),
					PRURL: pullRequestURL(run.Artifacts), CompletedAt: run.CompletedAt,
				})
				emitted++
				if *count > 0 && emitted >= *count {
					return 0
				}
			}
			if len(page.Runs) == 0 {
				break
			}
			cursor = page.Cursor
			if len(page.Runs) < pageSize {
				break
			}
		}
	}
}

func lookupTaskName(ctx context.Context, client apiclient.Client, taskID string) string {
	var task domain.Task
	if err := client.Do(ctx, http.MethodGet, "/v1/tasks/"+url.PathEscape(taskID), nil, &task); err != nil {
		return ""
	}
	return task.Name
}

func pullRequestURL(artifacts []domain.RunArtifact) string {
	for _, artifact := range artifacts {
		if artifact.Type == "pull_request" && artifact.URL != "" {
			return artifact.URL
		}
	}
	return ""
}

func truncateRunes(value string, limit int) string {
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	runes := []rune(value)
	return strings.TrimRightFunc(string(runes[:limit-3]), unicode.IsSpace) + "..."
}
