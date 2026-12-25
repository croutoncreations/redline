package resetsignal

import (
	"context"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// The recorded payloads were read at 2026-12-25T01:54Z, three hours after the
// December 24 reset was posted.
var antigravityNow = time.Date(2026, 12, 25, 1, 55, 0, 0, time.UTC)

const dec24Key = "announcement:2136233307503525904"

func antigravitySignals(t *testing.T, now time.Time, gemini, antigravity string) []SourceResult {
	t.Helper()
	bodies := map[string]string{GeminiResetURL: gemini, AntigravityResetURL: antigravity}
	fetcher := Fetcher{
		HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() == CostGoatURL+"gemini" {
				if r.Header.Get("Accept") != "text/html" {
					t.Errorf("costgoat Accept=%q", r.Header.Get("Accept"))
				}
				return response(http.StatusOK, "text/html; charset=utf-8", string(fixture(t, "costgoat-gemini.html")), nil), nil
			}
			return response(http.StatusOK, "application/json; charset=utf-8", bodies[r.URL.String()], nil), nil
		})},
		Now: func() time.Time { return now },
	}
	results := FetchAll(context.Background(), fetcher, AntigravitySources())
	for _, result := range results {
		if result.Error != nil {
			t.Fatalf("source error: %+v", result.Error)
		}
	}
	return results
}

func recordedAntigravity(t *testing.T) (string, string) {
	t.Helper()
	return string(fixture(t, "geminireset-status-2026-12-25.json")), string(fixture(t, "antigravityreset-resets-2026-12-25.json"))
}

func TestAntigravityTrackersAgreeOnOneCompletedPost(t *testing.T) {
	gemini, antigravity := recordedAntigravity(t)
	results := antigravitySignals(t, antigravityNow, gemini, antigravity)
	report := BuildReport(antigravityNow, results)
	// costgoat's page was built before the December 24 post, so it still names
	// the December 5 one, which is too old to matter.
	if report.State != KindCompleted || report.UniqueOriginalAnnouncements != 2 {
		t.Fatalf("report=%+v", report)
	}
	a := ViableAnnouncement(report)
	if a == nil || a.Key != dec24Key || a.Kind != KindCompleted || a.ProviderName() != ProviderAntigravity || a.Account != "_mohansolo" ||
		a.WindowEnd != nil || !slices.Equal(a.Feeds, []string{"antigravityreset", "geminireset"}) || !slices.Equal(a.Pools, []string{PoolGemini}) {
		t.Fatalf("announcement=%+v", a)
	}
	e := a.Notification(antigravityNow, false)
	if e.Title != "Antigravity (Gemini) reset announced" || e.Data["provider"] != "antigravity" || e.Data["pools"] != "gemini" ||
		!strings.HasPrefix(e.Message, `Varun Mohan (@_mohansolo): "Santa is in town`) ||
		!strings.HasSuffix(e.Message, "Data: https://antigravityreset.app/, https://geminireset.com/.") || strings.Contains(e.Message, "Codex") {
		t.Fatalf("notification=%+v", e)
	}
	if got := a.Notification(antigravityNow, true); got.Title != "Antigravity (Gemini) reset announcement retracted" || strings.Contains(got.Message, "Codex") {
		t.Fatalf("retraction=%+v", got)
	}
	if !slices.ContainsFunc(results[0].Signal.Warnings, func(w string) bool { return strings.Contains(w, "did not fully succeed") }) {
		t.Fatalf("monitor.ok=false is not visible: %v", results[0].Signal.Warnings)
	}
}

// A tracker that has not caught up still lists the previous reset. The newer
// post wins whichever tracker has it.
func TestAntigravityLaggingTrackerDoesNotHideNewerReset(t *testing.T) {
	gemini, antigravity := recordedAntigravity(t)
	lagging := strings.Replace(antigravity, `"announced_at":"2026-12-05T22:05:13.000Z"`, `"announced_at":"2026-12-23T22:05:13.000Z"`, 1)
	lagging = strings.Replace(lagging, `"verified":true`, `"verified":false`, 1)
	a := ViableAnnouncement(BuildReport(antigravityNow, antigravitySignals(t, antigravityNow, gemini, lagging)))
	if a == nil || a.Key != dec24Key || !slices.Equal(a.Feeds, []string{"geminireset"}) {
		t.Fatalf("announcement=%+v", a)
	}
}

