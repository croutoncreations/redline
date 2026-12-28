// Package nativeusage reads subscription allowance windows directly from provider APIs.
package nativeusage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
)

const (
	defaultClaudeUsageURL       = "https://api.anthropic.com/api/oauth/usage"
	defaultCodexUsageURL        = "https://chatgpt.com/backend-api/wham/usage"
	defaultCodexResetCreditsURL = "https://chatgpt.com/backend-api/wham/rate-limit-reset-credits"

	// Anthropic only includes banked limit resets (the "cedar_ember" program,
	// Claude Code's /limit-reset) when asked with these query parameters and a
	// Claude Code CLI user agent; any other agent is told it is ineligible
	// with reason "surface". skip_spend drops the spend block we do not read.
	claudeBankedResetsQuery = "cedar_ember=1&skip_spend=1"
	// claudeAtLimitQuery is what Claude Code's /limit-reset reads when the
	// account is at a limit: the same grants, plus which limits are used up
	// (exhausted) and the separate weekly program, juniper_tide.
	claudeAtLimitQuery = "at_wall=1&skip_spend=1"
	claudeUserAgent    = "claude-cli/2.1.280 (external, cli)"
)

type Credential struct {
	AccessToken string
	AccountID   string
}

type Credentials interface {
	Access(context.Context, string) (Credential, error)
}

// ReadOnlyCredentials can hand out a credential without refreshing it.
type ReadOnlyCredentials interface {
	AccessWithoutRefresh(context.Context, string) (Credential, error)
}

type Client struct {
	HTTPClient           *http.Client
	Credentials          Credentials
	ClaudeUsageURL       string
	CodexUsageURL        string
	CodexResetCreditsURL string
	Now                  func() time.Time
}

func (c Client) Name() string { return "native" }

func (c Client) Fetch(ctx context.Context, provider config.Provider) (decision.UsageSnapshot, []byte, error) {
	if provider.CodexAppServer {
		return (CodexAppServer{Now: c.Now}).Fetch(ctx, provider)
	}
	name := strings.ToLower(strings.TrimSpace(provider.Provider))
	body, err := c.fetchBody(ctx, name, profileDir(name, provider), false)
	if err != nil {
		return decision.UsageSnapshot{}, body, err
	}
	now := c.now()
	var snapshot decision.UsageSnapshot
	if name == "claude" {
		snapshot, err = parseClaude(body, now)
	} else {
		snapshot, err = parseCodex(body, now)
	}
	if err != nil {
		return decision.UsageSnapshot{}, body, err
	}
	return snapshot, body, nil
}

// BankedResets reads only the banked reset report, for supplementing a
// snapshot that came from a source which does not carry resets. A nil report
// with a nil error means the provider answered but reported no resets data
// (for example, the account is not in Anthropic's program).
func (c Client) BankedResets(ctx context.Context, provider config.Provider) (*decision.BankedResets, error) {
	if provider.CodexAppServer {
		return (CodexAppServer{Now: c.Now}).BankedResets(ctx, provider)
	}
	name := strings.ToLower(strings.TrimSpace(provider.Provider))
	if name == "codex" {
		url := c.CodexResetCreditsURL
		if url == "" {
			url = defaultCodexResetCreditsURL
		}
		body, err := c.fetchBodyURL(ctx, name, "", true, url)
		if err != nil {
			return nil, err
		}
		return parseCodexResetCredits(body, c.now())
	}
	if name != "claude" {
		return nil, fmt.Errorf("native banked resets for %q are unsupported", name)
	}
	// Supplementary: never refresh Claude Code's shared token for this.
	body, err := c.fetchBody(ctx, name, profileDir(name, provider), true)
	if err != nil {
		return nil, err
	}
	var payload struct {
		CedarEmber *claudeResetStatus `json:"cedar_ember"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("decode native claude banked resets: %w", err)
	}
	return claudeBankedResets(payload.CedarEmber, c.now()), nil
}

// ClaudeResetsAtLimit is a fresh read of Claude's resets for choosing which to
// spend, as Claude Code does just before /limit-reset claims one.
type ClaudeResetsAtLimit struct {
	Resets *decision.BankedResets
	// Exhausted lists the limits Claude reports as used up, in reset window
	// names ("weekly", "fable", "five_hour"), broadest first.
	Exhausted []string
}

// BankedResetsAtLimit reads Claude's resets with at_wall=1, read-only. It is
// a single request made only when the user asks to spend a reset.
func (c Client) BankedResetsAtLimit(ctx context.Context, provider config.Provider) (ClaudeResetsAtLimit, error) {
	name := strings.ToLower(strings.TrimSpace(provider.Provider))
	if name != "claude" {
		return ClaudeResetsAtLimit{}, fmt.Errorf("reading resets at a limit is only supported for Claude")
	}
	url := c.ClaudeUsageURL
	if url == "" {
		url = defaultClaudeUsageURL
	}
	body, err := c.fetchBodyURL(ctx, name, profileDir(name, provider), true, withQuery(url, claudeAtLimitQuery))
	if err != nil {
		return ClaudeResetsAtLimit{}, err
	}
	var payload struct {
		CedarEmber *claudeResetStatus `json:"cedar_ember"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return ClaudeResetsAtLimit{}, fmt.Errorf("decode native claude resets at limit: %w", err)
	}
	result := ClaudeResetsAtLimit{Resets: claudeBankedResets(payload.CedarEmber, c.now())}
	if payload.CedarEmber != nil {
		var normalized decision.UsageSnapshot
		normalized.ApplyBankedResets(&decision.BankedResets{Details: []decision.BankedReset{{Clears: resetDetail[[]string](payload.CedarEmber.Exhausted)}}})
		for _, limit := range []string{"weekly", "fable", "five_hour"} {
			if slices.Contains(normalized.BankedResetDetails[0].Clears, limit) {
				result.Exhausted = append(result.Exhausted, limit)
			}
		}
	}
	return result, nil
}

