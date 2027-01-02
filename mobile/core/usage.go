// Package core is the shared client core for the Redline mobile apps.
//
// It is compiled with gomobile and bound into Android and iOS, so every
// exported symbol must use types gomobile can bind: strings, numbers, bools,
// errors, and pointers to structs with those. Rich values cross the boundary as
// JSON strings, which is why the fetch methods return JSON rather than structs.
//
// Interpretation lives here rather than in the UI so the window arithmetic,
// staleness rules, and pool de-duplication are written and tested once instead
// of once per platform.
package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/decision"
)

// Window is one usage allowance rendered for display.
type Window struct {
	// RemainingPercent is 0-100, rounded, so the UI does not repeat the
	// conversion and risk disagreeing with itself.
	RemainingPercent int `json:"remaining_percent"`
	// ResetsInSeconds counts down to the reset and never goes negative.
	ResetsInSeconds int64     `json:"resets_in_seconds"`
	ResetsAt        time.Time `json:"resets_at"`
	// ElapsedPercent is how far through the window now is, 0-100. It is what
	// makes RemainingPercent readable: half left is on pace at the midpoint,
	// comfortable near the end, and a problem near the start. The UI draws it
	// as a mark on the bar. Computed here, like the countdown, so both
	// platforms put the mark in the same place for the same snapshot.
	ElapsedPercent int `json:"elapsed_percent"`
	// ResetInferred marks a reset the collector guessed rather than read.
	// Notification scheduling must skip these.
	ResetInferred bool `json:"reset_inferred,omitempty"`
	// NotStarted marks a window whose clock has not begun: nothing has been
	// used yet, and the provider only starts the countdown on first use. It
	// is full, and it has no reset time -- ResetsAt, ResetsInSeconds, and
	// ElapsedPercent are all zero, and the screen should say the window
	// starts on first use rather than show a countdown to nothing.
	NotStarted bool `json:"not_started,omitempty"`
}

// Pool is a non-canonical allowance, such as a model-scoped quota.
type Pool struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Scope string `json:"scope"`
	// Role distinguishes a model short window such as Spark from its weekly
	// allowance. ReservePercent is non-zero only on a short pool the scheduler
	// protects, so the screen never has to infer policy from a label.
	Role           string `json:"role"`
	ReservePercent int    `json:"reserve_percent,omitempty"`
	Window
}

// ProviderUsage is one provider's capacity as the app renders it.
type ProviderUsage struct {
	WeeklyPolicy   string  `json:"weekly_policy,omitempty"`
	SessionReserve float64 `json:"session_reserve,omitempty"`
	ID             string  `json:"id"`
	Provider       string  `json:"provider"`
	// Label is the owner's name for the account, falling back to the ID, so
	// the screen always has something to call it. Never an email.
	Label string `json:"label"`
	// Plan is the plan name the source reported ("Max 20x", "Team"), or
	// empty when it reported none. Plans are not comparable capacity: a
	// percentage on one is not a percentage on another.
	Plan string `json:"plan,omitempty"`
	// AccountStatus is ok, stale, no_data, signed_out or error, as the
	// desktop derived it; "unknown" from a desktop that predates it.
	AccountStatus string `json:"account_status"`
	// AccountIndex and AccountCount place this account among the accounts of
	// the same provider, in display order (1-based index). A provider with
	// one account has AccountCount 1, and the screen shows it as it always
	// has; two or more get the accounts carousel.
	AccountIndex int    `json:"account_index"`
	AccountCount int    `json:"account_count"`
	Paused       bool   `json:"paused"`
	Stale        bool   `json:"stale"`
	Error        string `json:"error,omitempty"`
	// StaleReason is one short line saying why a stale provider is stale,
	// when the desktop knows a cause a person can fix (its CLI is signed
	// out). Empty otherwise, and the screen falls back to "Stale".
	StaleReason string `json:"stale_reason,omitempty"`
	// SourceLabel says where the numbers came from and how fresh they are,
	// which is what to check first when two surfaces disagree.
	SourceLabel string  `json:"source_label,omitempty"`
	Session     *Window `json:"session,omitempty"`
	// SessionUnknown marks a five hour window that exists but could not be
	// read. OpenUsage reports it without a reset time while provider state is
	// refreshing, and the collector drops it rather than inventing one, so the
	// screen has to distinguish "this provider has no such limit" from "this
	// limit exists and the number is missing right now". Omitting the row for
	// both looks like the limit does not exist, which is the wrong thing to
	// tell someone deciding whether to start a run.
	SessionUnknown bool `json:"session_unknown,omitempty"`
	// WeeklyNotReported marks an account whose source reports no
	// account-wide weekly limit (OpenUsage Team seats). Weekly is nil then;
	// the screen says "not reported" and never draws a bar or a number.
	WeeklyNotReported bool `json:"weekly_not_reported,omitempty"`
	// BankedResets counts quota resets the account can spend on demand.
	// Absent when the provider does not report them, which is not the same as
	// having none.
	BankedResets *int `json:"banked_resets,omitempty"`
	// ResetCredits is the same count with each credit's own deadline, which
	// is not the allowance's reset time and must never be shown as one. Nil
	// exactly when BankedResets is.
	ResetCredits *ResetCredits `json:"reset_credits,omitempty"`
	Weekly       *Window       `json:"weekly,omitempty"`
	// WeeklyLabel names the account window: "Weekly allowance" for Claude
	// and Codex, "Monthly allowance" for Cursor, whose subscription resets
	// monthly. Named here so the screen never calls a month a week.
	WeeklyLabel string `json:"weekly_label,omitempty"`
	Pools       []Pool `json:"pools,omitempty"`
	// Credits is set only for an API credits account (OpenAI or Claude), which has a
	// dollar balance instead of windows: Session, Weekly, WeeklyLabel and
	// Pools stay empty for it, so nothing calls the balance a week or a month.
	Credits *CreditsView `json:"credits,omitempty"`
	// Scheduling is where Redline will act, drawn on the meters. Nil from a
	// desktop that does not send its policy, in which case no zones are drawn
	// rather than guessed.
	Scheduling *SchedulingView `json:"scheduling,omitempty"`
	// PendingReset is a publicly announced Codex reset that has not landed.
	// It is a tracker report of a global reset, not proof this account will
	// refill, and is never shown as the allowance's own reset time.
	PendingReset *PendingReset `json:"pending_reset,omitempty"`
}

