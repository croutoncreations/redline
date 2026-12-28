package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"text/tabwriter"

	"github.com/croutoncreations/redline/internal/apiclient"
)

const accountUsage = `usage: redline account <list|add|edit|disable|enable|remove|discover|profiles|add-profile|add-antigravity|add-openai-credits|add-claude-credits|set-session-key|set-api-key|clear-keys>

  list                                   accounts, where each comes from, and their status
  discover <claude|codex>                OpenUsage cards on this Mac and which account reads each
  profiles [--prefix .claude-cc-]        Claude Code profile directories (CLAUDE_CONFIG_DIR) in your home folder
  add-profile <id> --dir ~/.claude-cc-NAME [--label L] [--dry-run]
                                         watch a Claude Code profile's own login (read-only); runs on this
                                         account start Claude Code with that profile
  add-antigravity [--prefix antigravity] [--pools gemini,partner] [--label L] [--agy-path PATH] [--dry-run]
                                         watch Google Antigravity quota through the signed-in agy CLI, one
                                         account per model group; jobs run on it with the antigravity harness
  add <id> --provider muse --muse-beta              link the personal assistant (requires a separate muse-cli installation and login)
  add <id> --provider duet --duet-beta               macOS only. Keep Claude Duet open on Tasks with the Claude Duet usage sheet open.
  add <id> --provider claude [--label L] [--card claude@abcd1234] [--openusage-url URL] [--source openusage|auto|native]
  edit <id> [--label L] [--card C] [--openusage-url URL] [--source S]
  disable <id> | enable <id>             keep an account on file but stop or restart watching it
  remove <id>                            forget a Redline-managed account (refused while profiles use it)

API credits (run on the machine running Redline; keys are read from standard input):
  add-openai-credits <id> [--org org-…] [--label L] [--min-balance USD] [--pacing firesale|even]
                                         read and spend the API credits a ChatGPT subscription grants
  add-claude-credits <id> [--organization-id UUID] [same flags]
                                         read and spend the API credits a Claude subscription grants
                                         to a linked Claude Console organization; with the sessionKey
                                         cookie piped and --session-key-stdin, the organization is found:
                                         pbpaste | redline account add-claude-credits <id> --session-key-stdin
  set-session-key <id>                   session key used only to read the balance: platform.openai.com
                                         (sess-…), or the sessionKey cookie from platform.claude.com (sk-ant-sid…)
  set-api-key <id>                       API key runs are given: OpenAI sk-… (pi, command), or a Claude
                                         personal (sk-ant-usr…), service account (sk-ant-svc…) or legacy
                                         workspace (sk-ant-api…) key from the linked Console org, scoped to
                                         one workspace (claude-code, pi, command; ideally a dedicated
                                         redline workspace with a spend limit)
  clear-keys <id>                        remove both keys

add, edit and add-profile also accept --weekly-policy session_only and --session-reserve 0.50
(Claude seats without reported weekly usage only; the reserve must be in [0,1)).

Accounts added to the main config file move to the accounts file when the service
starts, and can then be changed here.
Redline never signs in for you and stores no passwords or tokens. Changes made
here apply to the running service immediately.`

type cliAccount struct {
	WeeklyPolicy    string   `json:"weekly_policy,omitempty"`
	SessionReserve  *float64 `json:"session_reserve,omitempty"`
	ID              string   `json:"id"`
	Provider        string   `json:"provider"`
	Label           string   `json:"label"`
	UsageSource     string   `json:"usage_source"`
	OpenUsageCard   string   `json:"openusage_card"`
	ClaudeDir       string   `json:"claude_config_dir"`
	AntigravityPool string   `json:"antigravity_pool"`
	Origin          string   `json:"origin"`
	Disabled        bool     `json:"disabled"`
	Running         bool     `json:"running"`
	Pending         string   `json:"pending"`
	Status          string   `json:"status"`
	LastError       string   `json:"last_error"`
	SignIn          string   `json:"sign_in"`
}

// Keep the raw error in JSON. A failed connection alone says nothing about login state.
func (a cliAccount) diagnostic() (string, string) {
	message := strings.ToLower(a.LastError)
	if strings.Contains(message, "fetch openusage") && (strings.Contains(message, "connection refused") || strings.Contains(message, "actively refused")) {
		hint := "Start OpenUsage on the computer running Redline and check its local API address."
		if a.UsageSource == "auto" && a.OpenUsageCard == "" {
			hint += " For native usage, check that the provider CLI is installed and signed in on that computer."
		}
		return "Could not connect to OpenUsage", hint
	}
	return a.LastError, a.SignIn
}

type cliAccounts struct {
	Accounts        []cliAccount `json:"accounts"`
	RestartRequired bool         `json:"restart_required"`
	AccountsFile    string       `json:"accounts_file"`
}

