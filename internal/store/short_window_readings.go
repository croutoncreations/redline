package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// ShortWindowReading is one usable 5-hour window reading: what was left and
// when that window resets.
type ShortWindowReading struct {
	ObservedAt time.Time
	Remaining  float64
	ResetsAt   time.Time
}

// ListShortWindowReadings returns one account's 5-hour window readings in
// [since, until), oldest first. Readings without a 5-hour window, or marked
// stale by their source, are left out.
func (d *DB) ListShortWindowReadings(ctx context.Context, account, provider string, since, until time.Time) ([]ShortWindowReading, error) {
	if account == "" || provider == "" || since.IsZero() || until.IsZero() || !until.After(since) {
		return nil, fmt.Errorf("short window readings need an account, provider and valid time range")
	}
	rows, err := d.db.QueryContext(ctx, `SELECT observed_at, short_remaining, short_resets_at
FROM usage_snapshots
WHERE provider_account_id = ? AND provider = ? AND observed_at >= ? AND observed_at < ?
  AND short_remaining IS NOT NULL AND short_resets_at IS NOT NULL AND source_stale = 0
ORDER BY observed_at, id`, account, provider, formatTime(since), formatTime(until))
	if err != nil {
		return nil, fmt.Errorf("list short window readings: %w", err)
	}
	defer rows.Close()
	readings := make([]ShortWindowReading, 0)
	for rows.Next() {
		var observedAt, resetsAt string
		var remaining sql.NullFloat64
		if err := rows.Scan(&observedAt, &remaining, &resetsAt); err != nil {
			return nil, fmt.Errorf("scan short window reading: %w", err)
		}
		reading := ShortWindowReading{Remaining: remaining.Float64}
		if reading.ObservedAt, err = parseStoredTime(observedAt); err != nil {
			return nil, err
		}
		if reading.ResetsAt, err = parseStoredTime(resetsAt); err != nil {
			return nil, err
		}
		readings = append(readings, reading)
	}
	return readings, rows.Err()
}
