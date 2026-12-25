package resetsignal

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

var museNow = time.Date(2026, 10, 15, 18, 51, 0, 0, time.UTC)

const (
	musePost      = "2110798276932853945"
	museScheduled = `"scheduled_reset": {"scheduled_for":"2026-10-15T23:00:00Z","reset_type":"full","status":"pending","observed_at":"2026-10-15T18:40:00Z","tweet_id":"2110803201893232663","tweet_url":"https://x.com/alexandr_wang/status/2110803201893232663","text":"reset tonight"}`
)

func fetchMuse(t *testing.T, body string, now time.Time) Report {
	t.Helper()
	fetcher := Fetcher{
		HTTP: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return response(http.StatusOK, "application/json; charset=utf-8", body, nil), nil
		})},
		Now: func() time.Time { return now },
	}
	return BuildReport(now, FetchAll(context.Background(), fetcher, SourcesFor([]string{ProviderMuseCode})))
}

func TestMuseCodeResetIsAnnounced(t *testing.T) {
	report := fetchMuse(t, string(fixture(t, "musecode-status.json")), museNow)
	a := ViableAnnouncement(report)
	if a == nil || a.Provider != ProviderMuseCode || a.Kind != KindCompleted || a.Key != "muse-code:announcement:"+musePost ||
		a.Account != "mjdouglas" || a.WindowEnd != nil || strings.Contains(a.Quote, "t.co") {
		t.Fatalf("announcement=%+v report=%+v", a, report)
	}
	event := a.Notification(museNow, false)
	if event.Title != "Muse Code reset announced" || event.Data["provider"] != ProviderMuseCode ||
		strings.Contains(event.Message, "Codex") || !strings.Contains(event.Message, "https://musecode-resets.com/") {
		t.Fatalf("event=%+v", event)
	}
	if retracted := a.Notification(museNow, true); strings.Contains(retracted.Title+retracted.Message, "Codex") {
		t.Fatalf("retraction=%+v", retracted)
	}
}

func TestMuseCodeRecordsThatAreNotResetsNeverAnnounce(t *testing.T) {
	reset := string(fixture(t, "musecode-status.json"))
	limitChange := time.Date(2026, 9, 15, 22, 11, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		body string
		now  time.Time
	}{
		"limit change":       {string(fixture(t, "musecode-limit-change.json")), limitChange},
		"partial":            {strings.Replace(reset, `"reset_type": "full"`, `"reset_type": "partial"`, 1), museNow},
		"banked":             {strings.Replace(reset, `"reset_type": "full"`, `"reset_type": "banked"`, 1), museNow},
		"unknown type":       {strings.Replace(reset, `"reset_type": "full"`, `"reset_type": "new"`, 1), museNow},
		"unannounced":        {strings.Replace(reset, `"announced": true`, `"announced": false`, 1), museNow},
		"vendor page":        {strings.Replace(reset, `"x_post"`, `"vendor_page"`, 1), museNow},
		"no resets":          {`{"data":{"checked_at":"2026-10-15T18:50:00Z","latest_reset":null,"scheduled_reset":null}}`, museNow},
		"old reset":          {strings.Replace(reset, `"announced_at": "2026-10-15`, `"announced_at": "2026-10-11`, 1), museNow},
		"future reset":       {strings.Replace(reset, `"announced_at": "2026-10-15`, `"announced_at": "2026-10-16`, 1), museNow},
		"tracker stuck":      {reset, museNow.Add(museCodeSnapshotTTL)},
		"provisional":        {strings.Replace(reset, `"curated"`, `"provisional"`, 1), museNow},
		"no verification":    {strings.Replace(reset, `"verification"`, `"verified"`, 1), museNow},
		"active watch alone": {strings.Replace(strings.Replace(reset, `"kind": "reset"`, `"kind": "policy"`, 1), `"active_watch": null`, `"active_watch": {"level":"strong","reset_type":"full"}`, 1), museNow},
	} {
		t.Run(name, func(t *testing.T) {
			report := fetchMuse(t, tc.body, tc.now)
			if report.Sources[0].Error != nil {
				t.Fatalf("well-formed record rejected: %+v", report.Sources[0].Error)
			}
			if a := ViableAnnouncement(report); a != nil {
				t.Fatalf("announced %+v", a)
			}
		})
	}
}

