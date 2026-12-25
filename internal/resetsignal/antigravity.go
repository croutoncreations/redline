package resetsignal

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	GeminiResetURL      = "https://geminireset.com/api/v1/status.json"
	AntigravityResetURL = "https://antigravityreset.app/api/resets?locale=en"
)

// Antigravity model groups a reset can cover, named like antigravity_pool.
const (
	PoolGemini  = "gemini"
	PoolPartner = "partner"
)

// antigravityMonitorTTL is how long after a tracker's last successful check its
// record counts as fresh. Neither tracker publishes an expiry, and
// antigravityreset.app only rewrites its check time hourly, so this is
// Redline's own bound. The records are dated posts, which do not change
// between checks; the 72-hour announcement age limit still applies.
const antigravityMonitorTTL = 6 * time.Hour

// AntigravitySources are the public Google Antigravity reset trackers. The first
// two document a free, keyless JSON API and ask for a link back. costgoat.com is
// a slower backup read from its web page. All link the same X posts, so
// agreement is not independent confirmation.
func AntigravitySources() []Source {
	return []Source{
		{Name: "geminireset", Provider: ProviderAntigravity, Endpoint: GeminiResetURL, Attribution: "Data: geminireset.com", AttributionURL: "https://geminireset.com/", Normalize: normalizeGeminiReset},
		{Name: "antigravityreset", Provider: ProviderAntigravity, Endpoint: AntigravityResetURL, Attribution: "Data: antigravityreset.app", AttributionURL: "https://antigravityreset.app/", Normalize: normalizeAntigravityReset},
		costGoatSource(ProviderAntigravity, "gemini", ProviderAntigravity),
	}
}

type geminiResetEvent struct {
	Kind     string   `json:"kind"`
	PostedAt string   `json:"posted_at"`
	Models   []string `json:"models"`
	Review   string   `json:"review"`
	Source   struct {
		ID   string `json:"id"`
		URL  string `json:"url"`
		Text string `json:"text"`
	} `json:"source"`
}

type geminiResetPayload struct {
	LastReset *geminiResetEvent `json:"last_reset"`
	// PendingPromises is read leniently: its item shape is not documented and
	// is assumed to match the ledger's other events.
	PendingPromises json.RawMessage `json:"pending_promises"`
	Monitor         struct {
		LastSuccess string `json:"last_success"`
		OK          *bool  `json:"ok"`
	} `json:"monitor"`
}

// normalizeGeminiReset reports the tracker's newest post: its last confirmed
// reset, or an unfulfilled promise published after it.
func normalizeGeminiReset(body []byte, _ http.Header, now time.Time) (Signal, error) {
	var payload geminiResetPayload
	if err := decodeOne(body, &payload); err != nil {
		return Signal{}, err
	}
	signal, err := antigravitySignal(payload.Monitor.LastSuccess, "monitor.last_success", now)
	if err != nil {
		return Signal{}, err
	}
	if payload.Monitor.OK != nil && !*payload.Monitor.OK {
		signal.Warnings = append(signal.Warnings, "tracker reports its latest check did not fully succeed; freshness follows its last successful check")
	}
	var newest geminiResetEvent
	if payload.LastReset != nil && strings.EqualFold(strings.TrimSpace(payload.LastReset.Kind), "reset") {
		posted, err := requiredTime(payload.LastReset.PostedAt, "last_reset.posted_at")
		if err != nil {
			return Signal{}, err
		}
		signal.Kind, signal.PublishedAt, newest = KindCompleted, &posted, *payload.LastReset
	}
	var promises []geminiResetEvent
	if len(payload.PendingPromises) > 0 && json.Unmarshal(payload.PendingPromises, &promises) != nil {
		promises = nil
		signal.Warnings = append(signal.Warnings, "unreadable pending_promises ignored")
	}
	for _, promise := range promises {
		posted, err := requiredTime(promise.PostedAt, "pending_promises.posted_at")
		if err != nil || !strings.EqualFold(strings.TrimSpace(promise.Kind), "promise") {
			signal.Warnings = append(signal.Warnings, "unreadable pending promise ignored")
			continue
		}
		if signal.PublishedAt == nil || posted.After(*signal.PublishedAt) {
			signal.Kind, signal.PublishedAt, newest = KindPromised, &posted, promise
		}
	}
	if signal.PublishedAt != nil {
		allModels := slices.ContainsFunc(newest.Models, func(model string) bool {
			return strings.Contains(strings.ToLower(model), "all models")
		})
		nameAntigravityPost(&signal, newest.Source.ID, newest.Source.URL, newest.Source.Text, newest.Models, allModels)
		if review := strings.TrimSpace(newest.Review); review != "" && !strings.EqualFold(review, "editor") {
			signal.Warnings = append(signal.Warnings, "tracker classified this post automatically ("+strconv.Quote(review)+"); no editor has reviewed it")
		}
	}
	validateSignal(&signal, now)
	return signal, nil
}

