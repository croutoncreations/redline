package resetsignal

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// grokNow is shortly after the reset both fixtures list first.
var grokNow = time.Date(2026, 11, 9, 20, 0, 0, 0, time.UTC)

const botPost = "https://x.com/bot/status/2119871982946971659"

// costGoatFixture is the captured page as if it had been built at built.
func costGoatFixture(t *testing.T, built time.Time) []byte {
	t.Helper()
	const captured = "2026-12-24T05:53:58.242Z"
	page := string(fixture(t, "costgoat-grok.html"))
	if !strings.Contains(page, captured) {
		t.Fatal("fixture build time changed")
	}
	return []byte(strings.Replace(page, captured, built.Format(time.RFC3339), 1))
}

func costGoatEvents(built time.Time, events string) []byte {
	return []byte(fmt.Sprintf(`<html><script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"currentDateIso":%q,"tracker":{"events":[%s]}}}}</script></html>`, built.Format(time.RFC3339), events))
}

func TestNormalizeGrokBotResetCommunityReport(t *testing.T) {
	s, err := normalizeGrokBotReset(fixture(t, "grokbot-reset-history.json"), nil, grokNow)
	if err != nil {
		t.Fatal(err)
	}
	if s.Kind != KindCompleted || s.Freshness != Fresh || !s.PartialScope || s.GlobalAnnouncement || s.AnnouncementID != "2119689948739580234" ||
		s.OriginalAccount != "ShipGeneration" || s.QuoteSource != "original_post" || !s.PublishedAt.Equal(time.Date(2026, 11, 9, 7, 14, 0, 0, time.UTC)) {
		t.Fatalf("signal=%+v", s)
	}
}

func TestNormalizeGrokBotResetPrefersOfficialPost(t *testing.T) {
	posted := grokNow.Add(-time.Hour).UnixMilli()
	body := fmt.Sprintf(`[{"id":"old","at":1,"evidence":[]},{"id":"new","at":%d,"source":"official","evidence":[
		{"url":"https://x.com/someone/status/1","postedAt":%d,"text":"reset?"},
		{"url":"https://evil.example/bot/status/3","postedAt":%d,"text":"no"},
		{"url":%q,"postedAt":%d,"text":"We've reset\u0000 limits. https://t.co/x"}]}]`, posted, posted, posted, botPost, posted)
	s, err := normalizeGrokBotReset([]byte(body), nil, grokNow)
	if err != nil {
		t.Fatal(err)
	}
	if s.ClaimedOriginalURL != botPost || s.OriginalAccount != "bot" || s.PartialScope || !s.GlobalAnnouncement || s.Quote != "We've reset limits." {
		t.Fatalf("signal=%+v", s)
	}
}

func TestNormalizeGrokBotResetRejectsUnusableInput(t *testing.T) {
	for name, body := range map[string]string{
		"not a list": `{"lastReset":null}`, "null": `null`, "html": `<html>`, "two values": `[] []`,
		"no usable time": `[{"id":"x","at":0}]`,
		"future only":    fmt.Sprintf(`[{"id":"x","at":%d}]`, grokNow.Add(time.Hour).UnixMilli()),
	} {
		if s, err := normalizeGrokBotReset([]byte(body), nil, grokNow); err == nil {
			t.Errorf("%s accepted: %+v", name, s)
		}
	}
	s, err := normalizeGrokBotReset([]byte(`[]`), nil, grokNow)
	if err != nil || s.Kind != KindUnknown {
		t.Fatalf("empty history=%+v err=%v", s, err)
	}
	// Links that are not X posts never become the source, only the tracker ID.
	s, err = normalizeGrokBotReset([]byte(fmt.Sprintf(`[{"id":"ev-1","at":%d,"evidence":[{"url":"https://x.com/bot/status/12%%0a"},{"url":"javascript:alert(1)"}]}]`, grokNow.UnixMilli())), nil, grokNow)
	if err != nil || s.ClaimedOriginalURL != "" || s.AnnouncementID != "ev-1" {
		t.Fatalf("hostile links=%+v err=%v", s, err)
	}
}

