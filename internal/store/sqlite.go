package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/croutoncreations/redline/internal/decision"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

var (
	ErrNotFound = errors.New("record not found")
	ErrConflict = errors.New("record conflicts with current state")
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

func (d *DB) migrate(ctx context.Context) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS schema_migrations (
    version INTEGER PRIMARY KEY,
    applied_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
)`); err != nil {
		return fmt.Errorf("create migration table: %w", err)
	}
	var version int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&version); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	if version < 2 {
		if err := migrateSnapshotsV2(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (2)`); err != nil {
			return fmt.Errorf("record snapshot migration: %w", err)
		}
		version = 2
	}
	if version < 3 {
		if err := migrateOperationsV3(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (3)`); err != nil {
			return fmt.Errorf("record operations migration: %w", err)
		}
		version = 3
	}
	if version < 4 {
		if _, err := tx.ExecContext(ctx, `
CREATE TABLE provider_controls (
    provider_account_id TEXT PRIMARY KEY,
    paused INTEGER NOT NULL DEFAULT 0,
    updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
)`); err != nil {
			return fmt.Errorf("create provider controls: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (4)`); err != nil {
			return fmt.Errorf("record provider controls migration: %w", err)
		}
		version = 4
	}
	if version < 5 {
		if _, err := tx.ExecContext(ctx, `
ALTER TABLE execution_profiles ADD COLUMN harness_command TEXT NOT NULL DEFAULT '';
ALTER TABLE execution_profiles ADD COLUMN harness_args_json TEXT NOT NULL DEFAULT '[]';
ALTER TABLE execution_profiles ADD COLUMN require_clean INTEGER NOT NULL DEFAULT 0;
ALTER TABLE execution_profiles ADD COLUMN cleanup_policy TEXT NOT NULL DEFAULT '';
`); err != nil {
			return fmt.Errorf("extend execution profile schema: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (5)`); err != nil {
			return fmt.Errorf("record execution profile migration: %w", err)
		}
		version = 5
	}
	if version < 6 {
		if _, err := tx.ExecContext(ctx, `
ALTER TABLE runs ADD COLUMN workspace_directory TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN workspace_metadata TEXT NOT NULL DEFAULT '{}';
ALTER TABLE runs ADD COLUMN source_revision TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN error_file TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN finalize_state TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN finalize_error TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX idx_runs_one_active_provider
ON runs(provider_account_id) WHERE state IN ('preparing', 'running');
`); err != nil {
			return fmt.Errorf("extend run schema: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (6)`); err != nil {
			return fmt.Errorf("record run migration: %w", err)
		}
		version = 6
	}
	if version < 7 {
		if _, err := tx.ExecContext(ctx, `
CREATE TABLE dispatch_attempts (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    provider_account_id TEXT NOT NULL,
    trigger TEXT NOT NULL,
    outcome TEXT NOT NULL CHECK(outcome IN ('admitted', 'wait', 'no_task', 'error')),
    decision TEXT NOT NULL DEFAULT '',
    mode TEXT NOT NULL DEFAULT '',
    reason TEXT NOT NULL DEFAULT '',
    selected_task_id TEXT REFERENCES tasks(id),
    run_id TEXT REFERENCES runs(id),
    error TEXT NOT NULL DEFAULT '',
    started_at TEXT NOT NULL,
    completed_at TEXT NOT NULL
);
CREATE INDEX idx_dispatch_attempts_provider_completed
ON dispatch_attempts(provider_account_id, completed_at DESC, id DESC);
`); err != nil {
			return fmt.Errorf("create dispatch attempt schema: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (7)`); err != nil {
			return fmt.Errorf("record dispatch attempt migration: %w", err)
		}
		version = 7
	}
	if version < 8 {
		if _, err := tx.ExecContext(ctx, `
CREATE TABLE notification_deliveries (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    event_type TEXT NOT NULL,
    status TEXT NOT NULL CHECK(status IN ('pending', 'delivered', 'failed')),
    payload_json BLOB NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    last_error TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX idx_notification_deliveries_updated
ON notification_deliveries(updated_at DESC, id DESC);
`); err != nil {
			return fmt.Errorf("create notification delivery schema: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (8)`); err != nil {
			return fmt.Errorf("record notification delivery migration: %w", err)
		}
		version = 8
	}
	if version < 9 {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE execution_profiles ADD COLUMN workspace_args_json TEXT NOT NULL DEFAULT '[]'`); err != nil {
			return fmt.Errorf("extend workspace profile schema: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (9)`); err != nil {
			return fmt.Errorf("record workspace profile migration: %w", err)
		}
		version = 9
	}
	if version < 10 {
		if _, err := tx.ExecContext(ctx, `
CREATE TABLE run_events (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id TEXT NOT NULL REFERENCES runs(id),
    event_type TEXT NOT NULL,
    occurred_at TEXT NOT NULL,
    payload_json BLOB NOT NULL DEFAULT '{}'
);
CREATE INDEX idx_run_events_run_id ON run_events(run_id, id);
`); err != nil {
			return fmt.Errorf("create run event schema: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (10)`); err != nil {
			return fmt.Errorf("record run event migration: %w", err)
		}
		version = 10
	}
	if version < 11 {
		if _, err := tx.ExecContext(ctx, `
CREATE TABLE token_observations (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    provider TEXT NOT NULL,
    source TEXT NOT NULL,
    source_id TEXT NOT NULL,
    observed_at TEXT NOT NULL,
    model TEXT NOT NULL DEFAULT '',
    input_tokens INTEGER NOT NULL DEFAULT 0 CHECK(input_tokens >= 0),
    output_tokens INTEGER NOT NULL DEFAULT 0 CHECK(output_tokens >= 0),
    cache_read_tokens INTEGER NOT NULL DEFAULT 0 CHECK(cache_read_tokens >= 0),
    cache_creation_tokens INTEGER NOT NULL DEFAULT 0 CHECK(cache_creation_tokens >= 0),
    confidence TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(provider, source, source_id)
);
CREATE INDEX idx_token_observations_provider_observed
ON token_observations(provider, observed_at, id);`); err != nil {
			return fmt.Errorf("create token observation schema: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (11)`); err != nil {
			return fmt.Errorf("record token observation migration: %w", err)
		}
		version = 11
	}
	if version < 12 {
		if _, err := tx.ExecContext(ctx, `
CREATE TABLE usage_allowance_windows (
    snapshot_id INTEGER NOT NULL REFERENCES usage_snapshots(id) ON DELETE CASCADE,
    pool_key TEXT NOT NULL,
    source_label TEXT NOT NULL,
    scope TEXT NOT NULL CHECK(scope IN ('account', 'model')),
    role TEXT NOT NULL CHECK(role IN ('short', 'weekly')),
    remaining REAL NOT NULL CHECK(remaining >= 0 AND remaining <= 1),
    resets_at TEXT NOT NULL,
    period_duration_s INTEGER NOT NULL CHECK(period_duration_s > 0),
    PRIMARY KEY(snapshot_id, pool_key)
);
CREATE INDEX idx_allowance_windows_pool_reset
ON usage_allowance_windows(pool_key, resets_at);
`); err != nil {
			return fmt.Errorf("create allowance pool schema: %w", err)
		}
		hasSnapshots, err := tableExists(ctx, tx, "usage_snapshots")
		if err != nil {
			return err
		}
		if hasSnapshots {
			if _, err := tx.ExecContext(ctx, `
INSERT INTO usage_allowance_windows (
    snapshot_id, pool_key, source_label, scope, role, remaining, resets_at, period_duration_s
)
SELECT id, 'session', 'Session', 'account', 'short', short_remaining, short_resets_at, 18000
FROM usage_snapshots WHERE short_remaining IS NOT NULL AND short_resets_at IS NOT NULL;
INSERT INTO usage_allowance_windows (
    snapshot_id, pool_key, source_label, scope, role, remaining, resets_at, period_duration_s
)
SELECT id, 'weekly', 'Weekly', 'account', 'weekly', weekly_remaining, weekly_resets_at, 604800
FROM usage_snapshots;
`); err != nil {
				return fmt.Errorf("backfill allowance pools: %w", err)
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (12)`); err != nil {
			return fmt.Errorf("record allowance pool migration: %w", err)
		}
		version = 12
	}
	if version < 13 {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE execution_profiles ADD COLUMN budget_model_group TEXT NOT NULL DEFAULT ''`); err != nil {
			return fmt.Errorf("extend execution profile model routing: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (13)`); err != nil {
			return fmt.Errorf("record execution profile model routing migration: %w", err)
		}
		version = 13
	}
	if version < 14 {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE tasks ADD COLUMN dispatch_tier TEXT NOT NULL DEFAULT 'behind' CHECK(dispatch_tier IN ('behind', 'well_behind', 'expiring'))`); err != nil {
			return fmt.Errorf("extend task dispatch policy: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (14)`); err != nil {
			return fmt.Errorf("record task dispatch policy migration: %w", err)
		}
		version = 14
	}
	if version < 15 {
		hasSnapshots, err := tableExists(ctx, tx, "usage_snapshots")
		if err != nil {
			return err
		}
		if hasSnapshots {
			if _, err := tx.ExecContext(ctx, `
DELETE FROM usage_snapshots
WHERE id NOT IN (
    SELECT MAX(id) FROM usage_snapshots GROUP BY provider, observed_at, source
);
CREATE UNIQUE INDEX idx_usage_snapshots_identity
ON usage_snapshots(provider, observed_at, source);`); err != nil {
				return fmt.Errorf("deduplicate usage snapshots: %w", err)
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (15)`); err != nil {
			return fmt.Errorf("record usage snapshot identity migration: %w", err)
		}
		version = 15
	}
	if version < 16 {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE provider_controls ADD COLUMN policy_name TEXT NOT NULL DEFAULT ''`); err != nil {
			return fmt.Errorf("extend provider controls policy selection: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (16)`); err != nil {
			return fmt.Errorf("record provider policy migration: %w", err)
		}
		version = 16
	}
	if version < 17 {
		if _, err := tx.ExecContext(ctx, `
DROP INDEX idx_runs_one_active_provider;
CREATE TABLE run_allowance_pool_claims (
    run_id TEXT NOT NULL REFERENCES runs(id),
    provider_account_id TEXT NOT NULL,
    pool_key TEXT NOT NULL,
    PRIMARY KEY(run_id, pool_key)
);
CREATE INDEX idx_run_pool_claims_provider_pool
ON run_allowance_pool_claims(provider_account_id, pool_key);`); err != nil {
			return fmt.Errorf("add concurrent run pool claims: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (17)`); err != nil {
			return fmt.Errorf("record concurrent run migration: %w", err)
		}
		version = 17
	}
	if version < 18 {
		if _, err := tx.ExecContext(ctx, `
CREATE TABLE runtime_connections (
    id TEXT PRIMARY KEY,
    runtime TEXT NOT NULL,
    transport TEXT NOT NULL,
    url TEXT NOT NULL DEFAULT '',
    credential_source TEXT NOT NULL DEFAULT '',
    credential_ref TEXT NOT NULL DEFAULT '',
    desktop_config_path TEXT NOT NULL DEFAULT '',
    max_concurrent_runs INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL
);
CREATE TABLE agent_contexts (
    id TEXT PRIMARY KEY,
    runtime_connection_id TEXT NOT NULL REFERENCES runtime_connections(id),
    profile TEXT NOT NULL DEFAULT '',
    agent TEXT NOT NULL DEFAULT '',
    project TEXT NOT NULL DEFAULT '',
    working_directory TEXT NOT NULL DEFAULT '',
    session_mode TEXT NOT NULL DEFAULT 'isolated',
    max_concurrent_runs INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL
);
ALTER TABLE execution_profiles ADD COLUMN agent_context_id TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN runtime_connection_id TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN external_run_id TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN external_session_id TEXT NOT NULL DEFAULT '';
`); err != nil {
			return fmt.Errorf("add runtime connection schema: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (18)`); err != nil {
			return fmt.Errorf("record runtime connection migration: %w", err)
		}
		version = 18
	}
	if version < 19 {
		if _, err := tx.ExecContext(ctx, `
ALTER TABLE usage_allowance_windows
ADD COLUMN reset_inferred INTEGER NOT NULL DEFAULT 0;
`); err != nil {
			return fmt.Errorf("extend allowance reset metadata: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (19)`); err != nil {
			return fmt.Errorf("record allowance reset metadata migration: %w", err)
		}
		version = 19
	}
	if version < 20 {
		if _, err := tx.ExecContext(ctx, `
ALTER TABLE provider_controls
ADD COLUMN max_concurrent_runs INTEGER NOT NULL DEFAULT 0;
ALTER TABLE runs
ADD COLUMN agent_context_id TEXT NOT NULL DEFAULT '';
`); err != nil {
			return fmt.Errorf("add configurable concurrency controls: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (20)`); err != nil {
			return fmt.Errorf("record configurable concurrency migration: %w", err)
		}
		version = 20
	}
	if version < 21 {
		if _, err := tx.ExecContext(ctx, `
ALTER TABLE tasks ADD COLUMN runtime_job_id TEXT NOT NULL DEFAULT '';
`); err != nil {
			return fmt.Errorf("add runtime job task target: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (21)`); err != nil {
			return fmt.Errorf("record runtime job task target migration: %w", err)
		}
		version = 21
	}
	if version < 22 {
		if _, err := tx.ExecContext(ctx, `
ALTER TABLE runs ADD COLUMN activity_summary TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN activity_outcome TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN activity_artifacts_json TEXT NOT NULL DEFAULT '[]';
ALTER TABLE runs ADD COLUMN activity_warnings_json TEXT NOT NULL DEFAULT '[]';
ALTER TABLE runs ADD COLUMN actual_provider TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN actual_model TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN activity_read_at TEXT;
UPDATE runs SET activity_read_at = completed_at
WHERE state IN ('completed', 'failed') AND completed_at IS NOT NULL;
CREATE INDEX idx_runs_activity_unread
ON runs(completed_at DESC) WHERE activity_read_at IS NULL AND state IN ('completed', 'failed');
`); err != nil {
			return fmt.Errorf("add durable run activity: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (22)`); err != nil {
			return fmt.Errorf("record durable run activity migration: %w", err)
		}
		version = 22
	}
	if version < 23 {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE dispatch_attempts ADD COLUMN requested_task_id TEXT REFERENCES tasks(id);`); err != nil {
			return fmt.Errorf("add requested task dispatch target: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (23)`); err != nil {
			return fmt.Errorf("record requested task dispatch target migration: %w", err)
		}
		version = 23
	}
	if version < 24 {
		if err := migrateFixedWidthTimestampsV24(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (24)`); err != nil {
			return fmt.Errorf("record fixed-width timestamp migration: %w", err)
		}
	}
	if version < 26 {
		// Version 26 rather than 25: pre-release builds of the mobile branch
		// stamped 24 and 25 for different migrations (banked_resets and
		// short_window_unavailable), so every column is added only when
		// missing and the version sits above both histories. Nullable
		// banked_resets on purpose: "not reported" is not zero.
		if err := addColumnIfMissing(ctx, tx, "usage_snapshots", "banked_resets", "INTEGER"); err != nil {
			return err
		}
		if err := addColumnIfMissing(ctx, tx, "usage_snapshots", "banked_resets_expire_at", "TEXT"); err != nil {
			return err
		}
		// Not nullable: a snapshot either reported the five hour window as
		// unavailable or it did not, and older rows did not.
		if err := addColumnIfMissing(ctx, tx, "usage_snapshots", "short_window_unavailable", "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
		// Those mobile-branch databases skipped main's v24 timestamp rewrite
		// because their MAX(version) was already 24 or 25. The rewrite is
		// idempotent, so rerun it; on a database that did run it, it
		// rewrites nothing.
		if version >= 24 {
			if err := migrateFixedWidthTimestampsV24(ctx, tx); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (26)`); err != nil {
			return fmt.Errorf("record banked resets migration: %w", err)
		}
	}
	if version < 27 {
		if err := addColumnIfMissing(ctx, tx, "runs", "completion_sequence", "INTEGER"); err != nil {
			return fmt.Errorf("add run completion sequence: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `WITH ordered AS MATERIALIZED (
    SELECT id, (SELECT COALESCE(MAX(completion_sequence), 0) FROM runs) +
        ROW_NUMBER() OVER (ORDER BY completed_at, id) AS seq
    FROM runs WHERE completed_at IS NOT NULL AND completion_sequence IS NULL
)
UPDATE runs SET completion_sequence = (SELECT seq FROM ordered WHERE ordered.id = runs.id)
WHERE completed_at IS NOT NULL AND completion_sequence IS NULL;`); err != nil {
			return fmt.Errorf("backfill run completion sequence: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `CREATE UNIQUE INDEX IF NOT EXISTS idx_runs_completion_sequence
ON runs(completion_sequence) WHERE completion_sequence IS NOT NULL;`); err != nil {
			return fmt.Errorf("index run completion sequence: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (27)`); err != nil {
			return fmt.Errorf("record run completion sequence migration: %w", err)
		}
	}
	// short_window_unavailable came with the mobile branch's v25. Main's v26
	// skipped it, so a database main created is past 26 without the column:
	// add it whenever it is missing. Not nullable: a snapshot either reported
	// the five hour window as unavailable or it did not.
	if err := addColumnIfMissing(ctx, tx, "usage_snapshots", "short_window_unavailable", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	// Migrations 28–31 came from the mobile and multi-account branches, which
	// stamped those versions before main's own 32–43. A database created by
	// main is already at 43 and never ran them, so, like 32–43, each body is
	// guarded by the schema itself rather than the recorded version, and the
	// version row is only added when missing.
	//
	// 28: whether a snapshot saw an untouched five hour window. Not nullable,
	// like short_window_unavailable: older rows did not.
	if err := addColumnIfMissing(ctx, tx, "usage_snapshots", "short_window_not_started", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := recordMigration(ctx, tx, 28, "short window not started"); err != nil {
		return err
	}
	// 29: Cursor's subscription pools reset monthly. SQLite cannot alter a
	// CHECK constraint, so the allowance table is rebuilt with the wider role
	// list when it does not already allow monthly; every existing row is
	// copied unchanged. Nothing has a foreign key into this table, so
	// rebuilding it is safe in place. The rebuild copies only rows whose
	// snapshot exists, so it needs usage_snapshots; a legacy database
	// recorded at an early version can lack it
	// (TestOpenMigratesExistingVersionTwoDatabase), and cannot store any
	// snapshot, so skipping the rebuild there loses nothing.
	hasAllowances, err := tableExists(ctx, tx, "usage_allowance_windows")
	if err != nil {
		return err
	}
	hasSnapshots, err := tableExists(ctx, tx, "usage_snapshots")
	if err != nil {
		return err
	}
	if hasAllowances && hasSnapshots {
		var allowancesSQL string
		if err := tx.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'usage_allowance_windows'`).Scan(&allowancesSQL); err != nil {
			return fmt.Errorf("inspect allowance windows: %w", err)
		}
		if !strings.Contains(allowancesSQL, "'monthly'") {
			if err := rebuildAllowanceWindowsV29(ctx, tx); err != nil {
				return err
			}
		}
	}
	if err := recordMigration(ctx, tx, 29, "monthly allowance"); err != nil {
		return err
	}
	// 30: usage is recorded per provider account so two accounts of one
	// provider can never read each other's numbers. Existing rows keep an
	// empty account: AdoptLegacyUsage hands them to the provider's only
	// account at startup, and leaves them unowned when there are several,
	// because nothing recorded which account they came from. Every step is
	// idempotent (columns added when missing, indexes recreated).
	if err := migrateAccountUsageV30(ctx, tx); err != nil {
		return err
	}
	if err := recordMigration(ctx, tx, 30, "account usage"); err != nil {
		return err
	}
	// 31: accounts whose source reports no account-wide weekly limit (Team
	// seats in OpenUsage). The weekly columns stay NOT NULL for every older
	// reader; such rows store the zero window and this flag, and the flag is
	// what says "not reported". Additive only.
	if err := addColumnIfMissing(ctx, tx, "usage_snapshots", "weekly_unavailable", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := recordMigration(ctx, tx, 31, "weekly-unavailable"); err != nil {
		return err
	}
	// Versions 32–34 rather than 28–30: unmerged mobile, Grok, and multi-account
	// branches stamped 28–31 for unrelated migrations. Like v26, inspect the schema
	// so either history (including our earlier builds) can be opened safely.
	// Keep the bodies schema-guarded independently of the version stamp.
	if err := addColumnIfMissing(ctx, tx, "usage_snapshots", "banked_reset_details", "TEXT"); err != nil {
		return err
	}
	if version < 32 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (32)`); err != nil {
			return fmt.Errorf("record banked reset details migration: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS banked_reset_notices (
    provider_account_id TEXT NOT NULL,
    reset_id TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    kind TEXT NOT NULL,
    created_at TEXT NOT NULL,
    UNIQUE(provider_account_id, expires_at, kind)
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_banked_reset_notices_deadline
ON banked_reset_notices(provider_account_id, expires_at, kind);`); err != nil {
		return fmt.Errorf("create banked reset notices: %w", err)
	}
	if version < 33 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (33)`); err != nil {
			return fmt.Errorf("record banked reset notices migration: %w", err)
		}
	}
	if err := addColumnIfMissing(ctx, tx, "tasks", "firesale_min_interval_ns", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	var tasksSQL string
	if err := tx.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'tasks'`).Scan(&tasksSQL); err != nil {
		return fmt.Errorf("inspect task tier constraint: %w", err)
	}
	// Inspect the real tier's CHECK, not a leftover temporary column's constraint.
	tierCheck := regexp.MustCompile(`(?i)CHECK\s*\(\s*"?dispatch_tier"?\s+IN\s*\([^)]*\)`).FindString(tasksSQL)
	if !strings.Contains(tierCheck, "'firesale'") {
		if err := addColumnIfMissing(ctx, tx, "tasks", "dispatch_tier_v30", "TEXT NOT NULL DEFAULT 'behind' CHECK(dispatch_tier_v30 IN ('behind', 'well_behind', 'expiring', 'firesale'))"); err != nil {
			return err
		}
		// foreign_keys deliberately stays ON: ALTER ADD/DROP/RENAME COLUMN
		// preserves tasks and incoming references, unlike a table copy.
		if _, err := tx.ExecContext(ctx, `
UPDATE tasks SET dispatch_tier_v30 = dispatch_tier;
ALTER TABLE tasks DROP COLUMN dispatch_tier;
ALTER TABLE tasks RENAME COLUMN dispatch_tier_v30 TO dispatch_tier;
`); err != nil {
			return fmt.Errorf("migrate firesale task policy: %w", err)
		}
	}
	if version < 34 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (34)`); err != nil {
			return fmt.Errorf("record firesale task policy migration: %w", err)
		}
	}
	// As with 32–34, guard the actual schema independently of the stamp so
	// databases from colliding branch histories can safely reopen.
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS banked_reset_redemptions (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    provider_account_id TEXT NOT NULL,
    reset_id TEXT NOT NULL,
    request_id TEXT NOT NULL UNIQUE,
    trigger TEXT NOT NULL CHECK(trigger IN ('manual', 'automatic', 'dry_run')),
    state TEXT NOT NULL CHECK(state IN ('pending', 'done')),
    outcome TEXT NOT NULL DEFAULT '',
    code TEXT NOT NULL DEFAULT '',
    reason TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    completed_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_banked_reset_redemptions_provider
ON banked_reset_redemptions(provider_account_id, id DESC);`); err != nil {
		return fmt.Errorf("create banked reset redemptions: %w", err)
	}
	if version < 35 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (35)`); err != nil {
			return fmt.Errorf("record banked reset redemptions migration: %w", err)
		}
	}
	// Keep retry deadlines independently of telemetry: expired credits can
	// disappear from the next successful usage read.
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS automatic_banked_reset_redemptions (
    provider_account_id TEXT NOT NULL,
    reset_id TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    last_attempt_at TEXT NOT NULL,
    retry_at TEXT NOT NULL,
    outcome TEXT NOT NULL,
    PRIMARY KEY(provider_account_id, reset_id)
)`); err != nil {
		return fmt.Errorf("create automatic banked reset redemptions: %w", err)
	}
	if version < 36 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (36)`); err != nil {
			return fmt.Errorf("record automatic banked reset redemptions migration: %w", err)
		}
	}
	// As with 32–36, inspect the schema even when a colliding branch has
	// already stamped this version. NULL preserves legacy consumption guards.
	if err := addColumnIfMissing(ctx, tx, "banked_reset_redemptions", "resets_left_before", "INTEGER"); err != nil {
		return err
	}
	if version < 37 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (37)`); err != nil {
			return fmt.Errorf("record redemption observed count migration: %w", err)
		}
	}
	// Guard the schema itself as well as the version for branch collisions.
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS reset_announcements (
    announcement_key TEXT NOT NULL,
    kind TEXT NOT NULL,
    first_seen_at TEXT NOT NULL,
    last_seen_at TEXT NOT NULL,
    notified_at TEXT,
    retracted_at TEXT,
    payload_json BLOB NOT NULL,
    PRIMARY KEY (announcement_key, kind)
)`); err != nil {
		return fmt.Errorf("create reset announcements: %w", err)
	}
	if version < 38 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (38)`); err != nil {
			return fmt.Errorf("record reset announcements migration: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS reset_signal_firesales (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    announcement_key TEXT NOT NULL,
    provider_account_id TEXT NOT NULL,
    mode TEXT NOT NULL,
    deadline TEXT NOT NULL,
    started_at TEXT NOT NULL,
    ended_at TEXT,
    end_reason TEXT NOT NULL DEFAULT '',
    announcement_json BLOB NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS reset_signal_firesales_active ON reset_signal_firesales(provider_account_id) WHERE ended_at IS NULL;`); err != nil {
		return fmt.Errorf("create reset signal firesales: %w", err)
	}
	if version < 39 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (39)`); err != nil {
			return fmt.Errorf("record reset signal firesales migration: %w", err)
		}
	}
	// Repair stamped schemas too: version alone does not prove columns exist.
	for _, column := range []struct{ name, definition string }{
		{"baseline_weekly_remaining", "REAL"},
		{"baseline_weekly_resets_at", "TEXT"},
		{"baseline_observed_at", "TEXT"},
	} {
		if err := addColumnIfMissing(ctx, tx, "reset_signal_firesales", column.name, column.definition); err != nil {
			return err
		}
	}
	if version < 40 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (40)`); err != nil {
			return fmt.Errorf("record reset signal firesale baseline migration: %w", err)
		}
	}
	// Migration 41. Repair by table existence, not version alone.
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS device_sessions (
    id TEXT PRIMARY KEY,
    token_hash TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    kind TEXT NOT NULL CHECK(kind IN ('browser', 'mobile')),
    created_at TEXT NOT NULL,
    last_used_at TEXT NOT NULL,
    revoked_at TEXT,
    issuer TEXT NOT NULL DEFAULT ''
)`); err != nil {
		return fmt.Errorf("create device sessions: %w", err)
	}
	if err := addColumnIfMissing(ctx, tx, "device_sessions", "issuer", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) SELECT 41 WHERE NOT EXISTS (SELECT 1 FROM schema_migrations WHERE version=41)`); err != nil {
		return fmt.Errorf("record device sessions migration: %w", err)
	}
	// Migration 42. Repair even when another branch has already stamped it.
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS push_registrations (
    device_session_id TEXT PRIMARY KEY REFERENCES device_sessions(id),
    platform TEXT NOT NULL CHECK(platform IN ('android','ios')),
    provider TEXT NOT NULL,
    token TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
)`); err != nil {
		return fmt.Errorf("create push registrations: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) SELECT 42 WHERE NOT EXISTS (SELECT 1 FROM schema_migrations WHERE version=42)`); err != nil {
		return fmt.Errorf("record push registrations migration: %w", err)
	}
	// Migration 43 repairs branch collisions by checking the schema itself.
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS manual_firesales (
    id INTEGER PRIMARY KEY,
    provider_account_id TEXT NOT NULL,
    started_at TEXT NOT NULL,
    deadline TEXT NOT NULL,
    started_by TEXT NOT NULL,
    ended_at TEXT,
    end_reason TEXT,
    baseline_weekly_resets_at TEXT
);
CREATE UNIQUE INDEX IF NOT EXISTS manual_firesales_active ON manual_firesales(provider_account_id) WHERE ended_at IS NULL;`); err != nil {
		return fmt.Errorf("create manual firesales: %w", err)
	}
	if err := addColumnIfMissing(ctx, tx, "manual_firesales", "baseline_weekly_resets_at", "TEXT"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) SELECT 43 WHERE NOT EXISTS (SELECT 1 FROM schema_migrations WHERE version=43)`); err != nil {
		return fmt.Errorf("record manual firesales migration: %w", err)
	}
	// Migration 44: an OpenAI API credits account's dollar balance, as JSON.
	// Additive and schema-guarded like 41-43.
	if err := addColumnIfMissing(ctx, tx, "usage_snapshots", "credits", "TEXT"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) SELECT 44 WHERE NOT EXISTS (SELECT 1 FROM schema_migrations WHERE version=44)`); err != nil {
		return fmt.Errorf("record API credits migration: %w", err)
	}
	// Migration 45: a summary of every ended account window (usage_rollovers)
	// with a per-account cursor, and covering indexes for reading an
	// account's weekly history. Derived data, filled on first use.
	if _, err := tx.ExecContext(ctx, rolloverSchema); err != nil {
		return fmt.Errorf("create rollover summary: %w", err)
	}
	if hasAllowances, err = tableExists(ctx, tx, "usage_allowance_windows"); err != nil {
		return err
	}
	if hasSnapshots, err = tableExists(ctx, tx, "usage_snapshots"); err != nil {
		return err
	}
	if hasAllowances && hasSnapshots {
		if _, err := tx.ExecContext(ctx, rolloverIndexes); err != nil {
			return fmt.Errorf("index weekly readings: %w", err)
		}
	}
	if err := recordMigration(ctx, tx, 45, "rollover summary"); err != nil {
		return err
	}
	// Migration 46: rollovers a few seconds before the reset estimate are
	// scheduled, and two transitions seen at the same time are both kept
	// (keyed by the window's end too). Rebuild the derived summary under the
	// new rules, and index observed_at for the oldest-snapshot lookup.
	var applied46 int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = 46`).Scan(&applied46); err != nil {
		return fmt.Errorf("read migration 46: %w", err)
	}
	if applied46 == 0 {
		if _, err := tx.ExecContext(ctx, resetRolloverSummary+rolloverSchema); err != nil {
			return fmt.Errorf("rebuild rollover summary: %w", err)
		}
		if hasSnapshots {
			if _, err := tx.ExecContext(ctx, oldestSnapshotIndex); err != nil {
				return fmt.Errorf("index snapshot times: %w", err)
			}
		}
		if err := recordMigration(ctx, tx, 46, "rollover summary rules"); err != nil {
			return err
		}
	}
	// Migration 47. Version 30 made token-observation reads account-scoped,
	// but retained the old provider-wide UNIQUE identity. INSERT OR IGNORE then
	// silently dropped account B's record when account A had the same source ID.
	// Repair stamped schemas too, since sibling branches may also claim a version.
	if err := migrateTokenObservationIdentityV47(ctx, tx); err != nil {
		return err
	}
	if err := recordMigration(ctx, tx, 47, "account token observation identity"); err != nil {
		return err
	}
	// Migration 48 repairs by column existence, like 41–43.
	for _, column := range []struct{ table, name, definition string }{
		{"execution_profiles", "on_usage_limit_command", "TEXT NOT NULL DEFAULT ''"},
		{"execution_profiles", "retry_after_usage_limit", "INTEGER NOT NULL DEFAULT 0"},
		{"tasks", "retry_not_before", "TEXT"},
		{"tasks", "usage_limit_retries", "INTEGER NOT NULL DEFAULT 0"},
	} {
		if err := addColumnIfMissing(ctx, tx, column.table, column.name, column.definition); err != nil {
			return err
		}
	}
	if err := recordMigration(ctx, tx, 48, "usage limit recovery"); err != nil {
		return err
	}
	// Migration 49: a task whose run stopped at a usage limit waits for the
	// reset and then continues that run. Schema-guarded like 41–43.
	for _, column := range []struct{ name, definition string }{
		{"resume_run_id", "TEXT NOT NULL DEFAULT ''"},
		{"resume_fresh", "TEXT NOT NULL DEFAULT ''"},
	} {
		if err := addColumnIfMissing(ctx, tx, "tasks", column.name, column.definition); err != nil {
			return err
		}
	}
	if err := recordMigration(ctx, tx, 49, "usage-limit resume"); err != nil {
		return err
	}
	if err := ensureStatusIndexes(ctx, tx); err != nil {
		return err
	}
	if err := recordMigration(ctx, tx, 50, "status query indexes"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, primerSchema); err != nil {
		return fmt.Errorf("ensure window primer schema: %w", err)
	}
	if err := recordMigration(ctx, tx, 51, "window primer"); err != nil {
		return err
	}
	// The table is ensured on every start, not only when 52 is unrecorded, so
	// a database another branch already stamped 52 still gets it.
	if _, err := tx.ExecContext(ctx, bankedResetSettingsSchema); err != nil {
		return fmt.Errorf("ensure banked reset settings schema: %w", err)
	}
	// Existing sessions stay unmarked: nothing records how they were opened.
	if err := addColumnIfMissing(ctx, tx, "device_sessions", "local_dashboard", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := recordMigration(ctx, tx, 52, "banked reset settings"); err != nil {
		return err
	}
	// Existing registrations receive every category until the device opts out.
	if err := addColumnIfMissing(ctx, tx, "push_registrations", "muted", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := recordMigration(ctx, tx, 53, "per-device push categories"); err != nil {
		return err
	}
	// Migration 54: grok-bot webhook runtime connections carry a public
	// callback origin, wait timeout, and opaque callback_store JSON.
	// Columns are ensured on every start so a database that previously
	// recorded these fields as 52 or 53 still has them after those versions
	// were assigned to banked reset settings and per-device push categories.
	if err := addColumnIfMissing(ctx, tx, "runtime_connections", "callback_base_url", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := addColumnIfMissing(ctx, tx, "runtime_connections", "timeout_seconds", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := addColumnIfMissing(ctx, tx, "runtime_connections", "callback_store", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := recordMigration(ctx, tx, 54, "grok-bot runtime callback fields"); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration: %w", err)
	}
	return nil
}

func migrateTokenObservationIdentityV47(ctx context.Context, tx *sql.Tx) error {
	exists, err := tableExists(ctx, tx, "token_observations")
	if err != nil || !exists {
		return err
	}
	scoped, err := tokenObservationIdentityScoped(ctx, tx)
	if err != nil {
		return err
	}
	if scoped {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `
CREATE TABLE token_observations_v47 (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    provider TEXT NOT NULL,
    source TEXT NOT NULL,
    source_id TEXT NOT NULL,
    observed_at TEXT NOT NULL,
    model TEXT NOT NULL DEFAULT '',
    input_tokens INTEGER NOT NULL DEFAULT 0 CHECK(input_tokens >= 0),
    output_tokens INTEGER NOT NULL DEFAULT 0 CHECK(output_tokens >= 0),
    cache_read_tokens INTEGER NOT NULL DEFAULT 0 CHECK(cache_read_tokens >= 0),
    cache_creation_tokens INTEGER NOT NULL DEFAULT 0 CHECK(cache_creation_tokens >= 0),
    confidence TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
    provider_account_id TEXT NOT NULL DEFAULT '',
    UNIQUE(provider, source, source_id, provider_account_id)
);
INSERT INTO token_observations_v47 (
    id, provider, source, source_id, observed_at, model, input_tokens, output_tokens,
    cache_read_tokens, cache_creation_tokens, confidence, created_at, provider_account_id
)
SELECT id, provider, source, source_id, observed_at, model, input_tokens, output_tokens,
    cache_read_tokens, cache_creation_tokens, confidence, created_at, provider_account_id
FROM token_observations;
DROP TABLE token_observations;
ALTER TABLE token_observations_v47 RENAME TO token_observations;
CREATE INDEX idx_token_observations_provider_observed
ON token_observations(provider, observed_at, id);
CREATE INDEX idx_token_observations_account_observed
ON token_observations(provider_account_id, provider, observed_at, id);
`); err != nil {
		return fmt.Errorf("scope token observation identity to account: %w", err)
	}
	return nil
}

func tokenObservationIdentityScoped(ctx context.Context, tx *sql.Tx) (bool, error) {
	var tableSQL string
	if err := tx.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'token_observations'`).Scan(&tableSQL); err != nil {
		return false, fmt.Errorf("inspect token observation identity: %w", err)
	}
	identifier := `"?[[:alnum:]_]+"?`
	unique := regexp.MustCompile(`(?i)UNIQUE\s*\(\s*(` + identifier + `(?:\s*,\s*` + identifier + `)*)\s*\)`)
	for _, match := range unique.FindAllStringSubmatch(tableSQL, -1) {
		columns := strings.NewReplacer(`"`, "", " ", "", "\t", "", "\n", "", "\r", "").Replace(match[1])
		if columns == "provider,source,source_id" {
			return false, nil
		}
		if columns == "provider,source,source_id,provider_account_id" {
			return true, nil
		}
	}
	return false, nil
}

func rebuildAllowanceWindowsV29(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `
CREATE TABLE usage_allowance_windows_v29 (
    snapshot_id INTEGER NOT NULL REFERENCES usage_snapshots(id) ON DELETE CASCADE,
    pool_key TEXT NOT NULL,
    source_label TEXT NOT NULL,
    scope TEXT NOT NULL CHECK(scope IN ('account', 'model')),
    role TEXT NOT NULL CHECK(role IN ('short', 'weekly', 'monthly')),
    remaining REAL NOT NULL CHECK(remaining >= 0 AND remaining <= 1),
    resets_at TEXT NOT NULL,
    period_duration_s INTEGER NOT NULL CHECK(period_duration_s > 0),
    reset_inferred INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY(snapshot_id, pool_key)
);
INSERT INTO usage_allowance_windows_v29 (
    snapshot_id, pool_key, source_label, scope, role, remaining, resets_at, period_duration_s, reset_inferred
)
SELECT snapshot_id, pool_key, source_label, scope, role, remaining, resets_at, period_duration_s, reset_inferred
FROM usage_allowance_windows
-- Rows orphaned by a hand-run prune with foreign keys off (the sqlite3
-- shell's default) would fail the new table's foreign key and stop Redline
-- from starting. They belong to no snapshot and nothing can read them.
WHERE snapshot_id IN (SELECT id FROM usage_snapshots);
DROP TABLE usage_allowance_windows;
ALTER TABLE usage_allowance_windows_v29 RENAME TO usage_allowance_windows;
CREATE INDEX idx_allowance_windows_pool_reset
ON usage_allowance_windows(pool_key, resets_at);
`); err != nil {
		return fmt.Errorf("allow monthly allowance windows: %w", err)
	}
	return nil
}

// fixedWidthTimestampColumns lists every TEXT column written through
// formatTime/formatTokenTime, i.e. every column holding an RFC3339 timestamp
// that SQLite orders or range-filters byte-wise.
//
// Deliberately excluded are the columns defaulting to SQLite's
// CURRENT_TIMESTAMP (provider_controls.updated_at, schema_migrations.applied_at,
// usage_snapshots.created_at, token_observations.created_at). Those hold
// "YYYY-MM-DD HH:MM:SS", never RFC3339, and are not used for ordering. Values
// that do not parse as RFC3339 are left untouched anyway, but leaving these
// columns out keeps the intent clear.
var fixedWidthTimestampColumns = []struct{ table, column string }{
	{"agent_contexts", "created_at"},
	{"dispatch_attempts", "started_at"},
	{"dispatch_attempts", "completed_at"},
	{"execution_profiles", "created_at"},
	{"notification_deliveries", "created_at"},
	{"notification_deliveries", "updated_at"},
	{"run_events", "occurred_at"},
	{"runs", "started_at"},
	{"runs", "completed_at"},
	{"runs", "activity_read_at"},
	{"runtime_connections", "created_at"},
	{"scheduler_decisions", "created_at"},
	{"tasks", "last_started_at"},
	{"tasks", "last_completed_at"},
	{"tasks", "created_at"},
	{"tasks", "updated_at"},
	{"token_observations", "observed_at"},
	{"usage_allowance_windows", "resets_at"},
	{"usage_snapshots", "observed_at"},
	{"usage_snapshots", "short_resets_at"},
	{"usage_snapshots", "weekly_resets_at"},
}

// migrateFixedWidthTimestampsV24 rewrites RFC3339 timestamps written by
// earlier versions into the fixed-width storedTimeLayout.
//
// Without this, the formatTime change only helps rows written after the
// upgrade: a legacy "…T18:00:00Z" still sorts after a new
// "…T18:00:00.000000000Z", so ordering stays wrong until existing rows are
// rewritten.
//
// Each value is parsed in Go and re-encoded through formatTime rather than
// rewritten with string surgery in SQL. That handles every RFC3339 form the
// old writers could produce, including numeric offsets: SaveSnapshot used to
// call Format(time.RFC3339Nano) directly, without formatTime's .UTC()
// normalization, so a provider reporting "2026-07-16T20:00:00+05:00" was
// stored with that offset intact. Such a value sorts above any "…Z" value
// (all digits < 'Z'), which would have left a stale snapshot winning
// ORDER BY observed_at DESC even after this migration.
//
// Re-encoding through formatTime also guarantees the migration cannot drift
// from the writer if storedTimeLayout ever changes.
//
// Values that do not parse as RFC3339 (notably SQLite CURRENT_TIMESTAMP,
// "YYYY-MM-DD HH:MM:SS") and NULLs are left exactly as they are.
func migrateFixedWidthTimestampsV24(ctx context.Context, tx *sql.Tx) error {
	for _, target := range fixedWidthTimestampColumns {
		// A database can reach this migration without every table present:
		// one stamped at an early version skips the migrations that would
		// have created them (see TestOpenMigratesExistingVersionTwoDatabase).
		// Nothing to rewrite in that case.
		exists, err := tableExists(ctx, tx, target.table)
		if err != nil {
			return err
		}
		if !exists {
			continue
		}
		if err := rewriteTimestampColumn(ctx, tx, target.table, target.column); err != nil {
			return err
		}
	}
	return nil
}

// rewriteTimestampColumn re-encodes one column's RFC3339 values in place.
//
// Updates are keyed by rowid (every Redline table is a rowid table). Keying by
// the old value instead meant one full scan of an unindexed column per
// distinct timestamp -- quadratic, which hung startup for hours on a database
// with tens of thousands of snapshots and dispatch attempts. Values already in
// the fixed-width layout are filtered out in SQL so a rerun reads almost
// nothing.
func rewriteTimestampColumn(ctx context.Context, tx *sql.Tx, table, column string) error {
	// Already fixed-width UTC ("…T15:04:05.000000000Z": 30 chars, '.' at 20,
	// 'Z' at 30) is skipped here; everything else goes through Go parsing.
	rows, err := tx.QueryContext(ctx, fmt.Sprintf(
		`SELECT rowid, %[2]s FROM %[1]s
		 WHERE %[2]s IS NOT NULL AND %[2]s <> ''
		   AND NOT (length(%[2]s) = 30 AND substr(%[2]s, 20, 1) = '.' AND substr(%[2]s, 30, 1) = 'Z')`, table, column))
	if err != nil {
		return fmt.Errorf("read %s.%s timestamps: %w", table, column, err)
	}
	type storedValue struct {
		rowID int64
		value string
	}
	var stored []storedValue
	for rows.Next() {
		var row storedValue
		if err := rows.Scan(&row.rowID, &row.value); err != nil {
			rows.Close()
			return fmt.Errorf("scan %s.%s timestamp: %w", table, column, err)
		}
		stored = append(stored, row)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("read %s.%s timestamps: %w", table, column, err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("read %s.%s timestamps: %w", table, column, err)
	}

	if len(stored) == 0 {
		return nil
	}
	update, err := tx.PrepareContext(ctx, fmt.Sprintf(`UPDATE %s SET %s = ? WHERE rowid = ?`, table, column))
	if err != nil {
		return fmt.Errorf("prepare %s.%s normalization: %w", table, column, err)
	}
	defer update.Close()
	for _, row := range stored {
		parsed, err := time.Parse(time.RFC3339Nano, row.value)
		if err != nil {
			// Not an RFC3339 timestamp (e.g. a CURRENT_TIMESTAMP default).
			// Leave it alone rather than guessing at its format.
			continue
		}
		normalized := formatTime(parsed)
		if normalized == row.value {
			continue
		}
		_, err = update.ExecContext(ctx, normalized, row.rowID)
		// This upgrade once failed before it could record v24 (or v26 on
		// mobile). A later migration cannot repair a database stuck here.
		var sqliteErr *sqlite.Error
		if table == "usage_snapshots" && column == "observed_at" && errors.As(err, &sqliteErr) && sqliteErr.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE {
			err = resolveSnapshotCollision(ctx, tx, update, row.rowID, normalized, err)
		}
		if err != nil {
			return fmt.Errorf("normalize %s.%s timestamps: %w", table, column, err)
		}
	}
	return nil
}

// Only two shipped identity indexes can collapse different spellings of
// the same instant. Leave other constraint failures to roll back the upgrade.
// Match migration 15 by retaining the highest ID and its allowance windows.
func resolveSnapshotCollision(ctx context.Context, tx *sql.Tx, update *sql.Stmt, id int64, normalized string, conflict error) error {
	// Only a full unique index with ordinary binary key columns guarantees
	// that the equality lookup below identifies the conflicting row.
	// Expression keys have NULL names, which group_concat would skip.
	var identity string
	if err := tx.QueryRowContext(ctx, `
SELECT COALESCE(group_concat(key_name), '') FROM (
 SELECT CASE WHEN cid >= 0 AND coll = 'BINARY' AND "desc" = 0
                  AND name IN ('provider_account_id','provider','observed_at','source')
             THEN name ELSE '?' END AS key_name
 FROM pragma_index_xinfo('idx_usage_snapshots_identity')
 WHERE "key" = 1 AND EXISTS (
  SELECT 1 FROM pragma_index_list('usage_snapshots')
  WHERE name = 'idx_usage_snapshots_identity' AND "unique" = 1 AND partial = 0
 )
 ORDER BY seqno
)`).Scan(&identity); err != nil {
		return err
	}
	query := `SELECT other.id FROM usage_snapshots current JOIN usage_snapshots other
 ON other.provider = current.provider AND other.source = current.source
 WHERE current.id = ? AND other.observed_at = ? AND other.id != current.id`
	switch identity {
	case "provider,observed_at,source":
	case "provider_account_id,provider,observed_at,source":
		query += " AND other.provider_account_id = current.provider_account_id"
	default:
		return conflict
	}
	var other int64
	if err := tx.QueryRowContext(ctx, query, id, normalized).Scan(&other); err != nil {
		return errors.Join(conflict, err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM usage_snapshots WHERE id = ?`, min(id, other)); err != nil {
		return err
	}
	if id < other {
		return nil
	}
	_, err := update.ExecContext(ctx, normalized, id)
	return err
}

func migrateOperationsV3(ctx context.Context, tx *sql.Tx) error {
	const schema = `
CREATE TABLE execution_profiles (
    id TEXT PRIMARY KEY,
    provider_account_id TEXT NOT NULL,
    harness_type TEXT NOT NULL,
    model TEXT NOT NULL DEFAULT '',
    workspace_provider TEXT NOT NULL,
    repository TEXT NOT NULL DEFAULT '',
    base_branch TEXT NOT NULL DEFAULT '',
    prepare_command TEXT NOT NULL DEFAULT '',
    finalize_command TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL
);
CREATE INDEX idx_execution_profiles_provider ON execution_profiles(provider_account_id);

CREATE TABLE tasks (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    prompt TEXT NOT NULL DEFAULT '',
    prompt_file TEXT NOT NULL DEFAULT '',
    priority INTEGER NOT NULL,
    queue_sequence INTEGER NOT NULL,
    execution_profile_id TEXT NOT NULL REFERENCES execution_profiles(id),
    task_type TEXT NOT NULL CHECK(task_type IN ('one_off', 'recurring')),
    min_interval_ns INTEGER NOT NULL DEFAULT 0,
    require_repo_change INTEGER NOT NULL DEFAULT 0,
    enabled INTEGER NOT NULL DEFAULT 1,
    state TEXT NOT NULL CHECK(state IN ('queued', 'running', 'completed', 'failed', 'disabled')),
    last_started_at TEXT,
    last_completed_at TEXT,
    last_successful_source_revision TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX idx_tasks_queue ON tasks(state, enabled, priority DESC, queue_sequence ASC);

CREATE TABLE runs (
    id TEXT PRIMARY KEY,
    task_id TEXT NOT NULL REFERENCES tasks(id),
    provider_account_id TEXT NOT NULL,
    state TEXT NOT NULL,
    started_at TEXT NOT NULL,
    completed_at TEXT,
    exit_code INTEGER,
    output_file TEXT NOT NULL DEFAULT '',
    error TEXT NOT NULL DEFAULT ''
);

CREATE TABLE scheduler_decisions (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    provider_account_id TEXT NOT NULL,
    decision_json BLOB NOT NULL,
    selected_task_id TEXT REFERENCES tasks(id),
    created_at TEXT NOT NULL
);
CREATE INDEX idx_scheduler_decisions_provider_created
ON scheduler_decisions(provider_account_id, created_at DESC, id DESC);`
	if _, err := tx.ExecContext(ctx, schema); err != nil {
		return fmt.Errorf("create operational schema: %w", err)
	}
	return nil
}

func migrateSnapshotsV2(ctx context.Context, tx *sql.Tx) error {
	exists, err := tableExists(ctx, tx, "usage_snapshots")
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
CREATE TABLE usage_snapshots_v2 (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    provider TEXT NOT NULL,
    observed_at TEXT NOT NULL,
    short_remaining REAL,
    short_resets_at TEXT,
    weekly_remaining REAL NOT NULL,
    weekly_resets_at TEXT NOT NULL,
    source TEXT NOT NULL,
    confidence TEXT NOT NULL DEFAULT '',
    raw_payload BLOB,
    created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
)`); err != nil {
		return fmt.Errorf("create snapshot schema: %w", err)
	}
	if exists {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO usage_snapshots_v2 (
    id, provider, observed_at, short_remaining, short_resets_at,
    weekly_remaining, weekly_resets_at, source, confidence, raw_payload, created_at
)
SELECT id, provider, observed_at, short_remaining, short_resets_at,
       weekly_remaining, weekly_resets_at, source, confidence, raw_payload, created_at
FROM usage_snapshots`); err != nil {
			return fmt.Errorf("copy existing snapshots: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DROP TABLE usage_snapshots`); err != nil {
			return fmt.Errorf("replace snapshot schema: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `ALTER TABLE usage_snapshots_v2 RENAME TO usage_snapshots`); err != nil {
		return fmt.Errorf("activate snapshot schema: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
CREATE INDEX idx_usage_snapshots_provider_observed
ON usage_snapshots(provider, observed_at DESC, id DESC)`); err != nil {
		return fmt.Errorf("index snapshot schema: %w", err)
	}
	return nil
}

// recordMigration stamps a schema-guarded migration's version unless it is
// already recorded (by this build or a sibling branch).
func recordMigration(ctx context.Context, tx *sql.Tx, version int, name string) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) SELECT ? WHERE NOT EXISTS (SELECT 1 FROM schema_migrations WHERE version = ?)`, version, version); err != nil {
		return fmt.Errorf("record %s migration: %w", name, err)
	}
	return nil
}

func tableExists(ctx context.Context, tx *sql.Tx, name string) (bool, error) {
	var count int
	if err := tx.QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`,
		name,
	).Scan(&count); err != nil {
		return false, fmt.Errorf("inspect schema: %w", err)
	}
	return count > 0, nil
}

func addColumnIfMissing(ctx context.Context, tx *sql.Tx, table, column, definition string) error {
	hasTable, err := tableExists(ctx, tx, table)
	if err != nil || !hasTable {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return fmt.Errorf("inspect %s columns: %w", table, err)
	}
	found := false
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return fmt.Errorf("scan %s column: %w", table, err)
		}
		found = found || name == column
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("inspect %s columns: %w", table, err)
	}
	if found {
		return nil
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s %s`, table, column, definition)); err != nil {
		return fmt.Errorf("add %s.%s: %w", table, column, err)
	}
	return nil
}

func migrateAccountUsageV30(ctx context.Context, tx *sql.Tx) error {
	hasSnapshots, err := tableExists(ctx, tx, "usage_snapshots")
	if err != nil {
		return err
	}
	if hasSnapshots {
		for _, column := range []struct{ name, definition string }{
			{"provider_account_id", "TEXT NOT NULL DEFAULT ''"},
			{"banked_resets_expiries", "TEXT"},
			{"plan", "TEXT NOT NULL DEFAULT ''"},
			{"source_stale", "INTEGER NOT NULL DEFAULT 0"},
		} {
			if err := addColumnIfMissing(ctx, tx, "usage_snapshots", column.name, column.definition); err != nil {
				return err
			}
		}
		// The identity index gains provider_account_id. Rebuild it only
		// while it lacks the column, so reopening a migrated database
		// leaves the schema untouched.
		var identitySQL sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type = 'index' AND name = 'idx_usage_snapshots_identity'`).Scan(&identitySQL); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("inspect usage snapshot identity index: %w", err)
		}
		if !strings.Contains(identitySQL.String, "provider_account_id") {
			if _, err := tx.ExecContext(ctx, `
DROP INDEX IF EXISTS idx_usage_snapshots_identity;
CREATE UNIQUE INDEX idx_usage_snapshots_identity
ON usage_snapshots(provider_account_id, provider, observed_at, source);`); err != nil {
				return fmt.Errorf("index account usage snapshots: %w", err)
			}
		}
		if _, err := tx.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_usage_snapshots_account_observed
ON usage_snapshots(provider_account_id, provider, observed_at DESC, id DESC);`); err != nil {
			return fmt.Errorf("index account usage snapshots: %w", err)
		}
	}
	hasTokens, err := tableExists(ctx, tx, "token_observations")
	if err != nil {
		return err
	}
	if hasTokens {
		if err := addColumnIfMissing(ctx, tx, "token_observations", "provider_account_id", "TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_token_observations_account_observed
ON token_observations(provider_account_id, provider, observed_at, id)`); err != nil {
			return fmt.Errorf("index account token observations: %w", err)
		}
	}
	return nil
}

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
banked_resets_expiries, plan, source_stale, weekly_unavailable, banked_reset_details, credits
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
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
banked_resets_expiries, plan, source_stale, weekly_unavailable, banked_reset_details, credits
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
