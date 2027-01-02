package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/resetsignal"
)

// ResetAnnouncementRecord is one announced reset, with every kind it was seen
// as folded together.
type ResetAnnouncementRecord struct {
	// Announcement is the completion, or else the latest reading of the promise.
	// A completion keeps the deadline promised earlier, which it no longer states.
	Announcement resetsignal.Announcement
	FirstSeenAt  time.Time
	LastSeenAt   time.Time
	// CompletedAt is when a completion was first seen.
	CompletedAt *time.Time
	// PromisedFirst is set when a completion followed an earlier promise.
	PromisedFirst bool
	// WithdrawnAt is unset again if trackers bring the announcement back.
	WithdrawnAt *time.Time
	// AnsweredAt is when another report said a promised reset had happened.
	AnsweredAt *time.Time
}

// ResetAnnouncementHistory lists announced resets, newest first.
func (d *DB) ResetAnnouncementHistory(ctx context.Context, limit int) ([]ResetAnnouncementRecord, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT kind, first_seen_at, last_seen_at, withdrawn_at, answered_at, payload_json FROM reset_announcements
WHERE announcement_key IN (SELECT announcement_key FROM reset_announcements GROUP BY announcement_key ORDER BY MIN(first_seen_at) DESC LIMIT ?)
ORDER BY announcement_key, withdrawn_at IS NOT NULL, kind=? DESC, last_seen_at DESC, `+rankSQL("kind")+` DESC`, limit, resetsignal.KindCompleted)
	if err != nil {
		return nil, fmt.Errorf("list reset announcements: %w", err)
	}
	defer rows.Close()
	var records []ResetAnnouncementRecord
	for rows.Next() {
		var kind resetsignal.Kind
		var first, last string
		var withdrawn, answered sql.NullString
		var payload []byte
		if err := rows.Scan(&kind, &first, &last, &withdrawn, &answered, &payload); err != nil {
			return nil, err
		}
		var a resetsignal.Announcement
		if err := json.Unmarshal(payload, &a); err != nil {
			return nil, fmt.Errorf("decode reset announcement: %w", err)
		}
		firstSeen, err := parseStoredTime(first)
		if err != nil {
			return nil, err
		}
		lastSeen, err := parseStoredTime(last)
		if err != nil {
			return nil, err
		}
		// Rows still standing come first, so the first row decides the outcome.
		leads := len(records) == 0 || records[len(records)-1].Announcement.Key != a.Key
		if leads {
			records = append(records, ResetAnnouncementRecord{Announcement: a, FirstSeenAt: firstSeen, LastSeenAt: lastSeen})
		}
		r := &records[len(records)-1]
		if firstSeen.Before(r.FirstSeenAt) {
			r.FirstSeenAt = firstSeen
		}
		if lastSeen.After(r.LastSeenAt) {
			r.LastSeenAt = lastSeen
		}
		if kind == resetsignal.KindCompleted {
			if leads || !withdrawn.Valid {
				r.CompletedAt = &firstSeen
			}
		} else if r.CompletedAt != nil {
			r.PromisedFirst = r.PromisedFirst || firstSeen.Before(*r.CompletedAt)
			if r.Announcement.WindowEnd == nil {
				r.Announcement.WindowEnd = a.WindowEnd
			}
		}
		for _, outcome := range []struct {
			raw sql.NullString
			at  **time.Time
		}{{withdrawn, &r.WithdrawnAt}, {answered, &r.AnsweredAt}} {
			if outcome.raw.Valid && (leads || outcome.at != &r.WithdrawnAt) {
				at, err := parseStoredTime(outcome.raw.String)
				if err != nil {
					return nil, err
				}
				*outcome.at = &at
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(records, func(i, j int) bool { return records[i].FirstSeenAt.After(records[j].FirstSeenAt) })
	return records, nil
}

// MarkResetWithdrawn records a withdrawal for the Resets page. It is separate
// from ClaimResetAnnouncementRetraction, so it can never hold back an alert.
func (d *DB) MarkResetWithdrawn(ctx context.Context, key string, now time.Time) error {
	_, err := d.db.ExecContext(ctx, `UPDATE reset_announcements SET withdrawn_at=? WHERE announcement_key=? AND withdrawn_at IS NULL`, formatTime(now), key)
	return err
}

// MarkResetAnswered records that another report, which may name no post of its
// own, said a promised reset happened.
func (d *DB) MarkResetAnswered(ctx context.Context, key string, at time.Time) error {
	_, err := d.db.ExecContext(ctx, `UPDATE reset_announcements SET answered_at=? WHERE announcement_key=? AND answered_at IS NULL`, formatTime(at), key)
	return err
}

// ObservedBankedReset is a banked reset as usage readings last listed it.
type ObservedBankedReset struct {
	Reset      decision.BankedReset
	LastSeenAt time.Time
	// MissingAt is the first later reading from the same source without it.
	MissingAt *time.Time
}

// BankedResetHistory reads the resets an account's readings listed since then,
// keyed by reset ID. appServerOnly keeps to readings phones may see.
//
// Accounts are read every few minutes and each row is wide, so a month is
// sampled hourly and read in full only just before each sample whose list changed.
func (d *DB) BankedResetHistory(ctx context.Context, account, provider string, since time.Time, appServerOnly bool) (map[string]ObservedBankedReset, error) {
	samples, err := d.bankedReadings(ctx, appServerOnly, `id IN (SELECT MAX(id) FROM usage_snapshots
WHERE provider_account_id=? AND provider=? AND observed_at>=? GROUP BY substr(observed_at,1,13), source)`, account, provider, formatTime(since))
	if err != nil {
		return nil, err
	}
	filled, err := d.fillBankedHours(ctx, account, provider, since, appServerOnly, samples)
	if err != nil {
		return nil, err
	}
	samples = append(samples, filled...)
	sort.SliceStable(samples, func(i, j int) bool { return samples[i].at.Before(samples[j].at) })
	history := map[string]*ObservedBankedReset{}
	sources := map[string]string{}
	// Two collectors can list different resets, so compare within a source.
	last := map[string]bankedReading{}
	var details []bankedReading
	for _, sample := range samples {
		previous, seen := last[sample.source]
		last[sample.source] = sample
		if seen && !sample.sameResets(previous) {
			between, err := d.bankedReadings(ctx, appServerOnly, `provider_account_id=? AND provider=? AND source=? AND observed_at>? AND observed_at<?`,
				account, provider, sample.source, formatTime(maxTime(previous.at, sample.at.Add(-2*time.Hour))), formatTime(sample.at))
			if err != nil {
				return nil, err
			}
			details = append(details, between...)
		}
	}
	// Apply everything in time order, or one collector's older reading could
	// replace another's newer one.
	readings := append(samples, details...)
	sort.SliceStable(readings, func(i, j int) bool { return readings[i].at.Before(readings[j].at) })
	for _, reading := range readings {
		reading.addTo(history, sources)
	}
	result := make(map[string]ObservedBankedReset, len(history))
	for id, entry := range history {
		result[id] = *entry
	}
	return result, nil
}

// fillBankedHours finds a usable reading for each hour and source whose last
// one said nothing about resets, or came from a collector this caller may not
// see. Only those hours are read, since each row is wide.
func (d *DB) fillBankedHours(ctx context.Context, account, provider string, since time.Time, appServerOnly bool, samples []bankedReading) ([]bankedReading, error) {
	sampled := make(map[string]bool, len(samples))
	for _, sample := range samples {
		sampled[formatTime(sample.at)[:13]+sample.source] = true
	}
	rows, err := d.db.QueryContext(ctx, `SELECT DISTINCT substr(observed_at,1,13), source FROM usage_snapshots
WHERE provider_account_id=? AND provider=? AND observed_at>=?`, account, provider, formatTime(since))
	if err != nil {
		return nil, fmt.Errorf("list snapshot hours: %w", err)
	}
	defer rows.Close()
	type gap struct{ Hour, Source string }
	var missing []gap
	for rows.Next() {
		var g gap
		if err := rows.Scan(&g.Hour, &g.Source); err != nil {
			return nil, err
		}
		if !sampled[g.Hour+g.Source] {
			missing = append(missing, g)
		}
	}
	if err := rows.Err(); err != nil || len(missing) == 0 {
		return nil, err
	}
	rows.Close()
	gaps, err := json.Marshal(missing)
	if err != nil {
		return nil, err
	}
	usable := `s.banked_resets IS NOT NULL AND (s.banked_reset_details IS NOT NULL OR s.banked_resets=0)`
	if appServerOnly {
		usable += ` AND s.codex_app_server=1`
	}
	// The hour's range, not substr, so the index finds each hour's rows.
	return d.bankedReadings(ctx, appServerOnly, `id IN (SELECT MAX(s.id) FROM json_each(?) AS gap CROSS JOIN usage_snapshots AS s
WHERE s.provider_account_id=? AND s.provider=? AND s.observed_at>=max(?, json_extract(gap.value,'$.Hour'))
AND s.observed_at<json_extract(gap.value,'$.Hour')||';' AND s.source=json_extract(gap.value,'$.Source') AND `+usable+`
GROUP BY gap.key)`, string(gaps), account, provider, formatTime(since))
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// BankedResetSeenNear finds a reset in the readings around a time. History is
// sampled, so a reset granted and spent within an hour may not be in it.
func (d *DB) BankedResetSeenNear(ctx context.Context, account, provider, resetID string, at time.Time, appServerOnly bool) (*ObservedBankedReset, error) {
	readings, err := d.bankedReadings(ctx, appServerOnly, `provider_account_id=? AND provider=? AND observed_at>=? AND observed_at<=?`,
		account, provider, formatTime(at.Add(-2*time.Hour)), formatTime(at.Add(10*time.Minute)))
	if err != nil {
		return nil, err
	}
	for i := len(readings) - 1; i >= 0; i-- {
		for _, reset := range readings[i].resets {
			if reset.ID == resetID {
				return &ObservedBankedReset{Reset: reset, LastSeenAt: readings[i].at, MissingAt: &at}, nil
			}
		}
	}
	return nil, nil
}

// bankedReading is one usage reading that said which resets are held.
type bankedReading struct {
	at     time.Time
	source string
	resets []decision.BankedReset
}

func (d *DB) bankedReadings(ctx context.Context, appServerOnly bool, where string, args ...any) ([]bankedReading, error) {
	query := `SELECT observed_at, source, banked_resets, banked_reset_details FROM usage_snapshots WHERE ` + where + ` AND banked_resets IS NOT NULL`
	if appServerOnly {
		query += ` AND codex_app_server=1`
	}
	rows, err := d.db.QueryContext(ctx, query+` ORDER BY observed_at, id`, args...)
	if err != nil {
		return nil, fmt.Errorf("list banked reset history: %w", err)
	}
	defer rows.Close()
	var readings []bankedReading
	for rows.Next() {
		var observed string
		var count int
		var details sql.NullString
		var reading bankedReading
		if err := rows.Scan(&observed, &reading.source, &count, &details); err != nil {
			return nil, err
		}
		// Without details only a zero count says anything about one reset.
		if !details.Valid && count != 0 {
			continue
		}
		if reading.at, err = parseStoredTime(observed); err != nil {
			return nil, err
		}
		if details.Valid {
			var listed []decision.BankedReset
			if json.Unmarshal([]byte(details.String), &listed) != nil {
				continue // One unreadable old reading must not hide the rest.
			}
			for _, reset := range listed {
				if reset.ID != "" && reset.ResetsLeft > 0 {
					reading.resets = append(reading.resets, reset)
				}
			}
		}
		readings = append(readings, reading)
	}
	return readings, rows.Err()
}

func (r bankedReading) has(id string) bool {
	return slices.ContainsFunc(r.resets, func(reset decision.BankedReset) bool { return reset.ID == id })
}

func (r bankedReading) sameResets(other bankedReading) bool {
	return len(r.resets) == len(other.resets) &&
		!slices.ContainsFunc(r.resets, func(reset decision.BankedReset) bool { return !other.has(reset.ID) })
}

func (r bankedReading) addTo(history map[string]*ObservedBankedReset, sources map[string]string) {
	for _, reset := range r.resets {
		history[reset.ID] = &ObservedBankedReset{Reset: reset, LastSeenAt: r.at}
		sources[reset.ID] = r.source
	}
	for id, entry := range history {
		if entry.MissingAt == nil && sources[id] == r.source && !r.has(id) {
			missing := r.at
			entry.MissingAt = &missing
		}
	}
}