func TestNormalizeCostGoatCapturedPage(t *testing.T) {
	s, err := normalizeCostGoat(costGoatFixture(t, grokNow), "grok", grokNow)
	if err != nil {
		t.Fatal(err)
	}
	if s.Kind != KindCompleted || s.Freshness != Fresh || s.ClaimedOriginalURL != botPost || s.OriginalAccount != "bot" ||
		s.QuoteSource != "tracker_summary" || !strings.HasPrefix(s.Quote, "Reset weekly limits for all Grok Bot users") ||
		!s.PublishedAt.Equal(time.Date(2026, 11, 9, 19, 17, 20, 0, time.UTC)) {
		t.Fatalf("signal=%+v", s)
	}
	// An old cached copy is not current evidence.
	s, err = normalizeCostGoat(costGoatFixture(t, grokNow), "grok", grokNow.Add(49*time.Hour))
	if err != nil || s.Freshness != Stale {
		t.Fatalf("old copy=%+v err=%v", s, err)
	}
}

func TestNormalizeCostGoatFiltersBrandAndType(t *testing.T) {
	event := func(id, brand, kind, date string) string {
		return fmt.Sprintf(`{"id":%q,"brand":%q,"type":%q,"date":%q,"source":"https://example.com/news","summary":"s"}`, id, brand, kind, date)
	}
	page := costGoatEvents(grokNow, strings.Join([]string{
		event("codex-new", "codex", "reset", "2026-11-09T19:00:00Z"),
		event("grok-banked", "grok", "banked", "2026-11-09T18:00:00Z"),
		event("grok-limits", "grok", "limit-change", "2026-11-09T17:00:00Z"),
		event("grok-future", "grok", "reset", "2027-11-09T17:00:00Z"),
		event("grok-reset", "grok", "reset", "2026-11-08T17:00:00Z"),
	}, ","))
	for brand, want := range map[string]string{"grok": "grok-reset", "codex": "codex-new"} {
		s, err := normalizeCostGoat(page, brand, grokNow)
		if err != nil || s.AnnouncementID != want || s.ClaimedOriginalURL != "" {
			t.Errorf("%s: %+v err=%v", brand, s, err)
		}
	}
	for _, built := range []time.Time{grokNow.Add(time.Hour), time.Date(9999, 12, 31, 23, 59, 59, 0, time.FixedZone("", -23*3600)), {}} {
		if s, err := normalizeCostGoat(costGoatEvents(built, event("r", "grok", "reset", "2026-11-08T17:00:00Z")), "grok", grokNow); err == nil {
			t.Errorf("built %s accepted: %+v", built, s)
		}
	}
	s, err := normalizeCostGoat(costGoatEvents(grokNow, event("b", "grok", "banked", "2026-11-09T18:00:00Z")), "grok", grokNow)
	if err != nil || s.Kind != KindUnknown {
		t.Fatalf("banked only=%+v err=%v", s, err)
	}
	for name, body := range map[string][]byte{
		"brand missing": page, "no events": costGoatEvents(grokNow, ""), "no data": []byte("<html></html>"),
		"unterminated": []byte(`<script id="__NEXT_DATA__">{}`), "no build time": []byte(`<script id="__NEXT_DATA__">{}</script>`),
	} {
		if s, err := normalizeCostGoat(body, "antigravity", grokNow); err == nil {
			t.Errorf("%s accepted: %+v", name, s)
		}
	}
}

func fetchGrok(t *testing.T, history string) Report {
	t.Helper()
	fetcher := Fetcher{Now: func() time.Time { return grokNow }, HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == GrokBotResetURL {
			return response(http.StatusOK, "application/json; charset=utf-8", history, nil), nil
		}
		if got := r.Header.Get("Accept"); got != "text/html" {
			t.Errorf("costgoat Accept=%q", got)
		}
		return response(http.StatusOK, "text/html; charset=utf-8", string(costGoatFixture(t, grokNow)), nil), nil
	})}}
	results := FetchAll(context.Background(), fetcher, GrokSources())
	for _, r := range results {
		if r.Error != nil || r.Signal.Provider != ProviderGrok {
			t.Fatalf("result=%+v", r)
		}
	}
	return BuildReport(grokNow, results)
}

