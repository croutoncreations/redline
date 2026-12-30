package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync/atomic"

	"github.com/croutoncreations/redline/internal/decision"
)

var (
	ErrNotFound = errors.New("record not found")
	ErrConflict = errors.New("record conflicts with current state")
	// ErrInvalid matches errors made by Invalid.
	ErrInvalid = errors.New("invalid input")
)

type DB struct {
	db               *sql.DB
	snapshotRevision atomic.Uint64
}

// SnapshotRevision changes after this store commits usage history changes.
// Display caches can invalidate without querying or scanning the history.
func (d *DB) SnapshotRevision() uint64 { return d.snapshotRevision.Load() }

func Open(path string) (*DB, error) {
	if path == "" {
		return nil, fmt.Errorf("database path is required")
	}
	// The database holds task prompts, operator-authored prepare/finalize
	// shell commands, and runtime credential references. Created under the
	// process umask it is commonly 0644, letting any other local account read
	// it straight off disk and bypass the HTTP bearer-token boundary. Restrict
	// it before SQLite writes anything, matching how the API token file is
	// already protected.
	if err := restrictToOwner(path); err != nil {
		return nil, err
	}
	database, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open SQLite database: %w", err)
	}
	database.SetMaxOpenConns(1)
	if _, err := database.Exec(`PRAGMA foreign_keys = ON; PRAGMA journal_mode = WAL; PRAGMA busy_timeout = 5000;`); err != nil {
		database.Close()
		return nil, fmt.Errorf("configure SQLite database: %w", err)
	}
	// WAL mode creates -wal and -shm sidecars holding uncommitted page data,
	// which is just as sensitive as the main file. They are created by SQLite
	// above, so they are tightened here rather than up front.
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := restrictToOwner(path + suffix); err != nil {
			database.Close()
			return nil, err
		}
	}
	store := &DB{db: database}
	if err := store.migrate(context.Background()); err != nil {
		database.Close()
		return nil, err
	}
	// Older desktops retained push tokens when revoking a session. Prune
	// those records on open, including after a downgrade and re-upgrade.
	if _, err := database.Exec(`DELETE FROM push_registrations WHERE device_session_id IN
		(SELECT id FROM device_sessions WHERE revoked_at IS NOT NULL)`); err != nil {
		database.Close()
		return nil, fmt.Errorf("prune revoked push registrations: %w", err)
	}
	return store, nil
}

func (d *DB) Close() error { return d.db.Close() }

