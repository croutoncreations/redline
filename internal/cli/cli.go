package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/skip2/go-qrcode"

	"github.com/croutoncreations/redline/internal/api"
	"github.com/croutoncreations/redline/internal/apiauth"
	"github.com/croutoncreations/redline/internal/apiclient"
	"github.com/croutoncreations/redline/internal/apicredits"
	"github.com/croutoncreations/redline/internal/appdir"
	"github.com/croutoncreations/redline/internal/artifacts"
	"github.com/croutoncreations/redline/internal/calibration"
	"github.com/croutoncreations/redline/internal/capacity"
	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/demo"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/harness"
	"github.com/croutoncreations/redline/internal/launchmetrics"
	"github.com/croutoncreations/redline/internal/mcpserver"
	"github.com/croutoncreations/redline/internal/pairing"
	"github.com/croutoncreations/redline/internal/relay"
	"github.com/croutoncreations/redline/internal/resetsignal"
	autoscheduler "github.com/croutoncreations/redline/internal/scheduler"
	"github.com/croutoncreations/redline/internal/store"
	"github.com/croutoncreations/redline/internal/version"
	"gopkg.in/yaml.v3"
)

type decisionResponse struct {
	Snapshot decision.UsageSnapshot `json:"snapshot"`
	Result   decision.Result        `json:"result"`
}

type schedulerResponse struct {
	Snapshot     decision.UsageSnapshot `json:"snapshot"`
	Result       decision.Result        `json:"result"`
	SelectedTask *domain.Task           `json:"selected_task,omitempty"`
	Run          *domain.Run            `json:"run,omitempty"`
}

// defaultConfigPath is the --config value when the flag is not given.
const defaultConfigPath = "redline.yaml"

func Run(args []string, stdout, stderr io.Writer, now func() time.Time) int {
	return RunWithInput(args, os.Stdin, stdout, stderr, now)
}

// RunWithInput is Run with an explicit stdin, used by commands that accept a
// prompt on standard input ("-").
func RunWithInput(args []string, stdin io.Reader, stdout, stderr io.Writer, now func() time.Time) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help") {
		writeHelp(stdout)
		return 0
	}
	global := flag.NewFlagSet("redline", flag.ContinueOnError)
	global.SetOutput(stderr)
	configPath := global.String("config", defaultConfigPath, "service configuration file")
	apiURL := global.String("api", "http://127.0.0.1:7436", "Redline service API URL")
	showVersion := global.Bool("version", false, "print the Redline version and exit")
	if err := global.Parse(args); err != nil {
		return 1
	}
	if *showVersion {
		fmt.Fprintln(stdout, version.String())
		return 0
	}
	remaining := global.Args()
	if len(remaining) == 0 {
		fmt.Fprintln(stderr, "usage: redline [--api URL] <serve|dashboard|demo|mcp|health|decision|status|calibration|capacity|metrics|token|usage|task|later|profile|scheduler|primer|run|notification|reset|firesale|candidates|pause|resume|pair|devices|relay|account|version>")
		return 1
	}
	// The public reset preview is standalone and unauthenticated. Handle it
	// before constructing the service client so it never reads a local token.
	if remaining[0] == "reset" && (len(remaining) < 2 || (remaining[1] != "redeem" && remaining[1] != "signals" && remaining[1] != "firesale")) {
		return runResetPreview(remaining[1:], stdout, stderr, now)
	}
	client := apiclient.Client{BaseURL: *apiURL, Token: clientToken(*configPath)}
	switch remaining[0] {
	case "firesale":
		return runManualFiresale(client, remaining[1:], stdout, stderr)
	case "reset":
		if remaining[1] == "firesale" {
			return runResetFiresale(client, remaining[2:], stdout, stderr)
		}
		if remaining[1] == "signals" {
			if len(remaining) != 2 {
				fmt.Fprintln(stderr, "usage: redline reset signals")
				return 1
			}
			var state resetsignal.State
			if err := client.Do(context.Background(), http.MethodGet, "/v1/reset-signals", nil, &state); err != nil {
				fmt.Fprintln(stderr, err)
				return 1
			}
			writeJSON(stdout, state)
			return 0
		}
		return runResetRedeem(client, remaining[2:], stdin, stdout, stderr, now)
	case "version":
		fmt.Fprintln(stdout, version.String())
		return 0
	case "serve":
		return runServe(remaining[1:], *configPath, stdout, stderr, now)
	case "dashboard":
		return runDashboard(client, remaining[1:], stdout, stderr, openInBrowser)
	case "demo":
		return runDemo(remaining[1:], stdout, stderr, now)
	case "mcp":
		return runMCP(client, remaining[1:], stderr)
	case "health":
		return runHealth(client, remaining[1:], stdout, stderr)
	case "decision":
		return runDecision(client, remaining[1:], stdout, stderr)
	case "status":
		return runStatus(client, remaining[1:], stdout, stderr)
	case "calibration":
		return runCalibration(client, remaining[1:], stdout, stderr)
	case "capacity":
		return runCapacity(client, remaining[1:], stdout, stderr)
	case "metrics":
		return runMetrics(client, remaining[1:], stdout, stderr)
	case "token":
		return runToken(client, remaining[1:], *configPath, stdout, stderr)
	case "usage":
		return runUsage(client, remaining[1:], stdout, stderr)
	case "task":
		if len(remaining) > 1 && remaining[1] == "add" {
			return runTaskAddFlags(client, remaining[2:], stdin, stdout, stderr)
		}
		return runResource(client, "tasks", remaining[1:], stdout, stderr)
	case "later":
		return runLater(client, remaining[1:], stdin, stdout, stderr)
	case "profile":
		return runResource(client, "profiles", remaining[1:], stdout, stderr)
	case "scheduler":
		return runScheduler(client, remaining[1:], stdout, stderr)
	case "primer":
		return runPrimer(client, remaining[1:], stdout, stderr)
	case "run":
		if len(remaining) > 1 && remaining[1] == "watch" {
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return runWatch(ctx, client, remaining[2:], stdout, stderr)
		}
		return runRuns(client, remaining[1:], stdout, stderr)
	case "notification":
		return runNotifications(client, remaining[1:], stdout, stderr)
	case "candidates":
		return runCandidates(client, remaining[1:], stdout, stderr)
	case "pause", "resume":
		return runProviderControl(client, remaining[0], remaining[1:], stdout, stderr)
	case "pair":
		return runPair(client, remaining[1:], *configPath, stdout, stderr)
	case "devices":
		return runDevices(client, remaining[1:], stdout, stderr)
	case "relay":
		return runRelay(client, remaining[1:], stdout, stderr)
	case "account":
		// Profile commands work on this Mac's files, not through the API.
		if len(remaining) > 1 && remaining[1] == "profiles" {
			return runAccountProfiles(remaining[2:], *configPath, stdout, stderr)
		}
		if len(remaining) > 1 && remaining[1] == "add-profile" {
			return runAccountAddProfile(client, remaining[2:], *configPath, stdout, stderr)
		}
		if len(remaining) > 1 && remaining[1] == "add-antigravity" {
			return runAccountAddAntigravity(client, remaining[2:], *configPath, stdout, stderr)
		}
		// API credits accounts and their keys are set up locally: keys never
		// pass through the HTTP API.
		if len(remaining) > 1 {
			switch remaining[1] {
			case "add-openai-credits":
				return runAccountAddCredits(client, config.APICreditsVendorOpenAI, remaining[2:], *configPath, stdin, stdout, stderr)
			case "add-claude-credits":
				return runAccountAddCredits(client, config.APICreditsVendorAnthropic, remaining[2:], *configPath, stdin, stdout, stderr)
			case "set-session-key":
				return runAccountSetKey(apicredits.SecretSessionKey, remaining[2:], *configPath, stdin, stdout, stderr)
			case "set-api-key":
				return runAccountSetKey(apicredits.SecretAPIKey, remaining[2:], *configPath, stdin, stdout, stderr)
			case "clear-keys":
				return runAccountClearKeys(remaining[2:], *configPath, stdout, stderr)
			}
		}
		return runAccount(client, remaining[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "unknown command %q\n", remaining[0])
		return 1
	}
}

