package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/resetsignal"
)

type landingFixture struct {
	*Server
	t      *testing.T
	now    time.Time
	posted time.Time
	signal *resetsignal.Signal
	n      *redemptionNotifier
}

// antigravityFixture has two Antigravity pools and a Codex account, each read
// five minutes before and after an Antigravity reset covering Gemini was posted.
func antigravityFixture(t *testing.T, mode string) *landingFixture {
	t.Helper()
	s, _, _ := redemptionServer(t, "codex")
	f := &landingFixture{Server: s, t: t, n: &redemptionNotifier{}}
	f.posted = s.now().Add(24 * time.Hour)
	f.now = f.posted.Add(5 * time.Minute)
	s.now = func() time.Time { return f.now }
	s.notifier = f.n
	trigger := .9
	s.config.ActivePolicy = "standard"
	s.config.Policies = map[string]config.Policy{"standard": {PaceGapTrigger: &trigger}}
	s.config.Providers = map[string]config.Provider{
		"codex":   {Provider: "codex", WindowWeeklyCost: .1},
		"gemini":  {Provider: "antigravity", AntigravityPool: "gemini", WindowWeeklyCost: .1},
		"partner": {Provider: "antigravity", AntigravityPool: "partner", WindowWeeklyCost: .1},
	}
	s.config.ResetSignals.Antigravity = config.ProviderResetSignals{Enabled: true, Firesale: mode}
	s.config.Notifications = config.Notifications{Enabled: true, Events: []string{"reset.announced", "firesale.started", "firesale.ended"}}
	for id := range s.config.Providers {
		f.read(id, f.posted.Add(-5*time.Minute), .43)
		f.read(id, f.now, .43)
	}
	f.signal = &resetsignal.Signal{Kind: resetsignal.KindCompleted, Freshness: resetsignal.Fresh, AnnouncementID: "7", ClaimedOriginalURL: "https://x.com/_mohansolo/status/7",
		OriginalAccount: "_mohansolo", PublishedAt: &f.posted, Pools: []string{"gemini"}}
	installResetSignalFixture(t, s, f.signal)
	s.resetSignalSources[0].Provider = resetsignal.ProviderAntigravity
	return f
}

func (f *landingFixture) read(id string, at time.Time, remaining float64) {
	f.t.Helper()
	snapshot := decision.UsageSnapshot{Account: id, Provider: f.config.Providers[id].Provider, Source: "native", ObservedAt: at,
		Weekly: decision.UsageWindow{Remaining: remaining, ResetsAt: f.posted.Add(21 * time.Hour)}}
	if err := f.store.SaveSnapshot(f.t.Context(), snapshot, nil); err != nil {
		f.t.Fatal(err)
	}
}

func (f *landingFixture) poll() {
	f.t.Helper()
	for _, provider := range resetsignal.Providers() {
		if err := f.pollResetSignals(f.t.Context(), provider); err != nil {
			f.t.Fatal(err)
		}
	}
}

func (f *landingFixture) sale() resetsignal.FiresaleState {
	return f.ResetSignalState().Antigravity.Firesale
}

func TestAntigravityResetFiresaleRunsUntilTheAccountRefills(t *testing.T) {
	f := antigravityFixture(t, "auto")
	f.poll()
	f.poll()
	sale := f.sale()
	if !sale.Active || !slices.Equal(sale.Providers, []string{"gemini"}) || !sale.Deadline.Equal(f.posted.Add(antigravityLandingLimit)) {
		t.Fatalf("sale=%+v", sale)
	}
	if codex := f.ResetSignalState(); codex.Enabled || codex.Firesale.Active || codex.Announcement != nil {
		t.Fatalf("antigravity reset leaked into codex state: %+v", codex)
	}
	if len(f.n.events) != 2 || f.n.events[0].Type != domain.EventFiresaleStarted || !strings.Contains(f.n.events[0].Message, "has not reached this account yet") ||
		f.n.events[1].Type != domain.EventResetAnnounced || f.n.events[1].Data["firesale_action"] != "active" {
		t.Fatalf("events=%+v", f.n.events)
	}
	for id, want := range map[string]bool{"gemini": true, "partner": false, "codex": false} {
		snapshot, _, err := f.store.LatestSnapshot(t.Context(), id, f.config.Providers[id].Provider)
		if err != nil {
			t.Fatal(err)
		}
		events, err := f.providerResetEvents(t.Context(), id, snapshot)
		if err != nil || f.hasResetAnnouncementEvent(events) != want {
			t.Fatalf("%s forced=%v want %v err=%v", id, !want, want, err)
		}
	}
	// The reset lands: remaining jumps but, since December 24, the weekly
	// reset time does not move.
	f.now = f.now.Add(25 * time.Minute)
	f.read("gemini", f.now, 1)
	f.poll()
	f.poll()
	if f.sale().Active || len(f.n.events) != 3 || f.n.events[2].Data["reason"] != "completed" || f.n.events[2].Data["completion_source"] != "usage_refill" {
		t.Fatalf("sale=%+v events=%+v", f.sale(), f.n.events)
	}
}

