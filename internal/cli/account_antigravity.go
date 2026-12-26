package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/agyusage"
	"github.com/croutoncreations/redline/internal/apiclient"
	"github.com/croutoncreations/redline/internal/config"
)

// agyRunner runs the agy CLI for add-antigravity; tests replace it.
var agyRunner agyusage.Runner

// agyLookPath finds agy on PATH; tests replace it.
var agyLookPath = exec.LookPath

// runAccountAddAntigravity adds one Antigravity account per model group the
// signed-in agy CLI reports. Like add-profile it runs on the Mac itself and
// edits the accounts file directly: which local login the service reads is
// not something a paired phone may change. No credential is read or stored;
// agy is asked only whether it is signed in and what its quota is.
func runAccountAddAntigravity(client apiclient.Client, args []string, configPath string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("account add-antigravity", flag.ContinueOnError)
	flags.SetOutput(stderr)
	prefix := flags.String("prefix", "antigravity", "account ID prefix; accounts are <prefix>-gemini and <prefix>-partner")
	pools := flags.String("pools", "gemini,partner", "comma-separated pools to add: gemini, partner")
	agyPath := flags.String("agy-path", "", "the agy CLI to use (default: agy on PATH)")
	label := flags.String("label", "", "label prefix, e.g. Ultra (shown as \"Ultra · Gemini\"); no email addresses")
	dryRun := flags.Bool("dry-run", false, "check everything and show the change without saving it")
	jsonOutput := flags.Bool("json", false, "emit JSON")
	if err := flags.Parse(args); err != nil {
		return 1
	}
	if flags.NArg() > 0 {
		fmt.Fprintln(stderr, "usage: redline account add-antigravity [--prefix antigravity] [--pools gemini,partner] [--agy-path PATH] [--label L] [--dry-run]")
		return 1
	}
	wanted := []string{}
	for _, pool := range strings.Split(*pools, ",") {
		pool = strings.ToLower(strings.TrimSpace(pool))
		if pool == "" {
			continue
		}
		if pool != config.AntigravityPoolGemini && pool != config.AntigravityPoolPartner {
			fmt.Fprintf(stderr, "unknown pool %q: use gemini or partner\n", pool)
			return 1
		}
		wanted = append(wanted, pool)
	}
	if len(wanted) == 0 {
		fmt.Fprintln(stderr, "--pools names no pool")
		return 1
	}
	resolved := resolveTokenConfigPath(configPath)
	cfg, err := config.Load(resolved)
	if err != nil {
		fmt.Fprintf(stderr, "load %s: %v\n", resolved, err)
		return 1
	}

	binary := strings.TrimSpace(*agyPath)
	if binary == "" {
		found, lookErr := agyLookPath("agy")
		if lookErr != nil {
			fmt.Fprintln(stderr, "agy is not installed or not on PATH; install the Antigravity CLI, or pass --agy-path")
			return 1
		}
		binary = found
	} else {
		binary = (config.Provider{AgyPath: binary}).AgyBinary()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	probe, err := agyusage.ProbeCLI(ctx, binary, agyRunner, time.Now())
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}

	path := cfg.AccountsFilePath()
	saved, err := config.ReadManagedAccounts(path)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	next := append([]config.ManagedAccount(nil), saved...)
	type added struct {
		ID    string `json:"id"`
		Pool  string `json:"pool"`
		Label string `json:"label"`
	}
	var adds []added
	for _, pool := range wanted {
		if problem, bad := probe.Problems[pool]; bad {
			fmt.Fprintf(stderr, "the %s pool cannot be read yet: %s\n", pool, problem)
			return 1
		}
		account := config.ManagedAccount{
			ID: *prefix + "-" + pool, Provider: config.ProviderAntigravity, UsageSource: "native",
			AntigravityPool: pool, Label: poolLabel(*label, pool),
		}
		// The path checked here is the one the service will run: its PATH
		// (set by the macOS app) need not include this shell's.
		account.AgyPath = binary
		if err := config.ValidateAccountID(account.ID); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if cfg.ConfigFileAccount(account.ID) {
			fmt.Fprintf(stderr, "account %q is defined in the config file\n", account.ID)
			return 1
		}
		for _, existing := range next {
			if existing.ID == account.ID {
				fmt.Fprintf(stderr, "account %q already exists\n", account.ID)
				return 1
			}
			if existing.Disabled && strings.EqualFold(existing.Provider, config.ProviderAntigravity) &&
				strings.EqualFold(existing.AntigravityPool, pool) {
				fmt.Fprintf(stderr, "%v: switched-off account %q already reads the Antigravity %s pool; switch it back on instead\n",
					config.ErrAccountConflict, existing.ID, pool)
				return 1
			}
		}
		next = append(next, account)
		adds = append(adds, added{ID: account.ID, Pool: pool, Label: account.Label})
	}
	// The checks the service applies at start: one account per pool, label
	// rules, provider validity.
	if _, err := cfg.WithManagedAccounts(next); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	service := ""
	if !*dryRun {
		if err := config.SaveManagedAccounts(path, saved, next); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		service = reloadAccounts(client, path)
	}
	if *jsonOutput {
		writeJSON(stdout, map[string]any{"accounts": adds, "agy_version": probe.Version, "accounts_file": path, "saved": !*dryRun, "service": service})
		return 0
	}
	verb := "added"
	if *dryRun {
		verb = "would add"
	}
	for _, account := range adds {
		fmt.Fprintf(stdout, "%s account %s watching the Antigravity %s pool (%s)\n", verb, account.ID, account.Pool, account.Label)
	}
	fmt.Fprintln(stdout, "\nTo run jobs on an account, give it a profile with the antigravity harness and a model from its group (see `agy models`).")
	if !*dryRun {
		fmt.Fprintln(stdout, service)
	}
	return 0
}

func poolLabel(prefix, pool string) string {
	name := map[string]string{config.AntigravityPoolGemini: "Gemini", config.AntigravityPoolPartner: "Claude & GPT"}[pool]
	if prefix = strings.TrimSpace(prefix); prefix != "" {
		return prefix + " · " + name
	}
	return name
}
