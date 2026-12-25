package resetsignal

import (
	"strings"
	"time"
)

// Providers whose public resets Redline can follow. A signal, announcement and
// firesale apply only to accounts configured with the same provider.
const (
	ProviderCodex = "codex"
	ProviderGrok  = "grok"
)

// KnownProviders lists every value reset_signals.providers accepts.
func KnownProviders() []string { return []string{ProviderCodex, ProviderGrok} }

// SourcesFor returns the feeds for the named providers, in order.
func SourcesFor(providers []string) []Source {
	var sources []Source
	for _, provider := range providers {
		switch providerFamily(provider) {
		case ProviderCodex:
			sources = append(sources, DefaultSources()...)
		case ProviderGrok:
			sources = append(sources, GrokSources()...)
		}
	}
	return sources
}

// GrokSources are the public trackers of Grok (including Grok Bot) resets.
func GrokSources() []Source {
	return []Source{grokBotResetSource(), costGoatSource(ProviderGrok, "grok", "grok")}
}

// providerFamily normalizes a record's provider. Records stored before signals
// named a provider are all Codex.
func providerFamily(provider string) string {
	if provider = strings.ToLower(strings.TrimSpace(provider)); provider != "" {
		return provider
	}
	return ProviderCodex
}

// providerKey keeps announcement keys apart: they share one table, so without
// it one provider's feed could claim another's post and suppress its alert.
// Codex keys stay unprefixed because installed databases already hold them.
func providerKey(provider, key string) string {
	if family := providerFamily(provider); key != "" && family != ProviderCodex {
		return family + ":" + key
	}
	return key
}

// ProviderFamily is the source's provider; an unset one is Codex.
func (s Source) ProviderFamily() string { return providerFamily(s.Provider) }

// ProviderFamily is the provider whose accounts the announcement concerns.
func (a Announcement) ProviderFamily() string { return providerFamily(a.Provider) }

// AppliesTo reports whether the announcement concerns an account configured
// with this provider. An unknown (empty) account provider never matches.
func (a Announcement) AppliesTo(accountProvider string) bool {
	return strings.EqualFold(strings.TrimSpace(accountProvider), a.ProviderFamily())
}

func productName(provider string) string {
	switch family := providerFamily(provider); family {
	case ProviderCodex:
		return "Codex"
	case ProviderGrok:
		return "Grok"
	default:
		return family
	}
}

// sameResetWindow is how close two differently linked completions must be to
// count as one reset. Grok's trackers link different posts for one reset (users'
// first reports, then @bot's post hours later), and its resets are days apart.
// Codex is absent on purpose: it has had separate resets within a day.
var sameResetWindow = map[string]time.Duration{ProviderGrok: 24 * time.Hour}

// SameReset reports whether two announcements describe one reset: the same
// post, or for some providers completions published close together.
func SameReset(a, b Announcement) bool {
	if a.ProviderFamily() != b.ProviderFamily() {
		return false
	}
	if a.Key == b.Key {
		return true
	}
	window, ok := sameResetWindow[a.ProviderFamily()]
	if !ok || a.Kind != KindCompleted || b.Kind != KindCompleted || a.PublishedAt == nil || b.PublishedAt == nil {
		return false
	}
	return a.PublishedAt.Sub(*b.PublishedAt).Abs() <= window
}

// ProviderState is one non-Codex provider's share of State.
type ProviderState struct {
	Provider     string        `json:"provider"`
	Firesale     FiresaleState `json:"firesale"`
	Report       *Report       `json:"report,omitempty"`
	Announcement *Announcement `json:"announcement,omitempty"`
}

// ForProvider narrows the state to one provider, so its evidence is never
// weighed against another provider's. An unmonitored provider has none.
func (s State) ForProvider(provider string) State {
	provider = providerFamily(provider)
	if provider != ProviderCodex {
		var own ProviderState
		for _, other := range s.OtherProviders {
			if other.Provider == provider {
				own = other
			}
		}
		s.Report, s.Announcement, s.Firesale = own.Report, own.Announcement, own.Firesale
	}
	s.OtherProviders = nil
	return s
}

// AlertCandidates lists the announcements to consider alerting on. Where
// SameReset can tell nearby reports of one reset apart from a new one, that is
// every viable announcement: a tracker still listing the previous reset must
// not hide a new one that only the other tracker has. Otherwise it is each
// provider's best-backed announcement.
func (s State) AlertCandidates() []Announcement {
	var result []Announcement
	if s.Announcement != nil {
		result = append(result, *s.Announcement)
	}
	for _, other := range s.OtherProviders {
		if _, ok := sameResetWindow[other.Provider]; ok && other.Report != nil {
			result = append(result, viableAnnouncements(*other.Report)...)
		} else if other.Announcement != nil {
			result = append(result, *other.Announcement)
		}
	}
	return result
}

// Announcements lists each provider's current viable announcement, Codex first.
func (s State) Announcements() []Announcement {
	var result []Announcement
	if s.Announcement != nil {
		result = append(result, *s.Announcement)
	}
	for _, other := range s.OtherProviders {
		if other.Announcement != nil {
			result = append(result, *other.Announcement)
		}
	}
	return result
}
