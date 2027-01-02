package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/resetsignal"
	"github.com/croutoncreations/redline/internal/store"
)

const (
	resetHistoryWindow = 30 * 24 * time.Hour
	resetHistoryLimit  = 20
	// undatedResetPending is how long a promise without a deadline stays
	// pending after trackers last listed it.
	undatedResetPending = 24 * time.Hour
	// laterCompletionWindow is how long after a promise another post's
	// completion is taken to answer it.
	laterCompletionWindow = 7 * 24 * time.Hour
	// redemptionLag is how long a provider may still list a spent reset.
	redemptionLag = time.Hour
	// bankedResetNotice is how close an expiry must be to call it out.
	bankedResetNotice = 72 * time.Hour
)

// resetEffect says whether a reset changes scheduling now. Times are separate
// from the text so that every client shows them in its own zone.
type resetEffect struct {
	AffectsSchedule bool       `json:"affects_schedule"`
	Detail          string     `json:"detail,omitempty"`
	At              *time.Time `json:"at,omitempty"`
	// AtLabel says what happens at At, for example "Planned redemption".
	AtLabel string `json:"at_label,omitempty"`
}

type announcedReset struct {
	Key      string `json:"key"`
	Provider string `json:"provider"`
	Product  string `json:"product"`
	// Status is promised, scheduled, completed, superseded, unconfirmed or
	// withdrawn. A passed deadline is never reported as a completed reset.
	Status        string      `json:"status"`
	Quote         string      `json:"quote,omitempty"`
	QuoteOriginal bool        `json:"quote_original"`
	QuoteFeed     string      `json:"quote_feed,omitempty"`
	Author        string      `json:"author,omitempty"`
	URL           string      `json:"url,omitempty"`
	Feeds         []string    `json:"feeds"`
	SourceURLs    []string    `json:"source_urls"`
	PublishedAt   *time.Time  `json:"published_at,omitempty"`
	ExpectedBy    *time.Time  `json:"expected_by,omitempty"`
	FirstSeenAt   time.Time   `json:"first_seen_at"`
	ResolvedAt    *time.Time  `json:"resolved_at,omitempty"`
	Effect        resetEffect `json:"effect"`
	CanStart      bool        `json:"can_start_firesale"`
}

