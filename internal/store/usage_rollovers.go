package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/decision"
)

// usage_rollovers summarises every account window that has ended, so reports
// read a few hundred rows instead of every usage reading. It is derived data:
// RefreshRollovers keeps it current from new readings, and RebuildRollovers
// recomputes an account from scratch (after a fix to detection, or when a
// reading arrived out of order or was later marked stale).
//
// usage_rollover_cursors remembers, per account, the highest snapshot id
// summarised and the last usable reading (the one a new reading pairs with).
// dirty is set when an already-summarised reading changes.
const rolloverSchema = `
CREATE TABLE IF NOT EXISTS usage_rollovers (
    provider_account_id TEXT NOT NULL,
    provider TEXT NOT NULL,
    new_window_observed_at TEXT NOT NULL,
    kind TEXT NOT NULL CHECK(kind IN ('scheduled', 'early')),
    window_ended_at TEXT NOT NULL,
    final_remaining REAL NOT NULL,
    last_observed_at TEXT NOT NULL,
    new_window_resets_at TEXT NOT NULL,
    new_window_remaining REAL NOT NULL,
    period_seconds INTEGER NOT NULL,
    PRIMARY KEY(provider_account_id, provider, new_window_observed_at, window_ended_at)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS usage_rollover_cursors (
    provider_account_id TEXT NOT NULL,
    provider TEXT NOT NULL,
    last_snapshot_id INTEGER NOT NULL,
    last_observed_at TEXT NOT NULL,
    previous_observed_at TEXT,
    previous_remaining REAL,
    previous_resets_at TEXT,
    previous_period_seconds INTEGER,
    dirty INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY(provider_account_id, provider)
) WITHOUT ROWID;`

// resetRolloverSummary empties the summary so it is rebuilt with the
// current detection rules; bump it with a new migration after any change to
// DetectRollovers or the summary's key.
const resetRolloverSummary = `
DROP TABLE IF EXISTS usage_rollovers;
DROP TABLE IF EXISTS usage_rollover_cursors;`

// oldestSnapshotIndex lets MIN(observed_at) read one index entry.
const oldestSnapshotIndex = `CREATE INDEX IF NOT EXISTS idx_usage_snapshots_observed_at ON usage_snapshots(observed_at)`

// rolloverIndexes are created when their tables exist (a legacy database at
// an early version can lack them).
const rolloverIndexes = `
CREATE INDEX IF NOT EXISTS idx_usage_snapshots_weekly_readings
ON usage_snapshots(provider_account_id, provider, observed_at, id,
    source, weekly_remaining, weekly_resets_at, weekly_unavailable, source_stale);
CREATE INDEX IF NOT EXISTS idx_allowance_windows_snapshot_period
ON usage_allowance_windows(snapshot_id, pool_key, scope, period_duration_s);`

// newReadingsQuery reads an account's readings saved in a snapshot id range.
// It walks the rowid range (NOT INDEXED keeps SQLite off the account index,
// which would scan the account's whole history), so its cost is the readings
// every account saved since the last refresh. Cursors advance even for idle
// accounts, so that stays small.
const newReadingsQuery = `SELECT s.id, s.observed_at, s.source, s.weekly_remaining, s.weekly_resets_at,
s.weekly_unavailable, s.source_stale, COALESCE(a.period_duration_s, ?)
FROM usage_snapshots s NOT INDEXED
LEFT JOIN usage_allowance_windows a INDEXED BY idx_allowance_windows_snapshot_period
    ON a.snapshot_id = s.id AND a.pool_key = 'weekly' AND a.scope = 'account'
WHERE s.id > ? AND s.id <= ? AND s.provider_account_id = ? AND s.provider = ?`

type rolloverCursor struct {
	lastSnapshotID int64
	lastObservedAt time.Time
	previous       *WeeklyObservation
	dirty          bool
}