func writeHelp(output io.Writer) {
	fmt.Fprintln(output, "Redline - budget-aware dispatch for deferred LLM work")
	fmt.Fprintln(output, "")
	fmt.Fprintln(output, "usage: redline [--api URL] [--config FILE] <command>")
	fmt.Fprintln(output, "")
	fmt.Fprintln(output, "commands: serve, dashboard, demo, mcp, health, decision, status, calibration, capacity, metrics, token,")
	fmt.Fprintln(output, "          usage, task, later, profile, scheduler, primer, run, notification, reset, candidates, pause, resume,")
	fmt.Fprintln(output, "          firesale, pair, devices, relay, account, version")
	fmt.Fprintln(output, "")
	fmt.Fprintln(output, `later "<text>"       queue a one-off task for this repository; it runs only when usage`)
	fmt.Fprintln(output, "                     is behind pace and above your reserve, or the week is about to reset")
	fmt.Fprintln(output, "primer set ...       start Claude's 5-hour window at chosen times or after every reset")
	fmt.Fprintln(output, "token rotate --yes   replace the API token and sign out every paired device")
	fmt.Fprintln(output, "firesale start       --provider ACCOUNT (--for DURATION | --until-reset)")
	fmt.Fprintln(output, "firesale stop        --provider ACCOUNT; firesale status prints JSON")
	fmt.Fprintln(output, "")
	fmt.Fprintln(output, "GitHub:  https://github.com/croutoncreations/redline")
	fmt.Fprintln(output, "Updates: https://buttondown.com/croutoncreations?utm_source=redline&utm_medium=cli&utm_campaign=redline")
}

func runResetPreview(args []string, stdout, stderr io.Writer, now func() time.Time) int {
	if len(args) == 0 || args[0] != "preview" {
		fmt.Fprintln(stderr, "usage: redline reset preview [--provider codex|antigravity] [--timeout 5s]\n       redline reset signals\n       redline reset firesale <start|stop> [--provider codex|antigravity] [--announcement KEY]\n       redline reset redeem --provider ID [--kind KIND] [--dry-run] [--json] [--yes]")
		return 1
	}
	flags := flag.NewFlagSet("reset preview", flag.ContinueOnError)
	flags.SetOutput(stderr)
	timeout := flags.Duration("timeout", 5*time.Second, "total timeout for each bounded source request")
	provider := flags.String("provider", resetsignal.ProviderCodex, "whose resets to report: codex or antigravity")
	if err := flags.Parse(args[1:]); err != nil {
		return 1
	}
	if !slices.Contains(resetsignal.Providers(), *provider) {
		fmt.Fprintf(stderr, "invalid --provider %q: must be codex or antigravity\n", *provider)
		return 1
	}
	if flags.NArg() != 0 || *timeout <= 0 || *timeout > 30*time.Second {
		fmt.Fprintln(stderr, "invalid reset preview arguments; timeout must be between 0 and 30s")
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout+time.Second)
	defer cancel()
	fetcher := resetsignal.Fetcher{
		Timeout:   *timeout,
		MaxBody:   256 << 10,
		UserAgent: "redline-reset-preview/" + version.Version + " (+https://github.com/croutoncreations/redline)",
		Now:       now,
	}
	sources := resetsignal.FetchAll(ctx, fetcher, resetsignal.SourcesFor(*provider))
	report := resetsignal.BuildReport(now(), sources)
	writeJSON(stdout, report)
	return 0
}

func runDemo(args []string, stdout, stderr io.Writer, now func() time.Time) int {
	if len(args) == 1 && args[0] == "list" {
		fmt.Fprintln(stdout, "Available Redline demo scenarios:")
		for _, scenario := range demo.Scenarios() {
			fmt.Fprintf(stdout, "  %-10s %s\n", scenario.Name, scenario.Description)
		}
		return 0
	}
	if len(args) == 0 || args[0] != "serve" {
		fmt.Fprintln(stderr, "usage: redline demo <list|serve> [--scenario NAME] [--provider claude-main|codex-main] [--listen 127.0.0.1:7446] [--state-dir DIR] [--keep] [--open] [--run-duration 1.2s]")
		return 1
	}
	flags := flag.NewFlagSet("demo serve", flag.ContinueOnError)
	flags.SetOutput(stderr)
	scenario := flags.String("scenario", "overview", "named fixture scenario")
	provider := flags.String("provider", "claude-main", "provider for decision scenarios")
	listen := flags.String("listen", "127.0.0.1:7446", "loopback listen address")
	stateDir := flags.String("state-dir", "", "new or empty isolated state directory")
	keep := flags.Bool("keep", false, "preserve temporary demo state after exit")
	openDashboard := flags.Bool("open", false, "open the demo dashboard in the default browser")
	runDuration := flags.Duration("run-duration", 0, "how long an admitted demo job stays running (default 1.2s); lengthen for recordings")
	if err := flags.Parse(args[1:]); err != nil {
		return 1
	}
	if rejectStrayArguments(flags, stderr) {
		return 1
	}
	if *runDuration < 0 || *runDuration > 10*time.Minute {
		fmt.Fprintln(stderr, "--run-duration must be between 0 and 10m")
		return 1
	}
	if err := validateDemoListen(*listen); err != nil {
		fmt.Fprintf(stderr, "redline demo serve: --listen %q: %v\n", *listen, err)
		return 1
	}
	listener, err := net.Listen("tcp", *listen)
	if err != nil {
		fmt.Fprintf(stderr, "redline demo serve: cannot listen on %s: %v\n", *listen, err)
		if addressInUse(err, runtime.GOOS) {
			fmt.Fprintf(stderr, "another process holds %s; stop it or pass --listen with a different loopback address, e.g. 127.0.0.1:0 for any free port\n", *listen)
		}
		return 1
	}
	defer listener.Close()
	root, temporary, err := prepareDemoState(*stateDir)
	if err != nil {
		fmt.Fprintf(stderr, "redline demo serve: prepare state directory (--state-dir %q): %v\n", *stateDir, err)
		return 1
	}
	if temporary && !*keep {
		defer os.RemoveAll(root)
	}
	env, err := demo.CreateForProvider(context.Background(), *scenario, *provider, root, now())
	if err != nil {
		fmt.Fprintf(stderr, "redline demo serve: create scenario %q for provider %q in %s: %v\n", *scenario, *provider, root, err)
		return 1
	}
	defer env.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	apiServer := api.NewDemoServer(env.Config, env.Database, now, env.Snapshots,
		demo.Discoverer{Now: now}, demo.Executor{Store: env.Database, Root: root, Now: now, Delay: *runDuration, Shutdown: ctx.Done()})
	server := &http.Server{Addr: *listen, Handler: apiServer, ReadHeaderTimeout: 5 * time.Second}
	serveLauncherSocket(server, listener.Addr(), root, stderr)
	address := "http://" + listener.Addr().String()
	fmt.Fprintf(stdout, "Redline demo (%s) listening on %s\n", *scenario, address)
	fmt.Fprintf(stdout, "Synthetic state: %s\n", root)
	fmt.Fprintln(stdout, "This process does not read real Redline data or invoke provider harnesses.")
	if *openDashboard {
		if err := openInBrowser(address); err != nil {
			fmt.Fprintf(stderr, "open dashboard: %v\n", err)
		}
	}
	errors := make(chan error, 1)
	go func() { errors <- server.Serve(listener) }()
	select {
	case err := <-errors:
		if err != nil && err != http.ErrServerClosed {
			fmt.Fprintln(stderr, err)
			return 1
		}
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			fmt.Fprintf(stderr, "redline demo serve: HTTP shutdown on %s: %v\n", address, err)
			return 1
		}
	}
	apiServer.Wait()
	return 0
}

// openInBrowser opens address in the platform's default browser. macOS uses
// "open", Windows uses "cmd /c start" (the leading "" argument is the empty
// window-title start expects), and everything else falls back to xdg-open,
// which most Linux desktop environments provide.
func openInBrowser(address string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", address).Start()
	case "windows":
		return exec.Command("cmd", "/c", "start", "", address).Start()
	default:
		return exec.Command("xdg-open", address).Start()
	}
}

func validateDemoListen(address string) error {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("invalid demo listen address: %w", err)
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("host %q is not an explicit loopback IP; demo mode only listens on one such as 127.0.0.1", host)
	}
	// Compare numerically: "07436" binds the same port as "7436".
	if number, err := strconv.Atoi(port); err == nil && number == 7436 {
		return fmt.Errorf("port 7436 is Redline's production port and demo mode refuses it; use 127.0.0.1:7446 or 127.0.0.1:0")
	}
	return nil
}

func prepareDemoState(requested string) (string, bool, error) {
	if requested == "" {
		root, err := os.MkdirTemp("", "redline-demo-")
		if err != nil {
			return "", false, fmt.Errorf("create temporary demo directory: %w", err)
		}
		return root, true, nil
	}
	root, err := filepath.Abs(requested)
	if err != nil {
		return "", false, fmt.Errorf("resolve %s: %w", requested, err)
	}
	if production, prodErr := appdir.Default(); prodErr == nil {
		// Windows paths are case-insensitive; filepath.Abs does not
		// canonicalize case, so compare case-insensitively there.
		sameDirectory := root == production
		if runtime.GOOS == "windows" {
			sameDirectory = strings.EqualFold(root, production)
		}
		if sameDirectory {
			return "", false, fmt.Errorf("%s is Redline's production state directory; pass a different empty directory", root)
		}
	}
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		if err := os.MkdirAll(root, 0o700); err != nil {
			return "", false, fmt.Errorf("create %s: %w", root, err)
		}
		return root, false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("read %s: %w", root, err)
	}
	if len(entries) != 0 {
		return "", false, fmt.Errorf("%s must be empty but holds %d entries; pass a new or empty directory", root, len(entries))
	}
	return root, false, nil
}

