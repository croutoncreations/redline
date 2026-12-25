package resetsignal

import "time"

// GrokSources are the public trackers of Grok (including Grok Bot) resets.
func GrokSources() []Source {
	return []Source{grokBotResetSource(), costGoatSource(ProviderGrok, "grok", "grok")}
}

// ProviderName is the provider type the announcement applies to.
func (a Announcement) ProviderName() string {
	if a.Provider == "" {
		return ProviderCodex
	}
	return a.Provider
}

// product is the name used in alerts.
func (a Announcement) product() string {
	if a.ProviderName() == ProviderGrok {
		return "Grok"
	}
	return "Codex"
}

// sameResetWindow is how close two differently linked completions must be to
// count as one reset. Grok's trackers link different posts for one reset (users'
// first reports, then @bot's post hours later), and its resets are days apart.
// Codex is absent on purpose: it has had separate resets within a day.
var sameResetWindow = map[string]time.Duration{ProviderGrok: 24 * time.Hour}

// SameReset reports whether two announcements describe one reset: the same
// post, or for some providers completions published close together.
func SameReset(a, b Announcement) bool {
	if a.ProviderName() != b.ProviderName() {
		return false
	}
	if a.Key == b.Key {
		return true
	}
	window, ok := sameResetWindow[a.ProviderName()]
	if !ok || a.Kind != KindCompleted || b.Kind != KindCompleted || a.PublishedAt == nil || b.PublishedAt == nil {
		return false
	}
	return a.PublishedAt.Sub(*b.PublishedAt).Abs() <= window
}

// AlertCandidates lists the announcements in one provider's report to consider
// alerting on. Where SameReset can tell nearby reports of one reset apart from a
// new one, that is every viable announcement: a tracker still listing the
// previous reset must not hide a new one that only the other tracker has.
// Otherwise it is the best-backed announcement.
func AlertCandidates(report Report, provider string) []Announcement {
	candidates := viableAnnouncements(report)
	if _, ok := sameResetWindow[provider]; !ok && len(candidates) > 1 {
		return candidates[:1]
	}
	return candidates
}