// Without proof that the old allowance is still there, a firesale could burn
// the new one.
func TestAntigravityResetNeverStartsOnAnAccountItMayHaveReached(t *testing.T) {
	for name, change := range map[string]func(*landingFixture){
		"already refilled": func(f *landingFixture) { f.now = f.now.Add(time.Minute); f.read("gemini", f.now, 1) },
		"refilled, then used": func(f *landingFixture) {
			f.read("gemini", f.now.Add(time.Minute), 1)
			f.now = f.now.Add(2 * time.Minute)
			f.read("gemini", f.now, .4)
		},
		"stale reading": func(f *landingFixture) { f.now = f.now.Add(time.Hour) },
		"gap that could hide a refill": func(f *landingFixture) {
			f.now = f.now.Add(time.Hour)
			f.read("gemini", f.now, .4)
		},
		"pool reported untouched": func(f *landingFixture) {
			f.now = f.now.Add(time.Minute)
			if err := f.store.SaveSnapshot(f.t.Context(), decision.UsageSnapshot{Account: "gemini", Provider: "antigravity", Source: "native", ObservedAt: f.now, WeeklyUnavailable: true,
				Short: &decision.UsageWindow{Remaining: 1, ResetsAt: f.now.Add(5 * time.Hour)}}, nil); err != nil {
				f.t.Fatal(err)
			}
		},
		"no reading before the post": func(f *landingFixture) {
			f.posted = f.posted.Add(-30 * time.Minute)
		},
		"limit passed":     func(f *landingFixture) { f.now = f.posted.Add(antigravityLandingLimit); f.read("gemini", f.now, .43) },
		"nothing left":     func(f *landingFixture) { f.now = f.now.Add(time.Minute); f.read("gemini", f.now, 0) },
		"pool not covered": func(f *landingFixture) { f.signal.Pools = nil },
		"promise, no deadline": func(f *landingFixture) {
			f.signal.Kind = resetsignal.KindPromised
		},
		"off": func(f *landingFixture) { f.config.ResetSignals.Antigravity.Firesale = "off" },
	} {
		t.Run(name, func(t *testing.T) {
			f := antigravityFixture(t, "auto")
			change(f)
			f.poll()
			if f.sale().Active {
				t.Fatalf("sale=%+v", f.sale())
			}
			if len(f.n.events) != 1 || f.n.events[0].Type != domain.EventResetAnnounced || f.n.events[0].Data["firesale_action"] != "" {
				t.Fatalf("events=%+v", f.n.events)
			}
		})
	}
}

// With little used, work between two readings can hide the refill entirely.
func TestAntigravityResetNeedsEnoughUsedToSeeTheRefill(t *testing.T) {
	for remaining, want := range map[float64]bool{.97: false, .76: false, .74: true} {
		f := antigravityFixture(t, "auto")
		f.config.Providers["gemini-2"] = f.config.Providers["gemini"]
		delete(f.config.Providers, "gemini")
		f.read("gemini-2", f.posted.Add(-5*time.Minute), remaining)
		f.read("gemini-2", f.now, remaining)
		f.poll()
		if f.sale().Active != want {
			t.Errorf("remaining %v: active=%v want %v", remaining, !want, want)
		}
	}
}