func runMetrics(client apiclient.Client, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || (args[0] != "launch" && args[0] != "rollovers") {
		fmt.Fprintln(stderr, "usage: redline metrics <launch|rollovers> [--days N] [--provider ID] [--exclude-early]")
		return 1
	}
	report := args[0]
	defaultDays := 21
	if report == "rollovers" {
		defaultDays = 56
	}
	flags := flag.NewFlagSet("metrics "+report, flag.ContinueOnError)
	flags.SetOutput(stderr)
	days := flags.Int("days", defaultDays, "report window in days")
	provider := flags.String("provider", "", "optional configured provider account")
	var excludeEarly *bool
	if report == "rollovers" {
		excludeEarly = flags.Bool("exclude-early", false, "hide early (redeemed or provider-issued) rollovers")
	}
	if err := flags.Parse(args[1:]); err != nil || *days < 1 || *days > 365 {
		if *days < 1 || *days > 365 {
			fmt.Fprintln(stderr, "--days must be between 1 and 365")
		}
		return 1
	}
	if rejectStrayArguments(flags, stderr) {
		return 1
	}
	values := url.Values{"days": {strconv.Itoa(*days)}}
	if *provider != "" {
		values.Set("provider", *provider)
	}
	if excludeEarly != nil && *excludeEarly {
		values.Set("exclude_early", "true")
	}
	var result any = &launchmetrics.Report{}
	if report == "rollovers" {
		result = &launchmetrics.RolloverReport{}
	}
	if err := client.Do(context.Background(), http.MethodGet, "/v1/metrics/"+report+"?"+values.Encode(), nil, result); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	writeJSON(stdout, result)
	return 0
}

func runMCP(client apiclient.Client, args []string, stderr io.Writer) int {
	if len(args) != 0 {
		fmt.Fprintln(stderr, "usage: redline [--api URL] mcp")
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := mcpserver.RunStdio(ctx, client); err != nil && ctx.Err() == nil {
		fmt.Fprintf(stderr, "run Redline MCP server: %v\n", err)
		return 1
	}
	return 0
}

func runCapacity(client apiclient.Client, args []string, stdout, stderr io.Writer) int {
	provider, _, ok := providerFlags("capacity", args, stderr)
	if !ok {
		return 1
	}
	var estimate capacity.EstimateResult
	path := "/v1/providers/" + url.PathEscape(provider) + "/capacity"
	if err := client.Do(context.Background(), http.MethodGet, path, nil, &estimate); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	writeJSON(stdout, estimate)
	return 0
}

func runToken(client apiclient.Client, args []string, configPath string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "rotate" {
		return runTokenRotate(args[1:], configPath, stdout, stderr)
	}
	if len(args) == 0 || args[0] != "sync" {
		fmt.Fprintln(stderr, "usage: redline token <sync --provider ID|rotate>")
		return 1
	}
	provider, _, ok := providerFlags("token sync", args[1:], stderr)
	if !ok {
		return 1
	}
	var result map[string]any
	path := "/v1/providers/" + url.PathEscape(provider) + "/token-sync"
	if err := client.Do(context.Background(), http.MethodPost, path, map[string]any{}, &result); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	writeJSON(stdout, result)
	return 0
}

func runTokenRotate(args []string, configPath string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("token rotate", flag.ContinueOnError)
	flags.SetOutput(stderr)
	confirmed := flags.Bool("yes", false, "rotate without the interactive confirmation prompt")
	if err := flags.Parse(args); err != nil {
		return 1
	}
	if rejectStrayArguments(flags, stderr) {
		return 1
	}
	resolvedPath := resolveTokenConfigPath(configPath)
	tokenPath := apiauth.TokenPath(resolvedPath)
	if !*confirmed {
		fmt.Fprintf(stderr, "Rotating %s signs out every paired browser and invalidates saved API tokens.\n", tokenPath)
		fmt.Fprintln(stderr, "Re-run with --yes to confirm.")
		return 1
	}
	// Device sessions are bound to the master token that issued them, so
	// replacing the token file is the whole rotation: no database to find,
	// and nothing left half done if it fails. The new token is intentionally
	// not printed; `pair --qr` is the supported way to hand it to a device.
	if _, err := apiauth.RotateToken(resolvedPath); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "Rotated the Redline API token at %s\n", tokenPath)
	fmt.Fprintln(stdout, "Restart Redline to apply it: every paired device, including legacy pairings, is signed out. Then run `redline pair --qr` to pair devices again.")
	return 0
}

func runCalibration(client apiclient.Client, args []string, stdout, stderr io.Writer) int {
	provider, _, ok := providerFlags("calibration", args, stderr)
	if !ok {
		return 1
	}
	var estimate calibration.Estimate
	path := "/v1/providers/" + url.PathEscape(provider) + "/calibration"
	if err := client.Do(context.Background(), http.MethodGet, path, nil, &estimate); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	writeJSON(stdout, estimate)
	return 0
}

func runHealth(client apiclient.Client, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("health", flag.ContinueOnError)
	flags.SetOutput(stderr)
	window := flags.String("window", "24h", "summary duration")
	if err := flags.Parse(args); err != nil {
		return 1
	}
	if rejectStrayArguments(flags, stderr) {
		return 1
	}
	var health domain.OperationalHealth
	path := "/v1/health/details?window=" + url.QueryEscape(*window)
	if err := client.Do(context.Background(), http.MethodGet, path, nil, &health); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	writeJSON(stdout, health)
	return 0
}

func runNotifications(client apiclient.Client, args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "test" {
		return runNotificationTest(client, args[1:], stdout, stderr)
	}
	if len(args) != 1 || args[0] != "list" {
		fmt.Fprintln(stderr, "usage: redline notification <list|test [--event TYPE|all] [--provider ID] [--push] [--json]>")
		return 1
	}
	var deliveries []domain.NotificationDelivery
	if err := client.Do(context.Background(), http.MethodGet, "/v1/notifications", nil, &deliveries); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	writeJSON(stdout, deliveries)
	return 0
}

// wsaeaddrinuse is Winsock's WSAEADDRINUSE. Windows reports it for a bind to
// a held address, and syscall.EADDRINUSE does not match it there.
const wsaeaddrinuse = syscall.Errno(10048)

// addressInUse reports whether a listen error means another process holds the
// address on the given GOOS.
func addressInUse(err error, goos string) bool {
	if errors.Is(err, syscall.EADDRINUSE) {
		return true
	}
	return goos == "windows" && errors.Is(err, wsaeaddrinuse)
}