// RefreshRollovers brings an account's stored rollovers up to date and
// returns how many readings it read. An account with no summary yet, or one
// whose summarised readings changed, is rebuilt from all of its readings.
func (d *DB) RefreshRollovers(ctx context.Context, account, provider string) (int, error) {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin rollover refresh: %w", err)
	}
	defer tx.Rollback()
	cursor, found, err := readRolloverCursor(ctx, tx, account, provider)
	if err != nil {
		return 0, err
	}
	var read int
	if !found || cursor.dirty {
		read, err = rebuildRollovers(ctx, tx, account, provider)
	} else {
		read, err = extendRollovers(ctx, tx, account, provider, cursor)
	}
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit rollover refresh: %w", err)
	}
	return read, nil
}

// RebuildRollovers recomputes an account's stored rollovers from every one
// of its readings.
func (d *DB) RebuildRollovers(ctx context.Context, account, provider string) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin rollover rebuild: %w", err)
	}
	defer tx.Rollback()
	if _, err := rebuildRollovers(ctx, tx, account, provider); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit rollover rebuild: %w", err)
	}
	return nil
}

// ListRollovers returns an account's stored rollovers, oldest first. Call
// RefreshRollovers first for an up-to-date list.
func (d *DB) ListRollovers(ctx context.Context, account, provider string) ([]Rollover, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT kind, window_ended_at, final_remaining, last_observed_at,
new_window_observed_at, new_window_resets_at, new_window_remaining, period_seconds
FROM usage_rollovers WHERE provider_account_id = ? AND provider = ?
ORDER BY new_window_observed_at, window_ended_at`, account, provider)
	if err != nil {
		return nil, fmt.Errorf("list rollovers: %w", err)
	}
	defer rows.Close()
	result := []Rollover{}
	for rows.Next() {
		var rollover Rollover
		var ended, last, observed, resets string
		if err := rows.Scan(&rollover.Kind, &ended, &rollover.FinalRemaining, &last, &observed, &resets,
			&rollover.NewWindowRemaining, &rollover.PeriodSeconds); err != nil {
			return nil, fmt.Errorf("scan rollover: %w", err)
		}
		for _, field := range []struct {
			into  *time.Time
			value string
		}{{&rollover.WindowEndedAt, ended}, {&rollover.LastObservedAt, last}, {&rollover.NewWindowObservedAt, observed}, {&rollover.NewWindowResetsAt, resets}} {
			if *field.into, err = parseStoredTimeField("stored rollover time", field.value); err != nil {
				return nil, err
			}
		}
		completeRollover(&rollover)
		result = append(result, rollover)
	}
	return result, rows.Err()
}

// completeRollover fills the fields derived from the stored ones, exactly as
// DetectRollovers sets them.
func completeRollover(rollover *Rollover) {
	rollover.FinalPercent = RoundPercent(rollover.FinalRemaining)
	gap := rollover.WindowEndedAt.Sub(rollover.LastObservedAt)
	if rollover.Kind == RolloverEarly {
		gap = rollover.NewWindowObservedAt.Sub(rollover.LastObservedAt)
	}
	rollover.ObservationGapSeconds = max(int64(gap/time.Second), 0)
}

// markRolloversDirty makes the next refresh rebuild an account, after one of
// its summarised readings changed.
func markRolloversDirty(ctx context.Context, tx *sql.Tx, account, provider string) error {
	if _, err := tx.ExecContext(ctx, `UPDATE usage_rollover_cursors SET dirty = 1
WHERE provider_account_id = ? AND provider = ?`, account, provider); err != nil {
		return fmt.Errorf("mark rollovers for rebuild: %w", err)
	}
	return nil
}

func readRolloverCursor(ctx context.Context, tx *sql.Tx, account, provider string) (rolloverCursor, bool, error) {
	var cursor rolloverCursor
	var lastObserved string
	var previousObserved, previousResets sql.NullString
	var previousRemaining sql.NullFloat64
	var previousPeriod sql.NullInt64
	err := tx.QueryRowContext(ctx, `SELECT last_snapshot_id, last_observed_at, previous_observed_at, previous_remaining,
previous_resets_at, previous_period_seconds, dirty
FROM usage_rollover_cursors WHERE provider_account_id = ? AND provider = ?`, account, provider).Scan(
		&cursor.lastSnapshotID, &lastObserved, &previousObserved, &previousRemaining, &previousResets, &previousPeriod, &cursor.dirty)
	if errors.Is(err, sql.ErrNoRows) {
		return cursor, false, nil
	}
	if err != nil {
		return cursor, false, fmt.Errorf("read rollover cursor: %w", err)
	}
	if cursor.lastObservedAt, err = parseStoredTimeField("rollover cursor time", lastObserved); err != nil {
		return cursor, false, err
	}
	if previousObserved.Valid {
		previous := WeeklyObservation{Remaining: previousRemaining.Float64, PeriodSeconds: previousPeriod.Int64}
		if previous.ObservedAt, err = parseStoredTimeField("rollover cursor reading", previousObserved.String); err != nil {
			return cursor, false, err
		}
		if previous.ResetsAt, err = parseStoredTimeField("rollover cursor reset", previousResets.String); err != nil {
			return cursor, false, err
		}
		cursor.previous = &previous
	}
	return cursor, true, nil
}

// extendRollovers adds the rollovers found in readings saved since the
// cursor. A new reading older than the newest summarised one can change
// which windows rolled over, so it triggers a rebuild instead.
func extendRollovers(ctx context.Context, tx *sql.Tx, account, provider string, cursor rolloverCursor) (int, error) {
	// Read up to the newest snapshot now, and move the cursor there even when
	// none of it is this account's: an idle account must not walk every
	// other account's readings again on each refresh.
	var newest int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM usage_snapshots`).Scan(&newest); err != nil {
		return 0, fmt.Errorf("read newest snapshot id: %w", err)
	}
	if newest <= cursor.lastSnapshotID {
		return 0, nil
	}
	readings, _, err := readingsBetween(ctx, tx, account, provider, cursor.lastSnapshotID, newest)
	if err != nil {
		return 0, err
	}
	if len(readings) == 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE usage_rollover_cursors SET last_snapshot_id = ?