func (c Client) now() time.Time {
	if c.Now != nil {
		return c.Now().UTC()
	}
	return time.Now().UTC()
}

// profileDir is the Claude Code profile directory an account reads, or ""
// for the default login.
func profileDir(name string, provider config.Provider) string {
	if name != "claude" {
		return ""
	}
	return config.NormalizeClaudeConfigDir(provider.ClaudeConfigDir)
}

func (c Client) fetchBody(ctx context.Context, name, profile string, readOnly bool) ([]byte, error) {
	return c.fetchBodyURL(ctx, name, profile, readOnly, "")
}

func (c Client) fetchBodyURL(ctx context.Context, name, profile string, readOnly bool, overrideURL string) ([]byte, error) {
	if c.Credentials == nil {
		return nil, fmt.Errorf("native credentials are unavailable")
	}
	var credential Credential
	var err error
	if profile != "" {
		// A profile's login is always read without refreshing, for the
		// usage fetch too: it is never the default login's to rotate.
		reader, ok := c.Credentials.(ProfileCredentials)
		if !ok {
			return nil, fmt.Errorf("claude profile credentials are unavailable")
		}
		credential, err = reader.AccessClaudeProfile(ctx, profile)
	} else if readOnly {
		reader, ok := c.Credentials.(ReadOnlyCredentials)
		if !ok {
			return nil, fmt.Errorf("native %s credentials cannot be read without refreshing", name)
		}
		credential, err = reader.AccessWithoutRefresh(ctx, name)
	} else {
		credential, err = c.Credentials.Access(ctx, name)
	}
	if err != nil {
		return nil, err
	}
	if credential.AccessToken == "" {
		return nil, fmt.Errorf("%s access token is unavailable", name)
	}
	url := c.CodexUsageURL
	if url == "" {
		url = defaultCodexUsageURL
	}
	if name == "claude" {
		url = c.ClaudeUsageURL
		if url == "" {
			url = defaultClaudeUsageURL
		}
		url = withQuery(url, claudeBankedResetsQuery)
	} else if name != "codex" {
		return nil, fmt.Errorf("native provider %q is unsupported", name)
	}
	if overrideURL != "" {
		url = overrideURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("build native %s usage request: %w", name, err)
	}
	req.Header.Set("Authorization", "Bearer "+credential.AccessToken)
	req.Header.Set("Accept", "application/json")
	if name == "claude" {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("anthropic-beta", "oauth-2025-04-20")
		req.Header.Set("User-Agent", claudeUserAgent)
	} else {
		req.Header.Set("User-Agent", "Redline")
		if credential.AccountID != "" {
			req.Header.Set("ChatGPT-Account-Id", credential.AccountID)
		}
	}
	httpClient := c.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch native %s usage: %w", name, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, fmt.Errorf("read native %s usage: %w", name, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return body, &HTTPError{Provider: name, StatusCode: resp.StatusCode,
			retryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), c.now())}
	}
	return body, nil
}