func runServe(args []string, configPath string, stdout, stderr io.Writer, now func() time.Time) int {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.SetOutput(stderr)
	listen := flags.String("listen", "127.0.0.1:7436", "listen address")
	if err := flags.Parse(args); err != nil {
		return 1
	}
	if rejectStrayArguments(flags, stderr) {
		return 1
	}
	// Before anything can start a child process that would inherit it.
	apicredits.CaptureSessionKeyEnv()
	cfg, err := config.LoadForService(configPath)
	if err != nil {
		fmt.Fprintf(stderr, "redline serve: %v\n", err)
		return 1
	}
	for _, warning := range cfg.Warnings {
		fmt.Fprintf(stderr, "config %s: %s\n", configPath, warning)
	}
	// Claim the service boundary before RelayResolver can initialize or update
	// managed state. A losing second service therefore cannot mutate state.
	listener, err := net.Listen("tcp", *listen)
	if err != nil {
		fmt.Fprintf(stderr, "redline serve: cannot listen on %s: %v\n", *listen, err)
		if addressInUse(err, runtime.GOOS) {
			fmt.Fprintf(stderr, "another process (often a running redline service) holds %s; stop it or pass --listen with a different address\n", *listen)
		}
		return 1
	}
	defer listener.Close()
	if move, err := config.MoveConfigAccounts(configPath, now()); err != nil {
		fmt.Fprintf(stderr, "accounts stay in %s and cannot be edited from Redline: %v\n", configPath, err)
	} else {
		if len(move.Accounts) > 0 {
			fmt.Fprintf(stderr, "moved accounts %s from %s to %s (backups: %s)\n",
				strings.Join(move.Accounts, ", "), configPath, move.AccountsFile, strings.Join(move.Backups, ", "))
		}
		// Even when nothing moved here, another service may have just moved them.
		if cfg, err = config.LoadForService(configPath); err != nil {
			fmt.Fprintf(stderr, "redline serve: %v\n", err)
			return 1
		}
	}
	// From this boundary onward service components receive one deep owner, not
	// separate state, Keychain, issuer, controller, or coordinator capabilities.
	management, err := config.NewServiceRelayManager(context.Background(), cfg)
	if err != nil {
		fmt.Fprintln(stderr, "relay:", err)
		return 1
	}
	var connectionGeneration uint64
	relayManager := newRelaySupervisor(management, func(snapshot config.ResolvedRelay, tokenSource func() string) (relayDialerRun, error) {
		connectionGeneration++
		identity := config.RelayConnectionIdentity{
			URL: snapshot.URL, SessionID: snapshot.SessionID, ReconnectGeneration: snapshot.ReconnectGeneration,
			ConnectionGeneration: connectionGeneration,
		}
		management.SetConnection(identity, false)
		dialer, err := newRelayDialer(cfg, snapshot, tokenSource, listener.Addr().String(), management.TriggerRelayEntitlement, func(connected bool) {
			management.SetConnection(identity, connected)
		}, func(format string, args ...any) {
			fmt.Fprintf(stderr, format+"\n", args...)
		})
		if err != nil {
			return nil, err
		}
		return dialer.Run, nil
	})
	defer relayManager.Close()
	initialRelay := relayManager.Initial()
	switch initialRelay.Readiness {
	case config.RelayReadinessNeedsLicense:
		fmt.Fprintln(stderr, "relay: needs_license")
	case config.RelayReadinessUnavailable:
		fmt.Fprintln(stderr, "relay: unavailable (secure store unavailable)")
	}
	cfg.APIToken, err = apiauth.EnsureToken(configPath)
	if err != nil {
		fmt.Fprintf(stderr, "redline serve: prepare API token beside config %s: %v\n", configPath, err)
		return 1
	}
	database, err := store.Open(cfg.Database)
	if err != nil {
		fmt.Fprintf(stderr, "redline serve: open database %s (from config %s): %v\n", cfg.Database, configPath, err)
		return 1
	}
	defer database.Close()
	// Usage recorded before accounts were tracked belongs to the provider's
	// only account, when there is exactly one; otherwise it stays unowned.
	if _, err := database.AdoptLegacyUsage(context.Background(), cfg.LegacyUsageOwners()); err != nil {
		fmt.Fprintf(stderr, "redline serve: adopt legacy usage in %s: %v\n", cfg.Database, err)
		return 1
	}
	if err := database.RecoverInterruptedRuns(context.Background(), now()); err != nil {
		fmt.Fprintf(stderr, "redline serve: recover interrupted runs in %s: %v\n", cfg.Database, err)
		return 1
	}
	// Runs interrupted by a crash also left their scratch directories.
	harness.SweepRunScratch(now())
	if err := database.RecoverPendingNotificationDeliveries(context.Background(), now()); err != nil {
		fmt.Fprintf(stderr, "redline serve: recover pending notification deliveries in %s: %v\n", cfg.Database, err)
		return 1
	}
	cfg.ListenAddress = listener.Addr().String()
	apiServer := api.NewServerWithRelayManager(cfg, database, now, management)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// HTTP admission and handler draining precede controller/dialer cancellation.
	// Keeping relay authority services alive during the drain lets every admitted
	// management transaction finish its prepare/commit/abort protocol.
	runtimeCtx, stopRuntime := context.WithCancel(context.Background())
	defer stopRuntime()
	apiServer.StartScheduler(ctx)
	server := &http.Server{
		Addr:              *listen,
		Handler:           apiServer,
		ReadHeaderTimeout: 5 * time.Second,
	}
	serveLauncherSocket(server, listener.Addr(), filepath.Dir(apiauth.TokenPath(configPath)), stderr)
	fmt.Fprintf(stdout, "Redline API listening on http://%s\n", listener.Addr())
	fmt.Fprintf(stdout, "Open the dashboard: redline --config %s --api %s dashboard\n", shellQuote(configPath), dashboardOrigin(listener.Addr().String()))

	// Remote access is opt-in. The supervisor dials out and follows the same
	// coordinator observed by API pairing instead of retaining startup state.
	if initialRelay.CanDial() {
		fmt.Fprintf(stdout, "Relay enabled via %s\n", initialRelay.URL)
	}
	relayDone := make(chan error, 1)
	go func() { relayDone <- relayManager.Run(runtimeCtx) }()
	controllerDone := make(chan struct{})
	go func() {
		management.Run(runtimeCtx)
		close(controllerDone)
	}()

	serverDone := make(chan error, 1)
	go func() { serverDone <- server.Serve(listener) }()
	relayFinished := false
	serverFinished := false
	exitCode := 0

	select {
	case err := <-serverDone:
		serverFinished = true
		stop()
		if err != nil && err != http.ErrServerClosed {
			fmt.Fprintf(stderr, "redline serve: HTTP server on %s stopped: %v\n", listener.Addr(), err)
			exitCode = 1
		}
	case err := <-relayDone:
		relayFinished = true
		stop()
		if err != nil {
			fmt.Fprintln(stderr, "relay:", err)
			exitCode = 1
		}
	case <-ctx.Done():
	}
	// The drain budget must exceed the longest legitimate admitted operation
	// (Configure's up-to-16s hosted-attempt wait, itself bounding a 15s issuer
	// HTTP call) plus margin, or shutdown can interrupt an already-persisted
	// mutation and leave its caller without an acknowledgement.
	shutdown, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	if err := management.CloseAdmission(shutdown); err != nil {
		fmt.Fprintln(stderr, "relay management shutdown:", err)
		exitCode = 1
	}
	if !serverFinished {
		if err := server.Shutdown(shutdown); err != nil {
			fmt.Fprintf(stderr, "redline serve: HTTP shutdown on %s did not finish within 20s: %v\n", listener.Addr(), err)
			exitCode = 1
		}
		<-serverDone
	}
	apiServer.Wait()
	cancel()
	stopRuntime()
	if !relayFinished {
		if err := <-relayDone; err != nil {
			fmt.Fprintln(stderr, "relay:", err)
			exitCode = 1
		}
	}
	<-controllerDone
	return exitCode
}

// newRelayDialer builds the outbound relay leg for a service that has remote
// access enabled.
//
// The session id has already been resolved from atomically managed state rather
// than minted per start, so a phone remains paired across service restarts.
func newRelayDialer(cfg config.Config, snapshot config.ResolvedRelay, tokenSource func() string, localAddr string, signal func(relay.EntitlementSignal), connectionState func(bool), logf func(string, ...any)) (*relay.Dialer, error) {
	keypair, err := relay.LoadOrCreateKeypair(
		relay.DefaultKeypairPath(cfg.Relay.KeypairPath, cfg.Database),
	)
	if err != nil {
		return nil, err
	}
	sessionID := strings.TrimSpace(snapshot.SessionID)
	if sessionID == "" {
		return nil, fmt.Errorf("resolved relay session_id is required when dial is enabled")
	}
	return relay.NewDialer(relay.DialerOptions{
		RelayURL:               snapshot.URL,
		SessionID:              sessionID,
		Keypair:                keypair,
		EntitlementTokenSource: tokenSource,
		EntitlementSignal:      signal,
		ConnectionState:        connectionState,
		Logf:                   logf,
		// Requests are replayed against this service's own listener, so the
		// phone reaches exactly the API a local browser would. A wildcard
		// listen address becomes loopback, or the API would not trust the Host.
		Forwarder: relay.NewForwarder(dashboardOrigin(localAddr), &http.Client{Timeout: 30 * time.Second}),
	}), nil
}

// resolveTokenConfigPath returns the config path whose API token the running
// service actually uses. When the caller did not override --config, an
// installed app keeps its credential beside the standard Application Support
// configuration rather than the working directory. Both credential readers and
// `token rotate` share this so rotation can never target a different file than
// the one the service reads.
func resolveTokenConfigPath(configPath string) string {
	if _, err := apiauth.ReadToken(configPath); err == nil {
		return configPath
	}
	if configPath != defaultConfigPath {
		return configPath
	}
	dataDir, err := appdir.Default()
	if err != nil {
		return configPath
	}
	standard := filepath.Join(dataDir, "redline.yaml")
	if _, err := apiauth.ReadToken(standard); err != nil {
		return configPath
	}
	return standard
}

func clientToken(configPath string) string {
	if token := strings.TrimSpace(os.Getenv("REDLINE_API_TOKEN")); token != "" {
		return token
	}
	if token, err := apiauth.ReadToken(resolveTokenConfigPath(configPath)); err == nil {
		return token
	}
	return ""
}

