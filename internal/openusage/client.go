package openusage

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
)

type Client struct {
	BaseURL    string
	HTTPClient *http.Client
}

// Source adapts the OpenUsage loopback API to the shared usage-source contract.
// An empty URL in auto mode probes the conventional local endpoint.
type Source struct{ HTTPClient *http.Client }

func (Source) Name() string { return "openusage" }

func (s Source) Fetch(ctx context.Context, provider config.Provider) (decision.UsageSnapshot, []byte, error) {
	baseURL := strings.TrimSpace(provider.OpenUsageURL)
	if baseURL == "" {
		baseURL = "http://127.0.0.1:6736"
	}
	client := Client{BaseURL: baseURL, HTTPClient: s.HTTPClient}
	// An account bound to an OpenUsage card reads exactly that card from the
	// limits API. Without one, the historical single-account route is kept
	// unchanged so existing installs behave exactly as before.
	if card := strings.TrimSpace(provider.OpenUsageCard); card != "" {
		return client.FetchCard(ctx, provider.Provider, card)
	}
	return client.Fetch(ctx, provider.Provider)
}

func (c Client) Fetch(ctx context.Context, provider string) (decision.UsageSnapshot, []byte, error) {
	base := strings.TrimRight(c.BaseURL, "/")
	if base == "" {
		return decision.UsageSnapshot{}, nil, fmt.Errorf("OpenUsage base URL is required")
	}
	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		base+"/v1/usage/"+url.PathEscape(provider),
		nil,
	)
	if err != nil {
		return decision.UsageSnapshot{}, nil, fmt.Errorf("build OpenUsage request: %w", err)
	}
	httpClient := c.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return decision.UsageSnapshot{}, nil, fmt.Errorf("fetch OpenUsage: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return decision.UsageSnapshot{}, nil, fmt.Errorf("read OpenUsage response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return decision.UsageSnapshot{}, body, fmt.Errorf("OpenUsage returned HTTP %d", resp.StatusCode)
	}
	snapshot, err := Parse(body, provider)
	if err != nil {
		return decision.UsageSnapshot{}, body, err
	}
	return snapshot, body, nil
}

type providerPayload struct {
	ProviderID string      `json:"providerId"`
	FetchedAt  string      `json:"fetchedAt"`
	Lines      []usageLine `json:"lines"`
}

type usageLine struct {
	Type  string `json:"type"`
	Label string `json:"label"`
	Value string `json:"value"`
	// A pointer so "used 0" can be told apart from no used field at all:
	// only the former says a window is untouched (see ShortWindowNotStarted).
	Used *float64 `json:"used"`
	// A pointer for the same reason: only an explicit "limit": 0 says there
	// is no 5-hour limit.
	Limit            *float64 `json:"limit"`
	ResetsAt         string   `json:"resetsAt"`
	PeriodDurationMS int64    `json:"periodDurationMs"`
}