// PendingReset is an anticipated reset with a deadline still ahead.
type PendingReset struct {
	// Kind is "PROMISED" or "SCHEDULED".
	Kind       string    `json:"kind"`
	ExpectedBy time.Time `json:"expected_by"`
	// ExpectedInSeconds counts down to ExpectedBy; always positive.
	ExpectedInSeconds int64    `json:"expected_in_seconds"`
	Source            string   `json:"source,omitempty"`
	Feeds             []string `json:"feeds,omitempty"`
	URL               string   `json:"url,omitempty"`
	Firesale          bool     `json:"firesale,omitempty"`
}

type pendingResetPayload struct {
	Kind       string    `json:"kind"`
	ExpectedBy time.Time `json:"expected_by"`
	Source     string    `json:"source"`
	Feeds      []string  `json:"feeds"`
	URL        string    `json:"url"`
	Firesale   bool      `json:"firesale"`
}

// pendingReset drops a reset whose deadline has passed, so a cached payload
// cannot keep promising one.
func pendingReset(p *pendingResetPayload, now time.Time) *PendingReset {
	if p == nil || !p.ExpectedBy.After(now) {
		return nil
	}
	return &PendingReset{
		Kind: p.Kind, ExpectedBy: p.ExpectedBy.UTC(), ExpectedInSeconds: int64(p.ExpectedBy.Sub(now).Seconds()),
		Source: p.Source, Feeds: p.Feeds, URL: p.URL, Firesale: p.Firesale,
	}
}

// ResetCredits is an account's balance of one-off limit resets.
type ResetCredits struct {
	Available int `json:"available"`
	// Expiries are each credit's deadline, soonest first, already past ones
	// removed. Fewer entries than Available means the rest were reported
	// without one; none means no deadline was reported at all.
	Expiries []time.Time `json:"expiries,omitempty"`
	// NextExpiresInSeconds counts down to the soonest deadline; zero when
	// none is known.
	NextExpiresInSeconds int64 `json:"next_expires_in_seconds,omitempty"`
	// Kinds breaks the balance down by what each reset refills (Claude's
	// full and Fable resets, for example), in display order. Empty unless the
	// provider's per-reset details account for the whole of Available, so a
	// partial or stale breakdown is never shown as if it were complete.
	Kinds []ResetKindGroup `json:"kinds,omitempty"`
}

// ResetKindGroup is the resets of one kind an account holds.
type ResetKindGroup struct {
	// Kind is the provider's name ("full", "fable", "session", "weekly",
	// "opus", "sonnet"), or "" when it did not say.
	Kind string `json:"kind"`
	// Label names the kind for display: "Full", "Fable", "5-hour", ...;
	// "Other" when the kind is unknown.
	Label string `json:"label"`
	// Available counts the resets of this kind that can be spent.
	Available int `json:"available"`
	// Held counts resets that are paused or not active yet: owned, but not
	// in Available.
	Held int `json:"held,omitempty"`
	// Expiries are each spendable reset's deadline, soonest first, one entry
	// per reset; fewer than Available when some had none.
	Expiries []time.Time `json:"expiries,omitempty"`
	// Notes say why some of these resets cannot be spent now, in Claude
	// Code's words ("2 paused", "Isn't active yet").
	Notes []string `json:"notes,omitempty"`
}

// SchedulingView is the scheduler's policy for one provider, interpreted for
// the meters. The bars show what is left; this says where Redline draws its
// own lines on them, and what it last decided.
type SchedulingView struct {
	// ReservePercent is the floor on the 5-hour bar: below it Redline never
	// dispatches. That much of every window is kept for the person.
	ReservePercent int `json:"reserve_percent"`
	// WeeklyFloors are lines on the weekly bar, each live only once the reset
	// is within its time window. Ordered by when they arm, soonest first.
	WeeklyFloors []WeeklyFloor `json:"weekly_floors,omitempty"`
	// Decision and Reason are the scheduler's last verdict for this provider,
	// so a screen showing the lines can also say which side of them it is on.
	Decision string `json:"decision,omitempty"`
	Reason   string `json:"reason,omitempty"`
	// ProjectedTriggerAt is when flat usage would first qualify to run, or
	// zero when it never does before the reset.
	ProjectedTriggerAt time.Time `json:"projected_trigger_at,omitzero"`
}