type bankedResetEntry struct {
	Count     int        `json:"count"`
	Kind      string     `json:"kind,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	Note      string     `json:"note,omitempty"`
}

type bankedResetAccount struct {
	Account  string             `json:"account"`
	Label    string             `json:"label,omitempty"`
	Provider string             `json:"provider"`
	Title    string             `json:"title"`
	Count    int                `json:"count"`
	Stale    bool               `json:"stale"`
	Resets   []bankedResetEntry `json:"resets"`
	Effect   resetEffect        `json:"effect"`
}

type pastBankedReset struct {
	ID       string `json:"id"`
	Account  string `json:"account"`
	Label    string `json:"label,omitempty"`
	Provider string `json:"provider"`
	// Status is redeemed, expired or gone.
	Status string    `json:"status"`
	At     time.Time `json:"at"`
	Detail string    `json:"detail"`
}

// resetNotice is something worth a banner. Clients remember the IDs a person
// dismissed, so a changed deadline (a new ID) is shown again.
type resetNotice struct {
	ID      string     `json:"id"`
	Section string     `json:"section"`
	Text    string     `json:"text"`
	At      *time.Time `json:"at,omitempty"`
}

type resetsResponse struct {
	GeneratedAt   time.Time  `json:"generated_at"`
	Monitoring    bool       `json:"monitoring"`
	LastCheckedAt *time.Time `json:"last_checked_at,omitempty"`
	// CheckFailed means no tracker for some provider answered the last check,
	// so an empty pending list may be out of date. LastCheckedAt is then that
	// provider's last good check.
	CheckFailed bool `json:"check_failed"`
	Announced   struct {
		Pending []announcedReset `json:"pending"`
		Recent  []announcedReset `json:"recent"`
	} `json:"announced"`
	Banked struct {
		Available []bankedResetAccount `json:"available"`
		Recent    []pastBankedReset    `json:"recent"`
		// Limited means this phone is not shown every account's resets.
		Limited bool `json:"limited"`
	} `json:"banked"`
	Notices []resetNotice `json:"notices"`
}

// resets serves announced and banked resets, pending and past. It only reads:
// it never polls a tracker or provider, or starts a firesale.
func (s *Server) resets(w http.ResponseWriter, r *http.Request) {
	response := resetsResponse{GeneratedAt: s.now().UTC(), Monitoring: s.cfg().ResetSignalsEnabled(), Notices: []resetNotice{}}
	if err := s.addAnnouncedResets(r.Context(), &response); err != nil {
		writeError(w, err)
		return
	}
	if err := s.addBankedResets(r.Context(), &response); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) addAnnouncedResets(ctx context.Context, response *resetsResponse) error {
	now := s.now()
	response.Announced.Pending, response.Announced.Recent = []announcedReset{}, []announcedReset{}
	states := map[string]resetsignal.State{}
	for _, provider := range resetsignal.Providers() {
		state := s.providerResetSignalState(provider)
		states[provider] = state
		if !state.Enabled || state.LastPollAt == nil {
			continue
		}
		failed := state.LastSuccessAt == nil || state.LastSuccessAt.Before(*state.LastPollAt)
		switch at := state.LastSuccessAt; {
		case failed && !response.CheckFailed:
			response.CheckFailed, response.LastCheckedAt = true, at
		case failed != response.CheckFailed:
			// A working provider says nothing about the failing one.
		case at == nil || response.LastCheckedAt == nil:
			// Of two failing, one never answered: there is no good check.
			if failed {
				at = nil
			}
			response.LastCheckedAt = at
		case at.Before(*response.LastCheckedAt):
			// The page is only as current as its older check.
			response.LastCheckedAt = at
		}
	}
	records, err := s.store.ResetAnnouncementHistory(ctx, 2*resetHistoryLimit)
	if err != nil {
		return err
	}
	for _, record := range records {
		a, state := record.Announcement, states[record.Announcement.ProviderName()]
		item := announcedReset{
			Key: a.Key, Provider: a.ProviderName(), Product: a.Product(),
			Quote: a.Quote, QuoteOriginal: a.QuoteSource == "original_post", QuoteFeed: a.QuoteFeed,
			Author: strings.TrimPrefix(a.Account, "@"), URL: httpsOnly(a.URL), Feeds: append([]string{}, a.Feeds...), SourceURLs: []string{},
			PublishedAt: a.PublishedAt, ExpectedBy: a.WindowEnd, FirstSeenAt: record.FirstSeenAt,
		}
		if mobileScoped(ctx) {
			// As in mobile alerts: link the post, but never copy its text.
			item.Quote, item.QuoteFeed, item.QuoteOriginal = "", "", false
		}
		for _, source := range strings.Split(a.AttributionURLs, ",") {
			if source = httpsOnly(strings.TrimSpace(source)); source != "" {
				item.SourceURLs = append(item.SourceURLs, source)
			}
		}
		pending := false
		item.Status, item.ResolvedAt, pending = announcedResetStatus(record, records, state, now)
		active := state.Firesale.Active && state.Firesale.AnnouncementKey == a.Key
		mode := s.cfg().ResetSignalsFor(a.ProviderName()).FiresaleMode()
		if live := firesaleAnnouncement(state.Announcement, now); live != nil && live.Key == a.Key && !state.Firesale.Active && mode != "off" && !s.redemptionDisabled {
			accounts, err := s.firesaleAccounts(ctx, *live)
			if err != nil {
				return err
			}
			item.CanStart = len(accounts) > 0
		}
		switch {
		case active:
			item.Effect = resetEffect{AffectsSchedule: true, At: state.Firesale.Deadline, AtLabel: "Firesale ends by", Detail: "A firesale is running so queued jobs can use the remaining allowance before the deadline."}
		case item.CanStart:
			item.Effect.Detail = "Start a firesale to use the remaining allowance before the reset."
		}
		if !pending {
			if len(response.Announced.Recent) < resetHistoryLimit {
				response.Announced.Recent = append(response.Announced.Recent, item)
			}
			continue
		}
		response.Announced.Pending = append(response.Announced.Pending, item)
		notice := resetNotice{ID: "announced:" + a.Key, Section: "announced", Text: item.Product + " reset " + item.Status, At: a.WindowEnd}
		if a.WindowEnd != nil {
			notice.ID += ":" + a.WindowEnd.UTC().Format(time.RFC3339)
			notice.Text = item.Product + " reset expected by"
		}
		response.Notices = append(response.Notices, notice)
	}
	return nil
}

// announcedResetStatus returns the reset's status, when it was settled, and
// whether it is still pending.
func announcedResetStatus(record store.ResetAnnouncementRecord, all []store.ResetAnnouncementRecord, state resetsignal.State, now time.Time) (string, *time.Time, bool) {
	a := record.Announcement
	if record.WithdrawnAt != nil {
		return "withdrawn", record.WithdrawnAt, false
	}
	// The stored withdrawal waits for its alert; the live report does not.
	if state.Report != nil && resetsignal.AnnouncementRetracted(*state.Report, a) {
		return "withdrawn", state.LastPollAt, false
	}
	if a.Kind == resetsignal.KindCompleted {
		return "completed", completedAt(record), false
	}
	if record.AnsweredAt != nil {
		return "superseded", record.AnsweredAt, false
	}
	for _, other := range all {
		b := other.Announcement
		if b.Kind != resetsignal.KindCompleted || other.WithdrawnAt != nil || b.ProviderName() != a.ProviderName() {
			continue
		}
		if state.Report != nil && resetsignal.AnnouncementRetracted(*state.Report, b) {
			continue
		}
		if at := *completedAt(other); answersReset(record, at, b.Pools) {
			return "superseded", &at, false
		}
	}
	if a.WindowEnd != nil {
		if !a.WindowEnd.After(now) {
			return "unconfirmed", a.WindowEnd, false
		}
	} else if now.Sub(record.LastSeenAt) > undatedResetPending {
		return "unconfirmed", &record.LastSeenAt, false
	}
	return strings.ToLower(string(a.Kind)), nil, true
}

// answersReset reports whether a completion published at that time plausibly is
// the promised reset: it came later, but not long after the reset was due.
func answersReset(record store.ResetAnnouncementRecord, at time.Time, pools []string) bool {
	announced := announcedAt(record)
	until := announced
	if due := record.Announcement.WindowEnd; due != nil && due.After(until) {
		until = *due
	}
	return samePools(record.Announcement.Pools, pools) && at.After(announced) && at.Before(until.Add(laterCompletionWindow))
}

// completedAt is when a completion was reported: the post's own time, unless
// the same post promised the reset first and was later marked complete.
func completedAt(record store.ResetAnnouncementRecord) *time.Time {
	if at := record.Announcement.PublishedAt; at != nil && !record.PromisedFirst {
		return at
	}
	if record.CompletedAt != nil {
		return record.CompletedAt
	}
	return &record.LastSeenAt
}

func announcedAt(record store.ResetAnnouncementRecord) time.Time {
	if at := record.Announcement.PublishedAt; at != nil {
		return *at
	}
	return record.FirstSeenAt
}

// samePools reports whether two resets share a model group; an unnamed group
// could be any.
func samePools(a, b []string) bool {
	return len(a) == 0 || len(b) == 0 || slices.ContainsFunc(a, func(pool string) bool { return slices.Contains(b, pool) })
}

// httpsOnly drops tracker-supplied links that are not plain https.
func httpsOnly(link string) string {
	if strings.HasPrefix(strings.ToLower(link), "https://") {
		return link
	}
	return ""
}

func (s *Server) addBankedResets(ctx context.Context, response *resetsResponse) error {
	now, scoped := s.now(), mobileScoped(ctx)
	maxAge, err := s.cfg().SnapshotAge()
	if err != nil {
		return err
	}
	response.Banked.Available, response.Banked.Recent = []bankedResetAccount{}, []pastBankedReset{}
	providers := s.cfg().Providers
	ids := make([]string, 0, len(providers))
	for id := range providers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		provider := providers[id]
		if !supportsBankedResets(provider) {
			continue
		}
		// Phones only see banked resets that Codex App Server reported.
		if scoped && (!strings.EqualFold(provider.Provider, "codex") || !provider.CodexAppServer) {
			response.Banked.Limited = true
			continue
		}
		name := strings.ToLower(strings.TrimSpace(provider.Provider))
		completed, err := s.store.RedeemedBankedResetRedemptions(ctx, id)
		if err != nil {
			return err
		}
		snapshot, _, err := s.store.LatestSnapshotFromSource(ctx, id, provider.Provider, s.usageSources.Status(id).Active)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if err == nil && (!scoped || snapshot.CodexAppServer) {
			age := now.Sub(snapshot.ObservedAt)
			stale := age < 0 || age > maxAge || snapshot.SourceStale
			account, held, err := s.availableBankedResets(ctx, id, provider, snapshot, completed, stale)
			if err != nil {
				return err
			}
			if held {
				response.Banked.Available = append(response.Banked.Available, account)
				response.Notices = append(response.Notices, bankedNotices(account, now)...)
			}
		}
		history, err := s.store.BankedResetHistory(ctx, id, provider.Provider, now.Add(-resetHistoryWindow), scoped)
		if err != nil {
			return err
		}
		for _, r := range completed {
			if _, known := history[r.ResetID]; known || !scoped || r.CompletedAt == nil || now.Sub(*r.CompletedAt) > resetHistoryWindow {
				continue
			}
			seen, err := s.store.BankedResetSeenNear(ctx, id, provider.Provider, r.ResetID, *r.CompletedAt, scoped)
			if err != nil {
				return err
			}
			if seen != nil {
				history[r.ResetID] = *seen
			}
		}
		for _, past := range pastBankedResets(history, completed, now, scoped) {
			// Two accounts can share a login, and so a reset.
			past.ID = id + ":" + past.ID
			past.Account, past.Label, past.Provider = id, provider.Label, name
			response.Banked.Recent = append(response.Banked.Recent, past)
		}
	}
	sort.SliceStable(response.Banked.Available, func(i, j int) bool {
		return entryBefore(response.Banked.Available[i].Resets[0], response.Banked.Available[j].Resets[0])
	})
	sort.SliceStable(response.Banked.Recent, func(i, j int) bool {
		return response.Banked.Recent[i].At.After(response.Banked.Recent[j].At)
	})
	if len(response.Banked.Recent) > resetHistoryLimit {
		response.Banked.Recent = response.Banked.Recent[:resetHistoryLimit]
	}
	return nil
}

func entryBefore(a, b bankedResetEntry) bool {
	return a.ExpiresAt != nil && (b.ExpiresAt == nil || a.ExpiresAt.Before(*b.ExpiresAt))
}

// availableBankedResets describes what an account holds; false means nothing.
func (s *Server) availableBankedResets(ctx context.Context, id string, provider config.Provider, snapshot decision.UsageSnapshot, completed []store.BankedResetRedemption, stale bool) (bankedResetAccount, bool, error) {
	now := s.now()
	account := bankedResetAccount{Account: id, Label: provider.Label, Provider: strings.ToLower(strings.TrimSpace(provider.Provider)), Stale: stale, Resets: []bankedResetEntry{}}
	attempts, err := s.store.AutomaticBankedResetRedemptions(ctx, id)
	if err != nil {
		return account, false, err
	}
	spent := spentBankedResets(completed, snapshot.BankedResetDetails, snapshot.ObservedAt, attempts)
	held, listed, kinds := 0, 0, map[string]bool{}
	for _, reset := range snapshot.BankedResetDetails {
		if reset.ResetsLeft <= 0 {
			continue
		}
		spendable := reset.Spendable(now)
		if spendable {
			listed += reset.ResetsLeft
		}
		if spent[reset.ID] || (reset.ExpiresAt != nil && !reset.ExpiresAt.After(now)) {
			continue
		}
		entry := bankedResetEntry{Count: reset.ResetsLeft, Kind: reset.Kind, ExpiresAt: reset.ExpiresAt}
		if text := decision.ResetUnavailableText(reset.UnavailableReason); text != "" {
			entry.Note = strings.ToUpper(text[:1]) + text[1:]
		}
		if spendable {
			account.Count += reset.ResetsLeft
			kinds[reset.Kind] = true
		} else {
			held += reset.ResetsLeft
		}
		account.Resets = append(account.Resets, entry)
	}
	// The provider's count wins when its details do not add up to it.
	if snapshot.BankedResets != nil && *snapshot.BankedResets != listed {
		account.Resets, account.Count, held, kinds = []bankedResetEntry{}, *snapshot.BankedResets, 0, map[string]bool{}
		for _, r := range completed {
			if redeemedSince([]store.BankedResetRedemption{r}, snapshot.ObservedAt) {
				account.Count--
			}
		}
		// The soonest deadline can belong to a reset the provider did not list.
		expiries := snapshot.BankedResetsExpiries
		if soonest := snapshot.BankedResetsExpireAt; soonest != nil && !slices.ContainsFunc(expiries, soonest.Equal) {
			expiries = append([]time.Time{*soonest}, expiries...)
		}
		dated := 0
		for _, at := range expiries {
			if !at.After(now) {
				account.Count--
				continue
			}
			if dated < account.Count {
				expires := at
				account.Resets = append(account.Resets, bankedResetEntry{Count: 1, ExpiresAt: &expires})
				dated++
			}
		}
		if rest := account.Count - dated; rest > 0 {
			account.Resets = append(account.Resets, bankedResetEntry{Count: rest})
		}
	}
	if account.Count+held <= 0 || len(account.Resets) == 0 {
		return account, false, nil
	}
	sort.SliceStable(account.Resets, func(i, j int) bool { return entryBefore(account.Resets[i], account.Resets[j]) })
	total, kind := account.Count, ""
	if len(kinds) == 1 {
		for only := range kinds {
			kind = map[string]string{"full": "full ", "weekly": "weekly ", "session": "5-hour ", "fable": "Fable ", "opus": "Opus ", "sonnet": "Sonnet "}[only]
		}
	}
	suffix := ""
	if total == 0 {
		total, suffix = held, " not usable yet"
	}
	account.Title = fmt.Sprintf("%d %sreset", total, kind)
	if total != 1 {
		account.Title += "s"
	}
	account.Title += suffix
	account.Effect, err = s.bankedResetEffect(ctx, id, provider, snapshot, stale)
	return account, true, err
}

func (s *Server) bankedResetEffect(ctx context.Context, id string, provider config.Provider, snapshot decision.UsageSnapshot, stale bool) (resetEffect, error) {
	if stale {
		return resetEffect{Detail: "Redline is waiting for a current usage reading."}, nil
	}
	effective, _, err := s.effectiveBankedResets(ctx, id, provider)
	if err != nil {
		return resetEffect{}, err
	}
	switch effective.BankedResetOnExpiry() {
	case "off":
		return resetEffect{Detail: "No action is set for when these expire."}, nil
	case "redeem":
		if s.redemptionDisabled {
			return resetEffect{Detail: "Automatic redemption is disabled in demo mode."}, nil
		}
		if reason := s.automaticRedemptionUnavailable(effective); reason != "" {
			return resetEffect{Detail: "Automatic redemption is unavailable. " + reason}, nil
		}
		reset, at, shortens, err := s.nextBankedRedemption(ctx, id, effective, snapshot)
		if err != nil {
			return resetEffect{}, err
		}
		if reset.ID == "" {
			return resetEffect{Detail: "Automatic redemption is on, but none of these can be redeemed automatically before they expire."}, nil
		}
		if !shortens {
			return resetEffect{At: &at, AtLabel: "Planned redemption", Detail: "Redline plans to redeem the next one then."}, nil
		}
		return resetEffect{AffectsSchedule: true, At: &at, AtLabel: "Planned redemption", Detail: "Redline plans to redeem the next one then, so jobs are paced to that time instead of the weekly reset."}, nil
	}
	if !s.resetRemindersEnabled() {
		return resetEffect{Detail: "Redline won’t redeem these, and reset reminders are off."}, nil
	}
	return resetEffect{Detail: "Redline will remind you before these expire."}, nil
}

func bankedNotices(account bankedResetAccount, now time.Time) []resetNotice {
	name := account.Label
	if name == "" {
		name = account.Account
	}
	for _, entry := range account.Resets {
		if entry.ExpiresAt == nil || entry.ExpiresAt.Sub(now) > bankedResetNotice {
			continue
		}
		// Entries are soonest first; one notice per account is enough.
		return []resetNotice{{ID: "banked:" + account.Account + ":" + entry.ExpiresAt.UTC().Format(time.RFC3339), Section: "banked", Text: name + " banked reset expires", At: entry.ExpiresAt}}
	}
	return nil
}

// pastBankedResets lists resets that were redeemed, expired or disappeared.
// Redemptions come from Redline's own record; the rest is read from usage.
func pastBankedResets(history map[string]store.ObservedBankedReset, completed []store.BankedResetRedemption, now time.Time, scoped bool) []pastBankedReset {
	var past []pastBankedReset
	redeemed := map[string]time.Time{}
	for _, r := range completed {
		at := r.CreatedAt
		if r.CompletedAt != nil {
			at = *r.CompletedAt
		}
		if at.After(redeemed[r.ResetID]) {
			redeemed[r.ResetID] = at
		}
		if _, known := history[r.ResetID]; now.Sub(at) > resetHistoryWindow || (scoped && !known) {
			continue
		}
		detail := "Redeemed from Redline."
		if r.Trigger == "automatic" {
			detail = "Redline redeemed it automatically before it expired."
		}
		past = append(past, pastBankedReset{ID: fmt.Sprintf("redemption:%d", r.ID), Status: "redeemed", At: at, Detail: detail})
	}
	for id, seen := range history {
		used, wasRedeemed := redeemed[id]
		expires := seen.Reset.ExpiresAt
		switch {
		case seen.MissingAt != nil && (expires == nil || seen.MissingAt.Before(*expires)):
			if !wasRedeemed {
				past = append(past, pastBankedReset{ID: "reset:" + id, Status: "gone", At: *seen.MissingAt, Detail: "It disappeared before it expired. It may have been used outside Redline."})
			}
		case expires != nil && !expires.After(now) && !(wasRedeemed && used.Add(redemptionLag).After(seen.LastSeenAt)):
			past = append(past, pastBankedReset{ID: "reset:" + id, Status: "expired", At: *expires, Detail: "It expired with no redemption recorded by Redline."})
		}
	}
	return past
}
