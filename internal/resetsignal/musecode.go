package resetsignal

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// MuseCodeResetsURL is the tracker's documented status endpoint. Unlike its
// history feeds (/data/resets.json, /rss/resets.xml) it says when the tracker
// last checked its sources and carries a scheduled reset's stated time.
const MuseCodeResetsURL = "https://musecode-resets.com/api/v1/status"

// museCodeSnapshotTTL bounds how long after the tracker's own last source
// check a snapshot counts as current. The feed publishes no expiry; it checks
// about once a minute, so a much older check means the tracker is stuck.
const museCodeSnapshotTTL = 30 * time.Minute

func museCodeSources() []Source {
	return []Source{{
		Name: "musecode-resets", Provider: ProviderMuseCode, Endpoint: MuseCodeResetsURL,
		Attribution: "Data: Muse Code Resets (https://musecode-resets.com/)", AttributionURL: "https://musecode-resets.com/",
		Normalize: normalizeMuseCodeResets,
	}}
}

type museCodePayload struct {
	Data *struct {
		CheckedAt string `json:"checked_at"`
		// Raw so that a missing field (a schema change) is an error, while
		// an explicit null means there is no such record.
		LatestReset    json.RawMessage `json:"latest_reset"`
		ScheduledReset json.RawMessage `json:"scheduled_reset"`
	} `json:"data"`
}

type museCodeReset struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	ResetType   string `json:"reset_type"`
	AnnouncedAt string `json:"announced_at"`
	Text        string `json:"text"`
	Announced   bool   `json:"announced"`
	// Verification is "curated" (human reviewed) or "provisional".
	Verification string `json:"verification"`
	Source       struct {
		Type string `json:"type"`
		URL  string `json:"url"`
	} `json:"source"`
}

type museCodeScheduled struct {
	ScheduledFor string `json:"scheduled_for"`
	ResetType    string `json:"reset_type"`
	Status       string `json:"status"`
	ObservedAt   string `json:"observed_at"`
	TweetID      string `json:"tweet_id"`
	TweetURL     string `json:"tweet_url"`
	Text         string `json:"text"`
}

// normalizeMuseCodeResets accepts only full resets linked to an X post. Limit
// changes, partial and unannounced resets, watches, and forecasts never become
// an announcement; malformed records are errors, not partial evidence.
func normalizeMuseCodeResets(body []byte, _ http.Header, now time.Time) (Signal, error) {
	var payload museCodePayload
	if err := decodeOne(body, &payload); err != nil {
		return Signal{}, err
	}
	if payload.Data == nil {
		return Signal{}, errors.New("missing data")
	}
	if payload.Data.LatestReset == nil || payload.Data.ScheduledReset == nil {
		return Signal{}, errors.New("missing latest_reset or scheduled_reset")
	}
	checked, err := requiredTime(payload.Data.CheckedAt, "checked_at")
	if err != nil {
		return Signal{}, err
	}
	var latest *museCodeReset
	if err := json.Unmarshal(payload.Data.LatestReset, &latest); err != nil {
		return Signal{}, fmt.Errorf("invalid latest_reset: %w", err)
	}
	var scheduled *museCodeScheduled
	if err := json.Unmarshal(payload.Data.ScheduledReset, &scheduled); err != nil {
		return Signal{}, fmt.Errorf("invalid scheduled_reset: %w", err)
	}
	expires := checked.Add(museCodeSnapshotTTL)
	signal := Signal{
		Kind: KindUnknown, CheckedAt: &checked, ExpiresAt: &expires,
		Freshness: freshness(now, &checked, &expires, nil, false),
		Window:    Window{Certainty: WindowMissing},
	}
	// The tracker lists a scheduled reset only while its post is newer than
	// the latest reset, so an upcoming one is the current announcement.
	used := false
	if scheduled != nil {
		if used, err = applyMuseCodeScheduled(&signal, *scheduled, now); err != nil {
			return Signal{}, err
		}
	}
	if !used && latest != nil {
		if err := applyMuseCodeLatest(&signal, *latest); err != nil {
			return Signal{}, err
		}
	}
	validateSignal(&signal, now)
	return signal, nil
}

func applyMuseCodeScheduled(signal *Signal, item museCodeScheduled, now time.Time) (bool, error) {
	at, err := requiredTime(item.ScheduledFor, "scheduled_reset.scheduled_for")
	if err != nil {
		return false, err
	}
	if item.ResetType != "full" || (item.Status != "pending" && item.Status != "awaiting_confirmation") {
		signal.Warnings = append(signal.Warnings, "scheduled reset not used: type "+strconv.Quote(item.ResetType)+", status "+strconv.Quote(item.Status))
		return false, nil
	}
	if !at.After(now) {
		signal.Warnings = append(signal.Warnings, "scheduled reset time has passed; this does not prove completion")
		return false, nil
	}
	if err := linkMuseCodePost(signal, item.TweetID, item.TweetURL, item.ObservedAt, item.Text); err != nil {
		return false, fmt.Errorf("scheduled_reset: %w", err)
	}
	signal.Kind = KindScheduled
	signal.Window = Window{End: &at, Certainty: WindowMirrorInterpretation, Basis: "Muse Code Resets' reading of the post's stated time; not independently verified"}
	return true, nil
}

func applyMuseCodeLatest(signal *Signal, item museCodeReset) error {
	kind := KindCompleted
	switch {
	case item.Kind != "reset":
		signal.Warnings = append(signal.Warnings, "latest record of kind "+strconv.Quote(item.Kind)+" is not a reset")
		return nil
	case !item.Announced:
		signal.Warnings = append(signal.Warnings, "latest reset has not been announced by the vendor")
		return nil
	case item.Source.Type != "x_post":
		signal.Warnings = append(signal.Warnings, "latest reset source of type "+strconv.Quote(item.Source.Type)+" is not an X post")
		return nil
	case item.ResetType == "banked":
		kind = KindBanked
	case item.ResetType != "full":
		signal.Warnings = append(signal.Warnings, "latest reset of type "+strconv.Quote(item.ResetType)+" is not a full reset")
		return nil
	}
	if err := linkMuseCodePost(signal, item.ID, item.Source.URL, item.AnnouncedAt, item.Text); err != nil {
		return fmt.Errorf("latest_reset: %w", err)
	}
	if item.Verification != "curated" {
		signal.Warnings = append(signal.Warnings, "the tracker has not yet reviewed this record by hand")
	}
	signal.Kind = kind
	return nil
}

// linkMuseCodePost identifies the announcement by its X post, because the post
// ID becomes the persistent deduplication key. A tracker ID that is itself a
// post ID must agree; a reset confirmed late keeps the tracker's own ID.
func linkMuseCodePost(signal *Signal, id, rawURL, at, text string) error {
	url, account := canonicalOriginal(rawURL)
	postID := statusID(url)
	if postID == "" || !allDigits(postID) || (allDigits(id) && id != postID) {
		return errors.New("record is not linked to a matching X post")
	}
	published, err := requiredTime(at, "post time")
	if err != nil {
		return err
	}
	signal.AnnouncementID, signal.ClaimedOriginalURL, signal.OriginalAccount = postID, url, account
	signal.PublishedAt = &published
	signal.Quote = sanitizeText(stripTrailingPostLinks(text), 280)
	signal.QuoteSource = "original_post"
	signal.GlobalAnnouncement = true
	return nil
}

func allDigits(text string) bool {
	return strings.Trim(text, "0123456789") == ""
}