func runAccount(client apiclient.Client, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, accountUsage)
		return 1
	}
	ctx := context.Background()
	switch args[0] {
	case "list":
		flags := flag.NewFlagSet("account list", flag.ContinueOnError)
		flags.SetOutput(stderr)
		jsonOutput := flags.Bool("json", false, "emit JSON")
		if err := flags.Parse(args[1:]); err != nil {
			return 1
		}
		if rejectStrayArguments(flags, stderr) {
			return 1
		}
		var response cliAccounts
		if err := client.Do(ctx, http.MethodGet, "/v1/accounts", nil, &response); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if *jsonOutput {
			writeJSON(stdout, response)
			return 0
		}
		writeAccounts(stdout, response)
		return 0
	case "discover":
		if len(args) < 2 {
			fmt.Fprintln(stderr, "usage: redline account discover <claude|codex> [--json]")
			return 1
		}
		flags := flag.NewFlagSet("account discover", flag.ContinueOnError)
		flags.SetOutput(stderr)
		jsonOutput := flags.Bool("json", false, "emit JSON")
		if err := flags.Parse(args[2:]); err != nil {
			return 1
		}
		if rejectStrayArguments(flags, stderr) {
			return 1
		}
		var response struct {
			Source string `json:"source"`
			Error  string `json:"error"`
			Hint   string `json:"hint"`
			Cards  []struct {
				ID            string `json:"id"`
				Plan          string `json:"plan"`
				Stale         bool   `json:"stale"`
				HasWeekly     bool   `json:"has_weekly"`
				Error         string `json:"error"`
				LinkedAccount string `json:"linked_account"`
			} `json:"cards"`
		}
		if err := client.Do(ctx, http.MethodGet, "/v1/accounts/discover/"+url.PathEscape(args[1]), nil, &response); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if *jsonOutput {
			writeJSON(stdout, response)
			if response.Error != "" {
				return 1
			}
			return 0
		}
		if response.Error != "" {
			fmt.Fprintln(stdout, response.Error)
			return 1
		}
		if len(response.Cards) == 0 {
			fmt.Fprintf(stdout, "OpenUsage at %s has no %s cards.\n%s\n", response.Source, args[1], response.Hint)
			return 0
		}
		table := tabwriter.NewWriter(stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(table, "CARD\tPLAN\tDATA\tLINKED TO")
		for _, card := range response.Cards {
			data := "ok"
			switch {
			case card.Error != "":
				data = card.Error
			case card.Stale:
				data = "stale"
			case !card.HasWeekly:
				data = "weekly not reported"
			}
			linked := card.LinkedAccount
			if linked == "" {
				linked = "-"
			}
			fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", card.ID, dash(card.Plan), data, linked)
		}
		_ = table.Flush()
		fmt.Fprintln(stdout, "\nLink a card with: redline account add <id> --provider "+args[1]+" --card <CARD> --label <name>")
		return 0
	case "add", "edit":
		if len(args) < 2 || strings.HasPrefix(args[1], "-") {
			fmt.Fprintf(stderr, "usage: redline account %s <id> [flags]\n", args[0])
			return 1
		}
		id := args[1]
		flags := flag.NewFlagSet("account "+args[0], flag.ContinueOnError)
		flags.SetOutput(stderr)
		museBeta := flags.Bool("muse-beta", false, "link the Muse personal assistant via muse-cli")
		duetBeta := flags.Bool("duet-beta", false, "opt in to the macOS-only Claude Duet beta. Keep Claude Duet running with Tasks and the usage detail open")
		provider := flags.String("provider", "", "provider type: claude, duet, muse or codex (add only)")
		label := flags.String("label", "", "display name, e.g. Personal or Client (no email addresses)")
		card := flags.String("card", "", "OpenUsage card id, e.g. claude@ab12cd34 (see `redline account discover`)")
		openUsageURL := flags.String("openusage-url", "", "OpenUsage local API URL")
		source := flags.String("source", "", "usage source: openusage, auto or native")
		weeklyPolicy := flags.String("weekly-policy", "", "weekly policy: session_only for Claude seats without a weekly limit; empty holds")
		sessionReserve := flags.Float64("session-reserve", 0.50, "fraction of each 5-hour window protected by session_only (0 <= reserve < 1)")
		jsonOutput := flags.Bool("json", false, "emit JSON")
		if err := flags.Parse(args[2:]); err != nil {
			return 1
		}
		if rejectStrayArguments(flags, stderr) {
			return 1
		}
		set := map[string]bool{}
		flags.Visit(func(f *flag.Flag) { set[f.Name] = true })
		body := map[string]any{}
		if *museBeta != (args[0] == "add" && strings.EqualFold(strings.TrimSpace(*provider), "muse")) {
			fmt.Fprintln(stderr, "Use account add ID --provider muse --muse-beta to link the personal assistant")
			return 1
		}
		if *museBeta {
			body["muse_beta"] = true
		}
		isDuet := args[0] == "add" && strings.EqualFold(strings.TrimSpace(*provider), "duet")
		if *duetBeta != isDuet {
			fmt.Fprintln(stderr, "To opt in, use account add ID --provider duet --duet-beta. macOS only. Keep Claude Duet running with Tasks and the usage detail open.")
			return 1
		}
		if isDuet {
			body["duet_beta"] = true
		}
		if args[0] == "add" {
			if *provider == "" {
				fmt.Fprintln(stderr, "--provider is required")
				return 1
			}
			body["id"], body["provider"] = id, *provider
		} else if set["provider"] {
			fmt.Fprintln(stderr, "an account's provider cannot be changed; add a new account instead")
			return 1
		}
		for name, value := range map[string]*string{"label": label, "openusage_card": card, "openusage_url": openUsageURL, "usage_source": source} {
			flagName := map[string]string{"label": "label", "openusage_card": "card", "openusage_url": "openusage-url", "usage_source": "source"}[name]
			if set[flagName] {
				body[name] = *value
			}
		}
		if set["weekly-policy"] {
			body["weekly_policy"] = *weeklyPolicy
		}
		if set["session-reserve"] {
			body["session_reserve"] = *sessionReserve
		}
		if *card != "" && !set["source"] && args[0] == "add" {
			body["usage_source"] = "openusage"
		}
		method, path := http.MethodPost, "/v1/accounts"
		if args[0] == "edit" {
			method, path = http.MethodPatch, "/v1/accounts/"+url.PathEscape(id)
		}
		return accountChange(client, method, path, body, id, args[0], *jsonOutput, stdout, stderr)
	case "disable", "enable":
		if len(args) != 2 {
			fmt.Fprintf(stderr, "usage: redline account %s <id>\n", args[0])
			return 1
		}
		return accountChange(client, http.MethodPatch, "/v1/accounts/"+url.PathEscape(args[1]),
			map[string]any{"disabled": args[0] == "disable"}, args[1], args[0], false, stdout, stderr)
	case "remove":
		if len(args) != 2 {
			fmt.Fprintln(stderr, "usage: redline account remove <id>")
			return 1
		}
		return accountChange(client, http.MethodDelete, "/v1/accounts/"+url.PathEscape(args[1]), nil, args[1], "remove", false, stdout, stderr)
	default:
		fmt.Fprintln(stderr, accountUsage)
		return 1
	}
}