func runDecision(client apiclient.Client, args []string, stdout, stderr io.Writer) int {
	provider, jsonOutput, ok := providerFlags("decision", args, stderr)
	if !ok {
		return 1
	}
	var response decisionResponse
	path := "/v1/providers/" + url.PathEscape(provider) + "/decision"
	if err := client.Do(context.Background(), http.MethodPost, path, map[string]any{}, &response); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if jsonOutput {
		writeJSON(stdout, response)
	} else {
		writeDecisionText(stdout, response)
	}
	if response.Result.Decision == decision.Unknown {
		return 2
	}
	return 0
}

func runStatus(client apiclient.Client, args []string, stdout, stderr io.Writer) int {
	provider, jsonOutput, ok := providerFlagsMissing("status", args, stderr, func() string {
		return missingProviderMessage(client)
	})
	if !ok {
		return 1
	}
	var snapshot decision.UsageSnapshot
	path := "/v1/providers/" + url.PathEscape(provider) + "/status"
	if err := client.Do(context.Background(), http.MethodGet, path, nil, &snapshot); err != nil {
		var statusErr *apiclient.StatusError
		if errors.As(err, &statusErr) && statusErr.Code == http.StatusNotFound {
			if explainNoSnapshot(client, provider, stderr) {
				return 2
			}
		}
		fmt.Fprintln(stderr, err)
		return 1
	}
	if jsonOutput {
		writeJSON(stdout, snapshot)
	} else if snapshot.Credits != nil {
		// A dollar balance has no 5-hour or weekly window to describe.
		var balance []string
		for _, row := range creditsRows(*snapshot.Credits) {
			balance = append(balance, strings.ToLower(row[0])+" "+row[1])
		}
		fmt.Fprintf(stdout, "%s: %s (observed %s)\n",
			snapshot.Provider, strings.Join(balance, ", "), snapshot.ObservedAt.Format(time.RFC3339))
	} else {
		short := "unrestricted"
		if snapshot.Short != nil {
			short = percent(snapshot.Short.Remaining) + " remaining"
		} else if snapshot.ShortWindowNotStarted {
			// Full: the provider starts the clock on first use.
			short = "100% remaining (starts on first use)"
		} else if snapshot.ShortWindowUnavailable {
			short = "unavailable (dispatch held until readable)"
		}
		window := "weekly"
		if snapshot.Weekly.Monthly() {
			window = "monthly"
		}
		weekly := percent(snapshot.Weekly.Remaining) + " " + window + " remaining"
		if snapshot.WeeklyUnavailable {
			weekly = "weekly limit not reported"
		}
		fmt.Fprintf(stdout, "%s: 5-hour %s, %s (observed %s)\n",
			snapshot.Provider, short, weekly, snapshot.ObservedAt.Format(time.RFC3339))
		for _, allowance := range snapshot.Allowances {
			if allowance.Key == "session" || allowance.Key == "weekly" {
				continue
			}
			fmt.Fprintf(stdout, "  %s: %s remaining (resets %s)\n", allowance.SourceLabel,
				percent(allowance.Remaining), allowance.ResetsAt.Format(time.RFC3339))
		}
	}
	return 0
}

// explainNoSnapshot handles a status 404 for an account that is configured but
// has no usage record yet (for example before its provider login). It reports
// the account state and recovery hint `account list` shows, and returns false
// when the account is unknown or not running (disabled at startup or pending a
// restart: the API's 404 is then about configuration, not a missing snapshot)
// so the caller prints the original error. The caller exits 2, as for an
// UNKNOWN decision: no snapshot never reads as usable.
func explainNoSnapshot(client apiclient.Client, provider string, stderr io.Writer) bool {
	var response cliAccounts
	if err := client.Do(context.Background(), http.MethodGet, "/v1/accounts", nil, &response); err != nil {
		return false
	}
	for _, account := range response.Accounts {
		if account.ID != provider {
			continue
		}
		if !account.Running {
			return false
		}
		// Same precedence as `account list`: a running account's saved
		// change (such as a disable) only applies after a restart.
		state := account.Status
		switch {
		case account.Pending != "":
			state = "pending " + account.Pending + " (restart)"
		case account.Disabled:
			state = "disabled"
		case state == "":
			state = "unknown"
		}
		fmt.Fprintf(stderr, "%s: no usage snapshot yet (account state: %s", provider, state)
		message, hint := account.diagnostic()
		if message != "" {
			fmt.Fprintf(stderr, " - %s", message)
		}
		fmt.Fprintln(stderr, ")")
		if hint != "" {
			fmt.Fprintf(stderr, "  %s\n", hint)
		}
		return true
	}
	return false
}

func runUsage(client apiclient.Client, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "refresh" {
		fmt.Fprintln(stderr, "usage: redline usage refresh --provider <name> [--json]")
		return 1
	}
	provider, jsonOutput, ok := providerFlags("usage refresh", args[1:], stderr)
	if !ok {
		return 1
	}
	var snapshot decision.UsageSnapshot
	path := "/v1/providers/" + url.PathEscape(provider) + "/refresh"
	if err := client.Do(context.Background(), http.MethodPost, path, map[string]any{}, &snapshot); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if jsonOutput {
		writeJSON(stdout, snapshot)
	} else {
		fmt.Fprintf(stdout, "refreshed %s usage observed at %s\n", snapshot.Provider, snapshot.ObservedAt.Format(time.RFC3339))
	}
	return 0
}

func runResource(
	client apiclient.Client,
	resource string,
	args []string,
	stdout, stderr io.Writer,
) int {
	if len(args) == 0 {
		commands := "add|list"
		if resource == "tasks" {
			commands = "add|list|enable|disable|retry|dispatch|delete"
		}
		fmt.Fprintf(stderr, "usage: redline %s <%s>\n", strings.TrimSuffix(resource, "s"), commands)
		return 1
	}
	switch args[0] {
	case "list":
		if !onlyJSONFlag(strings.TrimSuffix(resource, "s")+" list", args[1:], stderr) {
			return 1
		}
		var output any
		if resource == "tasks" {
			output = &[]domain.Task{}
		} else {
			output = &[]domain.ExecutionProfile{}
		}
		if err := client.Do(context.Background(), http.MethodGet, "/v1/"+resource, nil, output); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		writeJSON(stdout, output)
		return 0
	case "add":
		resourceName := strings.TrimSuffix(resource, "s")
		flags := flag.NewFlagSet(resource+" add", flag.ContinueOnError)
		flags.SetOutput(stderr)
		file := flags.String("file", "", "YAML definition")
		jsonOutput := flags.Bool("json", false, "emit JSON")
		if err := flags.Parse(args[1:]); err != nil || *file == "" {
			if *file == "" {
				fmt.Fprintln(stderr, "--file is required")
			}
			return 1
		}
		if rejectStrayArguments(flags, stderr) {
			return 1
		}
		request, err := readYAML(*file)
		if err != nil {
			fmt.Fprintf(stderr, "load %s definition %q: %v\n", resourceName, *file, err)
			return 1
		}
		var output any
		if resource == "tasks" {
			output = &domain.Task{}
		} else {
			output = &domain.ExecutionProfile{}
		}
		if err := client.Do(context.Background(), http.MethodPost, "/v1/"+resource, request, output); err != nil {
			fmt.Fprintf(stderr, "create %s from definition %q: %v\n", resourceName, *file, err)
			return 1
		}
		if *jsonOutput {
			writeJSON(stdout, output)
		} else {
			fmt.Fprintf(stdout, "created %s\n", strings.TrimSuffix(resource, "s"))
		}
		return 0
	case "delete":
		if resource == "tasks" && len(args) == 2 && (args[1] == "--help" || args[1] == "-h") {
			fmt.Fprintln(stdout, "usage: redline task delete <id>")
			return 0
		}
		if resource != "tasks" || len(args) != 2 || args[1] == "" {
			fmt.Fprintln(stderr, "usage: redline task delete <id>")
			return 1
		}
		if err := client.Do(context.Background(), http.MethodDelete, "/v1/tasks/"+url.PathEscape(args[1]), nil, nil); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "deleted task %s\n", args[1])
		return 0
	case "enable", "disable", "retry", "dispatch":
		if resource != "tasks" || len(args) < 2 {
			fmt.Fprintf(stderr, "usage: redline task %s <id> [--json]\n", args[0])
			return 1
		}
		if args[1] == "--help" || args[1] == "-h" {
			fmt.Fprintf(stdout, "usage: redline task %s <id> [--json]\n", args[0])
			return 0
		}
		if args[1] == "" || args[1] == "--json" {
			fmt.Fprintf(stderr, "usage: redline task %s <id> [--json]\n", args[0])
			return 1
		}
		flags := flag.NewFlagSet("task "+args[0], flag.ContinueOnError)
		flags.SetOutput(stderr)
		jsonOutput := flags.Bool("json", false, "emit JSON")
		if err := flags.Parse(args[2:]); err != nil {
			return 1
		}
		if flags.NArg() != 0 {
			fmt.Fprintf(stderr, "usage: redline task %s <id> [--json]\n", args[0])
			return 1
		}
		var task domain.Task
		path := "/v1/tasks/" + url.PathEscape(args[1]) + "/" + args[0]
		var body any = map[string]any{}
		var output any = &task
		if args[0] == "dispatch" {
			body = nil
			output = &map[string]any{}
		}
		if err := client.Do(context.Background(), http.MethodPost, path, body, output); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if *jsonOutput || args[0] == "dispatch" {
			writeJSON(stdout, output)
		} else {
			fmt.Fprintf(stdout, "%s task %s\n", taskControlPastTense(args[0]), task.ID)
		}
		return 0
	default:
		fmt.Fprintf(stderr, "unknown %s command %q\n", strings.TrimSuffix(resource, "s"), args[0])
		return 1
	}
}