// WeeklyFloor is one pace threshold: once the reset is ArmsInSeconds away or
// less, the scheduler dispatches while the weekly bar is at or above Percent.
type WeeklyFloor struct {
	Percent int `json:"percent"`
	// ArmsInSeconds is how long until this floor is live, zero when it is.
	ArmsInSeconds int64 `json:"arms_in_seconds"`
	Armed         bool  `json:"armed"`
}

// UsageView is the whole capacity screen.
type UsageView struct {
	SchedulingEnabled *bool           `json:"scheduling_enabled,omitempty"`
	GeneratedAt       time.Time       `json:"generated_at"`
	Providers         []ProviderUsage `json:"providers"`
	// Health rides along because the same payload already carries it and the
	// header shows a health pill; fetching it separately would ask the desktop
	// twice for something it already sent.
	Health *HealthView `json:"health,omitempty"`
	// Cursor is Cursor's usage card, when the desktop tracks it. Nil from a
	// desktop with Cursor usage off or from before it existed.
	Cursor *CursorUsageView `json:"cursor,omitempty"`
	// SampledAgeSeconds is how old the oldest current provider's numbers are.
	//
	// The stream pushes every five seconds while the collector polls the
	// provider every five minutes, so a connected stream sat above numbers
	// that were minutes old and the header said only "live". Both facts were
	// true and the screen showed one of them.
	//
	// The oldest rather than the freshest, because the header speaks for the
	// whole screen and claiming the freshest would overstate the rest.
	// Accounts already marked stale are left out, because their own cards say
	// so and one of them would make every number look old. They count only when
	// no account is current.
	// Seconds rather than a phrase, so the wording stays with the UI.
	SampledAgeSeconds int `json:"sampled_age_seconds,omitempty"`
	// Relayed says this particular response crossed the relay rather than the
	// tailnet, so the screen can report the route it actually used.
	//
	// Carried in the payload rather than read back from the client afterwards.
	// Three view models share one client, so a flag on the client is
	// last-write-wins: a Runs refresh going direct would clear what a Usage
	// refresh had just set, and the pill would claim the tailnet over data
	// that crossed the paid relay. This is the same defect as the status race,
	// one layer up, and the same cure -- travel with the answer.
	Relayed bool `json:"relayed,omitempty"`
}

// sourceLabel describes where a provider's numbers came from, how many runs it
// is carrying, and how recently it was sampled.
//
// This mirrors the line the web dashboard shows. When the phone and the
// dashboard disagree, the first question is which snapshot each was looking at,
// and this is the answer.
func sourceLabel(usageSource, snapshotSource string, active, maximum int, observedAt, now time.Time) string {
	source := usageSource
	if source == "" {
		source = snapshotSource
	}

	parts := make([]string, 0, 3)
	if source != "" {
		parts = append(parts, source+" source")
	}
	if maximum > 0 {
		parts = append(parts, fmt.Sprintf("%d/%d active", active, maximum))
	}
	if !observedAt.IsZero() {
		parts = append(parts, "sampled "+relativeLabel(observedAt, now))
	}
	return strings.Join(parts, " \u00b7 ")
}

// canonicalPoolKeys are the account pools the collectors also publish as the
// snapshot's short and weekly windows. They are rendered as dedicated windows,
// so repeating them as pools would duplicate every meter.
var canonicalPoolKeys = map[string]bool{"session": true, "weekly": true}

// isCanonicalPool reports whether an allowance is already shown as a dedicated
// window.
//
// Collectors emit the keys "session" and "weekly" today, but the domain model
// permits any key, so matching the semantics as well as the literal keys keeps
// a renamed account window from reappearing as a duplicate meter. Model-scoped
// pools such as model:fable:weekly are never account-scoped and so are never
// hidden by this.
func isCanonicalPool(allowance decision.AllowanceWindow) bool {
	if canonicalPoolKeys[allowance.Key] {
		return true
	}
	return allowance.Scope == "account" && (allowance.Role == "short" || allowance.Role == "weekly")
}