WHERE provider_account_id = ? AND provider = ?`, newest, account, provider); err != nil {
			return 0, fmt.Errorf("advance rollover cursor: %w", err)
		}
		return 0, nil
	}
	lastID := newest
	if readings[0].ObservedAt.Before(cursor.lastObservedAt) {
		return rebuildRollovers(ctx, tx, account, provider)
	}
	sequence := readings
	if cursor.previous != nil {
		sequence = append([]WeeklyObservation{*cursor.previous}, readings...)
	}
	if err := saveRollovers(ctx, tx, account, provider, sequence, lastID); err != nil {
		return 0, err
	}
	return len(readings), nil
}

// rebuildRollovers replaces an account's rollovers with those found in all
// of its readings.
func rebuildRollovers(ctx context.Context, tx *sql.Tx, account, provider string) (int, error) {
	if _, err := tx.ExecContext(ctx, `DELETE FROM usage_rollovers WHERE provider_account_id = ? AND provider = ?`,
		account, provider); err != nil {
		return 0, fmt.Errorf("clear rollovers: %w", err)
	}
	var newest int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM usage_snapshots`).Scan(&newest); err != nil {
		return 0, fmt.Errorf("read newest snapshot id: %w", err)
	}
	readings, _, err := readingsBetween(ctx, tx, account, provider, 0, newest)
	if err != nil {
		return 0, err
	}
	lastID := newest
	if len(readings) == 0 {
		_, err := tx.ExecContext(ctx, `DELETE FROM usage_rollover_cursors WHERE provider_account_id = ? AND provider = ?`, account, provider)
		return 0, err
	}
	return len(readings), saveRollovers(ctx, tx, account, provider, readings, lastID)
}

