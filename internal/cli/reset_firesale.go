package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"slices"

	"github.com/croutoncreations/redline/internal/apiclient"
	"github.com/croutoncreations/redline/internal/resetsignal"
)

func runResetFiresale(client apiclient.Client, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || (args[0] != "start" && args[0] != "stop") {
		fmt.Fprintln(stderr, "usage: redline reset firesale start|stop [--provider codex|antigravity] [--announcement KEY]")
		return 1
	}
	flags := flag.NewFlagSet("reset firesale "+args[0], flag.ContinueOnError)
	flags.SetOutput(stderr)
	key := flags.String("announcement", "", "announcement key (defaults to current announcement for start, active sale for stop)")
	provider := flags.String("provider", "", "whose reset: codex or antigravity (start defaults to codex, stop to every active sale)")
	if err := flags.Parse(args[1:]); err != nil {
		return 1
	}
	if *provider != "" && !slices.Contains(resetsignal.Providers(), *provider) {
		fmt.Fprintf(stderr, "invalid --provider %q: must be codex or antigravity\n", *provider)
		return 1
	}
	if *provider != "" && *key != "" {
		fmt.Fprintln(stderr, "use --provider or --announcement, not both")
		return 1
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "unexpected arguments")
		return 1
	}
	if *key == "" {
		var state resetsignal.State
		if err := client.Do(context.Background(), http.MethodGet, "/v1/reset-signals", nil, &state); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if args[0] == "stop" {
			var active []string
			for _, name := range resetsignal.Providers() {
				if s := state.For(name); s != nil && s.Firesale.AnnouncementKey != "" && (*provider == "" || *provider == name) {
					active = append(active, s.Firesale.AnnouncementKey)
				}
			}
			switch {
			case len(active) == 1:
				*key = active[0]
			case *provider != "":
				// An empty key would stop the other provider's sale.
				fmt.Fprintf(stderr, "no active %s reset firesale\n", *provider)
				return 0
			}
		} else {
			name := *provider
			if name == "" {
				name = resetsignal.ProviderCodex
			}
			current := state.For(name)
			if current == nil || current.Announcement == nil {
				fmt.Fprintf(stderr, "no current %s reset announcement\n", name)
				return 1
			}
			*key = current.Announcement.Key
		}
	}
	body := map[string]string{"announcement_key": *key, "action": args[0]}
	var state resetsignal.FiresaleState
	if err := client.Do(context.Background(), http.MethodPost, "/v1/reset-signals/firesale", body, &state); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	writeJSON(stdout, state)
	return 0
}