func Parse(data []byte, provider string) (decision.UsageSnapshot, error) {
	var payloads []providerPayload
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return decision.UsageSnapshot{}, fmt.Errorf("decode OpenUsage response: empty body")
	}
	switch trimmed[0] {
	case '[':
		if err := json.Unmarshal(trimmed, &payloads); err != nil {
			return decision.UsageSnapshot{}, fmt.Errorf("decode OpenUsage response: %w", err)
		}
	case '{':
		var payload providerPayload
		if err := json.Unmarshal(trimmed, &payload); err != nil {
			return decision.UsageSnapshot{}, fmt.Errorf("decode OpenUsage response: %w", err)
		}
		payloads = []providerPayload{payload}
	default:
		return decision.UsageSnapshot{}, fmt.Errorf("decode OpenUsage response: expected object or array")
	}
	var selected *providerPayload
	for i := range payloads {
		if strings.EqualFold(payloads[i].ProviderID, provider) {
			selected = &payloads[i]
			break
		}
	}
	if selected == nil {
		return decision.UsageSnapshot{}, fmt.Errorf("provider %q not found in OpenUsage response", provider)
	}
	observedAt, err := parseTime("fetchedAt", selected.FetchedAt)
	if err != nil {
		return decision.UsageSnapshot{}, err
	}
	snapshot := decision.UsageSnapshot{
		Provider:   strings.ToLower(selected.ProviderID),
		ObservedAt: observedAt,
		Source:     "openusage",
		Confidence: "high",
	}
	var accountWeeklyReset time.Time
	for _, line := range selected.Lines {
		key, _, _ := normalizeLabel(line.Label)
		if key != "weekly" || strings.TrimSpace(line.ResetsAt) == "" {
			continue
		}
		if reset, parseErr := parseTime("resetsAt", line.ResetsAt); parseErr == nil {
			accountWeeklyReset = reset
		}
		break
	}
	weeklyFound := false
	for _, line := range selected.Lines {
		if strings.EqualFold(line.Type, "text") {
			if resets, ok := bankedResets(line); ok {
				if resets.NextExpiresAt != nil && !resets.NextExpiresAt.After(observedAt) {
					// Already lapsed when observed; the count may be stale
					// too, but the expiry is certainly wrong. Keep the count.
					resets.NextExpiresAt = nil
				}
				snapshot.ApplyBankedResets(&resets)
			}
			continue
		}
		if !strings.EqualFold(line.Type, "progress") {
			continue
		}
		key, scope, role := normalizeLabel(line.Label)
		if key == "" {
			continue
		}
		if scope == "account" && role == "short" {
			if line.Limit == nil {
				// Not the same as a zero limit: this window cannot be read,
				// so dispatch holds. The rest of the snapshot is kept.
				snapshot.Confidence = "medium"
				snapshot.ShortWindowUnavailable = true
				continue
			}
			if *line.Limit == 0 {
				// No session limit (verified Claude Ultra): there is no
				// denominator and no session window. Scheduling uses the
				// weekly window alone; the session is neither exhausted nor
				// held.
				continue
			}
		}
		remaining, err := remainingFraction(line)
		if err != nil {
			return decision.UsageSnapshot{}, fmt.Errorf("line %q: %w", line.Label, err)
		}
		// Tested on the reported number, not the remaining fraction: a tiny
		// nonzero use can round 1-used/limit to exactly 1, and a missing used
		// field defaults to zero there. Neither says the window is untouched.
		if strings.TrimSpace(line.ResetsAt) == "" && role == "short" && scope == "account" && line.Used != nil && *line.Used == 0 {
			// Entirely unused: the provider starts a five hour window's clock
			// on first use, so an untouched window has no reset time yet.
			// That is a known state -- all of it is available -- not a gap,
			// and it must not lower confidence or read as "not available".
			// No reset is invented for it; see ShortWindowNotStarted.
			snapshot.ShortWindowNotStarted = true
			continue
		}
		if strings.TrimSpace(line.ResetsAt) == "" && role == "short" {
			// A short window is optional and OpenUsage can briefly report one
			// without a reset while provider state is refreshing. Preserve the
			// rest of the snapshot rather than inventing a reset or failing
			// over: the weekly is usually fine and is what most of the screen
			// is made of.
			//
			// This covers model-scoped short windows (Codex's Spark) as well as
			// the account one. Guarding only on scope == "account" meant a
			// resetless Spark line rejected the entire Codex snapshot, so the
			// screen showed nothing at all -- the same asymmetry this branch
			// exists to prevent, one scope over.
			snapshot.Confidence = "medium"
			if scope == "account" {
				// Only the account window drives the "not available" row; a
				// missing model pool is simply absent, as it is for a provider
				// that has no such pool.
				snapshot.ShortWindowUnavailable = true
			}
			continue
		}
		if line.Used == nil {
			// An absent used field is not zero use; reading it that way would
			// publish a full allowance from an incomplete response.
			return decision.UsageSnapshot{}, fmt.Errorf("line %q: used is missing", line.Label)
		}
		resetInferred := false
		var reset time.Time
		if strings.TrimSpace(line.ResetsAt) == "" && scope == "model" && role == "weekly" && !accountWeeklyReset.IsZero() {
			reset, resetInferred = accountWeeklyReset, true
			snapshot.Confidence = "medium"
		} else {
			reset, err = parseTime("resetsAt", line.ResetsAt)
			if err != nil {
				return decision.UsageSnapshot{}, fmt.Errorf("line %q: %w", line.Label, err)
			}
		}
		periodSeconds := line.PeriodDurationMS / 1000
		if periodSeconds == 0 {
			if role == "short" {
				periodSeconds = int64(decision.ShortWindowDuration / time.Second)
			} else {
				periodSeconds = int64((7 * 24 * time.Hour) / time.Second)
			}
		}
		allowance := decision.AllowanceWindow{Key: key, SourceLabel: line.Label, Scope: scope, Role: role,
			Remaining: remaining, ResetsAt: reset, PeriodDurationSeconds: periodSeconds, ResetInferred: resetInferred}
		snapshot.Allowances = append(snapshot.Allowances, allowance)
		switch key {
		case "session":
			snapshot.Short = &decision.UsageWindow{Remaining: remaining, ResetsAt: reset}
		case "weekly":
			snapshot.Weekly = decision.UsageWindow{Remaining: remaining, ResetsAt: reset}
			weeklyFound = true
		}
	}
	if snapshot.ShortWindowNotStarted && (snapshot.Short != nil || snapshot.ShortWindowUnavailable) {
		// More than one account short-window line, and they disagree. A timed
		// window is real data and an unknown one is unknown; either beats
		// "untouched", which would draw a full bar over usage that exists.
		snapshot.ShortWindowNotStarted = false
	}
	if !weeklyFound {
		return decision.UsageSnapshot{}, fmt.Errorf(
			"provider %q is missing required weekly usage window",
			provider,
		)
	}
	if err := snapshot.Validate(); err != nil {
		return decision.UsageSnapshot{}, fmt.Errorf("normalize OpenUsage snapshot: %w", err)
	}
	return snapshot, nil
}

