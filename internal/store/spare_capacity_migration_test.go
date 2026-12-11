package store_test

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/croutoncreations/redline/internal/store"
)

// Feature worktrees can open an existing database in either order. A higher
// migration stamp must not hide an absent additive schema from a sibling.
func TestSpareCapacityMigrationsRepairSiblingSchemas(t *testing.T) {
	for _, tc := range []struct {
		name string
		sql  string
	}{
		{"routing-before-inbox-and-digest", `
DROP TABLE followups;
DROP TABLE followup_settings;
DROP TABLE digest_checkpoint;
ALTER TABLE tasks DROP COLUMN followup_ttl;
DELETE FROM schema_migrations WHERE version IN (47,48);`},
		{"inbox-and-digest-before-routing", `
DROP TABLE task_account_holds;
DROP TABLE provider_capacity_holds;
ALTER TABLE tasks DROP COLUMN fallback_execution_profile_ids;
ALTER TABLE tasks DROP COLUMN continuation_json;
ALTER TABLE runs DROP COLUMN execution_profile_id;
ALTER TABLE runs DROP COLUMN resumed_from_run_id;
DELETE FROM schema_migrations WHERE version=50;`},
		{"stamped-routing-with-missing-columns", `
DROP TABLE task_account_holds;
ALTER TABLE tasks DROP COLUMN fallback_execution_profile_ids;
ALTER TABLE tasks DROP COLUMN continuation_json;`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "redline.db")
			db, err := store.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			raw, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := raw.Exec(tc.sql); err != nil {
				raw.Close()
				t.Fatal(err)
			}
			raw.Close()
			db, err = store.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.RunDigest(t.Context()); err != nil {
				t.Fatalf("digest schema: %v", err)
			}
			raw, err = sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()
			for _, query := range []string{
				`SELECT followup_ttl,fallback_execution_profile_ids,continuation_json FROM tasks LIMIT 0`,
				`SELECT execution_profile_id,resumed_from_run_id FROM runs LIMIT 0`,
				`SELECT * FROM followups LIMIT 0`,
				`SELECT * FROM followup_settings LIMIT 0`,
				`SELECT * FROM task_account_holds LIMIT 0`,
				`SELECT * FROM provider_capacity_holds LIMIT 0`,
			} {
				rows, err := raw.Query(query)
				if err != nil {
					t.Fatalf("missing sibling schema (%s): %v", query, err)
				}
				rows.Close()
			}
			var count int
			if err := raw.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version IN (47,48,50)`).Scan(&count); err != nil || count != 3 {
				t.Fatalf("migration records=%d, error=%v", count, err)
			}
		})
	}
}
