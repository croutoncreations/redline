package resetsignal

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// The recorded page keeps only the title and the embedded data; the CDN served
// a copy built at this time.
var costGoatBuilt = time.Date(2026, 12, 24, 4, 49, 48, 863e6, time.UTC)

func costGoatBody(built time.Time, events ...string) []byte {
	return fmt.Appendf(nil, `<html><script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"currentDateIso":%q,"tracker":{"events":[%s]}}}}</script></html>`,
		built.Format(time.RFC3339), strings.Join(events, ","))
}

func costGoatItem(id, brand, kind, date, source string) string {
	return fmt.Sprintf(`{"id":%q,"brand":%q,"type":%q,"date":%q,"source":%q,"summary":"s"}`, id, brand, kind, date, source)
}

func TestCostGoatRecordedGeminiPage(t *testing.T) {
	page := fixture(t, "costgoat-gemini.html")
	s, err := normalizeCostGoat(page, ProviderAntigravity, costGoatBuilt.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if s.Kind != KindCompleted || s.Freshness != Fresh || s.AnnouncementID != "2129336314948681895" || s.OriginalAccount != "_mohansolo" ||
		s.QuoteSource != "tracker_summary" || s.Window.End != nil || s.Pools != nil || !s.PublishedAt.Equal(time.Date(2026, 12, 5, 22, 5, 13, 0, time.UTC)) {
		t.Fatalf("signal=%+v", s)
	}
	if s, err = normalizeCostGoat(page, ProviderAntigravity, costGoatBuilt.Add(costGoatTTL)); err != nil || s.Freshness != Stale {
		t.Fatalf("old copy=%+v err=%v", s, err)
	}
}

// The adapter is shared: another product's page needs only its brand.
func TestCostGoatPicksNewestResetOfItsBrand(t *testing.T) {
	now := costGoatBuilt
	page := costGoatBody(now,
		costGoatItem("a-limit", "antigravity", "limit-change", "2026-12-23T00:00:00Z", ""),
		costGoatItem("a-future", "antigravity", "reset", "2027-12-23T00:00:00Z", ""),
		costGoatItem("a-reset", "antigravity", "reset", "2026-12-21T00:00:00Z", "javascript:alert(1)"),
		costGoatItem("a-older", "antigravity", "reset", "2026-12-20T00:00:00Z", ""),
		costGoatItem("g-banked", "grok", "banked", "2026-12-23T00:00:00Z", ""),
		costGoatItem("g-reset", "grok", "reset", "2026-12-22T00:00:00Z", ""))
	for brand, want := range map[string]string{"antigravity": "a-reset", "grok": "g-reset"} {
		if s, err := normalizeCostGoat(page, brand, now); err != nil || s.AnnouncementID != want || s.ClaimedOriginalURL != "" {
			t.Errorf("%s: %+v err=%v", brand, s, err)
		}
	}
	for name, body := range map[string][]byte{
		"brand missing": costGoatBody(now, costGoatItem("g", "grok", "reset", "2026-12-22T00:00:00Z", "")),
		"no events":     costGoatBody(now),
		"no data":       []byte("<html></html>"),
		"unterminated":  []byte(`<script id="__NEXT_DATA__">{}`),
		"no build time": []byte(`<script id="__NEXT_DATA__">{}</script>`),
		"future build":  costGoatBody(now.Add(time.Hour), costGoatItem("a", "antigravity", "reset", "2026-12-21T00:00:00Z", "")),
	} {
		if s, err := normalizeCostGoat(body, ProviderAntigravity, now); err == nil {
			t.Errorf("%s accepted: %+v", name, s)
		}
	}
}

// costgoat does not say which model groups a reset covers. It backs the same
// post without changing the groups the others name, and alone names none.
func TestCostGoatNeverDecidesPools(t *testing.T) {
	const post = "https://x.com/_mohansolo/status/2136233307503525904"
	costgoat, err := normalizeCostGoat(costGoatBody(antigravityNow, costGoatItem("a", "antigravity", "reset", "2026-12-24T22:51:24Z", post)), ProviderAntigravity, antigravityNow)
	if err != nil {
		t.Fatal(err)
	}
	costgoat.Feed, costgoat.Provider = "costgoat-antigravity", ProviderAntigravity
	gemini, err := normalizeGeminiReset(fixture(t, "geminireset-status-2026-12-25.json"), nil, antigravityNow)
	if err != nil {
		t.Fatal(err)
	}
	gemini.Feed, gemini.Provider = "geminireset", ProviderAntigravity
	both := ViableAnnouncement(BuildReport(antigravityNow, []SourceResult{{Signal: &costgoat}, {Signal: &gemini}}))
	if both == nil || both.Key != dec24Key || len(both.Feeds) != 2 || !slices.Equal(both.Pools, []string{PoolGemini}) || both.QuoteFeed != "geminireset" {
		t.Fatalf("both=%+v", both)
	}
	alone := ViableAnnouncement(BuildReport(antigravityNow, []SourceResult{{Signal: &costgoat}}))
	if alone == nil || alone.Key != dec24Key || alone.Pools != nil || alone.CoversPool(PoolGemini) || alone.Notification(antigravityNow, false).Title != "Antigravity reset announced" {
		t.Fatalf("alone=%+v", alone)
	}
}
