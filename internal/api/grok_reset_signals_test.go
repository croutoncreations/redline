package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/resetsignal"
)

// addResetFeed adds a feed for provider next to the ones already installed.
func addResetFeed(t *testing.T, s *Server, name, provider string, signal *resetsignal.Signal) *atomic.Int32 {
	t.Helper()
	existing := s.resetSignalSources
	calls := installResetSignalFixture(t, s, signal)
	source := s.resetSignalSources[0]
	source.Name, source.Provider = name, provider
	s.resetSignalSources = append(existing, source)
	return calls
}

func pollReset(t *testing.T, s *Server) {
	t.Helper()
	for _, provider := range resetsignal.Providers() {
		if err := s.pollResetSignals(t.Context(), provider); err != nil {
			t.Fatal(err)
		}
	}
}

func grokSignal(s *Server, kind resetsignal.Kind, id string, age time.Duration) *resetsignal.Signal {
	published, end := s.now().Add(-age), s.now().Add(2*time.Hour)
	return &resetsignal.Signal{Kind: kind, Freshness: resetsignal.Fresh, AnnouncementID: id, OriginalAccount: "bot", PublishedAt: &published, Window: resetsignal.Window{End: &end, Certainty: resetsignal.WindowExplicitPrimary}}
}

// withGrok monitors Grok with its own firesale mode and adds accounts beside
// the fixture's codex "main".
func withGrok(s *Server, mode string, accounts ...string) {
	s.config.ResetSignals.Grok = config.ProviderResetSignals{Enabled: true, Firesale: mode}
	for _, provider := range accounts {
		s.config.Providers[provider+"-main"] = config.Provider{Provider: provider, WindowWeeklyCost: .1}
	}
}