// HTTPError is a non-2xx answer from a provider usage endpoint.
type HTTPError struct {
	Provider   string
	StatusCode int
	retryAfter time.Duration
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("native %s usage returned HTTP %d", e.Provider, e.StatusCode)
}

// RetryAfter is how long the provider asked us to wait, or zero if it did not
// say. Asking again sooner only extends a rate limit.
func (e *HTTPError) RetryAfter() time.Duration { return e.retryAfter }

// RateLimited reports whether the provider refused the request for rate.
func (e *HTTPError) RateLimited() bool { return e.StatusCode == http.StatusTooManyRequests }

// parseRetryAfter accepts both forms RFC 9110 allows: delay-seconds and an
// HTTP-date. Anthropic's usage endpoint is known to answer "retry-after: 0"
// while still limiting; zero is returned as-is and callers apply their own
// backoff floor.
func parseRetryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	// ParseUint can report ErrRange as soon as a digit prefix overflows, before it
	// looks at the rest. Only an all-digit value above uint64 is still a valid
	// delay-seconds, and it saturates like any other oversized one.
	if seconds, err := strconv.ParseUint(value, 10, 64); err == nil || (errors.Is(err, strconv.ErrRange) && allASCIIDigits(value)) {
		const maxRetryAfter = time.Duration(1<<63 - 1)
		if err != nil || seconds > uint64(maxRetryAfter/time.Second) {
			return maxRetryAfter
		}
		return time.Duration(seconds) * time.Second
	}
	if at, err := http.ParseTime(value); err == nil && at.After(now) {
		return at.Sub(now)
	}
	return 0
}

func allASCIIDigits(value string) bool {
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return false
		}
	}
	return value != ""
}

type claudeWindow struct {
	Utilization     *float64        `json:"utilization"`
	ResetsAt        json.RawMessage `json:"resets_at"`
	utilizationNull bool
}

// Claude returns an explicit null reset for a session window that has not
// started. An explicit null utilization means the account has no session limit
// (verified Ultra accounts since 2026-10-30); Claude Code's /usage hides the
// bar in that case. Missing fields, empty strings, and active windows with no
// reset remain errors.
func (w claudeWindow) inactive() bool {
	if w.utilizationNull {
		return true
	}
	return w.Utilization != nil && *w.Utilization == 0 && bytes.Equal(bytes.TrimSpace(w.ResetsAt), []byte("null"))
}