// readingsBetween lists an account's readings with a snapshot id in
// (afterID, throughID], oldest first, and the highest id read. A first read
// (afterID 0) uses the covering account index; later reads walk the rowid.
func readingsBetween(ctx context.Context, tx *sql.Tx, account, provider string, afterID, throughID int64) ([]WeeklyObservation, int64, error) {
	query, args := newReadingsQuery, []any{decision.WeekSeconds, afterID, throughID, account, provider}
	if afterID == 0 {
		query = strings.Replace(weeklyObservationsQuery, "SELECT ", "SELECT s.id, ", 1)
		args = []any{decision.WeekSeconds, account, provider, formatTime(time.Unix(0, 0)), formatTime(time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC))}
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("read readings for rollovers: %w", err)
	}
	defer rows.Close()
	type reading struct {
		id          int64
		observation WeeklyObservation
	}
	var list []reading
	var lastID int64
	for rows.Next() {
		var item reading
		var observedAt, resetsAt string
		if err := rows.Scan(&item.id, &observedAt, &item.observation.Source, &item.observation.Remaining, &resetsAt,
			&item.observation.Unavailable, &item.observation.Stale, &item.observation.PeriodSeconds); err != nil {
			return nil, 0, fmt.Errorf("scan reading for rollovers: %w", err)
		}
		if item.observation.ObservedAt, err = parseStoredTimeField("stored observation time", observedAt); err != nil {
			return nil, 0, err
		}
		if !item.observation.Unavailable {
			if item.observation.ResetsAt, err = parseStoredTimeField("stored weekly reset", resetsAt); err != nil {
				return nil, 0, err
			}
		}
		lastID = max(lastID, item.id)
		list = append(list, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	sort.SliceStable(list, func(i, j int) bool {
		if !list[i].observation.ObservedAt.Equal(list[j].observation.ObservedAt) {
			return list[i].observation.ObservedAt.Before(list[j].observation.ObservedAt)
		}
		return list[i].id < list[j].id
	})
	readings := make([]WeeklyObservation, len(list))
	for i, item := range list {
		readings[i] = item.observation
	}
	return readings, lastID, nil
}

// saveRollovers stores the rollovers found in a run of readings (the first
// may be the cursor's previous reading) and moves the cursor to its end.
func saveRollovers(ctx context.Context, tx *sql.Tx, account, provider string, readings []WeeklyObservation, lastID int64) error {
	for _, rollover := range DetectRollovers(readings, time.Time{}, time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)) {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO usage_rollovers (
provider_account_id, provider, new_window_observed_at, kind, window_ended_at, final_remaining,
last_observed_at, new_window_resets_at, new_window_remaining, period_seconds
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, account, provider, formatTime(rollover.NewWindowObservedAt), rollover.Kind,
			formatTime(rollover.WindowEndedAt), rollover.FinalRemaining, formatTime(rollover.LastObservedAt),
			formatTime(rollover.NewWindowResetsAt), rollover.NewWindowRemaining, rollover.PeriodSeconds); err != nil {
			return fmt.Errorf("save rollover: %w", err)
		}
	}
	// The cursor pairs the next reading with the last usable one, as
	// DetectRollovers would.
	var previous *WeeklyObservation
	for index := len(readings) - 1; index >= 0; index-- {
		if usableForRollover(readings[index]) {
			previous = &readings[index]
			break
		}
	}
	var previousObserved, previousResets, previousRemaining, previousPeriod any
	if previous != nil {
		previousObserved, previousResets = formatTime(previous.ObservedAt), formatTime(previous.ResetsAt)
		previousRemaining, previousPeriod = previous.Remaining, previous.PeriodSeconds
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO usage_rollover_cursors (
provider_account_id, provider, last_snapshot_id, last_observed_at, previous_observed_at, previous_remaining,
previous_resets_at, previous_period_seconds, dirty
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0)
ON CONFLICT(provider_account_id, provider) DO UPDATE SET
    last_snapshot_id = excluded.last_snapshot_id, last_observed_at = excluded.last_observed_at,
    previous_observed_at = excluded.previous_observed_at, previous_remaining = excluded.previous_remaining,
    previous_resets_at = excluded.previous_resets_at, previous_period_seconds = excluded.previous_period_seconds,
    dirty = 0`, account, provider, lastID, formatTime(readings[len(readings)-1].ObservedAt),
		previousObserved, previousRemaining, previousResets, previousPeriod); err != nil {
		return fmt.Errorf("save rollover cursor: %w", err)
	}
	return nil
}
