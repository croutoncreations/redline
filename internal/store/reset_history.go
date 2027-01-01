package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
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
ORDER BY announcement_key, kind=? DESC, last_seen_at DESC, `+rankSQL("kind")+` DESC`, limit, resetsignal.KindCompleted)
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
		if len(records) == 0 || records[len(records)-1].Announcement.Key != a.Key {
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
			r.CompletedAt = &firstSeen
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
			if outcome.raw.Valid {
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
func (d *DB) BankedResetHistory(ctx context.Context, account, provider string, since time.Time, appServerOnly bool) (map[string]ObservedBankedReset, error) {
	query := `SELECT observed_at, source, banked_resets, banked_reset_details FROM usage_snapshots
WHERE provider_account_id=? AND provider=? AND observed_at>=? AND banked_resets IS NOT NULL`
	if appServerOnly {
		query += ` AND codex_app_server=1`
	}
	rows, err := d.db.QueryContext(ctx, query+` ORDER BY observed_at, id`, account, provider, formatTime(since))
	if err != nil {
		return nil, fmt.Errorf("list banked reset history: %w", err)
	}
	defer rows.Close()
	type seen struct {
		ObservedBankedReset
		source string
	}
	history := map[string]*seen{}
	previous := ""
	var listed []decision.BankedReset
	for rows.Next() {
		var observed, source string
		var count int
		var details sql.NullString
		if err := rows.Scan(&observed, &source, &count, &details); err != nil {
			return nil, err
		}
		// Without details only a zero count says anything about one reset.
		if !details.Valid && count != 0 {
			continue
		}
		at, err := parseStoredTime(observed)
		if err != nil {
			return nil, err
		}
		if !details.Valid {
			listed, previous = nil, ""
		} else if details.String != previous {
			listed = nil
			if err := json.Unmarshal([]byte(details.String), &listed); err != nil {
				// One unreadable old reading must not hide the rest.
				previous = ""
				continue
			}
			previous = details.String
		}
		present := make(map[string]bool, len(listed))
		for _, reset := range listed {
			if reset.ID == "" || reset.ResetsLeft <= 0 {
				continue
			}
			present[reset.ID] = true
			history[reset.ID] = &seen{ObservedBankedReset{Reset: reset, LastSeenAt: at}, source}
		}
		for id, entry := range history {
			if !present[id] && entry.MissingAt == nil && entry.source == source {
				missing := at
				entry.MissingAt = &missing
			}
		}
	}
	result := make(map[string]ObservedBankedReset, len(history))
	for id, entry := range history {
		result[id] = entry.ObservedBankedReset
	}
	return result, rows.Err()
}