// taskControlPastTense renders a task control verb in the past tense for the
// confirmation line. Appending "d" suits enable and disable but produces
// "retryd" for retry. The remaining control, dispatch, takes the JSON branch
// above and never reaches here.
func taskControlPastTense(action string) string {
	if action == "retry" {
		return "retried"
	}
	return action + "d"
}

func runCandidates(client apiclient.Client, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("candidates", flag.ContinueOnError)
	flags.SetOutput(stderr)
	provider := flags.String("provider", "", "provider account")
	if err := flags.Parse(args); err != nil {
		return 1
	}
	if rejectStrayArguments(flags, stderr) {
		return 1
	}
	if strings.TrimSpace(*provider) == "" {
		fmt.Fprintln(stderr, "--provider is required")
		return 1
	}
	var response map[string]any
	path := "/v1/providers/" + url.PathEscape(*provider) + "/candidates"
	if err := client.Do(context.Background(), http.MethodGet, path, nil, &response); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	writeJSON(stdout, response)
	return 0
}

func runRelay(client apiclient.Client, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: redline relay <status|signin|activate|devices|device deactivate|setup|off|deactivate>")
		return 1
	}
	requestStatus := func(method, path string, body any) int {
		var status config.RelayStatus
		if err := client.Do(context.Background(), method, path, body, &status); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		writeJSON(stdout, status)
		return 0
	}
	switch args[0] {
	case "status":
		if len(args) != 1 {
			fmt.Fprintln(stderr, "usage: redline relay status")
			return 1
		}
		return requestStatus(http.MethodGet, "/v1/relay/status", nil)
	case "signin":
		flags := flag.NewFlagSet("relay signin", flag.ContinueOnError)
		flags.SetOutput(stderr)
		label := flags.String("label", "", "name shown for this computer on your Crouton HQ account")
		noBrowser := flags.Bool("no-browser", false, "print the sign-in link instead of opening it")
		if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 {
			return 1
		}
		return runRelaySignIn(client, *label, !*noBrowser, stdout, stderr, relaySignInPollInterval)
	case "activate":
		if len(args) < 2 || args[1] == "" {
			fmt.Fprintln(stderr, "usage: redline relay activate <key> [--label LABEL]")
			return 1
		}
		flags := flag.NewFlagSet("relay activate", flag.ContinueOnError)
		flags.SetOutput(stderr)
		label := flags.String("label", "", "optional device label")
		if err := flags.Parse(args[2:]); err != nil || flags.NArg() != 0 {
			return 1
		}
		licenseKey := args[1]
		var status config.RelayStatus
		if err := client.Do(context.Background(), http.MethodPost, "/v1/relay/configure", config.RelayConfigureRequest{
			Mode: config.RelayModeHosted, LicenseKey: licenseKey, Label: *label,
		}, &status); err != nil {
			fmt.Fprintln(stderr, strings.ReplaceAll(err.Error(), licenseKey, "[REDACTED]"))
			return 1
		}
		var redacted bytes.Buffer
		writeJSON(&redacted, status)
		_, _ = fmt.Fprint(stdout, strings.ReplaceAll(redacted.String(), licenseKey, "[REDACTED]"))
		return 0
	case "devices":
		if len(args) != 1 {
			fmt.Fprintln(stderr, "usage: redline relay devices")
			return 1
		}
		var response struct {
			Devices []relay.Activation `json:"devices"`
		}
		if err := client.Do(context.Background(), http.MethodGet, "/v1/relay/devices", nil, &response); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		writeJSON(stdout, response.Devices)
		return 0
	case "device":
		if len(args) != 3 || args[1] != "deactivate" || !validCLIActivationID(args[2]) {
			fmt.Fprintln(stderr, "usage: redline relay device deactivate <id>")
			return 1
		}
		path := "/v1/relay/devices/" + url.PathEscape(args[2])
		if err := client.Do(context.Background(), http.MethodDelete, path, nil, nil); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintln(stdout, "relay device deactivated")
		return 0
	case "setup":
		flags := flag.NewFlagSet("relay setup", flag.ContinueOnError)
		flags.SetOutput(stderr)
		relayURL := flags.String("url", "", "self-hosted relay URL")
		if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 || *relayURL == "" {
			if *relayURL == "" {
				fmt.Fprintln(stderr, "--url is required")
			}
			return 1
		}
		return requestStatus(http.MethodPost, "/v1/relay/configure", config.RelayConfigureRequest{Mode: config.RelayModeSelfHosted, URL: *relayURL})
	case "off":
		if len(args) != 1 {
			fmt.Fprintln(stderr, "usage: redline relay off")
			return 1
		}
		return requestStatus(http.MethodPost, "/v1/relay/configure", config.RelayConfigureRequest{Mode: config.RelayModeOff})
	case "deactivate":
		if len(args) != 1 {
			fmt.Fprintln(stderr, "usage: redline relay deactivate")
			return 1
		}
		return requestStatus(http.MethodPost, "/v1/relay/deactivate", map[string]any{})
	default:
		fmt.Fprintf(stderr, "unknown relay command %q\n", args[0])
		return 1
	}
}

var relaySignInPollInterval = 2 * time.Second

// runRelaySignIn asks the service to start "Sign in on this Mac", opens the
// Crouton HQ approval page, and waits while the service finishes in the
// background. The CLI never sees the device code or the issued credential.
func runRelaySignIn(client apiclient.Client, label string, openBrowser bool, stdout, stderr io.Writer, interval time.Duration) int {
	var status config.RelaySignInStatus
	if err := client.Do(context.Background(), http.MethodPost, "/v1/relay/signin", map[string]string{"label": label}, &status); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "Confirm this code in your browser: %s\n%s\n", status.UserCode, status.VerificationURL)
	if openBrowser && status.VerificationURL != "" {
		if err := openInBrowser(status.VerificationURL); err != nil {
			fmt.Fprintln(stderr, "Couldn't open a browser; open the link above.")
		}
	}
	for status.Phase == config.RelaySignInWaiting {
		time.Sleep(interval)
		if err := client.Do(context.Background(), http.MethodGet, "/v1/relay/signin", nil, &status); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	if status.Phase != config.RelaySignInComplete {
		message := status.Error
		if message == "" {
			message = "sign-in did not finish"
		}
		fmt.Fprintln(stderr, message)
		return 1
	}
	if status.Email != "" {
		fmt.Fprintf(stdout, "Signed in as %s.\n", status.Email)
	}
	if status.Relay != nil {
		writeJSON(stdout, *status.Relay)
	}
	return 0
}

func validCLIActivationID(id string) bool {
	if id == "" || len(id) > 512 {
		return false
	}
	for _, character := range id {
		if (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') || (character >= '0' && character <= '9') || character == '_' || character == '-' {
			continue
		}
		return false
	}
	return true
}

