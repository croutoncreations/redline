// Package agyusage reads Google Antigravity quota through Google's own `agy`
// CLI (`agy usage --json`) on the machine where it is signed in. Redline
// never handles a Google token and never calls Antigravity's endpoints.
package agyusage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
)

const (
	shortPeriodSeconds  = int64((5 * time.Hour) / time.Second)
	weeklyPeriodSeconds = int64((7 * 24 * time.Hour) / time.Second)
	// fullFraction is how close to 1 a bucket with no reset time must be to
	// count as not started rather than unreadable.
	fullFraction = 0.9999
	// maxFraction is the most a bucket can plausibly report: a whole refill
	// granted on top of an unused allowance. Anything above it is another unit,
	// such as a percentage, and is rejected.
	maxFraction = 2
)

// Report is the part of `agy usage --json` Redline reads. Unknown fields are
// ignored; missing ones are pointers so absence is never read as zero (agy
// once reported 0 for missing data, which was wrong).
type Report struct {
	Status string `json:"status"`
	// The CLI's free-text error is deliberately not decoded: it is never
	// used, and the report is stored beside every snapshot.
	Command struct {
		Name string `json:"name"`
		Data struct {
			Groups []Group `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

type Group struct {
	Name    string   `json:"name"`
	Buckets []Bucket `json:"buckets"`
}

type Bucket struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Window            string   `json:"window"`
	RemainingFraction *float64 `json:"remaining_fraction"`
	RemainingAmount   *float64 `json:"remaining_amount"`
	ResetTime         *string  `json:"reset_time"`
}

// poolPrefixes are the bucket ID prefixes agy uses for each pool. IDs are
// matched first because display names are for people and may be reworded.
var poolPrefixes = map[string]string{
	config.AntigravityPoolGemini:  "gemini-",
	config.AntigravityPoolPartner: "3p-",
}

// poolLabels are the pool names shown on allowance windows.
var poolLabels = map[string]string{
	config.AntigravityPoolGemini:  "Gemini models",
	config.AntigravityPoolPartner: "Claude and GPT models",
}

// ParseReport decodes `agy usage --json` output. Anything before the first
// "{" (a progress line or update notice) is skipped.
func ParseReport(output []byte) (Report, error) {
	start := bytes.IndexByte(output, '{')
	if start < 0 {
		return Report{}, errors.New("agy usage did not return JSON")
	}
	var report Report
	decoder := json.NewDecoder(bytes.NewReader(output[start:]))
	if err := decoder.Decode(&report); err != nil {
		return Report{}, errors.New("agy usage returned malformed JSON")
	}
	if !strings.EqualFold(report.Status, "SUCCESS") {
		if report.Status == "" {
			return Report{}, errors.New("agy usage reported no status")
		}
		return Report{}, fmt.Errorf("agy usage reported status %s", sanitize(report.Status))
	}
	return report, nil
}

// Snapshot turns one pool of a report into a scheduling snapshot. Every
// unexpected shape is an error, which the scheduler treats as UNKNOWN:
// missing or unfamiliar telemetry must never admit work.
func Snapshot(report Report, pool string, observedAt time.Time) (decision.UsageSnapshot, error) {
	group, err := findGroup(report.Command.Data.Groups, pool)
	if err != nil {
		return decision.UsageSnapshot{}, err
	}
	var weekly, short *Bucket
	for index := range group.Buckets {
		bucket := &group.Buckets[index]
		switch strings.ToLower(strings.TrimSpace(bucket.Window)) {
		case "weekly":
			if weekly != nil {
				return decision.UsageSnapshot{}, fmt.Errorf("antigravity %s pool reported two weekly buckets", pool)
			}
			weekly = bucket
		case "5h":
			if short != nil {
				return decision.UsageSnapshot{}, fmt.Errorf("antigravity %s pool reported two 5-hour buckets", pool)
			}
			short = bucket
		default:
			// A limit Redline does not know could be the one that is used
			// up; pacing on the others would ignore it.
			return decision.UsageSnapshot{}, fmt.Errorf("antigravity %s pool reported an unfamiliar %q bucket", pool, sanitize(bucket.Window))
		}
	}
	if weekly == nil {
		return decision.UsageSnapshot{}, fmt.Errorf("antigravity %s pool did not report a weekly bucket", pool)
	}
	label := poolLabels[pool]
	snapshot := decision.UsageSnapshot{
		Provider: config.ProviderAntigravity, ObservedAt: observedAt.UTC(), Confidence: "high",
	}

	weeklyRemaining, err := fraction(*weekly, pool)
	if err != nil {
		return decision.UsageSnapshot{}, err
	}
	weeklyReset, ok, err := resetTime(*weekly)
	if err != nil {
		return decision.UsageSnapshot{}, err
	}
	switch {
	case ok:
		snapshot.Weekly = decision.UsageWindow{Remaining: weeklyRemaining, ResetsAt: weeklyReset, PeriodSeconds: weeklyPeriodSeconds}
		snapshot.Allowances = append(snapshot.Allowances, decision.AllowanceWindow{
			Key: "weekly", SourceLabel: label + " · weekly", Scope: "account", Role: "weekly",
			Remaining: weeklyRemaining, ResetsAt: weeklyReset, PeriodDurationSeconds: weeklyPeriodSeconds,
		})
	case weeklyRemaining >= fullFraction:
		// A full pool with no reset has not started its week: agy starts the
		// clock on first use (seen 2026-12-18, after the partner pool's
		// reset). That is a reading, not a failure, so the account is not
		// left on its last sample. There is still no reset to pace against
		// and none is invented, so the weekly window is recorded as
		// unavailable, which holds dispatch.
		snapshot.WeeklyUnavailable = true
	default:
		// Partly used with no reset is not a shape agy has been seen to
		// report; holding is the only safe answer.
		return decision.UsageSnapshot{}, fmt.Errorf("antigravity %s pool weekly bucket has no reset time", pool)
	}

	if short == nil {
		// Every Antigravity pool has a 5-hour window. Not seeing one is a
		// change in the CLI's output, not an absent limit.
		snapshot.ShortWindowUnavailable = true
	} else {
		shortRemaining, err := fraction(*short, pool)
		if err != nil {
			return decision.UsageSnapshot{}, err
		}
		shortReset, ok, err := resetTime(*short)
		if err != nil {
			return decision.UsageSnapshot{}, err
		}
		switch {
		case ok:
			snapshot.Short = &decision.UsageWindow{Remaining: shortRemaining, ResetsAt: shortReset, PeriodSeconds: shortPeriodSeconds}
			snapshot.Allowances = append(snapshot.Allowances, decision.AllowanceWindow{
				Key: "session", SourceLabel: label + " · 5-hour", Scope: "account", Role: "short",
				Remaining: shortRemaining, ResetsAt: shortReset, PeriodDurationSeconds: shortPeriodSeconds,
			})
		case shortRemaining >= fullFraction:
			// A full window with no reset has not started its clock.
			snapshot.ShortWindowNotStarted = true
		default:
			snapshot.ShortWindowUnavailable = true
		}
	}
	if err := snapshot.Validate(); err != nil {
		return decision.UsageSnapshot{}, fmt.Errorf("normalize antigravity snapshot: %w", err)
	}
	return snapshot, nil
}

func findGroup(groups []Group, pool string) (Group, error) {
	prefix, ok := poolPrefixes[pool]
	if !ok {
		return Group{}, fmt.Errorf("unknown antigravity pool %q", pool)
	}
	var found []Group
	for _, group := range groups {
		for _, bucket := range group.Buckets {
			if strings.HasPrefix(strings.ToLower(bucket.ID), prefix) {
				found = append(found, group)
				break
			}
		}
	}
	if len(found) == 1 {
		return found[0], nil
	}
	if len(found) > 1 {
		return Group{}, fmt.Errorf("antigravity usage reported the %s pool more than once", pool)
	}
	// Fallback on the display name, logged so a rename is noticed.
	for _, group := range groups {
		name := strings.ToLower(group.Name)
		matches := false
		switch pool {
		case config.AntigravityPoolGemini:
			matches = strings.Contains(name, "gemini")
		case config.AntigravityPoolPartner:
			matches = strings.Contains(name, "claude") || strings.Contains(name, "gpt")
		}
		if matches {
			found = append(found, group)
		}
	}
	if len(found) == 1 {
		log.Printf("redline antigravity: no bucket ID starts with %q; matched the %s pool by its name %q", prefix, pool, sanitize(found[0].Name))
		return found[0], nil
	}
	return Group{}, fmt.Errorf("antigravity usage did not report the %s pool", pool)
}

func fraction(bucket Bucket, pool string) (float64, error) {
	if bucket.RemainingFraction == nil {
		if bucket.RemainingAmount != nil {
			// A count with no total cannot be paced; mapped only once a real
			// one has been seen.
			return 0, fmt.Errorf("antigravity %s pool %s bucket reports a count, not a fraction", pool, bucket.Window)
		}
		return 0, fmt.Errorf("antigravity %s pool %s bucket has no remaining fraction", pool, bucket.Window)
	}
	value := *bucket.RemainingFraction
	if math.IsNaN(value) || value < 0 || value > maxFraction {
		return 0, fmt.Errorf("antigravity %s pool %s bucket remaining fraction %g is out of range", pool, bucket.Window, value)
	}
	// Readings failed the range check for 40 minutes while the 2026-12-28 quota
	// reset landed, between 84% and 100% left. More than all of it is all of it;
	// the reported value stays in the payload stored beside the snapshot.
	return min(value, 1), nil
}

func resetTime(bucket Bucket) (time.Time, bool, error) {
	if bucket.ResetTime == nil || strings.TrimSpace(*bucket.ResetTime) == "" {
		return time.Time{}, false, nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(*bucket.ResetTime))
	if err != nil {
		return time.Time{}, false, fmt.Errorf("antigravity %s bucket reset time is not a timestamp", bucket.Window)
	}
	return parsed.UTC(), true, nil
}

// sanitize keeps CLI text short and single-line before it reaches an error,
// a log line or the dashboard.
func sanitize(text string) string {
	text = emailLike.ReplaceAllString(text, "[account]")
	text = strings.Join(strings.Fields(text), " ")
	if len(text) > 160 {
		cut := 157
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = strings.TrimSpace(text[:cut]) + "..."
	}
	return text
}
