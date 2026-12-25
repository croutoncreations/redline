package resetsignal

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// GrokBotResetURL is the JSON behind grokbot-reset.com's reset archive. It is
// undocumented, but the site's robots.txt allows it explicitly.
const GrokBotResetURL = "https://grokbot-reset.com/api/history"

// grokBotResetTTL bounds how long a read stands in for the live list. The feed
// is served no-store and carries no check time or expiry of its own.
const grokBotResetTTL = time.Hour

func grokBotResetSource() Source {
	return Source{
		Name: "grokbot-reset", Provider: ProviderGrok, Endpoint: GrokBotResetURL,
		Attribution: "Data: grokbot-reset.com", AttributionURL: "https://grokbot-reset.com/",
		Normalize: normalizeGrokBotReset,
	}
}

type grokBotResetEvent struct {
	ID       string `json:"id"`
	At       int64  `json:"at"`
	Source   string `json:"source"`
	Scope    string `json:"scope"`
	Evidence []struct {
		URL      string `json:"url"`
		PostedAt int64  `json:"postedAt"`
		Text     string `json:"text"`
	} `json:"evidence"`
}

func normalizeGrokBotReset(body []byte, _ http.Header, now time.Time) (Signal, error) {
	var events []grokBotResetEvent
	if err := decodeOne(body, &events); err != nil {
		return Signal{}, err
	}
	if events == nil {
		return Signal{}, errors.New("reset history is not a list")
	}
	expires := now.Add(grokBotResetTTL)
	signal := Signal{
		Kind: KindUnknown, CheckedAt: &now, ExpiresAt: &expires, Freshness: Fresh,
		Window: Window{Certainty: WindowMissing}, GlobalAnnouncement: true,
	}
	var latest *grokBotResetEvent
	for i := range events {
		event := &events[i]
		if !plausibleTime(time.UnixMilli(event.At), now) {
			signal.Warnings = append(signal.Warnings, "ignored an undated or future-dated reset")
			continue
		}
		if latest == nil || event.At > latest.At {
			latest = event
		}
	}
	if latest == nil {
		if len(events) > 0 {
			return Signal{}, errors.New("no reset in the history has a usable time")
		}
		return signal, nil
	}
	signal.Kind = KindCompleted
	published := time.UnixMilli(latest.At).UTC()
	signal.PublishedAt = &published
	if strings.EqualFold(latest.Source, "community_reported") || strings.EqualFold(latest.Scope, "some_accounts") {
		signal.PartialScope, signal.GlobalAnnouncement = true, false
		signal.Warnings = append(signal.Warnings, "users reported this reset on some accounts; the tracker has not confirmed it for everyone")
	}
	for _, evidence := range latest.Evidence {
		url, account, id := xPost(evidence.URL)
		official := strings.EqualFold(account, "bot")
		if url == "" || (signal.ClaimedOriginalURL != "" && !official) {
			continue
		}
		signal.ClaimedOriginalURL, signal.OriginalAccount, signal.AnnouncementID = url, account, id
		signal.Quote = sanitizeText(stripTrailingPostLinks(evidence.Text), 280)
		signal.QuoteSource = "original_post"
		if posted := time.UnixMilli(evidence.PostedAt).UTC(); plausibleTime(posted, now) {
			signal.PublishedAt = &posted
		}
		if official {
			break
		}
	}
	if signal.AnnouncementID == "" {
		signal.AnnouncementID = trackerEventID(latest.ID)
	}
	validateSignal(&signal, now)
	return signal, nil
}

// plausibleTime rejects future times and nonsense ones, such as a zero value or
// a year JSON cannot encode.
func plausibleTime(at, now time.Time) bool {
	return at.UTC().Year() >= 2020 && !at.After(now.Add(5*time.Minute))
}

var (
	xAccount  = regexp.MustCompile(`^[A-Za-z0-9_]{1,15}$`)
	xStatusID = regexp.MustCompile(`^[0-9]{1,20}$`)
	eventID   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:._-]{0,99}$`)
)

// trackerEventID returns a tracker's own event ID, which identifies a reset
// that links no X post, or "" when it is not a plain identifier.
func trackerEventID(id string) string {
	if !eventID.MatchString(id) {
		return ""
	}
	return id
}

// xPost returns a post's canonical URL, account and status ID, or empty
// strings for anything but a well-formed X post link.
func xPost(raw string) (url, account, id string) {
	url, account = canonicalOriginal(raw)
	if url == "" || !xAccount.MatchString(account) || !xStatusID.MatchString(statusID(url)) {
		return "", "", ""
	}
	return url, account, statusID(url)
}