func (w *claudeWindow) UnmarshalJSON(data []byte) error {
	var raw struct {
		Utilization json.RawMessage `json:"utilization"`
		ResetsAt    json.RawMessage `json:"resets_at"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*w = claudeWindow{ResetsAt: raw.ResetsAt}
	if bytes.Equal(bytes.TrimSpace(raw.Utilization), []byte("null")) {
		w.utilizationNull = true
	} else if len(raw.Utilization) > 0 {
		var utilization float64
		if err := json.Unmarshal(raw.Utilization, &utilization); err != nil {
			return err
		}
		w.Utilization = &utilization
	}
	return nil
}

func (w claudeWindow) normalized(key, label, role string, period time.Duration) (decision.UsageWindow, decision.AllowanceWindow, error) {
	if w.Utilization == nil {
		return decision.UsageWindow{}, decision.AllowanceWindow{}, fmt.Errorf("native claude %s utilization is missing", label)
	}
	var reset string
	if err := json.Unmarshal(w.ResetsAt, &reset); err != nil {
		return decision.UsageWindow{}, decision.AllowanceWindow{}, fmt.Errorf("parse %s reset: %w", label, err)
	}
	return normalizedWindow(key, label, role, *w.Utilization, reset, period)
}

type claudeLimit struct {
	Kind     string   `json:"kind"`
	Percent  *float64 `json:"percent"`
	ResetsAt string   `json:"resets_at"`
	Scope    struct {
		Model struct {
			DisplayName string `json:"display_name"`
		} `json:"model"`
	} `json:"scope"`
}
type claudePayload struct {
	FiveHour   *claudeWindow      `json:"five_hour"`
	SevenDay   json.RawMessage    `json:"seven_day"`
	Limits     []claudeLimit      `json:"limits"`
	CedarEmber *claudeResetStatus `json:"cedar_ember"`
}

// claudeResetStatus is the banked limit reset block. Field names follow
// Claude Code's own schema for this undocumented response (checked against
// 2.1.318, which added Fable resets).
type claudeResetStatus struct {
	Eligible      bool               `json:"eligible"`
	Grants        []claudeResetGrant `json:"grants"`
	NextGrantID   json.RawMessage    `json:"next_grant_id"`
	CooldownUntil json.RawMessage    `json:"cooldown_until"`
	Exhausted     json.RawMessage    `json:"exhausted"`
}

type claudeResetGrant struct {
	ID            string          `json:"id"`
	ResetsLeft    *int            `json:"resets_left"`
	EndsAt        string          `json:"ends_at"`
	Clears        json.RawMessage `json:"clears"`
	UsableNow     json.RawMessage `json:"usable_now"`
	RequiresLimit json.RawMessage `json:"use_requires_limit"`
	Type          json.RawMessage `json:"type"`
	// GivesBackWeekly marks a Fable reset: it refills the 5-hour limit and the
	// Fable allowance and returns only what Fable used of the weekly limit.
	// Fable grants also say "type":"full", so this flag wins, as in Claude Code.
	GivesBackWeekly   json.RawMessage `json:"gives_back_weekly"`
	StartsAt          json.RawMessage `json:"starts_at"`
	Paused            json.RawMessage `json:"paused"`
	Blocking          json.RawMessage `json:"blocking"`
	UnavailableReason json.RawMessage `json:"unavailable_reason"`
}

// claudeResetKind names what a grant refills the way Claude Code does.
func claudeResetKind(grant claudeResetGrant) string {
	if resetDetail[bool](grant.GivesBackWeekly) {
		return "fable"
	}
	switch kind := resetDetail[string](grant.Type); kind {
	case "session", "weekly", "full":
		return kind
	}
	clears := resetDetail[[]string](grant.Clears)
	if len(clears) == 0 {
		return ""
	}
	// A grant that clears only one model's weekly limit is model-scoped;
	// calling it "weekly" would promise a refill of the whole week.
	if len(clears) == 1 {
		switch clears[0] {
		case "seven_day_opus":
			return "opus"
		case "seven_day_sonnet":
			return "sonnet"
		}
	}
	session, other := false, false
	for _, window := range clears {
		if window == "five_hour" {
			session = true
		} else {
			other = true
		}
	}
	switch {
	case session && !other:
		return "session"
	case other && !session:
		return "weekly"
	}
	return "full"
}

// claudeUnavailableReason explains why a grant cannot be spent now, the way
// Claude Code does: the server's own reason, then pause/start/cooldown, then
// a limit it is blocked by. Empty when the grant reports itself usable.
func claudeUnavailableReason(grant claudeResetGrant, paused bool, startsAt *time.Time, cooldown *time.Time, now time.Time) string {
	if reason := strings.TrimSpace(resetDetail[string](grant.UnavailableReason)); reason != "" {
		return reason
	}
	if paused {
		return "paused"
	}
	if startsAt != nil && startsAt.After(now) {
		return "not_started"
	}
	if cooldown != nil && cooldown.After(now) {
		return "cooldown"
	}
	blocking := resetDetail[[]string](grant.Blocking)
	for _, window := range blocking {
		switch window {
		case "five_hour":
			return "blocked_five_hour"
		case "seven_day":
			return "blocked_seven_day"
		case "seven_day_opus":
			return "blocked_opus"
		case "seven_day_sonnet":
			return "blocked_sonnet"
		}
	}
	if len(blocking) > 0 {
		return "blocked_other"
	}
	if usable := resetDetail[*bool](grant.UsableNow); usable != nil && !*usable {
		if requires := resetDetail[*bool](grant.RequiresLimit); requires != nil && *requires {
			return "needs_limit"
		}
		return "unavailable"
	}
	return ""
}

// Informational reset fields must not invalidate usage or aggregate counts.
func resetDetail[T any](raw json.RawMessage) T {
	var value T
	if err := json.Unmarshal(raw, &value); err != nil {
		var zero T
		return zero
	}
	return value
}

// claudeBankedResets totals the spendable resets left across grants the way
// Claude Code does, and reports the soonest expiry among them. Paused grants
// and grants that have not started are kept in the details, flagged, but not
// counted: they are held, not usable.
//
// Absent block, ineligible account, or a malformed grant set all report
// nothing rather than a guess: the account may not be in the program, or the
// shape may have changed, and neither means "zero".
func claudeBankedResets(status *claudeResetStatus, now time.Time) *decision.BankedResets {
	if status == nil || !status.Eligible {
		return nil
	}
	resets := decision.BankedResets{ObservedAt: now}
	for _, grant := range status.Grants {
		if grant.ResetsLeft == nil || *grant.ResetsLeft < 0 {
			return nil
		}
		if *grant.ResetsLeft == 0 {
			continue
		}
		var expires time.Time
		if text := strings.TrimSpace(grant.EndsAt); text != "" {
			parsed, err := time.Parse(time.RFC3339Nano, text)
			if err != nil {
				return nil
			}
			if !parsed.After(now) {
				// Expired grants can linger briefly; they are not spendable.
				continue
			}
			expires = parsed
		}
		paused := resetDetail[bool](grant.Paused)
		startsAt := resetDetail[*time.Time](grant.StartsAt)
		cooldown := resetDetail[*time.Time](status.CooldownUntil)
		detail := decision.BankedReset{ID: grant.ID, Kind: claudeResetKind(grant), ResetsLeft: *grant.ResetsLeft,
			Clears: resetDetail[[]string](grant.Clears), UsableNow: resetDetail[*bool](grant.UsableNow), RequiresLimit: resetDetail[*bool](grant.RequiresLimit),
			CooldownUntil: cooldown, Claimable: grant.ID == resetDetail[string](status.NextGrantID),
			StartsAt: startsAt, Paused: paused, Blocking: resetDetail[[]string](grant.Blocking),
			UnavailableReason: claudeUnavailableReason(grant, paused, startsAt, cooldown, now)}
		if !expires.IsZero() {
			detail.ExpiresAt = &expires
		}
		spendable := detail.Spendable(now)
		if spendable {
			resets.Available += *grant.ResetsLeft
			if !expires.IsZero() && (resets.NextExpiresAt == nil || expires.Before(*resets.NextExpiresAt)) {
				resets.NextExpiresAt = &expires
			}
		}
		// A missing id must not invalidate an otherwise usable aggregate.
		if strings.TrimSpace(grant.ID) != "" {
			resets.Details = append(resets.Details, detail)
		}
	}
	return &resets
}

func withQuery(rawURL, query string) string {
	if strings.Contains(rawURL, "?") {
		return rawURL + "&" + query
	}
	return rawURL + "?" + query
}

func parseClaude(body []byte, now time.Time) (decision.UsageSnapshot, error) {
	var payload claudePayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return decision.UsageSnapshot{}, fmt.Errorf("decode native claude usage: %w", err)
	}
	snapshot := decision.UsageSnapshot{Provider: "claude", ObservedAt: now, Source: "native", Confidence: "high"}
	// The session window is optional. A null utilization means the account
	// has none (verified Ultra accounts, from 2026-10-30): scheduling falls
	// back to the weekly window alone. A zero window with no reset exists
	// but has not started; any other window without a reset is unreadable.
	if payload.FiveHour != nil && payload.FiveHour.utilizationNull {
		// No session window to record.
	} else if payload.FiveHour != nil && bytes.Equal(bytes.TrimSpace(payload.FiveHour.ResetsAt), []byte("null")) {
		if payload.FiveHour.inactive() {
			snapshot.ShortWindowNotStarted = true
		} else {
			// Preserve weekly telemetry for display, but never schedule with
			// an unreadable active session window.
			snapshot.ShortWindowUnavailable = true
			snapshot.Confidence = "medium"
		}
	} else if payload.FiveHour != nil {
		window, allowance, err := payload.FiveHour.normalized("session", "Session", "short", 5*time.Hour)
		if err != nil {
			return decision.UsageSnapshot{}, err
		}
		snapshot.Short = &window
		snapshot.Allowances = append(snapshot.Allowances, allowance)
	}
	if len(payload.SevenDay) == 0 {
		return decision.UsageSnapshot{}, fmt.Errorf("native claude usage is missing weekly window")
	}
	if bytes.Equal(bytes.TrimSpace(payload.SevenDay), []byte("null")) {
		for _, limit := range payload.Limits {
			if limit.Kind == "weekly_all" {
				return decision.UsageSnapshot{}, fmt.Errorf("native claude usage has weekly_all but no readable weekly window")
			}
		}
		// Team seats can report session and model limits without disclosing
		// their account-wide weekly cap. Never infer that cap from a model.
		snapshot.WeeklyUnavailable = true
	} else {
		var window claudeWindow
		if err := json.Unmarshal(payload.SevenDay, &window); err != nil {
			return decision.UsageSnapshot{}, fmt.Errorf("decode native claude weekly window: %w", err)
		}
		weekly, allowance, err := window.normalized("weekly", "Weekly", "weekly", 7*24*time.Hour)
		if err != nil {
			return decision.UsageSnapshot{}, err
		}
		snapshot.Weekly = weekly
		snapshot.Allowances = append(snapshot.Allowances, allowance)
	}
	for _, limit := range payload.Limits {
		if limit.Kind != "weekly_scoped" || !strings.EqualFold(limit.Scope.Model.DisplayName, "Fable") {
			continue
		}
		if limit.Percent == nil {
			return decision.UsageSnapshot{}, fmt.Errorf("native claude Fable limit percent is missing")
		}
		resetText := limit.ResetsAt
		resetInferred := false
		if strings.TrimSpace(resetText) == "" {
			if snapshot.WeeklyUnavailable {
				continue // There is no account reset from which to infer this model's reset.
			}
			resetText = snapshot.Weekly.ResetsAt.Format(time.RFC3339Nano)
			resetInferred = true
			snapshot.Confidence = "medium"
		}
		_, fable, err := normalizedWindow("model:fable:weekly", "Fable", "weekly", *limit.Percent, resetText, 7*24*time.Hour)
		if err != nil {
			return decision.UsageSnapshot{}, err
		}
		fable.Scope = "model"
		fable.ResetInferred = resetInferred
		snapshot.Allowances = append(snapshot.Allowances, fable)
		break
	}
	snapshot.ApplyBankedResets(claudeBankedResets(payload.CedarEmber, now))
	if err := snapshot.Validate(); err != nil {
		return decision.UsageSnapshot{}, fmt.Errorf("normalize native claude snapshot: %w", err)
	}
	return snapshot, nil
}

type codexWindow struct {
	UsedPercent        *float64 `json:"used_percent"`
	LimitWindowSeconds int64    `json:"limit_window_seconds"`
	ResetAt            float64  `json:"reset_at"`
	ResetAfterSeconds  float64  `json:"reset_after_seconds"`
}
type codexPayload struct {
	RateLimit struct {
		Primary   *codexWindow `json:"primary_window"`
		Secondary *codexWindow `json:"secondary_window"`
	} `json:"rate_limit"`
	ResetCredits *struct {
		AvailableCount *int `json:"available_count"`
	} `json:"rate_limit_reset_credits"`
}

func parseCodexResetCredits(body []byte, now time.Time) (*decision.BankedResets, error) {
	var payload struct {
		AvailableCount *int              `json:"available_count"`
		Credits        []json.RawMessage `json:"credits"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("decode native codex reset credits: %w", err)
	}
	if payload.AvailableCount == nil || *payload.AvailableCount < 0 {
		return nil, fmt.Errorf("native codex reset credits available_count is missing or negative")
	}
	resets := &decision.BankedResets{Available: *payload.AvailableCount}
	for _, raw := range payload.Credits {
		var credit struct {
			ID        string     `json:"id"`
			ExpiresAt *time.Time `json:"expires_at"`
		}
		if err := json.Unmarshal(raw, &credit); err != nil || strings.TrimSpace(credit.ID) == "" {
			continue
		}
		if credit.ExpiresAt != nil && !credit.ExpiresAt.After(now) {
			continue
		}
		// Codex does not report clears; both windows are assumed (see design).
		resets.Details = append(resets.Details, decision.BankedReset{ID: credit.ID, ExpiresAt: credit.ExpiresAt,
			ResetsLeft: 1, Clears: []string{"five_hour", "weekly"}})
		if credit.ExpiresAt != nil && (resets.NextExpiresAt == nil || credit.ExpiresAt.Before(*resets.NextExpiresAt)) {
			resets.NextExpiresAt = credit.ExpiresAt
		}
	}
	return resets, nil
}

