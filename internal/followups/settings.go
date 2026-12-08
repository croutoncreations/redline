package followups

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store"
)

// Push levels for follow-up notifications.
const (
	PushHighAndCritical = "high"
	PushAll             = "all"
	PushOff             = "off"
)

// Settings are the owner's follow-up preferences. Durations are whole days
// in JSON; zero means never expire.
type Settings struct {
	DefaultTarget string `json:"default_target"`
	TTLDays       int    `json:"ttl_days"`
	// TTLDaysBySeverity overrides TTLDays; a missing key uses the default.
	TTLDaysBySeverity map[domain.FollowupSeverity]int `json:"ttl_days_by_severity"`
	Push              string                          `json:"push"`
	RequireReview     bool                            `json:"require_review"`
}

// DefaultSettings: any account with surplus, 30 days, critical and high
// never expire, push for high and critical.
func DefaultSettings() Settings {
	return Settings{
		DefaultTarget: TargetAnySurplus, TTLDays: 30,
		TTLDaysBySeverity: map[domain.FollowupSeverity]int{domain.SeverityCritical: 0, domain.SeverityHigh: 0},
		Push:              PushHighAndCritical,
	}
}

var allowedTTLDays = map[int]bool{0: true, 7: true, 14: true, 30: true, 90: true}

func (s Settings) Validate() error {
	if !allowedTTLDays[s.TTLDays] {
		return fmt.Errorf("ttl_days must be 7, 14, 30, 90 or 0 (never)")
	}
	for severity, days := range s.TTLDaysBySeverity {
		if !severity.Valid() {
			return fmt.Errorf("ttl_days_by_severity: unsupported severity %q", severity)
		}
		if !allowedTTLDays[days] {
			return fmt.Errorf("ttl_days_by_severity must be 7, 14, 30, 90 or 0 (never)")
		}
	}
	switch s.Push {
	case PushHighAndCritical, PushAll, PushOff:
	default:
		return fmt.Errorf("push must be high, all or off")
	}
	if s.DefaultTarget == "" {
		return fmt.Errorf("default_target is required")
	}
	return nil
}

// Policy turns settings (and an optional per-job TTL override, in days) into
// the store's expiry policy.
func (s Settings) Policy(taskTTLDays *int) store.FollowupPolicy {
	day := 24 * time.Hour
	policy := store.FollowupPolicy{TTL: time.Duration(s.TTLDays) * day, TTLBySeverity: map[domain.FollowupSeverity]time.Duration{}}
	for severity, days := range s.TTLDaysBySeverity {
		policy.TTLBySeverity[severity] = time.Duration(days) * day
	}
	if taskTTLDays != nil {
		// A job's own setting replaces the default but not severity overrides
		// that keep important items open.
		policy.TTL = time.Duration(*taskTTLDays) * day
	}
	return policy
}

// ShouldPush reports whether a run's new follow-ups warrant a push.
func (s Settings) ShouldPush(bySeverity map[domain.FollowupSeverity]int) bool {
	switch s.Push {
	case PushOff:
		return false
	case PushAll:
		for _, n := range bySeverity {
			if n > 0 {
				return true
			}
		}
		return false
	}
	return bySeverity[domain.SeverityCritical] > 0 || bySeverity[domain.SeverityHigh] > 0
}

// SettingsStore is where settings live.
type SettingsStore interface {
	FollowupSettings(context.Context) ([]byte, bool, error)
	SaveFollowupSettings(context.Context, []byte, time.Time) error
}

// LoadSettings returns the saved settings over the defaults. A missing or
// unreadable document falls back to the defaults rather than blocking work.
func LoadSettings(ctx context.Context, db SettingsStore) Settings {
	settings := DefaultSettings()
	raw, ok, err := db.FollowupSettings(ctx)
	if err != nil {
		log.Printf("redline follow-up settings: %v; using defaults", err)
		return settings
	}
	if !ok {
		return settings
	}
	// A stored map replaces the default overrides rather than merging into
	// them, so overrides can be cleared; the defaults apply only when the
	// field was never saved.
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) == nil {
		if _, saved := fields["ttl_days_by_severity"]; saved {
			settings.TTLDaysBySeverity = nil
		}
	}
	if err := json.Unmarshal(raw, &settings); err != nil {
		log.Printf("redline follow-up settings are unreadable: %v; using defaults", err)
		return DefaultSettings()
	}
	if settings.TTLDaysBySeverity == nil {
		settings.TTLDaysBySeverity = map[domain.FollowupSeverity]int{}
	}
	if err := settings.Validate(); err != nil {
		log.Printf("redline follow-up settings are invalid: %v; using defaults", err)
		return DefaultSettings()
	}
	return settings
}

// SaveSettings validates and stores settings.
func SaveSettings(ctx context.Context, db SettingsStore, settings Settings, now time.Time) error {
	if err := settings.Validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(settings)
	if err != nil {
		return fmt.Errorf("encode follow-up settings: %w", err)
	}
	return db.SaveFollowupSettings(ctx, raw, now)
}