// dashboardPayload mirrors only the parts of GET /v1/dashboard the apps need.
// It deliberately does not embed the server's dashboardResponse, which is
// unexported and carries scheduler and task detail the usage screen ignores.
type dashboardPayload struct {
	Scheduler struct {
		Enabled *bool `json:"enabled"`
	} `json:"scheduler"`
	GeneratedAt time.Time      `json:"generated_at"`
	Health      *healthPayload `json:"health,omitempty"`
	CursorUsage *cursorReport  `json:"cursor_usage,omitempty"`
	Providers   []struct {
		WeeklyPolicy   string  `json:"weekly_policy"`
		SessionReserve float64 `json:"session_reserve"`
		ID             string  `json:"id"`
		Provider       string  `json:"provider"`
		Label          string  `json:"label"`
		OpenUsageCard  string  `json:"openusage_card"`
		// AntigravityPool names the Antigravity model group an antigravity
		// account tracks (gemini or partner); empty for other providers.
		AntigravityPool string `json:"antigravity_pool"`
		AccountStatus   string `json:"account_status"`
		Paused          bool   `json:"paused"`
		SnapshotStale   bool   `json:"snapshot_stale"`
		Error           string `json:"error,omitempty"`
		// usage_source is an object describing the collector in use, not a
		// bare name: it also records when the collector last changed and how
		// many times it has failed in a row.
		UsageSource struct {
			Active string `json:"active"`
			// Reason is set when collection is failing for a cause a person
			// can fix, such as "signed_out".
			Reason string `json:"reason"`
		} `json:"usage_source"`
		ActiveRuns        int                     `json:"active_runs"`
		MaxConcurrentRuns int                     `json:"max_concurrent_runs"`
		Snapshot          *decision.UsageSnapshot `json:"snapshot,omitempty"`
		Scheduling        *struct {
			RollingReserve float64 `json:"rolling_reserve"`
			PaceThresholds []struct {
				TimeRemainingSeconds int64   `json:"time_remaining_seconds"`
				MinWeeklyRemaining   float64 `json:"min_weekly_remaining"`
			} `json:"pace_thresholds"`
		} `json:"scheduling,omitempty"`
		LatestDecision *struct {
			Decision           string    `json:"decision"`
			Reason             string    `json:"reason"`
			UnlockedTier       string    `json:"unlocked_tier"`
			ProjectedTriggerAt time.Time `json:"projected_trigger_at"`
		} `json:"latest_decision,omitempty"`
		PendingReset *pendingResetPayload `json:"pending_reset,omitempty"`
	} `json:"providers"`
}

// sampledAgeSeconds is the age of the oldest sample among current accounts, or
// among all accounts when none is current. See UsageView.SampledAgeSeconds.
func sampledAgeSeconds(payload dashboardPayload, now time.Time) int {
	current, all := 0, 0
	anyCurrent := false
	for _, item := range payload.Providers {
		if item.Snapshot == nil || item.Snapshot.ObservedAt.IsZero() {
			continue
		}
		age := max(0, int(now.Sub(item.Snapshot.ObservedAt).Seconds()))
		all = max(all, age)
		if item.SnapshotStale {
			continue
		}
		anyCurrent = true
		current = max(current, age)
	}
	if anyCurrent {
		return current
	}
	return all
}