func runPair(client apiclient.Client, args []string, configPath string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("pair", flag.ContinueOnError)
	flags.SetOutput(stderr)
	qrOutput := flags.Bool("qr", false, "print a terminal pairing QR code")
	host := flags.String("host", "", "Tailscale MagicDNS hostname")
	port := flags.Int("port", 443, "Tailscale Serve HTTPS port")
	relayOnly := flags.Bool("relay-only", false, "emit a relay-only code even when a tailnet host is available")
	if err := flags.Parse(args); err != nil {
		return 1
	}
	if rejectStrayArguments(flags, stderr) {
		return 1
	}
	if !*qrOutput {
		fmt.Fprintln(stderr, "--qr is required")
		return 1
	}
	if *port < 1 || *port > 65535 {
		fmt.Fprintln(stderr, "--port must be between 1 and 65535")
		return 1
	}
	_ = configPath // Pairing state belongs to the authenticated running service.
	var code struct {
		Token        string                     `json:"pairing_token"`
		ExpiresAt    time.Time                  `json:"expires_at"`
		PairingURL   string                     `json:"pairing_url"`
		Routes       []pairing.Route            `json:"routes"`
		Endpoint     string                     `json:"endpoint"`
		RelayStatus  string                     `json:"relay_status"`
		RelayRefusal pairing.RelayRefusalReason `json:"relay_refusal"`
	}
	request := map[string]any{"host": *host, "port": *port, "relay_only": *relayOnly}
	if err := client.Do(context.Background(), http.MethodPost, "/v1/pairing", request, &code); err != nil {
		fmt.Fprintln(stderr, "create pairing token:", err)
		return 1
	}
	fmt.Fprintf(stdout, "Relay: %s\n", strings.ReplaceAll(code.RelayStatus, "_", " "))
	if code.RelayRefusal != "" {
		fmt.Fprintf(stdout, "Relay route unavailable: %s\n", strings.ReplaceAll(string(code.RelayRefusal), "_", " "))
	}
	if code.Token == "" || code.PairingURL == "" || !code.ExpiresAt.After(time.Now()) {
		fmt.Fprintln(stderr, "create pairing token: service returned an invalid pairing credential or no usable route")
		return 1
	}
	qr, err := qrcode.New(code.PairingURL, qrcode.Medium)
	if err != nil {
		fmt.Fprintln(stderr, "create pairing QR:", err)
		return 1
	}
	// Says exactly which routes the code offers, because "from a device on
	// your tailnet" was wrong for two of the three.
	hasDirect, hasRelay := false, false
	for _, route := range code.Routes {
		hasDirect = hasDirect || route == pairing.RouteDirect
		hasRelay = hasRelay || route == pairing.RouteRelay
	}
	switch {
	case hasDirect && hasRelay:
		fmt.Fprintf(stdout, "Scan this QR code to pair — pairs over your tailnet (%s) and falls back to the relay:\n", code.Endpoint)
	case hasDirect:
		fmt.Fprintf(stdout, "Scan this QR code to pair — pairs over your tailnet (%s):\n", code.Endpoint)
	default:
		fmt.Fprintln(stdout, "Scan this QR code to pair — pairs over the relay only:")
	}
	renderTerminalQR(stdout, qr.Bitmap())
	fmt.Fprintln(stdout, "WARNING: This QR contains a pairing credential that grants device control. Keep it private; revoke the device session or rotate the API token if exposed.")
	return 0
}

func renderTerminalQR(output io.Writer, bitmap [][]bool) {
	const margin = 2
	width := 0
	if len(bitmap) > 0 {
		width = len(bitmap[0])
	}
	blank := strings.Repeat(" ", width+2*margin)
	for range margin / 2 {
		fmt.Fprintln(output, blank)
	}
	for y := -margin; y < len(bitmap)+margin; y += 2 {
		for x := -margin; x < width+margin; x++ {
			// go-qrcode sets bitmap[y][x] true for DARK modules ("bitmap[y][x]
			// is true if the pixel at (x, y) is set"), so the cell value is
			// used directly. Negating it inverted the code — rendering the
			// quiet zone as solid ink — which scanners cannot read.
			top := y >= 0 && y < len(bitmap) && x >= 0 && x < len(bitmap[y]) && bitmap[y][x]
			bottom := y+1 >= 0 && y+1 < len(bitmap) && x >= 0 && x < len(bitmap[y+1]) && bitmap[y+1][x]
			switch {
			case top && bottom:
				fmt.Fprint(output, "█")
			case top:
				fmt.Fprint(output, "▀")
			case bottom:
				fmt.Fprint(output, "▄")
			default:
				fmt.Fprint(output, " ")
			}
		}
		fmt.Fprintln(output)
	}
}

func runProviderControl(
	client apiclient.Client,
	control string,
	args []string,
	stdout, stderr io.Writer,
) int {
	provider, jsonOutput, ok := providerFlags(control, args, stderr)
	if !ok {
		return 1
	}
	var response map[string]any
	path := "/v1/providers/" + url.PathEscape(provider) + "/" + control
	if err := client.Do(context.Background(), http.MethodPost, path, map[string]any{}, &response); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if jsonOutput {
		writeJSON(stdout, response)
		return 0
	}
	verb := "paused"
	if control == "resume" {
		verb = "resumed"
	}
	fmt.Fprintf(stdout, "%s %s\n", verb, provider)
	return 0
}

func runScheduler(client apiclient.Client, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: redline scheduler <enable|disable|evaluate|execute|history|attempts|status>")
		return 1
	}
	if args[0] == "enable" || args[0] == "disable" {
		if len(args) != 1 {
			fmt.Fprintln(stderr, "usage: redline scheduler enable|disable (applies to all enabled tasks)")
			return 1
		}
		var status autoscheduler.Status
		if err := client.Do(context.Background(), http.MethodPost, "/v1/scheduler/"+args[0], nil, &status); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		writeJSON(stdout, status)
		return 0
	}
	if args[0] == "status" {
		if !onlyJSONFlag("scheduler status", args[1:], stderr) {
			return 1
		}
		var status autoscheduler.Status
		if err := client.Do(context.Background(), http.MethodGet, "/v1/scheduler/status", nil, &status); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		writeJSON(stdout, status)
		return 0
	}
	if args[0] == "history" {
		provider, _, ok := providerFlags("scheduler history", args[1:], stderr)
		if !ok {
			return 1
		}
		var records []domain.SchedulerDecision
		path := "/v1/scheduler/decisions?provider=" + url.QueryEscape(provider)
		if err := client.Do(context.Background(), http.MethodGet, path, nil, &records); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		writeJSON(stdout, records)
		return 0
	}
	if args[0] == "attempts" {
		provider, _, ok := providerFlags("scheduler attempts", args[1:], stderr)
		if !ok {
			return 1
		}
		var attempts []domain.DispatchAttempt
		path := "/v1/scheduler/attempts?provider=" + url.QueryEscape(provider)
		if err := client.Do(context.Background(), http.MethodGet, path, nil, &attempts); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		writeJSON(stdout, attempts)
		return 0
	}
	if args[0] != "evaluate" && args[0] != "execute" {
		fmt.Fprintf(stderr, "unknown scheduler command %q\n", args[0])
		return 1
	}
	command := args[0]
	flags := flag.NewFlagSet("scheduler "+command, flag.ContinueOnError)
	flags.SetOutput(stderr)
	provider := flags.String("provider", "", "configured provider name")
	revision := flags.String("revision", "", "current repository revision")
	jsonOutput := flags.Bool("json", false, "emit JSON")
	if err := flags.Parse(args[1:]); err != nil || *provider == "" {
		if *provider == "" {
			fmt.Fprintln(stderr, "--provider is required")
		}
		return 1
	}
	if rejectStrayArguments(flags, stderr) {
		return 1
	}
	var response schedulerResponse
	body := map[string]string{"provider_account_id": *provider, "current_revision": *revision}
	if err := client.Do(context.Background(), http.MethodPost, "/v1/scheduler/"+command, body, &response); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if *jsonOutput {
		writeJSON(stdout, response)
	} else {
		writeDecisionText(stdout, decisionResponse{Snapshot: response.Snapshot, Result: response.Result})
		if response.SelectedTask == nil {
			fmt.Fprintln(stdout, "Selected task:                none")
		} else {
			fmt.Fprintf(stdout, "Selected task:                %s (%s)\n", response.SelectedTask.Name, response.SelectedTask.ID)
		}
	}
	return 0
}