func TestMuseCodeMalformedFeedIsAnError(t *testing.T) {
	reset := string(fixture(t, "musecode-status.json"))
	for name, body := range map[string]string{
		"not json":           "<html>",
		"empty object":       `{}`,
		"null data":          `{"data":null}`,
		"trailing value":     reset + `{}`,
		"no checked_at":      strings.Replace(reset, `"checked_at"`, `"checked"`, 1),
		"future check":       strings.Replace(reset, `"checked_at": "2026-10-15`, `"checked_at": "2026-10-16`, 1),
		"year overflow":      strings.Replace(reset, `"2026-10-15T18:21:40.000Z"`, `"9999-12-31T23:59:59-23:59"`, 1),
		"no latest_reset":    strings.Replace(reset, `"latest_reset"`, `"latest"`, 1),
		"no scheduled_reset": strings.Replace(reset, `"scheduled_reset"`, `"scheduled"`, 1),
		"bad reset time":     strings.Replace(reset, `"2026-10-15T18:21:40.000Z"`, `"yesterday"`, 1),
		"reset is a list":    strings.Replace(reset, `"scheduled_reset": null`, `"scheduled_reset": []`, 1),
		"id mismatch":        strings.Replace(reset, `"id": "`+musePost, `"id": "123`, 1),
		"missing id":         strings.Replace(reset, `"id": "`+musePost, `"id": "`, 1),
		"foreign host":       strings.Replace(reset, "https://x.com/", "https://x.com.evil.example/", 1),
		"non-numeric post":   strings.Replace(reset, "/status/"+musePost, "/status/abc", 1),
		"bad schedule time":  strings.Replace(reset, `"scheduled_reset": null`, strings.Replace(museScheduled, "2026-10-15T23:00:00Z", "tonight", 1), 1),
	} {
		t.Run(name, func(t *testing.T) {
			report := fetchMuse(t, body, museNow)
			result := report.Sources[0]
			if result.Error == nil || result.Error.Code != "decode" || result.Provider != ProviderMuseCode || ViableAnnouncement(report) != nil {
				t.Fatalf("result=%+v", result)
			}
		})
	}
}

func TestMuseCodeLateConfirmationKeysOnThePost(t *testing.T) {
	body := strings.Replace(string(fixture(t, "musecode-status.json")), `"id": "`+musePost, `"id": "musecode-unannounced-2026-10-15`, 1)
	if a := ViableAnnouncement(fetchMuse(t, body, museNow)); a == nil || a.Key != "muse-code:announcement:"+musePost {
		t.Fatalf("announcement=%+v", a)
	}
}

func TestMuseCodeScheduledReset(t *testing.T) {
	body := strings.Replace(string(fixture(t, "musecode-status.json")), `"scheduled_reset": null`, museScheduled, 1)
	a := ViableAnnouncement(fetchMuse(t, body, museNow))
	want := time.Date(2026, 10, 15, 23, 0, 0, 0, time.UTC)
	// The time is the tracker's reading, so it is a promise, as for Codex.
	if a == nil || a.Kind != KindPromised || a.WindowEnd == nil || !a.WindowEnd.Equal(want) || a.Key != "muse-code:announcement:2110803201893232663" {
		t.Fatalf("announcement=%+v", a)
	}
	if title := a.Notification(museNow, false).Title; title != "Muse Code reset promised" {
		t.Fatalf("title=%q", title)
	}
	for name, replaced := range map[string]string{
		"passed":         strings.Replace(body, "2026-10-15T23:00:00Z", "2026-10-15T18:45:00Z", 1),
		"far off":        strings.Replace(body, "2026-10-15T23:00:00Z", "2099-10-15T23:00:00Z", 1),
		"older post":     strings.Replace(body, "2026-10-15T18:40:00Z", "2026-10-15T18:20:00Z", 1),
		"banked":         strings.Replace(body, `"reset_type":"full"`, `"reset_type":"banked"`, 1),
		"unknown status": strings.Replace(body, `"pending"`, `"cancelled"`, 1),
	} {
		if a := ViableAnnouncement(fetchMuse(t, replaced, museNow)); a == nil || a.Kind != KindCompleted {
			t.Errorf("%s: announcement=%+v, want the latest reset", name, a)
		}
	}
}

func TestSplitByProviderKeepsCodexSeparate(t *testing.T) {
	codex, others := SplitByProvider([]SourceResult{{}, {Provider: ProviderMuseCode}, {Provider: ProviderCodex}, {Provider: "other"}, {Provider: ProviderMuseCode}})
	if len(codex) != 2 || len(others) != 2 || len(others[0]) != 2 || others[0][0].Provider != ProviderMuseCode || len(others[1]) != 1 {
		t.Fatalf("codex=%+v others=%+v", codex, others)
	}
}
