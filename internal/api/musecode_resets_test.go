package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/resetsignal"
)

// museFeed serves the Muse Code tracker's payload shape around s.now().
type museFeed struct {
	status    int
	kind      string
	post      string
	scheduled bool
}

func (f *museFeed) source(t *testing.T, s *Server) resetsignal.Source {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if f.status != 0 {
			w.WriteHeader(f.status)
			return
		}
		at := func(d time.Duration) string { return s.now().Add(d).Format(time.RFC3339) }
		scheduled := "null"
		if f.scheduled {
			scheduled = fmt.Sprintf(`{"scheduled_for":%q,"reset_type":"full","status":"pending","observed_at":%q,"tweet_id":"999","tweet_url":"https://x.com/alexandr_wang/status/999","text":"soon"}`, at(time.Hour), at(-time.Minute))
		}
		fmt.Fprintf(w, `{"data":{"checked_at":%q,"scheduled_reset":%s,"latest_reset":{"id":%q,"kind":%q,"reset_type":"full","announced":true,"verification":"curated","announced_at":%q,"text":"muse code reset!!","source":{"type":"x_post","url":"https://x.com/alexandr_wang/status/%s"}}}}`,
			at(-time.Minute), scheduled, f.post, f.kind, at(-30*time.Minute), f.post)
	}))
	t.Cleanup(server.Close)
	source := resetsignal.SourcesFor([]string{resetsignal.ProviderMuseCode})[0]
	source.Endpoint = server.URL
	return source
}

func pollMuse(t *testing.T, s *Server) {
	t.Helper()
	if err := s.pollResetSignals(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
}

func TestMuseCodeResetAlertsOncePerPost(t *testing.T) {
	s, db, _ := redemptionServer(t, "codex")
	enableResetSignalNotifications(s)
	n := &redemptionNotifier{}
	s.notifier = n
	feed := &museFeed{kind: "policy", post: "555"}
	source := feed.source(t, s)
	s.resetSignalSources = []resetsignal.Source{source}
	s.resetSignalFetcher = resetsignal.Fetcher{AllowHTTP: true, Now: s.now}
	pollMuse(t, s)
	if len(n.events) != 0 {
		t.Fatalf("limit change alerted: %+v", n.events)
	}
	feed.kind = "reset"
	pollMuse(t, s)
	pollMuse(t, s)
	restarted := newServer(s.config, db, s.now, nil, nil, n)
	restarted.resetSignalSources, restarted.resetSignalFetcher = s.resetSignalSources, s.resetSignalFetcher
	pollMuse(t, restarted)
	if len(n.events) != 1 || n.events[0].Title != "Muse Code reset announced" {
		t.Fatalf("events=%+v", n.events)
	}
	feed.post = "556"
	pollMuse(t, restarted)
	if len(n.events) != 2 {
		t.Fatalf("a new reset did not alert: %+v", n.events)
	}
	state := restarted.ResetSignalState()
	if state.Announcement != nil || len(state.OtherProviders) != 1 || state.OtherProviders[0].Announcement == nil {
		t.Fatalf("state=%+v", state)
	}
	// The stored record names its provider for a future Muse provider.
	stored, err := db.UnretractedResetAnnouncements(t.Context())
	if err != nil || len(stored) != 2 || stored[0].Provider != resetsignal.ProviderMuseCode || stored[0].Key != "muse-code:announcement:555" {
		t.Fatalf("stored=%+v err=%v", stored, err)
	}
}

func TestCodexRetractionLeavesMuseAnnouncementAlone(t *testing.T) {
	s, signal, n := firesaleFixture(t, "off")
	enableResetSignalNotifications(s)
	signal.AnnouncementID = "555"
	feed := &museFeed{kind: "reset", post: "555"}
	s.resetSignalSources = append(s.resetSignalSources, feed.source(t, s))
	pollMuse(t, s)
	if len(n.events) != 2 {
		t.Fatalf("both providers should alert on the same post ID: %+v", n.events)
	}
	signal.Withdrawn = true
	pollMuse(t, s)
	pollMuse(t, s)
	if len(n.events) != 3 || n.events[2].Data["provider"] != "codex" || n.events[2].Data["retracted"] != "true" {
		t.Fatalf("events=%+v", n.events)
	}
}

func TestMuseCodeFeedFailureNeverAlerts(t *testing.T) {
	s, _, _ := redemptionServer(t, "codex")
	enableResetSignalNotifications(s)
	s.config.ResetSignals.Firesale = "auto"
	n := &redemptionNotifier{}
	s.notifier = n
	feed := &museFeed{status: http.StatusNotFound}
	s.resetSignalSources = []resetsignal.Source{feed.source(t, s)}
	s.resetSignalFetcher = resetsignal.Fetcher{AllowHTTP: true, Now: s.now}
	pollMuse(t, s)
	feed.status, feed.kind, feed.post = 0, "reset", "not-a-post"
	pollMuse(t, s)
	state := s.ResetSignalState()
	if len(n.events) != 0 || state.Firesale.Active || len(state.Errors) != 1 {
		t.Fatalf("events=%+v state=%+v", n.events, state)
	}
}

// A Muse reset never offers, starts, or ends a firesale: there is no Muse
// provider to run the work, and Codex's allowance did not change.
func TestMuseCodeResetNeverTouchesCodexFiresales(t *testing.T) {
	for _, mode := range []string{"off", "notify", "auto"} {
		t.Run(mode, func(t *testing.T) {
			s, signal, n := firesaleFixture(t, mode)
			enableResetSignalNotifications(s)
			signal.Kind = resetsignal.KindUnknown
			signal.AnnouncementID = ""
			feed := &museFeed{kind: "reset", post: "555", scheduled: true}
			s.resetSignalSources = append(s.resetSignalSources, feed.source(t, s))
			pollMuse(t, s)
			if s.ResetSignalState().Firesale.Active || len(n.events) != 1 {
				t.Fatalf("state=%+v events=%+v", s.ResetSignalState().Firesale, n.events)
			}
			data := n.events[0].Data
			if data["provider"] != "muse-code" || data["kind"] != "PROMISED" || data["firesale_action"] != "" || data["firesale_mode"] != "off" {
				t.Fatalf("data=%+v", data)
			}
			if w := firesaleAction(t, s, data["key"], "start"); w.Code != http.StatusConflict {
				t.Fatalf("start=%d %s", w.Code, w.Body.String())
			}
			dash, err := s.dashboardData(t.Context())
			if err != nil || dash.Providers[0].PendingReset != nil {
				t.Fatalf("pending=%+v err=%v", dash.Providers[0].PendingReset, err)
			}

			// Codex still follows its own mode beside a newer Muse completion.
			signal.Kind, signal.AnnouncementID = resetsignal.KindPromised, "123"
			feed.scheduled = false
			pollMuse(t, s)
			pollMuse(t, s)
			if got := s.ResetSignalState().Firesale.Active; got != (mode == "auto") {
				t.Fatalf("codex firesale active=%v", got)
			}
		})
	}
}
