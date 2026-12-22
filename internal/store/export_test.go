package store

import "context"

// LatestSchemaVersion is the newest migration Open applies. Bump it with
// each new migration rather than editing every migration test.
const LatestSchemaVersion = 44

// ExplainRunUsageObservations returns the SQLite query plan of the run-usage
// evidence query so tests can pin its index use.
func (d *DB) ExplainRunUsageObservations(ctx context.Context) ([]string, error) {
	return d.explain(ctx, runUsageObservationsQuery, "", "~")
}

// ExplainWeeklyObservations returns the query plan of the weekly-reading query.
func (d *DB) ExplainWeeklyObservations(ctx context.Context) ([]string, error) {
	return d.explain(ctx, weeklyObservationsQuery, int64(0), "account", "provider", "a", "b")
}

func (d *DB) explain(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := d.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			return nil, err
		}
		plan = append(plan, detail)
	}
	return plan, rows.Err()
}

// ExplainNewRolloverReadings returns the query plan of the incremental
// rollover read.
func (d *DB) ExplainNewRolloverReadings(ctx context.Context) ([]string, error) {
	return d.explain(ctx, newReadingsQuery, int64(0), int64(0), int64(0), "account", "provider")
}

// RolloverRowsToScan is how many snapshot rows the next incremental refresh
// of an account would walk.
func (d *DB) RolloverRowsToScan(ctx context.Context, account, provider string) (int, error) {
	var count int
	err := d.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM usage_snapshots
WHERE id > COALESCE((SELECT last_snapshot_id FROM usage_rollover_cursors WHERE provider_account_id = ? AND provider = ?), 0)`,
		account, provider).Scan(&count)
	return count, err
}

// ExplainOldestSnapshotTime returns the query plan of the oldest-snapshot lookup.
func (d *DB) ExplainOldestSnapshotTime(ctx context.Context) ([]string, error) {
	return d.explain(ctx, oldestSnapshotQuery)
}

// ForgetMigration removes a migration's record so the next Open runs it again.
func (d *DB) ForgetMigration(ctx context.Context, version int) error {
	_, err := d.db.ExecContext(ctx, `DELETE FROM schema_migrations WHERE version = ?`, version)
	return err
}
