package resetsignal

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// CostGoatURL serves one tracker page per product: claude, codex, grok, gemini.
const CostGoatURL = "https://costgoat.com/resets/"

const (
	// costGoatTTL follows the page's own build time. The CDN may serve a copy
	// for a day, so a normal page is up to about a day old.
	costGoatTTL = 48 * time.Hour
	// costGoatMinInterval avoids refetching a page that changes at most a few
	// times a day on every poll.
	costGoatMinInterval = time.Hour
	costGoatMaxBody     = int64(1 << 20)
)

// costGoatSource reads one costgoat.com tracker page. brand is the tracker's
// own name for the product, which can differ from the page (the gemini page
// lists "antigravity" events).
func costGoatSource(provider, page, brand string) Source {
	return Source{
		Name: "costgoat-" + provider, Provider: provider, Endpoint: CostGoatURL + page,
		Attribution: "Data: costgoat.com", AttributionURL: CostGoatURL + page,
		MediaType: "text/html", MaxBody: costGoatMaxBody, MinInterval: costGoatMinInterval,
		Normalize: func(body []byte, _ http.Header, now time.Time) (Signal, error) {
			return normalizeCostGoat(body, brand, now)
		},
	}
}

type costGoatPage struct {
	Props struct {
		PageProps struct {
			BuiltAt string `json:"currentDateIso"`
			Tracker struct {
				Events []costGoatEvent `json:"events"`
			} `json:"tracker"`
		} `json:"pageProps"`
	} `json:"props"`
}

type costGoatEvent struct {
	ID      string `json:"id"`
	Brand   string `json:"brand"`
	Date    string `json:"date"`
	Type    string `json:"type"`
	Summary string `json:"summary"`
	Source  string `json:"source"`
}

// normalizeCostGoat reports the newest reset listed for brand. Banked resets
// and limit changes are not resets and are left out.
func normalizeCostGoat(body []byte, brand string, now time.Time) (Signal, error) {
	data, err := nextData(body)
	if err != nil {
		return Signal{}, err
	}
	var page costGoatPage
	if err := decodeOne(data, &page); err != nil {
		return Signal{}, err
	}
	built, err := requiredTime(page.Props.PageProps.BuiltAt, "currentDateIso")
	if err != nil {
		return Signal{}, err
	}
	if !plausibleTime(built, now) {
		return Signal{}, errors.New("page build time is not plausible")
	}
	expires := built.Add(costGoatTTL)
	signal := Signal{
		Kind: KindUnknown, CheckedAt: &built, ExpiresAt: &expires,
		Freshness: freshness(now, &built, &expires, nil, false),
		Window:    Window{Certainty: WindowMissing}, GlobalAnnouncement: true,
	}
	var latest *costGoatEvent
	var published time.Time
	listed, resets := 0, 0
	for i := range page.Props.PageProps.Tracker.Events {
		event := &page.Props.PageProps.Tracker.Events[i]
		if !strings.EqualFold(event.Brand, brand) {
			continue
		}
		listed++
		if !strings.EqualFold(event.Type, "reset") {
			continue
		}
		resets++
		at, err := requiredTime(event.Date, "date")
		if err != nil || !plausibleTime(at, now) {
			signal.Warnings = append(signal.Warnings, "ignored an undated or future-dated reset")
			continue
		}
		if latest == nil || at.After(published) {
			latest, published = event, at
		}
	}
	if listed == 0 {
		// Every page has history, so an empty one means the layout changed.
		return Signal{}, fmt.Errorf("page lists no %s events", brand)
	}
	if latest == nil {
		if resets > 0 {
			return Signal{}, fmt.Errorf("no %s reset has a usable date", brand)
		}
		return signal, nil
	}
	signal.Kind = KindCompleted
	signal.PublishedAt = &published
	signal.Quote = sanitizeText(latest.Summary, 280)
	signal.QuoteSource = "tracker_summary"
	signal.ClaimedOriginalURL, signal.OriginalAccount, signal.AnnouncementID = xPost(latest.Source)
	if signal.AnnouncementID == "" {
		signal.AnnouncementID = trackerEventID(latest.ID)
	}
	validateSignal(&signal, now)
	return signal, nil
}

// nextData extracts the JSON a Next.js page embeds for its own scripts. Next.js
// escapes "<" inside it, so the first closing tag ends the document.
func nextData(body []byte) ([]byte, error) {
	_, rest, found := bytes.Cut(body, []byte(`<script id="__NEXT_DATA__"`))
	if found {
		_, rest, found = bytes.Cut(rest, []byte(">"))
	}
	if found {
		rest, _, found = bytes.Cut(rest, []byte("</script>"))
	}
	if !found {
		return nil, errors.New("page has no embedded __NEXT_DATA__ JSON")
	}
	return rest, nil
}