func TestAntigravitySaleEndsOnRefillPartlySpentBeforeTheReading(t *testing.T) {
	f := antigravityFixture(t, "auto")
	f.poll()
	f.now = f.now.Add(5 * time.Minute)
	f.read("gemini", f.now, .87)
	// A later, lower reading must not hide the one that showed the refill.
	f.now = f.now.Add(5 * time.Minute)
	f.read("gemini", f.now, .42)
	f.poll()
	if f.sale().Active {
		t.Fatalf("sale=%+v", f.sale())
	}
}

// 90% left at the post, refilled, then spent to 74%: every reading falls, and
// only the use before the post shows a refill could not have been seen.
func TestAntigravityMinimumUseIsJudgedAtThePost(t *testing.T) {
	f := antigravityFixture(t, "auto")
	f.config.Providers["gemini-2"] = f.config.Providers["gemini"]
	delete(f.config.Providers, "gemini")
	f.read("gemini-2", f.posted.Add(-5*time.Minute), .90)
	for _, remaining := range []float64{.87, .80, .74} {
		f.read("gemini-2", f.now, remaining)
		f.now = f.now.Add(5 * time.Minute)
	}
	f.poll()
	if f.sale().Active {
		t.Fatalf("sale=%+v", f.sale())
	}
}

func TestAntigravitySaleEndsAfterAGapInReadings(t *testing.T) {
	f := antigravityFixture(t, "auto")
	f.poll()
	f.now = f.now.Add(40 * time.Minute)
	f.read("gemini", f.now, .40)
	f.poll()
	f.poll()
	last := f.n.events[len(f.n.events)-1]
	if f.sale().Active || last.Type != domain.EventFiresaleEnded || last.Data["reason"] != "telemetry_gap" || !strings.Contains(last.Message, "readings were interrupted") {
		t.Fatalf("sale=%+v last=%+v", f.sale(), last)
	}
}

func TestAntigravitySaleEndsWhenItsPoolIsNoLongerCovered(t *testing.T) {
	f := antigravityFixture(t, "auto")
	f.signal.Pools = []string{"gemini", "partner"}
	f.poll()
	if !slices.Equal(f.sale().Providers, []string{"gemini", "partner"}) {
		t.Fatalf("sale=%+v", f.sale())
	}
	f.signal.Pools = []string{"gemini"}
	f.poll()
	if !slices.Equal(f.sale().Providers, []string{"gemini"}) {
		t.Fatalf("sale=%+v", f.sale())
	}
	sales, err := f.store.ActiveResetSignalFiresales(t.Context())
	if err != nil || len(sales) != 1 {
		t.Fatalf("active sales=%+v err=%v", sales, err)
	}
}

// Once only a tracker that names no model groups is current, the sale goes on:
// that is missing detail, not a correction.
func TestAntigravitySaleSurvivesATrackerThatNamesNoPools(t *testing.T) {
	f := antigravityFixture(t, "auto")
	f.poll()
	f.signal.Pools = nil
	f.poll()
	if !f.sale().Active {
		t.Fatalf("events=%+v", f.n.events)
	}
}

// A source with a minimum interval is not reread on every poll, and waiting for
// its next read is not an error.
func TestResetSourceMinimumInterval(t *testing.T) {
	f := antigravityFixture(t, "off")
	calls := installResetSignalFixture(t, f.Server, f.signal)
	f.resetSignalSources[0].Provider = resetsignal.ProviderAntigravity
	f.resetSignalSources[0].MinInterval = time.Hour
	for _, step := range []struct {
		wait time.Duration
		want int32
	}{{0, 1}, {10 * time.Minute, 1}, {50 * time.Minute, 2}} {
		f.now = f.now.Add(step.wait)
		f.poll()
		state := f.ResetSignalState().Antigravity
		if calls.Load() != step.want || state.Announcement == nil || len(state.Errors) != 0 {
			t.Fatalf("after %s: calls=%d want %d state=%+v", step.wait, calls.Load(), step.want, state)
		}
	}
}