func TestGrokResetNeverStartsFiresaleForOtherProviders(t *testing.T) {
	for _, mode := range []string{"auto", "notify"} {
		t.Run(mode, func(t *testing.T) {
			s, _, n := firesaleFixture(t, mode)
			s.resetSignalSources = nil
			enableResetSignalNotifications(s)
			withGrok(s, mode, "claude", "cursor")
			addResetFeed(t, s, "grok-feed", "grok", grokSignal(s, resetsignal.KindPromised, "900", time.Hour))
			pollReset(t, s)
			if len(n.events) != 1 || n.events[0].Type != domain.EventResetAnnounced || n.events[0].Title != "Grok reset promised" ||
				n.events[0].Data["firesale_action"] != "" || strings.Contains(n.events[0].Message, "Start a firesale") {
				t.Fatalf("events=%+v", n.events)
			}
			if w := firesaleAction(t, s, "announcement:900", "start"); w.Code != 409 || !strings.Contains(w.Body.String(), "no configured grok account") {
				t.Fatalf("start=%d %s", w.Code, w.Body.String())
			}
			if sales, err := s.store.ActiveResetSignalFiresales(t.Context()); err != nil || len(sales) != 0 {
				t.Fatalf("sales=%+v err=%v", sales, err)
			}
			dash, err := s.dashboardData(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			for _, p := range dash.Providers {
				if p.PendingReset != nil {
					t.Fatalf("%s shows a Grok reset: %+v", p.ID, p.PendingReset)
				}
			}
		})
	}
}

// Redline cannot dispatch to Grok yet; this pins that a grok account would
// get the firesale, and only it.
func TestGrokResetFiresaleMatchesGrokAccounts(t *testing.T) {
	s, codex, n := firesaleFixture(t, "auto")
	withGrok(s, "auto", "grok", "claude")
	grok := grokSignal(s, resetsignal.KindPromised, "900", time.Hour)
	addResetFeed(t, s, "grok-feed", "grok", grok)
	pollReset(t, s)
	state := s.ResetSignalState()
	if got := state.Firesale; !got.Active || got.AnnouncementKey != "announcement:123" || strings.Join(got.Providers, ",") != "main" {
		t.Fatalf("codex sale=%+v", got)
	}
	if got := state.Grok.Firesale; !got.Active || got.AnnouncementKey != "announcement:900" || strings.Join(got.Providers, ",") != "grok-main" {
		t.Fatalf("grok sale=%+v", got)
	}
	titles := map[string]bool{}
	for _, e := range n.events {
		titles[e.Title] = true
	}
	if len(n.events) != 2 || !titles["Codex firesale started"] || !titles["Grok firesale started"] {
		t.Fatalf("events=%+v", n.events)
	}

	// Stopping one provider's sale leaves the other's running.
	if w := firesaleAction(t, s, "announcement:900", "stop"); w.Code != 200 || !strings.Contains(w.Body.String(), `"active":false`) {
		t.Fatalf("stop=%d %s", w.Code, w.Body.String())
	}
	if state = s.ResetSignalState(); !state.Firesale.Active || state.Grok.Firesale.Active {
		t.Fatalf("after stop=%+v", state)
	}

	// A newer Grok completion or retraction is not evidence about Codex.
	grok.Kind = resetsignal.KindCompleted
	*grok.PublishedAt = s.now().Add(-time.Minute)
	pollReset(t, s)
	grok.Withdrawn = true
	pollReset(t, s)
	if state = s.ResetSignalState(); !state.Firesale.Active || state.Announcement == nil || state.Announcement.Key != "announcement:123" {
		t.Fatalf("grok evidence changed codex: %+v", state)
	}
	codex.Kind = resetsignal.KindCompleted
	pollReset(t, s)
	if s.ResetSignalState().Firesale.Active {
		t.Fatal("codex completion did not end its sale")
	}
}

func TestGrokResetAlertsOncePerReset(t *testing.T) {
	s, _, _ := redemptionServer(t, "codex")
	enableResetSignalNotifications(s)
	withGrok(s, "off")
	n := &redemptionNotifier{}
	s.notifier = n
	report := grokSignal(s, resetsignal.KindCompleted, "100", 13*time.Hour)
	report.PartialScope = true
	official := grokSignal(s, resetsignal.KindUnknown, "", time.Hour)
	addResetFeed(t, s, "grokbot-reset", "grok", report)
	addResetFeed(t, s, "costgoat-grok", "grok", official)
	pollReset(t, s)
	// Hours later the second tracker links @bot's own post for that reset.
	*official = *grokSignal(s, resetsignal.KindCompleted, "200", time.Hour)
	pollReset(t, s)
	pollReset(t, s)
	if len(n.events) != 1 || n.events[0].Data["provider"] != "grok" || n.events[0].Title != "Grok reset reported" {
		t.Fatalf("events=%+v", n.events)
	}
	if a := s.ResetSignalState().Grok.Announcement; a == nil || a.Key != "announcement:200" {
		t.Fatalf("announcement=%+v", a)
	}
}

func TestDisablingGrokEndsOnlyItsFiresale(t *testing.T) {
	s, _, _ := firesaleFixture(t, "auto")
	withGrok(s, "auto", "grok")
	addResetFeed(t, s, "grok-feed", "grok", grokSignal(s, resetsignal.KindPromised, "900", time.Hour))
	pollReset(t, s)
	s.config.ResetSignals.Grok = config.ProviderResetSignals{}
	pollReset(t, s)
	sales, err := s.store.ActiveResetSignalFiresales(t.Context())
	if err != nil || len(sales) != 1 || sales[0].ProviderAccountID != "main" {
		t.Fatalf("sales=%+v err=%v", sales, err)
	}
}

func TestResetFeedMinIntervalSkipsReadsWithoutError(t *testing.T) {
	s, _, _ := redemptionServer(t, "codex")
	withGrok(s, "off")
	now := s.now()
	s.now = func() time.Time { return now }
	var calls atomic.Int32
	signal := grokSignal(s, resetsignal.KindCompleted, "100", time.Hour)
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(signal)
	}))
	defer feed.Close()
	installResetSignalFixture(t, s, signal)
	s.resetSignalFetcher.HTTP = feed.Client()
	s.resetSignalSources[0].Endpoint = feed.URL
	s.resetSignalSources[0].Provider = "grok"
	s.resetSignalSources[0].MinInterval = time.Hour
	for _, step := range []struct {
		after time.Duration
		calls int32
	}{{0, 1}, {10 * time.Minute, 1}, {time.Hour, 2}} {
		now = now.Add(step.after)
		pollReset(t, s)
		state := s.ResetSignalState()
		if calls.Load() != step.calls || len(state.Grok.Errors) != 0 || state.Grok.Announcement == nil {
			t.Fatalf("after %s: calls=%d state=%+v", step.after, calls.Load(), state)
		}
	}
}

// A tracker still listing the previous reset ranks first (more feeds, a quoted
// post, or all users), but must not hold back the alert for a new reset.
func TestNewGrokResetAlertsWhileOldOneRanksFirst(t *testing.T) {
	for name, partial := range map[string]bool{"old has the quote": false, "new is partial": true} {
		t.Run(name, func(t *testing.T) {
			s, _, _ := redemptionServer(t, "codex")
			enableResetSignalNotifications(s)
			withGrok(s, "off")
			n := &redemptionNotifier{}
			s.notifier = n
			lagging := grokSignal(s, resetsignal.KindCompleted, "100", 31*time.Hour)
			lagging.Quote, lagging.QuoteSource = "We've reset limits.", "original_post"
			current := *lagging
			addResetFeed(t, s, "lagging", "grok", lagging)
			addResetFeed(t, s, "current", "grok", &current)
			pollReset(t, s)
			current = *grokSignal(s, resetsignal.KindCompleted, "200", time.Hour)
			current.PartialScope = partial
			pollReset(t, s)
			pollReset(t, s)
			if len(n.events) != 2 || n.events[1].Data["key"] != "announcement:200" {
				t.Fatalf("events=%+v", n.events)
			}
		})
	}
}