func parseCodex(body []byte, now time.Time) (decision.UsageSnapshot, error) {
	var payload codexPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return decision.UsageSnapshot{}, fmt.Errorf("decode native codex usage: %w", err)
	}
	snapshot := decision.UsageSnapshot{Provider: "codex", ObservedAt: now, Source: "native", Confidence: "high"}
	for _, window := range []*codexWindow{payload.RateLimit.Primary, payload.RateLimit.Secondary} {
		if window == nil {
			continue
		}
		reset := time.Unix(int64(window.ResetAt), 0).UTC()
		if window.ResetAt == 0 && window.ResetAfterSeconds > 0 {
			reset = now.Add(time.Duration(window.ResetAfterSeconds * float64(time.Second)))
		}
		recognized := window.LimitWindowSeconds == int64((5*time.Hour)/time.Second) ||
			window.LimitWindowSeconds == int64((7*24*time.Hour)/time.Second)
		// No reset time at all would otherwise read as the Unix epoch, a window
		// that looks already over instead of a response that is incomplete.
		if recognized && window.ResetAt <= 0 && window.ResetAfterSeconds <= 0 {
			return decision.UsageSnapshot{}, fmt.Errorf("native codex usage window is missing its reset time")
		}
		if window.LimitWindowSeconds == int64((5*time.Hour)/time.Second) {
			remaining, err := codexRemaining(window.UsedPercent)
			if err != nil {
				return decision.UsageSnapshot{}, err
			}
			snapshot.Short = &decision.UsageWindow{Remaining: remaining, ResetsAt: reset}
			snapshot.Allowances = append(snapshot.Allowances, decision.AllowanceWindow{Key: "session", SourceLabel: "Session", Scope: "account", Role: "short", Remaining: remaining, ResetsAt: reset, PeriodDurationSeconds: window.LimitWindowSeconds})
		} else if window.LimitWindowSeconds == int64((7*24*time.Hour)/time.Second) {
			remaining, err := codexRemaining(window.UsedPercent)
			if err != nil {
				return decision.UsageSnapshot{}, err
			}
			snapshot.Weekly = decision.UsageWindow{Remaining: remaining, ResetsAt: reset}
			snapshot.Allowances = append(snapshot.Allowances, decision.AllowanceWindow{Key: "weekly", SourceLabel: "Weekly", Scope: "account", Role: "weekly", Remaining: remaining, ResetsAt: reset, PeriodDurationSeconds: window.LimitWindowSeconds})
		}
	}
	if snapshot.Weekly.ResetsAt.IsZero() {
		return decision.UsageSnapshot{}, fmt.Errorf("native codex usage is missing weekly window")
	}
	// The usage endpoint carries the count but not the expiry; that lives on a
	// separate credits endpoint we do not call on every refresh.
	if credits := payload.ResetCredits; credits != nil && credits.AvailableCount != nil && *credits.AvailableCount >= 0 {
		snapshot.ApplyBankedResets(&decision.BankedResets{Available: *credits.AvailableCount})
	}
	if err := snapshot.Validate(); err != nil {
		return decision.UsageSnapshot{}, fmt.Errorf("normalize native codex snapshot: %w", err)
	}
	return snapshot, nil
}