func TestAntigravityNotifyModeOffersAndStartsOnRequest(t *testing.T) {
	f := antigravityFixture(t, "notify")
	f.poll()
	if f.sale().Active || len(f.n.events) != 1 || f.n.events[0].Data["firesale_action"] != "start" ||
		!strings.Contains(f.n.events[0].Message, "It has not reached gemini yet.") || !strings.Contains(f.n.events[0].Message, "redline reset firesale start --provider antigravity") {
		t.Fatalf("sale=%+v events=%+v", f.sale(), f.n.events)
	}
	w := firesaleAction(t, f.Server, "announcement:7", "start")
	var started resetsignal.FiresaleState
	if err := json.Unmarshal(w.Body.Bytes(), &started); err != nil || w.Code != 200 || !started.Active || !slices.Equal(started.Providers, []string{"gemini"}) {
		t.Fatalf("start=%d %s", w.Code, w.Body)
	}
	if w := firesaleAction(t, f.Server, "announcement:7", "stop"); w.Code != 200 || f.sale().Active {
		t.Fatalf("stop=%d %s", w.Code, w.Body)
	}
	f.now = f.now.Add(time.Minute)
	f.read("gemini", f.now, 1)
	if w := firesaleAction(t, f.Server, "announcement:7", "start"); w.Code != http.StatusConflict {
		t.Fatalf("start after landing=%d %s", w.Code, w.Body)
	}
}

// Both providers can run a sale at once; each keeps its own accounts, evidence
// and stop key.
func TestCodexAndAntigravityFiresalesAreIndependent(t *testing.T) {
	f := antigravityFixture(t, "auto")
	f.config.ResetSignals.Enabled, f.config.ResetSignals.Firesale = true, "auto"
	pub, end := f.now.Add(-time.Minute), f.now.Add(time.Hour)
	codex := resetsignal.Signal{Kind: resetsignal.KindPromised, Freshness: resetsignal.Fresh, AnnouncementID: "123", OriginalAccount: "thsottiaux", PublishedAt: &pub,
		Window: resetsignal.Window{End: &end, Certainty: resetsignal.WindowExplicitPrimary}}
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(codex)
	}))
	defer feed.Close()
	f.resetSignalSources = append(f.resetSignalSources, resetsignal.Source{Name: "codex-fixture", Endpoint: feed.URL, Normalize: f.resetSignalSources[0].Normalize})
	f.poll()
	f.poll()
	state := f.ResetSignalState()
	if !slices.Equal(state.Firesale.Providers, []string{"codex"}) || !slices.Equal(state.Antigravity.Firesale.Providers, []string{"gemini"}) {
		t.Fatalf("codex=%+v antigravity=%+v", state.Firesale, state.Antigravity.Firesale)
	}
	// A newer Codex completion ends only the Codex sale.
	done := f.now
	codex.Kind, codex.PublishedAt, codex.AnnouncementID = resetsignal.KindCompleted, &done, "124"
	f.now = f.now.Add(time.Minute)
	f.poll()
	if state = f.ResetSignalState(); state.Firesale.Active || !state.Antigravity.Firesale.Active {
		t.Fatalf("codex=%+v antigravity=%+v", state.Firesale, state.Antigravity.Firesale)
	}
	if w := firesaleAction(t, f.Server, "announcement:123", "stop"); w.Code != http.StatusConflict || !f.sale().Active {
		t.Fatalf("stop with another key=%d %s", w.Code, w.Body)
	}
	if w := firesaleAction(t, f.Server, "", "stop"); w.Code != 200 || f.sale().Active {
		t.Fatalf("stop=%d %s", w.Code, w.Body)
	}
}

func TestCodexOnlyConfigNeverReadsAntigravityTrackers(t *testing.T) {
	f := antigravityFixture(t, "")
	calls := installResetSignalFixture(t, f.Server, f.signal)
	f.resetSignalSources[0].Provider = resetsignal.ProviderAntigravity
	f.config.ResetSignals = config.ResetSignals{Enabled: true, Firesale: "auto"}
	f.poll()
	if calls.Load() != 0 || f.ResetSignalState().Antigravity != nil || len(f.n.events) != 0 {
		t.Fatalf("calls=%d events=%+v", calls.Load(), f.n.events)
	}
}