// rejectStrayArguments reports an argument left after flag parsing. Parsing
// stops there, so every flag after it (such as a card or --dry-run) would be
// silently dropped.
func rejectStrayArguments(flags *flag.FlagSet, stderr io.Writer) bool {
	if flags.NArg() == 0 {
		return false
	}
	fmt.Fprintf(stderr, "unexpected argument %q; quote values that contain spaces\n", flags.Arg(0))
	return true
}

func accountChange(client apiclient.Client, method, path string, body any, id, verb string, jsonOutput bool, stdout, stderr io.Writer) int {
	var response cliAccounts
	if err := client.Do(context.Background(), method, path, body, &response); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if jsonOutput {
		writeJSON(stdout, response)
		return 0
	}
	past := map[string]string{"add": "added", "edit": "updated", "disable": "disabled", "enable": "enabled", "remove": "removed"}[verb]
	fmt.Fprintf(stdout, "%s account %s\n", past, id)
	for _, account := range response.Accounts {
		if account.ID == id && verb == "add" {
			fmt.Fprintln(stdout, "\n"+account.SignIn)
		}
	}
	if response.RestartRequired {
		fmt.Fprintln(stdout, "\nRestart the Redline service to apply account changes.")
	}
	return 0
}

func writeAccounts(output io.Writer, response cliAccounts) {
	table := tabwriter.NewWriter(output, 0, 2, 2, ' ', 0)
	fmt.Fprintln(table, "ID\tPROVIDER\tLABEL\tREADS\tFROM\tSTATE")
	for _, account := range response.Accounts {
		reads := account.OpenUsageCard
		if account.ClaudeDir != "" {
			reads = "profile " + account.ClaudeDir
		}
		if account.AntigravityPool != "" {
			reads = "agy " + account.AntigravityPool + " pool"
		}
		if reads == "" {
			reads = "default login (" + account.UsageSource + ")"
		}
		state := account.Status
		switch {
		case account.Pending != "":
			state = "pending " + account.Pending + " (restart)"
		case account.Disabled:
			state = "disabled"
		case state == "":
			state = "-"
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\n", account.ID, account.Provider, dash(account.Label), reads, account.Origin, state)
	}
	_ = table.Flush()
	for _, account := range response.Accounts {
		if account.Status == "signed_out" || account.Status == "error" {
			message, hint := account.diagnostic()
			fmt.Fprintf(output, "\n%s: %s\n  %s\n", account.ID, dash(message), hint)
		}
	}
	if response.RestartRequired {
		fmt.Fprintln(output, "\nSaved changes are waiting for a Redline service restart.")
	}
}

func dash(value string) string {
	if strings.TrimSpace(value) == "" {
		return "-"
	}
	return value
}