// renderUsage turns a dashboard payload into the capacity screen.
//
// Normalize desktop timestamps to UTC. Older Android versions need the Z
// suffix for Instant.parse, including the generated_at comparison that
// keeps an older refresh from replacing a newer live frame.
//
// Shared by the polling and streaming paths so a live update and a manual
// refresh cannot render differently.
func renderUsage(payload dashboardPayload, now time.Time) UsageView {
	view := UsageView{
		SchedulingEnabled: payload.Scheduler.Enabled,
		GeneratedAt:       payload.GeneratedAt.UTC(),
		SampledAgeSeconds: sampledAgeSeconds(payload, now),
		Providers:         make([]ProviderUsage, 0, len(payload.Providers)),
	}
	if payload.Health != nil {
		health := payload.Health.render()
		view.Health = &health
	}
	cursorScheduled := false
	for _, item := range payload.Providers {
		if strings.EqualFold(item.Provider, "cursor") {
			cursorScheduled = true
		}
	}
	view.Cursor = renderCursorUsage(payload.CursorUsage, cursorScheduled, now)
	for _, item := range payload.Providers {
		provider := ProviderUsage{
			WeeklyPolicy: item.WeeklyPolicy, SessionReserve: item.SessionReserve,
			ID:            item.ID,
			Provider:      item.Provider,
			Label:         item.Label,
			AccountStatus: item.AccountStatus,
			Paused:        item.Paused,
			Stale:         item.SnapshotStale,
			Error:         item.Error,
			PendingReset:  pendingReset(item.PendingReset, now),
		}
		if provider.Label == "" {
			provider.Label = antigravityPoolLabel(item.AntigravityPool)
		}
		if provider.Label == "" {
			provider.Label = item.ID
		}
		if provider.AccountStatus == "" {
			provider.AccountStatus = "unknown"
		}
		readsCard := item.OpenUsageCard != "" && !strings.EqualFold(item.OpenUsageCard, item.Provider)
		if item.SnapshotStale {
			provider.StaleReason = staleReason(item.Provider, item.UsageSource.Reason)
			if readsCard && item.UsageSource.Reason == "signed_out" {
				provider.StaleReason = "Signed out in OpenUsage · sign this account in to OpenUsage on your computer"
			}
			if provider.StaleReason == "" && item.Snapshot != nil && item.Snapshot.SourceStale {
				provider.StaleReason = "OpenUsage says these numbers are out of date"
			}
		}
		if isCreditsProvider(item.Provider) {
			signedOut := item.AccountStatus == "signed_out" || item.UsageSource.Reason == "signed_out"
			provider.Credits = creditsView(item.Provider, item.Snapshot, item.SnapshotStale && !signedOut, signedOut, now)
			if c := provider.Credits; c != nil && !c.SignedOut && !c.Stale && item.LatestDecision != nil {
				c.DecisionLabel = creditsDecisionLabel(item.LatestDecision.Decision, item.LatestDecision.UnlockedTier, item.LatestDecision.Reason)
				c.DecisionReason = capitalised(item.LatestDecision.Reason)
			}
			if signedOut {
				provider.StaleReason = creditsSignedOutText(item.Provider)
			}
		}
		if item.Snapshot != nil && provider.Credits != nil {
			provider.SourceLabel = sourceLabel(
				item.UsageSource.Active, item.Snapshot.Source,
				item.ActiveRuns, item.MaxConcurrentRuns,
				item.Snapshot.ObservedAt, now,
			)
		} else if item.Snapshot != nil {
			provider.Session = shortWindow(item.Snapshot, now)
			if provider.Session == nil && item.Snapshot.ShortWindowNotStarted {
				// Full, and deliberately without a reset: the provider has
				// not started the clock, so any time here would be made up.
				provider.Session = &Window{RemainingPercent: 100, NotStarted: true}
			}
			// A provider that reports a short window at all is expected to keep
			// reporting one, so its absence here is a gap rather than a
			// permanent property. Claude sends one and Codex never does, and
			// the difference is what stops Codex growing a phantom row.
			provider.SessionUnknown = provider.Session == nil &&
				providesShortWindow(item.Snapshot)
			provider.BankedResets = item.Snapshot.BankedResets
			provider.ResetCredits = resetCredits(item.Snapshot, now)
			provider.Plan = strings.TrimSpace(item.Snapshot.Plan)
			provider.Weekly = weeklyWindow(item.Snapshot, now)
			provider.WeeklyNotReported = item.Snapshot.WeeklyUnavailable
			provider.WeeklyLabel = "Weekly allowance"
			if isMonthlyWindow(item.Snapshot.Weekly.Period()) {
				provider.WeeklyLabel = "Monthly allowance"
			}
			reservePercent := 0
			if item.Scheduling != nil {
				reservePercent = percent(item.Scheduling.RollingReserve)
			}
			provider.Pools = pools(item.Snapshot, now, reservePercent)
			provider.SourceLabel = sourceLabel(
				item.UsageSource.Active, item.Snapshot.Source,
				item.ActiveRuns, item.MaxConcurrentRuns,
				item.Snapshot.ObservedAt, now,
			)
		}
		if item.Scheduling != nil {
			scheduling := &SchedulingView{ReservePercent: percent(item.Scheduling.RollingReserve)}
			if provider.Weekly != nil {
				for _, threshold := range item.Scheduling.PaceThresholds {
					// The floor arms when the time left in the week falls to
					// the threshold's window. Time left is the countdown the
					// meter already shows, so the two agree by construction.
					armsIn := provider.Weekly.ResetsInSeconds - threshold.TimeRemainingSeconds
					if armsIn < 0 {
						armsIn = 0
					}
					scheduling.WeeklyFloors = append(scheduling.WeeklyFloors, WeeklyFloor{
						Percent:       percent(threshold.MinWeeklyRemaining),
						ArmsInSeconds: armsIn,
						Armed:         armsIn == 0,
					})
				}
				sort.Slice(scheduling.WeeklyFloors, func(i, j int) bool {
					return scheduling.WeeklyFloors[i].ArmsInSeconds < scheduling.WeeklyFloors[j].ArmsInSeconds
				})
			}
			if item.LatestDecision != nil {
				scheduling.Decision = item.LatestDecision.Decision
				scheduling.Reason = item.LatestDecision.Reason
				// A credits balance is not spent down by flat usage, so the
				// projection says nothing; the reason says why it waits.
				if provider.Credits == nil {
					scheduling.ProjectedTriggerAt = item.LatestDecision.ProjectedTriggerAt.UTC()
				}
			}
			provider.Scheduling = scheduling
		}
		view.Providers = append(view.Providers, provider)
	}
	numberAccounts(view.Providers)
	return view
}

// numberAccounts sets each account's position among its provider's accounts.
// The desktop sends accounts in display order (needing attention, then the
// soonest to lose unused allowance); that order is kept so every client agrees. The
// carousel remembers the selected account by ID, so a reorder between
// refreshes does not move the reader to another account.
func numberAccounts(providers []ProviderUsage) {
	counts := map[string]int{}
	for _, provider := range providers {
		counts[strings.ToLower(provider.Provider)]++
	}
	seen := map[string]int{}
	for index := range providers {
		key := strings.ToLower(providers[index].Provider)
		seen[key]++
		providers[index].AccountIndex, providers[index].AccountCount = seen[key], counts[key]
	}
}

