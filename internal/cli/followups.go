package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/croutoncreations/redline/internal/apiclient"
	"github.com/croutoncreations/redline/internal/domain"
)

const followupsUsage = `usage: redline followups [list [--state S] [--run ID] [--json]]
       redline followups show ID [--json]
       redline followups queue ID [--profile P] [--note TEXT] [--now] [--reviewed]
       redline followups dismiss ID [--reason TEXT]
       redline followups snooze ID --for 1d
       redline followups restore ID
       redline followups read (--all | --run ID | ID...)`

type followupSummaryView struct {
	Open       int `json:"open"`
	Unread     int `json:"unread"`
	UnreadHigh int `json:"unread_high"`
	Snoozed    int `json:"snoozed"`
}

type followupListView struct {
	Items   []domain.Followup   `json:"items"`
	Summary followupSummaryView `json:"summary"`
}

func runFollowups(client apiclient.Client, args []string, stdout, stderr io.Writer) int {
	command := "list"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		command, args = args[0], args[1:]
	}
	ctx := context.Background()
	fail := func(err error) int {
		fmt.Fprintln(stderr, err)
		return 1
	}
	usage := func() int {
		fmt.Fprintln(stderr, followupsUsage)
		return 1
	}
	flags := flag.NewFlagSet("followups "+command, flag.ContinueOnError)
	flags.SetOutput(stderr)
	jsonOutput := flags.Bool("json", false, "print JSON")
	switch command {
	case "list":
		state := flags.String("state", "open", "open, proposed, snoozed, queued, dismissed or expired")
		run := flags.String("run", "", "only follow-ups from this run")
		if flags.Parse(args) != nil || flags.NArg() != 0 {
			return usage()
		}
		query := url.Values{"state": {*state}}
		if *run != "" {
			query.Set("run", *run)
		}
		var list followupListView
		if err := client.Do(ctx, http.MethodGet, "/v1/followups?"+query.Encode(), nil, &list); err != nil {
			return fail(err)
		}
		if *jsonOutput {
			writeJSON(stdout, list)
			return 0
		}
		fmt.Fprintf(stdout, "%d open, %d unread (%d important)\n", list.Summary.Open, list.Summary.Unread, list.Summary.UnreadHigh)
		for _, item := range list.Items {
			marker := " "
			if !item.Read {
				marker = "*"
			}
			fmt.Fprintf(stdout, "%s %-8s %-24s %s  (%s)\n", marker, item.Severity, item.ID, item.Title, item.TaskName)
		}
		return 0
	case "show":
		if flags.Parse(reorderID(args)) != nil || flags.NArg() != 1 {
			return usage()
		}
		var item domain.Followup
		if err := client.Do(ctx, http.MethodGet, "/v1/followups/"+url.PathEscape(flags.Arg(0)), nil, &item); err != nil {
			return fail(err)
		}
		if *jsonOutput {
			writeJSON(stdout, item)
			return 0
		}
		printFollowup(stdout, item)
		return 0
	case "queue":
		profile := flags.String("profile", "", "profile to run on (default: your follow-up default)")
		note := flags.String("note", "", "a note appended to the prompt")
		now := flags.Bool("now", false, "also try to start it now (still budget-checked)")
		reviewed := flags.Bool("reviewed", false, "you have read the prompt (`followups show`); required when review is required")
		if flags.Parse(reorderID(args)) != nil || flags.NArg() != 1 {
			return usage()
		}
		body := map[string]any{"profile_id": *profile, "note": *note, "now": *now, "reviewed": *reviewed}
		var result struct {
			Task          domain.Task `json:"task"`
			DispatchError string      `json:"dispatch_error"`
		}
		if err := client.Do(ctx, http.MethodPost, "/v1/followups/"+url.PathEscape(flags.Arg(0))+"/queue", body, &result); err != nil {
			return fail(err)
		}
		if *jsonOutput {
			writeJSON(stdout, result)
			return 0
		}
		fmt.Fprintf(stdout, "Queued %s on %s: %s\n", result.Task.ID, result.Task.ExecutionProfileID, result.Task.Name)
		if result.DispatchError != "" {
			fmt.Fprintf(stdout, "Not started now: %s\n", result.DispatchError)
		}
		return 0
	case "dismiss", "snooze", "restore", "undo":
		reason := flags.String("reason", "", "why (dismiss)")
		duration := flags.String("for", "", "how long (snooze), e.g. 1d or 12h")
		if flags.Parse(reorderID(args)) != nil || flags.NArg() != 1 {
			return usage()
		}
		body := map[string]any{}
		if command == "dismiss" && *reason != "" {
			body["reason"] = *reason
		}
		if command == "snooze" {
			if *duration == "" {
				return usage()
			}
			body["for"] = *duration
		}
		var item domain.Followup
		if err := client.Do(ctx, http.MethodPost, "/v1/followups/"+url.PathEscape(flags.Arg(0))+"/"+command, body, &item); err != nil {
			return fail(err)
		}
		if *jsonOutput {
			writeJSON(stdout, item)
			return 0
		}
		fmt.Fprintf(stdout, "%s is now %s\n", item.ID, item.State)
		return 0
	case "read":
		all := flags.Bool("all", false, "mark every open follow-up read")
		run := flags.String("run", "", "mark one run's follow-ups read")
		if flags.Parse(args) != nil || (!*all && *run == "" && flags.NArg() == 0) {
			return usage()
		}
		body := map[string]any{"all": *all, "run": *run, "ids": flags.Args()}
		var summary followupSummaryView
		if err := client.Do(ctx, http.MethodPost, "/v1/followups/read", body, &summary); err != nil {
			return fail(err)
		}
		if *jsonOutput {
			writeJSON(stdout, summary)
			return 0
		}
		fmt.Fprintf(stdout, "%d open, %d unread\n", summary.Open, summary.Unread)
		return 0
	}
	return usage()
}

// reorderID lets the ID come before flags ("queue ID --note x"), which the
// flag package would otherwise treat as the end of flags.
func reorderID(args []string) []string {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		return append(append([]string{}, args[1:]...), args[0])
	}
	return args
}

func printFollowup(w io.Writer, item domain.Followup) {
	fmt.Fprintf(w, "%s  [%s, %s]\n", item.Title, item.Severity, item.State)
	fmt.Fprintf(w, "From %s (run %s)\n", item.TaskName, item.RunID)
	if item.ReportURL != "" {
		fmt.Fprintf(w, "Report: %s\n", item.ReportURL)
	}
	fmt.Fprintf(w, "\nFinding\n  %s\n", item.Finding.Summary)
	for _, line := range item.Finding.Evidence {
		fmt.Fprintf(w, "  - %s\n", line)
	}
	if item.Finding.Impact != "" {
		fmt.Fprintf(w, "  Impact: %s\n", item.Finding.Impact)
	}
	heading := "Agent prompt"
	if item.Edited {
		heading += " (edited)"
	}
	fmt.Fprintf(w, "\n%s\n%s\n", heading, indent(item.Prompt))
}

func indent(text string) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	for i := range lines {
		lines[i] = "  " + lines[i]
	}
	return strings.Join(lines, "\n")
}