func normalizedWindow(key, label, role string, used float64, resetText string, period time.Duration) (decision.UsageWindow, decision.AllowanceWindow, error) {
	remaining, err := remaining(used)
	if err != nil {
		return decision.UsageWindow{}, decision.AllowanceWindow{}, fmt.Errorf("%s utilization: %w", label, err)
	}
	reset, err := time.Parse(time.RFC3339Nano, resetText)
	if err != nil {
		return decision.UsageWindow{}, decision.AllowanceWindow{}, fmt.Errorf("parse %s reset: %w", label, err)
	}
	window := decision.UsageWindow{Remaining: remaining, ResetsAt: reset}
	allowance := decision.AllowanceWindow{Key: key, SourceLabel: label, Scope: "account", Role: role, Remaining: remaining, ResetsAt: reset, PeriodDurationSeconds: int64(period / time.Second)}
	return window, allowance, nil
}

// codexRemaining rejects a window with no used_percent: an absent field must
// not decode as 0% used, which would report a full allowance.
func codexRemaining(used *float64) (float64, error) {
	if used == nil {
		return 0, fmt.Errorf("native codex usage window is missing used_percent")
	}
	return remaining(*used)
}

func remaining(used float64) (float64, error) {
	if used < 0 || used > 100 {
		return 0, fmt.Errorf("used percent must be between zero and 100")
	}
	return 1 - used/100, nil
}