// resetCredits renders the reset-credit balance with its deadlines. A
// deadline already past is dropped; a valid count is kept as reported, because
// the desktop's collector, not the phone, decides when it is untrustworthy.
func resetCredits(snapshot *decision.UsageSnapshot, now time.Time) *ResetCredits {
	if snapshot.BankedResets == nil {
		return nil
	}
	if *snapshot.BankedResets < 0 {
		// An invalid total cannot validate a breakdown, even one with only held resets.
		return &ResetCredits{}
	}
	credits := &ResetCredits{Available: *snapshot.BankedResets}
	expiries := snapshot.BankedResetsExpiries
	if len(expiries) == 0 && snapshot.BankedResetsExpireAt != nil {
		expiries = []time.Time{*snapshot.BankedResetsExpireAt}
	}
	for _, expiry := range expiries {
		if expiry.After(now) {
			credits.Expiries = append(credits.Expiries, expiry.UTC())
		}
	}
	sort.Slice(credits.Expiries, func(i, j int) bool { return credits.Expiries[i].Before(credits.Expiries[j]) })
	if keep := credits.Available; len(credits.Expiries) > keep {
		credits.Expiries = credits.Expiries[:keep]
	}
	if len(credits.Expiries) > 0 {
		credits.NextExpiresInSeconds = secondsUntil(credits.Expiries[0], now)
	}
	credits.Kinds = resetKindGroups(snapshot.BankedResetDetails, credits.Available, now)
	// A breakdown missing a deadline the aggregate knows would show "No
	// expiry reported" where the count line shows a date; keep the count.
	if len(credits.Expiries) > 0 {
		for _, group := range credits.Kinds {
			if len(group.Expiries) < group.Available {
				credits.Kinds = nil
				break
			}
		}
	}
	return credits
}

var resetKindLabels = map[string]string{
	"full": "Full", "weekly": "Weekly", "session": "5-hour", "fable": "Fable", "opus": "Opus", "sonnet": "Sonnet",
}

var resetKindOrder = []string{"full", "weekly", "session", "fable", "opus", "sonnet", ""}

// resetKindGroups groups live per-reset details by kind, matching the
// desktop and the mobile web page. Nil unless the spendable resets add up to
// the reported count: a breakdown that disagrees with the headline number is
// worse than none.
func resetKindGroups(details []decision.BankedReset, available int, now time.Time) []ResetKindGroup {
	groups := map[string]*ResetKindGroup{}
	reasons := map[string]map[string]int{}
	var reasonOrder = map[string][]string{}
	spendable := 0
	for _, detail := range details {
		if detail.ResetsLeft <= 0 || (detail.ExpiresAt != nil && !detail.ExpiresAt.After(now)) {
			continue
		}
		kind := detail.Kind
		if _, known := resetKindLabels[kind]; !known {
			kind = ""
		}
		group := groups[kind]
		if group == nil {
			label := resetKindLabels[kind]
			if label == "" {
				label = "Other"
			}
			group = &ResetKindGroup{Kind: kind, Label: label}
			groups[kind] = group
			reasons[kind] = map[string]int{}
		}
		held := !detail.Spendable(now)
		if held {
			group.Held += detail.ResetsLeft
		} else {
			// Fall back to the aggregate if the breakdown is inconsistent
			// or would expand more deadlines than the service lists.
			if detail.ResetsLeft > available-spendable || detail.ResetsLeft > 100-spendable {
				return nil
			}
			group.Available += detail.ResetsLeft
			spendable += detail.ResetsLeft
			if detail.ExpiresAt != nil {
				for range detail.ResetsLeft {
					group.Expiries = append(group.Expiries, detail.ExpiresAt.UTC())
				}
			}
		}
		if text := resetNoteText(detail); text != "" {
			if reasons[kind][text] == 0 {
				reasonOrder[kind] = append(reasonOrder[kind], text)
			}
			reasons[kind][text] += detail.ResetsLeft
		}
	}
	if len(groups) == 0 || spendable != available {
		return nil
	}
	// Nothing said what any reset refills (Codex credits, for example): a
	// single "Other" group says less than the plain count with deadlines.
	if _, onlyUnknown := groups[""]; onlyUnknown && len(groups) == 1 {
		return nil
	}
	var out []ResetKindGroup
	for _, kind := range resetKindOrder {
		group := groups[kind]
		if group == nil {
			continue
		}
		sort.Slice(group.Expiries, func(i, j int) bool { return group.Expiries[i].Before(group.Expiries[j]) })
		total := group.Available + group.Held
		for _, text := range reasonOrder[kind] {
			if total > 1 {
				group.Notes = append(group.Notes, fmt.Sprintf("%d %s", reasons[kind][text], text))
			} else {
				group.Notes = append(group.Notes, capitalised(text))
			}
		}
		out = append(out, *group)
	}
	return out
}

// resetNoteText is why a reset cannot be spent, in Claude Code's words, or
// "" when it can or the provider did not say.
func resetNoteText(detail decision.BankedReset) string {
	switch {
	case detail.UnavailableReason == "paused" || (detail.UnavailableReason == "" && detail.Paused):
		return "paused"
	case detail.UnavailableReason == "not_started":
		return "isn't active yet"
	case detail.UnavailableReason == "":
		return ""
	}
	return decision.ResetUnavailableText(detail.UnavailableReason)
}