func TestResetFeedMinIntervalAppliesToFailedReads(t *testing.T) {
	s, _, _ := redemptionServer(t, "codex")
	s.config.ResetSignals.Enabled = true
	now := s.now()
	s.now = func() time.Time { return now }
	calls := installResetSignalFixture(t, s, &resetsignal.Signal{})
	s.resetSignalSources[0].MediaType = "text/html" // the fixture serves JSON
	s.resetSignalSources[0].MinInterval = time.Hour
	for _, want := range []int32{1, 1, 2} {
		pollReset(t, s)
		if calls.Load() != want || len(s.ResetSignalState().Errors) != 1 {
			t.Fatalf("calls=%d want %d errors=%v", calls.Load(), want, s.ResetSignalState().Errors)
		}
		now = now.Add(40 * time.Minute)
	}
}

// Each provider follows its own settings: Codex can start by itself while Grok
// only offers, or the reverse, and either can be monitored alone.
func TestGrokAndCodexResetSettingsAreIndependent(t *testing.T) {
	for _, tc := range []struct{ codex, grok string }{{"auto", "notify"}, {"notify", "auto"}, {"off", "auto"}, {"auto", "off"}} {
		t.Run(tc.codex+"/"+tc.grok, func(t *testing.T) {
			s, _, n := firesaleFixture(t, tc.codex)
			enableResetSignalNotifications(s)
			withGrok(s, tc.grok, "grok")
			addResetFeed(t, s, "grok-feed", "grok", grokSignal(s, resetsignal.KindPromised, "900", time.Hour))
			pollReset(t, s)
			state := s.ResetSignalState()
			if state.Firesale.Active != (tc.codex == "auto") || state.Grok.Firesale.Active != (tc.grok == "auto") {
				t.Fatalf("codex=%+v grok=%+v", state.Firesale, state.Grok.Firesale)
			}
			modes := map[string]string{}
			for _, e := range n.events {
				if e.Type == domain.EventResetAnnounced {
					modes[e.Data["provider"]] = e.Data["firesale_mode"]
				}
			}
			if modes["codex"] != tc.codex || modes["grok"] != tc.grok {
				t.Fatalf("modes=%v", modes)
			}
			w := firesaleAction(t, s, "announcement:900", "start")
			if want := map[bool]int{true: 409, false: 200}[tc.grok == "off"]; w.Code != want {
				t.Fatalf("grok start=%d %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestGrokNotifyAndMonitoringAreSeparateFromCodex(t *testing.T) {
	s, codex, n := firesaleFixture(t, "auto")
	enableResetSignalNotifications(s)
	s.config.ResetSignals.Enabled = false
	withGrok(s, "")
	addResetFeed(t, s, "grok-feed", "grok", grokSignal(s, resetsignal.KindCompleted, "900", time.Hour))
	pollReset(t, s)
	state := s.ResetSignalState()
	if state.Enabled || state.Report != nil || state.Grok == nil || !state.Grok.Enabled || len(n.events) != 1 || n.events[0].Data["provider"] != "grok" {
		t.Fatalf("grok alone: state=%+v events=%+v", state, n.events)
	}
	// Muting Grok leaves Codex alerts on.
	no := false
	s.config.ResetSignals.Enabled, s.config.ResetSignals.Firesale = true, "off"
	s.config.ResetSignals.Grok.Notify = &no
	codex.AnnouncementID = "124"
	s.resetSignalSources = s.resetSignalSources[:1]
	addResetFeed(t, s, "grok-feed", "grok", grokSignal(s, resetsignal.KindCompleted, "950", time.Minute))
	pollReset(t, s)
	if len(n.events) != 2 || n.events[1].Data["provider"] != "codex" {
		t.Fatalf("events=%+v", n.events)
	}
	s.config.ResetSignals.Grok.Enabled = false
	if s.ResetSignalState().Grok != nil {
		t.Fatal("unmonitored grok state shown")
	}
}

func TestResetAppliesOnlyToItsProvider(t *testing.T) {
	for _, tc := range []struct {
		announced, account string
		want               bool
	}{
		{"", "codex", true}, {"codex", " Codex ", true}, {"grok", "grok", true},
		{"grok", "codex", false}, {"grok", "claude", false}, {"grok", "cursor", false},
		{"", "claude", false}, {"", "", false}, {"grok", "", false},
	} {
		if got := resetAppliesTo(resetsignal.Announcement{Provider: tc.announced}, config.Provider{Provider: tc.account}); got != tc.want {
			t.Errorf("%q applies to %q=%v", tc.announced, tc.account, got)
		}
	}
}

// Keys are the post's ID for every provider, so a Grok tracker listing a Codex
// post must not redirect or block a Codex start.
func TestSharedPostStartsTheCodexFiresale(t *testing.T) {
	s, codex, _ := firesaleFixture(t, "notify")
	withGrok(s, "notify", "grok")
	addResetFeed(t, s, "grok-feed", "grok", grokSignal(s, resetsignal.KindPromised, codex.AnnouncementID, time.Hour))
	pollReset(t, s)
	if w := firesaleAction(t, s, "announcement:"+codex.AnnouncementID, "start"); w.Code != 200 {
		t.Fatalf("start=%d %s", w.Code, w.Body.String())
	}
	if state := s.ResetSignalState(); strings.Join(state.Firesale.Providers, ",") != "main" || state.Grok.Firesale.Active {
		t.Fatalf("codex=%+v grok=%+v", state.Firesale, state.Grok.Firesale)
	}
}
