package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/decision"
)

// WeeklyObservation is the account-window slice of one stored usage
// snapshot: just what rollover metrics need, without allowances or payloads.
type WeeklyObservation struct {
	ObservedAt  time.Time
	Source      string
	Remaining   float64
	ResetsAt    time.Time
	Unavailable bool
	Stale       bool
	// PeriodSeconds is the account window's length: a week for Claude and
	// Codex, the billing month for Cursor and credit grants.
	PeriodSeconds int64
}

const oldestSnapshotQuery = `SELECT MIN(observed_at) FROM usage_snapshots`

// OldestSnapshotTime is when the first usage snapshot was observed, or zero
// when there are none.
func (d *DB) OldestSnapshotTime(ctx context.Context) (time.Time, error) {
	var oldest *string
	if err := d.db.QueryRowContext(ctx, oldestSnapshotQuery).Scan(&oldest); err != nil {
		return time.Time{}, fmt.Errorf("oldest usage snapshot: %w", err)
	}
	if oldest == nil {
		return time.Time{}, nil
	}
	return parseStoredTimeField("stored observation time", *oldest)
}

// weeklyObservationsQuery reads one account's weekly-window readings. The
// account window's period lives on its "weekly" allowance row; rows written
// before allowance windows existed fall back to a week. Both lookups are
// pinned to covering indexes, so the query reads neither table: SQLite would
// otherwise prefer the provider index, which scans every account of that
// provider, and read each full snapshot row for six small columns.
const weeklyObservationsQuery = `SELECT s.observed_at, s.source, s.weekly_remaining, s.weekly_resets_at,
s.weekly_unavailable, s.source_stale, COALESCE(a.period_duration_s, ?)
FROM usage_snapshots s INDEXED BY idx_usage_snapshots_weekly_readings
LEFT JOIN usage_allowance_windows a INDEXED BY idx_allowance_windows_snapshot_period
    ON a.snapshot_id = s.id AND a.pool_key = 'weekly' AND a.scope = 'account'
WHERE s.provider_account_id = ? AND s.provider = ? AND s.observed_at >= ? AND s.observed_at < ?
ORDER BY s.observed_at ASC, s.id ASC`

// ListWeeklyObservations returns one provider account's stored weekly-window
// readings observed in [since, until), oldest first.
func (d *DB) ListWeeklyObservations(
	ctx context.Context, account, provider string, since, until time.Time,
) ([]WeeklyObservation, error) {
	return d.weeklyObservations(ctx, account, provider, since, until, weeklyObservationsQuery)
}

// ListMobileCodexObservations excludes older native samples of unknown origin before computing any totals.
func (d *DB) ListMobileCodexObservations(ctx context.Context, account string, since, until time.Time) ([]WeeklyObservation, error) {
	query := strings.Replace(weeklyObservationsQuery, "ORDER BY", "AND (s.codex_app_server = 1 OR s.source = 'openusage') ORDER BY", 1)
	return d.weeklyObservations(ctx, account, "codex", since, until, query)
}

func (d *DB) weeklyObservations(ctx context.Context, account, provider string, since, until time.Time, query string) ([]WeeklyObservation, error) {
	if strings.TrimSpace(provider) == "" || since.IsZero() || until.IsZero() || !until.After(since) {
		return nil, fmt.Errorf("weekly observation provider and valid time range are required")
	}
	rows, err := d.db.QueryContext(ctx, query,
		decision.WeekSeconds, account, provider, formatTime(since), formatTime(until))
	if err != nil {
		return nil, fmt.Errorf("list weekly observations: %w", err)
	}
	defer rows.Close()
	var result []WeeklyObservation
	for rows.Next() {
		var observation WeeklyObservation
		var observedAt, resetsAt string
		if err := rows.Scan(&observedAt, &observation.Source, &observation.Remaining, &resetsAt,
			&observation.Unavailable, &observation.Stale, &observation.PeriodSeconds); err != nil {
			return nil, fmt.Errorf("scan weekly observation: %w", err)
		}
		if observation.ObservedAt, err = parseStoredTimeField("stored observation time", observedAt); err != nil {
			return nil, err
		}
		if !observation.Unavailable {
			if observation.ResetsAt, err = parseStoredTimeField("stored weekly reset", resetsAt); err != nil {
				return nil, err
			}
		}
		result = append(result, observation)
	}
	return result, rows.Err()
}
