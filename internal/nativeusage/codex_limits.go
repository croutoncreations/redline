package nativeusage

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/decision"
)

// The JSON encoder cannot represent years beyond 9999. Reject milliseconds
// accidentally supplied as Unix seconds before storing a reset or expiry.
const maxCodexUnixSecond = 253402300799

// https://developers.openai.com/codex/app-server/ (account/rateLimits/read).
// Decode only the fields used for scheduling. Account IDs, upsells, workspace
// balances and other model pools must not be persisted with usage samples.
type appLimitBucket struct {
	LimitID              string
	Primary, Secondary   *appLimitWindow
	SpendControlReached  bool
	RateLimitReachedType string
}

type appLimitWindow struct {
	UsedPercent        *int
	WindowDurationMins int64
	ResetsAt           int64
}

type appResetCredits struct {
	AvailableCount *int
	Credits        []struct {
		ID, ResetType, Status string
		ExpiresAt             *int64
		GrantedAt             int64
	}
}

func decodeCodexLimits(raw []byte, now time.Time) (decision.UsageSnapshot, []byte, error) {
	var report struct {
		RateLimits            appLimitBucket
		RateLimitsByLimitID   map[string]appLimitBucket
		OrdinaryUsageAllowed  *bool
		RateLimitResetCredits *appResetCredits
	}
	if json.Unmarshal(raw, &report) != nil {
		return decision.UsageSnapshot{}, nil, errCodexProtocol
	}
	b := report.RateLimits
	if report.RateLimitsByLimitID != nil {
		var found bool
		b, found = report.RateLimitsByLimitID["codex"]
		if !found {
			return decision.UsageSnapshot{}, nil, errors.New("Codex app-server reported no Codex allowance")
		}
	}
	if b.LimitID != "" && b.LimitID != "codex" {
		return decision.UsageSnapshot{}, nil, errors.New("unexpected Codex allowance bucket")
	}
	// Normalize into the same minimal shape as the native parser. Durations,
	// not positions, distinguish a weekly-only plan from a dual-window plan.
	var payload codexPayload
	for _, w := range []*appLimitWindow{b.Primary, b.Secondary} {
		if w == nil {
			continue
		}
		// Validate the duration before doing arithmetic. A far-future weekly
		// deadline could otherwise force years of projected scheduler polls.
		if w.WindowDurationMins != 300 && w.WindowDurationMins != 10080 {
			return decision.UsageSnapshot{}, nil, errors.New("unsupported Codex app-server window")
		}
		// Allow one minute for server rounding and clock skew.
		if w.UsedPercent == nil || w.ResetsAt <= now.Unix() || w.ResetsAt > now.Unix()+(w.WindowDurationMins+1)*60 {
			return decision.UsageSnapshot{}, nil, errors.New("Codex app-server returned an expired or unsupported window")
		}
		dest := &payload.RateLimit.Primary
		if w.WindowDurationMins == 10080 {
			dest = &payload.RateLimit.Secondary
		}
		if *dest != nil {
			return decision.UsageSnapshot{}, nil, errors.New("duplicate Codex app-server window")
		}
		used := float64(*w.UsedPercent)
		*dest = &codexWindow{UsedPercent: &used, LimitWindowSeconds: w.WindowDurationMins * 60, ResetAt: float64(w.ResetsAt)}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return decision.UsageSnapshot{}, nil, errCodexProtocol
	}
	s, err := parseCodex(body, now)
	if err != nil {
		return decision.UsageSnapshot{}, nil, err
	}
	// Even an exhausted window can roll forward in dispatch projections.
	// Keep reset details but never infer a return to service from a clock.
	s.SourceStale = report.OrdinaryUsageAllowed == nil || !*report.OrdinaryUsageAllowed || b.SpendControlReached || b.RateLimitReachedType != ""
	s.CodexAppServer = true
	s.ApplyBankedResets(report.RateLimitResetCredits.available(now))
	return s, body, nil
}

// availableCount is authoritative. Details can be absent, empty or capped.
// Never infer a zero count, invent a credit ID or offer an expired grant.
func (r *appResetCredits) available(now time.Time) *decision.BankedResets {
	if r == nil || r.AvailableCount == nil || *r.AvailableCount < 0 {
		return nil
	}
	out := &decision.BankedResets{Available: *r.AvailableCount, ObservedAt: now}
	seen := make(map[string]bool)
	for _, c := range r.Credits {
		if len(out.Details) >= out.Available {
			break
		}
		if c.Status != "available" || c.ResetType != "codexRateLimits" || c.GrantedAt > now.Unix() || strings.TrimSpace(c.ID) == "" || seen[c.ID] {
			continue
		}
		detail := decision.BankedReset{ID: c.ID, ResetsLeft: 1, Clears: []string{"five_hour", "weekly"}}
		if c.ExpiresAt != nil {
			if *c.ExpiresAt <= now.Unix() || *c.ExpiresAt > maxCodexUnixSecond {
				continue
			}
			expiry := time.Unix(*c.ExpiresAt, 0).UTC()
			detail.ExpiresAt = &expiry
			if out.NextExpiresAt == nil || expiry.Before(*out.NextExpiresAt) {
				out.NextExpiresAt = &expiry
			}
		}
		seen[c.ID] = true
		out.Details = append(out.Details, detail)
	}
	return out
}