func runRuns(client apiclient.Client, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: redline run <list|show|events|logs|watch>")
		return 1
	}
	switch args[0] {
	case "list":
		if !onlyJSONFlag("run list", args[1:], stderr) {
			return 1
		}
		var runs []domain.Run
		if err := client.Do(context.Background(), http.MethodGet, "/v1/runs", nil, &runs); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		writeJSON(stdout, runs)
		return 0
	case "show":
		if len(args) < 2 {
			fmt.Fprintln(stderr, "usage: redline run show <id>")
			return 1
		}
		if !onlyJSONFlag("run show", args[2:], stderr) {
			return 1
		}
		var run domain.Run
		if err := client.Do(context.Background(), http.MethodGet, "/v1/runs/"+url.PathEscape(args[1]), nil, &run); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		writeJSON(stdout, run)
		return 0
	case "events":
		if len(args) < 2 {
			fmt.Fprintln(stderr, "usage: redline run events <id> [--limit N]")
			return 1
		}
		flags := flag.NewFlagSet("run events", flag.ContinueOnError)
		flags.SetOutput(stderr)
		limit := flags.Int("limit", 100, "maximum number of events")
		if err := flags.Parse(args[2:]); err != nil || *limit <= 0 {
			if *limit <= 0 {
				fmt.Fprintln(stderr, "--limit must be positive")
			}
			return 1
		}
		if rejectStrayArguments(flags, stderr) {
			return 1
		}
		path := "/v1/runs/" + url.PathEscape(args[1]) + "/events?limit=" + strconv.Itoa(*limit)
		var events []domain.RunEvent
		if err := client.Do(context.Background(), http.MethodGet, path, nil, &events); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		writeJSON(stdout, events)
		return 0
	case "logs":
		if len(args) < 2 {
			fmt.Fprintln(stderr, "usage: redline run logs <id> [--stream STREAM] [--tail-bytes N]")
			return 1
		}
		flags := flag.NewFlagSet("run logs", flag.ContinueOnError)
		flags.SetOutput(stderr)
		stream := flags.String("stream", "stdout", "stdout, stderr, prepare_stdout, prepare_stderr, finalize_stdout, finalize_stderr, usage_limit_stdout, or usage_limit_stderr")
		tailBytes := flags.Int64("tail-bytes", 32*1024, "maximum bytes from the end of the log")
		jsonOutput := flags.Bool("json", false, "emit JSON metadata and content")
		if err := flags.Parse(args[2:]); err != nil || !validRunLogStream(*stream) || *tailBytes <= 0 {
			if !validRunLogStream(*stream) {
				fmt.Fprintln(stderr, "--stream is not supported")
			}
			if *tailBytes <= 0 {
				fmt.Fprintln(stderr, "--tail-bytes must be positive")
			}
			return 1
		}
		if rejectStrayArguments(flags, stderr) {
			return 1
		}
		path := "/v1/runs/" + url.PathEscape(args[1]) + "/logs?stream=" + url.QueryEscape(*stream) +
			"&tail_bytes=" + strconv.FormatInt(*tailBytes, 10)
		var tail artifacts.Tail
		if err := client.Do(context.Background(), http.MethodGet, path, nil, &tail); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if *jsonOutput {
			writeJSON(stdout, tail)
		} else {
			fmt.Fprint(stdout, tail.Content)
		}
		return 0
	default:
		fmt.Fprintf(stderr, "unknown run command %q\n", args[0])
		return 1
	}
}

func validRunLogStream(stream string) bool {
	switch stream {
	case "stdout", "stderr", "prepare_stdout", "prepare_stderr", "finalize_stdout", "finalize_stderr",
		"usage_limit_stdout", "usage_limit_stderr":
		return true
	default:
		return false
	}
}

// onlyJSONFlag checks the arguments of a command that takes no options and
// always prints JSON. --json is accepted because it has never been an error.
func onlyJSONFlag(name string, args []string, stderr io.Writer) bool {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Bool("json", true, "emit JSON (always on)")
	return flags.Parse(args) == nil && !rejectStrayArguments(flags, stderr)
}

func providerFlags(name string, args []string, stderr io.Writer) (string, bool, bool) {
	return providerFlagsMissing(name, args, stderr, nil)
}

// missingProviderMessage explains a missing --provider with the configured
// account IDs, read through the local API. If the API is unreachable it falls
// back to a short hint.
func missingProviderMessage(client apiclient.Client) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var response cliAccounts
	if err := client.Do(ctx, http.MethodGet, "/v1/accounts", nil, &response); err == nil {
		ids := make([]string, 0, len(response.Accounts))
		for _, account := range response.Accounts {
			if account.ID != "" {
				ids = append(ids, account.ID)
			}
		}
		if len(ids) > 0 {
			return "--provider is required (one of: " + strings.Join(ids, ", ") + "; see `redline account list`)"
		}
	}
	return "--provider is required; run `redline account list` to see account IDs"
}

// providerFlagsMissing is providerFlags with a custom message for a missing
// --provider; a nil missing keeps the plain message.
func providerFlagsMissing(name string, args []string, stderr io.Writer, missing func() string) (string, bool, bool) {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(stderr)
	provider := flags.String("provider", "", "configured provider name")
	jsonOutput := flags.Bool("json", false, "emit JSON")
	if err := flags.Parse(args); err != nil {
		return "", false, false
	}
	if *provider == "" {
		message := "--provider is required"
		if missing != nil {
			message = missing()
		}
		fmt.Fprintln(stderr, message)
		return "", false, false
	}
	if rejectStrayArguments(flags, stderr) {
		return "", false, false
	}
	return *provider, *jsonOutput, true
}

func readYAML(path string) (any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read file: %w; check the --file path and permissions", err)
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	// Skip empty documents, such as a leading "---", before the definition.
	var value any
	for value == nil {
		err := decoder.Decode(&value)
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("decode YAML: %w; fix the YAML syntax in the file", err)
		}
	}
	// Only one definition is created, so content after it must not be dropped
	// silently. Empty documents, as a trailing "---" leaves, are harmless.
	for {
		var extra any
		err := decoder.Decode(&extra)
		if errors.Is(err, io.EOF) {
			return value, nil
		}
		if err != nil {
			return nil, fmt.Errorf("decode YAML: %w; fix the YAML syntax in the file", err)
		}
		if extra != nil {
			return nil, errors.New("decode YAML: the file holds more than one document; put each definition in its own file")
		}
	}
}

func writeJSON(writer io.Writer, value any) {
	encoder := json.NewEncoder(writer)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(value)
}

// writeJSONLine writes one compact JSON object followed by a newline.
func writeJSONLine(writer io.Writer, value any) {
	_ = json.NewEncoder(writer).Encode(value)
}

func writeDecisionText(w io.Writer, response decisionResponse) {
	s, r := response.Snapshot, response.Result
	window := "Weekly"
	if s.Weekly.Monthly() {
		window = "Monthly"
	}
	rows := [][2]string{
		{"Provider", s.Provider}, {"Observed at", s.ObservedAt.Format(time.RFC3339)},
		{window + " remaining", percent(s.Weekly.Remaining)},
		{window + " reset", s.Weekly.ResetsAt.Format(time.RFC3339)},
		{"Decision mode", string(r.Mode)},
	}
	if s.WeeklyUnavailable {
		rows[2], rows[3] = [2]string{"Weekly remaining", "not reported"}, [2]string{"Weekly reset", "not reported"}
	}
	if s.Credits != nil {
		rows = append(rows[:2:2], creditsRows(*s.Credits)...)
		rows = append(rows, [2]string{"Decision mode", string(r.Mode)})
	} else if s.Short == nil && s.ShortWindowNotStarted {
		rows = append(rows, [2]string{"5-hour window", "100% remaining (starts on first use)"})
	} else if s.Short == nil && s.ShortWindowUnavailable {
		rows = append(rows, [2]string{"5-hour window", "unavailable (dispatch held until readable)"})
	} else if s.Short == nil {
		rows = append(rows, [2]string{"5-hour window", "unrestricted"})
	} else {
		rows = append(rows,
			[2]string{"5-hour remaining", percent(s.Short.Remaining)},
			[2]string{"Next 5-hour reset", s.Short.ResetsAt.Format(time.RFC3339)},
		)
	}
	rows = append(rows,
		[2]string{"Slots", fmt.Sprintf("%d", len(r.Slots))},
		[2]string{"Maximum consumable", percent(r.MaximumConsumable)},
		[2]string{"Calculated overflow", percent(r.Overflow)},
	)
	// A held account is answered before usage is read. The empty snapshot's
	// zeros, and the totals derived from it, are not readings.
	if s.ObservedAt.IsZero() {
		rows = [][2]string{{"Usage", "not read"}, {"Decision mode", string(r.Mode)}}
	}
	rows = append(rows, [2]string{"Decision", string(r.Decision)}, [2]string{"Reason", r.Reason})
	if r.TaskSelectionReason != "" {
		rows = append(rows, [2]string{"Task selection", r.TaskSelectionReason})
	}
	for _, rejection := range r.CandidateRejections {
		rows = append(rows, [2]string{"Rejected " + rejection.TaskID, rejection.Reason})
	}
	for _, row := range rows {
		fmt.Fprintf(w, "%-29s %s\n", row[0]+":", row[1])
	}
}

// creditsRows describes an API credits balance as label and value pairs.
func creditsRows(c decision.CreditsBalance) [][2]string {
	rows := [][2]string{{"Promotional credit", fmt.Sprintf("$%.2f of $%.2f remaining", c.PromoRemaining, c.PromoGranted)}}
	if c.ExpiresAt != nil {
		rows = append(rows, [2]string{"Next expiry", fmt.Sprintf("$%.2f expires %s", c.NextExpiring, c.ExpiresAt.Format(time.RFC3339))})
	}
	return append(rows, [2]string{"Paid credit", fmt.Sprintf("$%.2f", c.PaidAvailable)})
}

func percent(value float64) string { return fmt.Sprintf("%.1f%%", value*100) }