// AdoptLegacyUsage assigns usage recorded before accounts existed to the
// provider's only account. It must be called with the full set of configured
// accounts: a provider with several accounts adopts nothing, because those
// rows cannot be attributed, and showing them on one account would be a
// guess. It is idempotent and safe to run at every start.
func (d *DB) AdoptLegacyUsage(ctx context.Context, accountsByProvider map[string][]string) (int64, error) {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin legacy usage adoption: %w", err)
	}
	defer tx.Rollback()
	var adopted int64
	for provider, accounts := range accountsByProvider {
		if len(accounts) != 1 || strings.TrimSpace(accounts[0]) == "" {
			continue
		}
		for _, table := range []string{"usage_snapshots", "token_observations"} {
			// A row the account already recorded with the same identity wins;
			// the unowned duplicate is left behind rather than colliding.
			result, err := tx.ExecContext(ctx, `UPDATE OR IGNORE `+table+` SET provider_account_id = ?
WHERE provider_account_id = '' AND provider = ?`, accounts[0], strings.ToLower(provider))
			if err != nil {
				return 0, fmt.Errorf("adopt legacy %s: %w", table, err)
			}
			count, _ := result.RowsAffected()
			adopted += count
			// Adopted readings keep their old snapshot ids, below the
			// account's rollover cursor: rebuild its summary next time.
			if table == "usage_snapshots" && count > 0 {
				if err := markRolloversDirty(ctx, tx, accounts[0], strings.ToLower(provider)); err != nil {
					return 0, err
				}
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit legacy usage adoption: %w", err)
	}
	if adopted > 0 {
		d.snapshotRevision.Add(1)
	}
	return adopted, nil
}

// bankedResetColumns converts a snapshot's optional reset report for storage.
func bankedResetColumns(s decision.UsageSnapshot) (count, expires, expiries any) {
	if s.BankedResets != nil {
		count = *s.BankedResets
	}
	if s.BankedResetsExpireAt != nil {
		expires = formatTime(*s.BankedResetsExpireAt)
	}
	if len(s.BankedResetsExpiries) > 0 {
		formatted := make([]string, len(s.BankedResetsExpiries))
		for i, expiry := range s.BankedResetsExpiries {
			formatted[i] = formatTime(expiry)
		}
		expiries = strings.Join(formatted, ",")
	}
	return count, expires, expiries
}

// scanBankedResetExpiries restores the per-reset deadline list.
func scanBankedResetExpiries(s *decision.UsageSnapshot, expiries sql.NullString) error {
	if !expiries.Valid || strings.TrimSpace(expiries.String) == "" {
		return nil
	}
	for _, value := range strings.Split(expiries.String, ",") {
		parsed, err := parseStoredTimeField("stored banked reset expiry list", value)
		if err != nil {
			return err
		}
		s.BankedResetsExpiries = append(s.BankedResetsExpiries, parsed)
	}
	return nil
}

// scanBankedResets restores the optional reset report, keeping zero distinct
// from absent.
func scanBankedResets(s *decision.UsageSnapshot, count sql.NullInt64, expires, details sql.NullString) error {
	if details.Valid {
		if err := json.Unmarshal([]byte(details.String), &s.BankedResetDetails); err != nil {
			s.BankedResetDetails = nil
			log.Printf("decode stored banked reset details: %v", err)
		}
	}
	if count.Valid {
		value := int(count.Int64)
		s.BankedResets = &value
	}
	if expires.Valid && expires.String != "" {
		parsed, err := parseStoredTimeField("stored banked reset expiry", expires.String)
		if err != nil {
			return err
		}
		s.BankedResetsExpireAt = &parsed
	}
	return nil
}

func (d *DB) SaveSnapshot(ctx context.Context, s decision.UsageSnapshot, raw []byte) error {
	if err := s.Validate(); err != nil {
		return fmt.Errorf("validate snapshot: %w", err)
	}
	var shortRemaining any
	var shortReset any
	if s.Short != nil {
		shortRemaining = s.Short.Remaining
		shortReset = formatTime(s.Short.ResetsAt)
	}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin snapshot save: %w", err)
	}
	defer tx.Rollback()
	bankedResets, bankedResetsExpireAt, bankedResetsExpiries := bankedResetColumns(s)
	var credits any
	if s.Credits != nil {
		encoded, err := json.Marshal(s.Credits)
		if err != nil {
			return fmt.Errorf("encode credits: %w", err)
		}
		credits = string(encoded)
	}
	var bankedResetDetails any
	if len(s.BankedResetDetails) > 0 {
		encoded, err := json.Marshal(s.BankedResetDetails)
		if err != nil {
			return fmt.Errorf("encode banked reset details: %w", err)
		}
		bankedResetDetails = string(encoded)
	}
	const query = `INSERT OR IGNORE INTO usage_snapshots (
provider_account_id, provider, observed_at, short_remaining, short_resets_at,
weekly_remaining, weekly_resets_at, source, confidence, raw_payload,
banked_resets, banked_resets_expire_at, short_window_unavailable, short_window_not_started,
banked_resets_expiries, plan, source_stale, weekly_unavailable, banked_reset_details, credits, codex_app_server
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	result, err := tx.ExecContext(
		ctx,
		query,
		s.Account,
		s.Provider,
		formatTime(s.ObservedAt),
		shortRemaining,
		shortReset,
		s.Weekly.Remaining,
		formatTime(s.Weekly.ResetsAt),
		s.Source,
		s.Confidence,
		raw,
		bankedResets,
		bankedResetsExpireAt,
		s.ShortWindowUnavailable,
		s.ShortWindowNotStarted,
		bankedResetsExpiries,
		s.Plan,
		s.SourceStale,
		s.WeeklyUnavailable,
		bankedResetDetails,
		credits,
		s.CodexAppServer,
	)
	if err != nil {
		return fmt.Errorf("save usage snapshot: %w", err)
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count saved usage snapshot: %w", err)
	}
	if inserted == 0 {
		var staleChanged bool
		// The same observation saved again can only learn that its report
		// has since expired (a fixed fetchedAt outlives its expiresAt), so
		// that one fact is carried onto the stored row; nothing else changes.
		if s.SourceStale {
			marked, err := tx.ExecContext(ctx, `UPDATE usage_snapshots SET source_stale = 1
WHERE provider_account_id = ? AND provider = ? AND observed_at = ? AND source = ? AND source_stale = 0`,
				s.Account, s.Provider, formatTime(s.ObservedAt), s.Source)
			if err != nil {
				return fmt.Errorf("mark duplicate usage snapshot stale: %w", err)
			}
			// A summarised reading no longer counts: rebuild on next refresh.
			// Re-saving one already marked stale changes nothing.
			changed, err := marked.RowsAffected()
			if err != nil {
				return fmt.Errorf("count stale usage snapshots: %w", err)
			}
			staleChanged = changed > 0
			if staleChanged {
				if err := markRolloversDirty(ctx, tx, s.Account, s.Provider); err != nil {
					return err
				}
			}
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit duplicate snapshot save: %w", err)
		}
		if staleChanged {
			d.snapshotRevision.Add(1)
		}
		return nil
	}
	snapshotID, err := result.LastInsertId()
	if err != nil {
		return fmt.Errorf("read saved snapshot id: %w", err)
	}
	for _, allowance := range s.AllAllowances() {
		_, err := tx.ExecContext(ctx, `INSERT INTO usage_allowance_windows (
snapshot_id, pool_key, source_label, scope, role, remaining, resets_at, period_duration_s, reset_inferred
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, snapshotID, allowance.Key, allowance.SourceLabel,
			allowance.Scope, allowance.Role, allowance.Remaining,
			formatTime(allowance.ResetsAt), allowance.PeriodDurationSeconds, allowance.ResetInferred)
		if err != nil {
			return fmt.Errorf("save allowance %q: %w", allowance.Key, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit snapshot save: %w", err)
	}
	d.snapshotRevision.Add(1)
	return nil
}

// LatestSnapshot returns the newest snapshot recorded for one provider
// account. account is the Redline provider ID; provider is its type.
func (d *DB) LatestSnapshot(
	ctx context.Context,
	account, provider string,
) (decision.UsageSnapshot, []byte, error) {
	return d.latestSnapshot(ctx, account, provider, "")
}

func (d *DB) LatestSnapshotFromSource(ctx context.Context, account, provider, source string) (decision.UsageSnapshot, []byte, error) {
	if strings.TrimSpace(source) == "" {
		return d.LatestSnapshot(ctx, account, provider)
	}
	return d.latestSnapshot(ctx, account, provider, source)
}

func (d *DB) latestSnapshot(ctx context.Context, account, provider, source string) (decision.UsageSnapshot, []byte, error) {
	query := `SELECT id, provider_account_id, provider, observed_at, short_remaining, short_resets_at,
weekly_remaining, weekly_resets_at, source, confidence, raw_payload,
banked_resets, banked_resets_expire_at, short_window_unavailable, short_window_not_started,
banked_resets_expiries, plan, source_stale, weekly_unavailable, banked_reset_details, credits, codex_app_server
FROM usage_snapshots WHERE provider_account_id = ? AND provider = ?`
	args := []any{account, provider}
	if source != "" {
		query += ` AND source = ?`
		args = append(args, source)
	}
	query += ` ORDER BY observed_at DESC, id DESC LIMIT 1`
	var s decision.UsageSnapshot
	var snapshotID int64
	var observedAt, weeklyReset string
	var shortRemaining sql.NullFloat64
	var shortReset sql.NullString
	var raw []byte
	var bankedResets sql.NullInt64
	var bankedResetsExpireAt, bankedResetsExpiries, bankedResetDetails, credits sql.NullString
	err := d.db.QueryRowContext(ctx, query, args...).Scan(
		&snapshotID,
		&s.Account,
		&s.Provider,
		&observedAt,
		&shortRemaining,
		&shortReset,
		&s.Weekly.Remaining,
		&weeklyReset,
		&s.Source,
		&s.Confidence,
		&raw,
		&bankedResets,
		&bankedResetsExpireAt,
		&s.ShortWindowUnavailable,
		&s.ShortWindowNotStarted,
		&bankedResetsExpiries,
		&s.Plan,
		&s.SourceStale,
		&s.WeeklyUnavailable,
		&bankedResetDetails,
		&credits,
		&s.CodexAppServer,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return decision.UsageSnapshot{}, nil, fmt.Errorf("%w for provider account %q", ErrNotFound, account)
	}
	if err != nil {
		return decision.UsageSnapshot{}, nil, fmt.Errorf("query latest snapshot: %w", err)
	}
	if s.ObservedAt, err = parseStoredTimeField("stored observation time", observedAt); err != nil {
		return decision.UsageSnapshot{}, nil, err
	}
	if s.Weekly, err = storedWeekly(s.WeeklyUnavailable, s.Weekly.Remaining, weeklyReset); err != nil {
		return decision.UsageSnapshot{}, nil, err
	}
	if shortRemaining.Valid != shortReset.Valid {
		return decision.UsageSnapshot{}, nil, fmt.Errorf("stored short window is incomplete")
	}
	if shortRemaining.Valid {
		parsed, err := parseStoredTimeField("stored short reset", shortReset.String)
		if err != nil {
			return decision.UsageSnapshot{}, nil, err
		}
		s.Short = &decision.UsageWindow{Remaining: shortRemaining.Float64, ResetsAt: parsed}
	}
	dropContradictoryNotStarted(&s)
	if err := scanBankedResets(&s, bankedResets, bankedResetsExpireAt, bankedResetDetails); err != nil {
		return decision.UsageSnapshot{}, nil, err
	}
	if err := scanBankedResetExpiries(&s, bankedResetsExpiries); err != nil {
		return decision.UsageSnapshot{}, nil, err
	}
	if s.Credits, err = scanCredits(credits); err != nil {
		return decision.UsageSnapshot{}, nil, err
	}
	s.Allowances, err = d.loadAllowances(ctx, snapshotID)
	if err != nil {
		return decision.UsageSnapshot{}, nil, err
	}
	restoreAccountPeriod(&s)
	return s, raw, nil
}

// storedWeekly reads the weekly columns. A row whose source reported no
// weekly limit stores the zero window there (the columns are NOT NULL for
// older readers) and loads back as the zero window: never a value.
func storedWeekly(unavailable bool, remaining float64, reset string) (decision.UsageWindow, error) {
	if unavailable {
		return decision.UsageWindow{}, nil
	}
	parsed, err := parseStoredTimeField("stored weekly reset", reset)
	if err != nil {
		return decision.UsageWindow{}, err
	}
	return decision.UsageWindow{Remaining: remaining, ResetsAt: parsed}, nil
}

// restoreAccountPeriod recovers the account window's period from its stored
// allowance row ("weekly" key, written by AllAllowances), so a monthly
// account (Cursor) keeps its period across a reload without a new column.
// Historical rows record the seven-day week, which is also the default.
func restoreAccountPeriod(s *decision.UsageSnapshot) {
	for _, allowance := range s.Allowances {
		// Only a period clearly not a week (Cursor's month) is restored. A
		// weekly row reported a second short would otherwise make the stored
		// snapshot pace differently from the fresh one, which never sets it.
		// A credit grant's period is always its own (a prorated first grant
		// can be days long), so it is restored whatever its length.
		if allowance.Key == "weekly" && allowance.Scope == "account" &&
			(allowance.PeriodDurationSeconds > decision.WeekSeconds+24*60*60 || s.Credits != nil) {
			s.Weekly.PeriodSeconds = allowance.PeriodDurationSeconds
		}
	}
}

// dropContradictoryNotStarted clears a "not started" flag stored beside a
// timed or unavailable short window. SaveSnapshot has refused that since
// UsageSnapshot.Validate forbade it, but rows written before then can still
// carry it, and the decision engine would reject the snapshot and pause
// dispatch until a new sample arrived. The other state is the stronger
// evidence -- real data, or knowing the window is unreadable -- so "not
// started" is the claim that goes.
func dropContradictoryNotStarted(s *decision.UsageSnapshot) {
	if s.ShortWindowNotStarted && (s.Short != nil || s.ShortWindowUnavailable) {
		s.ShortWindowNotStarted = false
	}
}

func (d *DB) loadAllowances(ctx context.Context, snapshotID int64) ([]decision.AllowanceWindow, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT pool_key, source_label, scope, role, remaining,
resets_at, period_duration_s, reset_inferred
FROM usage_allowance_windows WHERE snapshot_id = ? ORDER BY pool_key`, snapshotID)
	if err != nil {
		return nil, fmt.Errorf("list allowance windows: %w", err)
	}
	defer rows.Close()
	allowances := make([]decision.AllowanceWindow, 0)
	for rows.Next() {
		var allowance decision.AllowanceWindow
		var reset string
		if err := rows.Scan(&allowance.Key, &allowance.SourceLabel, &allowance.Scope, &allowance.Role,
			&allowance.Remaining, &reset, &allowance.PeriodDurationSeconds, &allowance.ResetInferred); err != nil {
			return nil, fmt.Errorf("scan allowance window: %w", err)
		}
		allowance.ResetsAt, err = parseStoredTimeField("allowance reset", reset)
		if err != nil {
			return nil, err
		}
		allowances = append(allowances, allowance)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list allowance windows: %w", err)
	}
	return allowances, nil
}

// scanCredits decodes a stored API credits balance; NULL is none.
func scanCredits(stored sql.NullString) (*decision.CreditsBalance, error) {
	if !stored.Valid || stored.String == "" {
		return nil, nil
	}
	var credits decision.CreditsBalance
	if err := json.Unmarshal([]byte(stored.String), &credits); err != nil {
		return nil, fmt.Errorf("decode stored credits: %w", err)
	}
	return &credits, nil
}