func TestAntigravityPromiseHasNoDeadline(t *testing.T) {
	now := time.Date(2026, 11, 20, 19, 0, 0, 0, time.UTC)
	signal, err := normalizeGeminiReset(fixture(t, "geminireset-promise-2026-11-20.json"), nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if signal.Kind != KindPromised || signal.AnnouncementID != "2123848516581892181" || signal.Window.End != nil || !slices.Equal(signal.Pools, []string{PoolGemini}) {
		t.Fatalf("signal=%+v", signal)
	}
}

func TestAntigravityFreshnessFollowsLastSuccessfulCheck(t *testing.T) {
	gemini, _ := recordedAntigravity(t)
	checked := time.Date(2026, 12, 25, 0, 0, 30, 301e6, time.UTC)
	for _, tc := range []struct {
		now  time.Time
		want Freshness
	}{
		{checked.Add(antigravityMonitorTTL - time.Second), Fresh},
		{checked.Add(antigravityMonitorTTL), Stale},
		{checked.Add(-time.Hour), FutureDated},
	} {
		signal, err := normalizeGeminiReset([]byte(gemini), nil, tc.now)
		if err != nil || signal.Freshness != tc.want {
			t.Errorf("at %s freshness=%s want %s err=%v", tc.now, signal.Freshness, tc.want, err)
		}
	}
}

func TestAntigravityNormalizersRejectOrIgnoreBadRecords(t *testing.T) {
	const monitor = `"monitor":{"last_success":"2026-12-25T00:00:00Z","lastSuccessAt":"2026-12-25T00:00:00Z"}`
	for name, tc := range map[string]struct {
		normalize func([]byte, http.Header, time.Time) (Signal, error)
		body      string
		wantErr   bool
	}{
		"gemini no monitor":       {normalizeGeminiReset, `{}`, true},
		"gemini undated reset":    {normalizeGeminiReset, `{"last_reset":{"kind":"reset"},` + monitor + `}`, true},
		"gemini limit change":     {normalizeGeminiReset, `{"last_reset":{"kind":"limit","posted_at":"2026-12-24T00:00:00Z"},` + monitor + `}`, false},
		"gemini odd promises":     {normalizeGeminiReset, `{"pending_promises":{"x":1},` + monitor + `}`, false},
		"antigravity no monitor":  {normalizeAntigravityReset, `{"events":[]}`, true},
		"antigravity unverified":  {normalizeAntigravityReset, `{"events":[{"id":"1","product":"Antigravity","announced_at":"2026-12-24T00:00:00Z"}],` + monitor + `}`, false},
		"antigravity other brand": {normalizeAntigravityReset, `{"events":[{"id":"1","product":"Codex","verified":true,"announced_at":"2026-12-24T00:00:00Z"}],` + monitor + `}`, false},
	} {
		signal, err := tc.normalize([]byte(tc.body), nil, antigravityNow)
		if (err != nil) != tc.wantErr || (err == nil && signal.Kind != KindUnknown) {
			t.Errorf("%s: signal=%+v err=%v", name, signal, err)
		}
	}
}

func TestAntigravityPools(t *testing.T) {
	both := []string{PoolGemini, PoolPartner}
	for _, tc := range []struct {
		models []string
		all    bool
		want   []string
	}{
		{[]string{"Gemini"}, false, []string{PoolGemini}},
		{[]string{"Gemini", "Gemini 4 Argon"}, false, []string{PoolGemini}},
		{[]string{"Claude Opus"}, false, []string{PoolPartner}},
		{[]string{"Gemini", "GPT"}, false, both},
		{nil, true, both},
		{nil, false, []string{PoolGemini}},
	} {
		if got := antigravityPools(tc.models, tc.all); !slices.Equal(got, tc.want) {
			t.Errorf("pools(%v, %v)=%v want %v", tc.models, tc.all, got, tc.want)
		}
	}
}

func TestAnnouncementsStoredBeforeAntigravityAreCodex(t *testing.T) {
	a := Announcement{Key: "announcement:1"}
	if a.ProviderName() != ProviderCodex || !a.CoversPool("") || a.CoversPool(PoolGemini) {
		t.Fatalf("legacy announcement=%+v", a)
	}
}

// Reads the real trackers once: REDLINE_LIVE_RESET_SIGNALS=1.
func TestLiveAntigravityTrackers(t *testing.T) {
	if os.Getenv("REDLINE_LIVE_RESET_SIGNALS") != "1" {
		t.Skip("set REDLINE_LIVE_RESET_SIGNALS=1 to read the public Antigravity reset trackers")
	}
	for _, result := range FetchAll(t.Context(), Fetcher{}, AntigravitySources()) {
		if result.Error != nil {
			t.Errorf("source error: %+v", result.Error)
			continue
		}
		s := result.Signal
		if s.PublishedAt == nil || s.ClaimedOriginalURL == "" {
			t.Errorf("%s: incomplete signal %+v", s.Feed, s)
		}
		t.Logf("%s: %s %s %s pools=%v freshness=%s", s.Feed, s.Kind, s.PublishedAt, s.ClaimedOriginalURL, s.Pools, s.Freshness)
	}
}