func normalizeLabel(label string) (key, scope, role string) {
	switch strings.ToLower(strings.TrimSpace(label)) {
	case "session", "5-hour", "5 hour", "five-hour", "five hour":
		return "session", "account", "short"
	case "weekly", "7-day", "7 day", "seven-day", "seven day":
		return "weekly", "account", "weekly"
	case "fable":
		return "model:fable:weekly", "model", "weekly"
	// Spark is a separate product with its own pair of windows, not Codex's
	// version of Session. OpenAI: GPT-5.3-Codex-Spark "runs on specialized
	// low-latency hardware [so] usage is governed by a separate usage limit",
	// and it stays usable after the main weekly is gone. Putting it in the
	// account short window claimed Codex has a general five hour limit it does
	// not have, and showed a separate budget where people read their main one.
	//
	// Model-scoped like Fable, so the screen names it rather than guessing.
	case "spark":
		return "model:spark:short", "model", "short"
	case "spark weekly":
		return "model:spark:weekly", "model", "weekly"
	default:
		return "", "", ""
	}
}

func remainingFraction(line usageLine) (float64, error) {
	if line.Limit == nil || *line.Limit <= 0 {
		return 0, fmt.Errorf("limit must be greater than zero")
	}
	limit := *line.Limit
	used := 0.0
	if line.Used != nil {
		used = *line.Used
	}
	if used < 0 || used > limit {
		return 0, fmt.Errorf("used must be between zero and limit")
	}
	return 1 - used/limit, nil
}

func parseTime(name, value string) (time.Time, error) {
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse %s: %w", name, err)
	}
	return parsed, nil
}

// bankedResets reads on-demand quota resets from OpenUsage's "Rate Limit
// Resets" text line ("2 available", resetsAt = soonest expiry).
//
// The count arrives as prose, so only a leading integer (or "none") is
// trusted; anything else is reported as absent rather than guessed at, since
// a wrong count would send someone looking for a reset they do not have. An
// unparseable expiry drops only the expiry, not the count.
func bankedResets(line usageLine) (decision.BankedResets, bool) {
	if !strings.EqualFold(strings.TrimSpace(line.Label), "rate limit resets") {
		return decision.BankedResets{}, false
	}
	value := strings.TrimSpace(line.Value)
	fields := strings.Fields(value)
	if len(fields) == 0 {
		return decision.BankedResets{}, false
	}
	var count int
	switch {
	case strings.EqualFold(fields[0], "none"), strings.EqualFold(fields[0], "no"),
		strings.Contains(strings.ToLower(value), "no rate limit resets"):
		count = 0
	default:
		parsed, err := strconv.Atoi(fields[0])
		if err != nil || parsed < 0 {
			return decision.BankedResets{}, false
		}
		count = parsed
	}
	resets := decision.BankedResets{Available: count}
	if expires, err := parseTime("resetsAt", strings.TrimSpace(line.ResetsAt)); err == nil {
		resets.NextExpiresAt = &expires
	}
	return resets, true
}