// FetchUsage returns the capacity screen as JSON.
func (c *Client) FetchUsage() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), defaultTimeout)
	defer cancel()

	// The route is recorded against this request, so the answer reports the
	// way it actually travelled rather than whatever another screen's refresh
	// did most recently.
	ctx, route := withRoute(ctx)

	var payload dashboardPayload
	// The read model also carries every run, task, and dispatch attempt, which
	// is roughly 97% of its weight and none of what this screen renders. Asking
	// for the members it uses keeps a refresh to a few kilobytes, which
	// matters on mobile data and matters more through a relay.
	err := c.get(ctx, "/v1/dashboard?fields="+usageFields, &payload)
	if isUnknownFieldError(err) {
		// A desktop from before Cursor usage rejects the unknown member, and
		// failing the whole screen over an optional card would be worse
		// than showing it without one.
		payload = dashboardPayload{}
		err = c.get(ctx, "/v1/dashboard?fields="+legacyUsageFields, &payload)
	}
	if err != nil {
		return "", err
	}

	view := renderUsage(payload, c.now())
	view.Relayed = route.relayed
	encoded, err := json.Marshal(view)
	if err != nil {
		return "", fmt.Errorf("encode usage view: %w", err)
	}
	return string(encoded), nil
}

// usageFields are the dashboard members the capacity screen renders. Cursor's
// usage card rides along; it is a few hundred bytes.
const usageFields = "providers,health,cursor_usage,scheduler"

// legacyUsageFields is what a desktop from before Cursor usage accepts.
const legacyUsageFields = "providers,health"

// isUnknownFieldError reports the 400 a desktop gives for a fields member it
// does not know.
func isUnknownFieldError(err error) bool {
	var problem *apiError
	return errors.As(err, &problem) && problem.StatusCode == http.StatusBadRequest &&
		strings.Contains(problem.Message, "unknown dashboard field")
}

// shortWindow prefers the snapshot's short window and falls back to the
// canonical session allowance, since not every collector populates both.
//
// A window counts as usable only when it carries a reset time. Both windows
// apply that same test: gating short on `Short != nil` alone would accept a
// non-nil but empty window and never consult the allowance, which is the
// asymmetry that made the two paths behave differently.
func shortWindow(snapshot *decision.UsageSnapshot, now time.Time) *Window {
	if snapshot.Short != nil && !snapshot.Short.ResetsAt.IsZero() {
		// The canonical short window has no period of its own on the wire; it
		// is the five-hour window by definition.
		return newWindow(snapshot.Short.Remaining, snapshot.Short.ResetsAt, decision.ShortWindowDuration, false, now)
	}
	return allowanceWindow(snapshot, "session", now)
}

func weeklyWindow(snapshot *decision.UsageSnapshot, now time.Time) *Window {
	if snapshot.WeeklyUnavailable {
		return nil
	}
	if !snapshot.Weekly.ResetsAt.IsZero() {
		// The window states its own period: a week for Claude and Codex, a
		// month for Cursor. Pace against a week would put Cursor's mark in
		// the wrong place for three weeks of every month.
		return newWindow(snapshot.Weekly.Remaining, snapshot.Weekly.ResetsAt, snapshot.Weekly.Period(), false, now)
	}
	return allowanceWindow(snapshot, "weekly", now)
}

// weeklyPeriod is the length of the canonical weekly window, which the wire
// format states only for allowances.
const weeklyPeriod = 7 * 24 * time.Hour

// allowanceWindow finds a canonical account allowance by key.
func allowanceWindow(snapshot *decision.UsageSnapshot, key string, now time.Time) *Window {
	for _, allowance := range snapshot.Allowances {
		if allowance.Key == key {
			return newWindow(allowance.Remaining, allowance.ResetsAt, allowancePeriod(allowance), allowance.ResetInferred, now)
		}
	}
	return nil
}

// pools returns every allowance that is not already shown as a dedicated
// window.
func pools(snapshot *decision.UsageSnapshot, now time.Time, reservePercent int) []Pool {
	var result []Pool
	for _, allowance := range snapshot.Allowances {
		if isCanonicalPool(allowance) {
			continue
		}
		label := allowance.SourceLabel
		if label == "" {
			label = allowance.Key
		}
		poolReserve := 0
		if allowance.Role == "short" {
			poolReserve = reservePercent
		}
		result = append(result, Pool{
			Key:            allowance.Key,
			Label:          label,
			Scope:          allowance.Scope,
			Role:           allowance.Role,
			ReservePercent: poolReserve,
			Window:         *newWindow(allowance.Remaining, allowance.ResetsAt, allowancePeriod(allowance), allowance.ResetInferred, now),
		})
	}
	return result
}

// allowancePeriod is the window length an allowance states for itself, or the
// canonical length for its role when it states none. Every allowance the
// desktop validates has a period; the fallback is for one that arrived from
// an older or looser source.
func allowancePeriod(allowance decision.AllowanceWindow) time.Duration {
	if allowance.PeriodDurationSeconds > 0 {
		return time.Duration(allowance.PeriodDurationSeconds) * time.Second
	}
	if allowance.Role == "weekly" {
		return weeklyPeriod
	}
	if allowance.Role == "monthly" {
		return 30 * 24 * time.Hour
	}
	return decision.ShortWindowDuration
}