func TestGrokSourcesDeduplicate(t *testing.T) {
	// Same post on both trackers: one announcement seen by both.
	posted := time.Date(2026, 11, 9, 19, 17, 20, 0, time.UTC).UnixMilli()
	a := ViableAnnouncement(fetchGrok(t, fmt.Sprintf(`[{"id":"x","at":%d,"source":"official","evidence":[{"url":%q,"postedAt":%d,"text":"We've reset weekly limits."}]}]`, posted, botPost, posted)))
	if a == nil || a.Key != "grok:announcement:2119871982946971659" || strings.Join(a.Feeds, ",") != "costgoat-grok,grokbot-reset" || a.Provider != ProviderGrok {
		t.Fatalf("shared post=%+v", a)
	}
	e := a.Notification(grokNow, false)
	if e.Title != "Grok reset announced" || e.Data["provider"] != "grok" || strings.Contains(e.Message, "Codex") {
		t.Fatalf("event=%+v", e)
	}

	// The captured pair links different posts for one reset. The confirmed,
	// all-users record wins over the partial community report.
	report := fetchGrok(t, string(fixture(t, "grokbot-reset-history.json")))
	all := viableAnnouncements(report)
	if len(all) != 2 || all[0].PartialScope || all[0].URL != botPost || !all[1].PartialScope {
		t.Fatalf("captured=%+v", all)
	}
	if !SameReset(all[0], all[1]) {
		t.Fatal("one reset counted twice")
	}
	partial := all[1].Notification(grokNow, false)
	if partial.Title != "Grok reset reported" || !strings.Contains(partial.Message, "Grok reset on some accounts reported complete") || strings.Contains(partial.Message, "Global") {
		t.Fatalf("partial=%+v", partial)
	}
}

func TestSameResetWindowIsGrokOnly(t *testing.T) {
	at := func(d time.Duration) *time.Time { v := grokNow.Add(d); return &v }
	a := Announcement{Key: "a", Provider: ProviderGrok, Kind: KindCompleted, PublishedAt: at(0)}
	b := Announcement{Key: "b", Provider: ProviderGrok, Kind: KindCompleted, PublishedAt: at(-12 * time.Hour)}
	if !SameReset(a, b) || !SameReset(b, a) {
		t.Fatal("nearby Grok reports not joined")
	}
	b.PublishedAt = at(-25 * time.Hour)
	if SameReset(a, b) {
		t.Fatal("separate Grok resets joined")
	}
	b.PublishedAt = at(-time.Hour)
	a.Provider, b.Provider = "", ""
	if SameReset(a, b) {
		t.Fatal("separate Codex resets joined")
	}
	b.Key, b.Provider = "a", ProviderGrok
	if SameReset(a, b) {
		t.Fatal("providers joined")
	}
}

func TestAnnouncementAppliesOnlyToItsProvider(t *testing.T) {
	for _, tc := range []struct {
		announced, account string
		want               bool
	}{
		{"", "codex", true}, {"codex", " Codex ", true}, {"grok", "grok", true},
		{"grok", "codex", false}, {"grok", "claude", false}, {"grok", "cursor", false},
		{"", "claude", false}, {"", "", false}, {"grok", "", false},
	} {
		if got := (Announcement{Provider: tc.announced}).AppliesTo(tc.account); got != tc.want {
			t.Errorf("%q applies to %q=%v", tc.announced, tc.account, got)
		}
	}
}

func TestFetchHTMLSourceTypeAndSize(t *testing.T) {
	source := costGoatSource(ProviderGrok, "grok", "grok")
	fetch := func(contentType, body string) *SourceError {
		fetcher := Fetcher{Now: func() time.Time { return grokNow }, HTTP: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return response(http.StatusOK, contentType, body, nil), nil
		})}}
		return FetchAll(context.Background(), fetcher, []Source{source})[0].Error
	}
	if err := fetch("application/json", "{}"); err == nil || err.Code != "unexpected_type" {
		t.Fatalf("type error=%+v", err)
	}
	if err := fetch("text/html", strings.Repeat("x", 1<<20+1)); err == nil || err.Code != "oversized" {
		t.Fatalf("size error=%+v", err)
	}
	if err := fetch("text/html", strings.Repeat("x", 300<<10)); err == nil || err.Code != "decode" {
		t.Fatalf("a page over the JSON limit must reach the parser: %+v", err)
	}
}