type antigravityResetPayload struct {
	Events []struct {
		ID          string   `json:"id"`
		AnnouncedAt string   `json:"announced_at"`
		SourceURL   string   `json:"source_url"`
		Text        string   `json:"text"`
		Product     string   `json:"product"`
		Models      []string `json:"models"`
		Verified    bool     `json:"verified"`
		ResetType   string   `json:"reset_type"`
	} `json:"events"`
	Monitor struct {
		LastSuccessAt string `json:"lastSuccessAt"`
	} `json:"monitor"`
}

// normalizeAntigravityReset reports the newest verified reset. The tracker
// lists only resets that happened, never promises.
func normalizeAntigravityReset(body []byte, _ http.Header, now time.Time) (Signal, error) {
	var payload antigravityResetPayload
	if err := decodeOne(body, &payload); err != nil {
		return Signal{}, err
	}
	signal, err := antigravitySignal(payload.Monitor.LastSuccessAt, "monitor.lastSuccessAt", now)
	if err != nil {
		return Signal{}, err
	}
	for _, event := range payload.Events {
		if !event.Verified || !strings.EqualFold(strings.TrimSpace(event.Product), ProviderAntigravity) {
			continue
		}
		announced, err := requiredTime(event.AnnouncedAt, "announced_at")
		if err != nil {
			return Signal{}, err
		}
		if signal.PublishedAt != nil && !announced.After(*signal.PublishedAt) {
			continue
		}
		signal.Kind, signal.PublishedAt = KindCompleted, &announced
		// reset_type "all" is also used for "Gemini and Argon", which are both
		// Gemini models; it means every model only when none are listed.
		allModels := len(event.Models) == 0 && strings.EqualFold(strings.TrimSpace(event.ResetType), "all")
		nameAntigravityPost(&signal, event.ID, event.SourceURL, event.Text, event.Models, allModels)
	}
	validateSignal(&signal, now)
	return signal, nil
}

func antigravitySignal(lastSuccess, field string, now time.Time) (Signal, error) {
	checked, err := requiredTime(lastSuccess, field)
	if err != nil {
		return Signal{}, err
	}
	expires := checked.Add(antigravityMonitorTTL)
	return Signal{
		Kind: KindUnknown, CheckedAt: &checked, ExpiresAt: &expires,
		Freshness:          freshness(now, &checked, &expires, nil, false),
		Window:             Window{Certainty: WindowMissing, Basis: "tracker provides no deadline"},
		GlobalAnnouncement: true,
	}, nil
}

// nameAntigravityPost links the signal to its post. Both trackers publish the
// post's own text, so it can be quoted as the author's words.
func nameAntigravityPost(signal *Signal, id, url, text string, models []string, allModels bool) {
	signal.AnnouncementID = strings.TrimSpace(id)
	signal.ClaimedOriginalURL, signal.OriginalAccount = canonicalOriginal(url)
	signal.Quote, signal.QuoteSource = stripTrailingPostLinks(text), "original_post"
	signal.Pools = antigravityPools(models, allModels)
}

// antigravityPools maps a tracker's model names to Antigravity's two model
// groups. The partner group is only Claude and GPT; everything else is a Gemini
// model. A post that names no models counts as Gemini only: every recorded reset
// covered Gemini and few covered partner models, and a firesale must not spend
// a pool the reset did not refill.
func antigravityPools(models []string, all bool) []string {
	if all {
		return []string{PoolGemini, PoolPartner}
	}
	gemini, partner := false, false
	for _, model := range models {
		name := strings.ToLower(model)
		if strings.Contains(name, "claude") || strings.Contains(name, "gpt") {
			partner = true
		} else {
			gemini = true
		}
	}
	switch {
	case gemini && partner:
		return []string{PoolGemini, PoolPartner}
	case partner:
		return []string{PoolPartner}
	}
	return []string{PoolGemini}
}