func newWindow(remaining float64, resetsAt time.Time, period time.Duration, inferred bool, now time.Time) *Window {
	return &Window{
		RemainingPercent: percent(remaining),
		ResetsInSeconds:  secondsUntil(resetsAt, now),
		ResetsAt:         resetsAt.UTC(),
		ResetInferred:    inferred,
		ElapsedPercent:   elapsedPercent(resetsAt, period, now),
	}
}

// elapsedPercent places now within the window that ends at resetsAt, clamped
// to 0-100: before the window began reads as 0, past the reset as 100, and a
// window with no usable period as 0 rather than a division by nothing.
func elapsedPercent(resetsAt time.Time, period time.Duration, now time.Time) int {
	if period <= 0 || resetsAt.IsZero() {
		return 0
	}
	started := resetsAt.Add(-period)
	fraction := float64(now.Sub(started)) / float64(period)
	return percent(fraction)
}

// percent clamps to 0-100 so a provider reporting a value outside that range
// cannot produce a nonsensical meter.
//
// Rounding matches the web dashboard exactly (`Math.round`, clamped), so the
// two surfaces never disagree about the same snapshot. That means a nearly-full
// window can read 100%, which is deliberate: notifications key off resets_at
// and the policy engine's own pressure model, never off this display integer.
func percent(remaining float64) int {
	if math.IsNaN(remaining) {
		return 0
	}
	value := int(math.Round(remaining * 100))
	if value < 0 {
		return 0
	}
	if value > 100 {
		return 100
	}
	return value
}

// secondsUntil never returns a negative countdown: a window whose reset has
// passed reads as zero rather than counting up.
func secondsUntil(target, now time.Time) int64 {
	if target.IsZero() {
		return 0
	}
	remaining := target.Sub(now)
	if remaining < 0 {
		return 0
	}
	return int64(remaining / time.Second)
}

// ErrUnauthorized marks a rejected credential, so the UI can prompt to pair
// again instead of showing a generic failure.
var ErrUnauthorized = errors.New("redline authentication is required")

// IsUnauthorized reports whether an error came from a rejected credential.
func IsUnauthorized(err error) bool { return errors.Is(err, ErrUnauthorized) }

type apiError struct {
	StatusCode int
	Message    string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("redline api: %d %s", e.StatusCode, e.Message)
}

func (e *apiError) Unwrap() error {
	if e.StatusCode == http.StatusUnauthorized || e.StatusCode == http.StatusForbidden {
		return ErrUnauthorized
	}
	return nil
}

// providesShortWindow reports whether this provider is one that has a five
// hour window at all.
//
// The distinction matters because the row must appear as "unknown" for a
// provider whose window is temporarily unreadable, and must not appear at all
// for one that has no such limit. Claude has a five hour window; Codex has
// only a weekly allowance, and a phantom "unknown" row on Codex would be its
// own kind of wrong.
//
// The desktop says so directly: ShortWindowUnavailable is set by the collector
// at the one point that knows a window was offered and refused.
//
// Confidence is deliberately not used, though it is tempting. The collector
// does drop to "medium" when it skips a short window, but it also drops to
// "medium" when a model weekly reset is inferred, and keying off it gave Codex
// -- which has no five hour window at all -- a phantom "unknown" row.
//
// An older desktop sends neither field, so this reads false and the row is
// simply absent: the behaviour before this existed, rather than a wrong claim.
func providesShortWindow(snapshot *decision.UsageSnapshot) bool {
	if snapshot.ShortWindowUnavailable {
		return true
	}
	if snapshot.Short != nil {
		return true
	}
	_, ok := snapshot.Allowance("session")
	return ok
}

// staleReason is the phone's one-line explanation for a stale provider, or ""
// when the desktop gave no cause a person can act on. The fix happens on the
// Mac, so the line says so: the phone itself has nothing to sign in to.
func staleReason(provider, reason string) string {
	if reason == "account_mismatch" {
		if strings.EqualFold(provider, "antigravity") {
			return "agy is signed in to a different Google account than before · sign it back in on your computer"
		}
		return "Cursor CLI and app are on different accounts · sign both in to the same one on your computer"
	}
	if reason != "signed_out" {
		return ""
	}
	switch strings.ToLower(provider) {
	case "muse":
		return "Muse is signed out · run muse-cli auth export on your computer"
	case "claude":
		return "Claude Code is signed out · run claude auth login on your computer"
	case "codex":
		return "Codex is signed out · run codex login on your computer"
	case "cursor":
		return "Cursor is signed out · run agent login on your computer"
	case "antigravity":
		return "Antigravity is signed out · run agy login on your computer"
	default:
		return "Signed out on your computer · sign in again to resume"
	}
}

// antigravityPoolLabel names an Antigravity model group for an account that
// has no label of its own, so two Antigravity accounts are told apart.
func antigravityPoolLabel(pool string) string {
	switch strings.ToLower(strings.TrimSpace(pool)) {
	case "gemini":
		return "Gemini"
	case "partner":
		return "Claude & GPT"
	default:
		return ""
	}
}
