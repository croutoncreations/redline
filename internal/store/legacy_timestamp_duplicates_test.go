package store_test

import (
	"database/sql"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/croutoncreations/redline/internal/store"
)

// Before the fixed-width timestamp rewrite (migration 24) the same instant
// could be stored under several spellings, which the identity index treated as
// distinct snapshots. Normalizing them must keep the newest instead of failing
// the upgrade on a UNIQUE violation.
func TestOpenUpgradesLegacySnapshotsThatShareAnInstant(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	fresh, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	fresh.Close()

	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec(`PRAGMA foreign_keys = ON; DELETE FROM schema_migrations WHERE version >= 24;
INSERT INTO usage_snapshots(id, provider, observed_at, weekly_remaining, weekly_resets_at, source, provider_account_id) VALUES
 (1, 'claude', '2026-01-02T06:00:00+05:00', .9, '2026-01-08T00:00:00Z', 's', 'a'),
 (2, 'claude', '2026-01-02T01:00:00Z', .8, '2026-01-08T00:00:00Z', 's', 'a'),
 (3, 'claude', '2026-01-02T01:00:00.000000000Z', .7, '2026-01-08T00:00:00Z', 's', 'a'),
 (4, 'claude', '2026-01-02T01:00:00Z', .6, '2026-01-08T00:00:00Z', 's', 'b'),
 (5, 'claude', '2026-01-02T01:00:00.5Z', .5, '2026-01-08T00:00:00Z', 's', 'a');
INSERT INTO usage_allowance_windows(snapshot_id, pool_key, source_label, scope, role, remaining, resets_at, period_duration_s)
 VALUES (1, 'weekly', 'Weekly', 'account', 'weekly', .9, '2026-01-08T00:00:00.000000000Z', 604800),
        (3, 'weekly', 'Weekly', 'account', 'weekly', .7, '2026-01-08T00:00:00.000000000Z', 604800);`); err != nil {
		t.Fatal(err)
	}
	raw.Close()

	db, err := store.Open(path)
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	db.Close()

	check, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer check.Close()
	rows, err := check.Query(`SELECT id, observed_at FROM usage_snapshots ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[int]string{}
	for rows.Next() {
		var id int
		var at string
		if err := rows.Scan(&id, &at); err != nil {
			t.Fatal(err)
		}
		got[id] = at
	}
	want := map[int]string{3: "2026-01-02T01:00:00.000000000Z", 4: "2026-01-02T01:00:00.000000000Z", 5: "2026-01-02T01:00:00.500000000Z"}
	if len(got) != len(want) {
		t.Fatalf("snapshots = %v, want ids 3, 4, 5 only", got)
	}
	for id, at := range want {
		if got[id] != at {
			t.Fatalf("snapshot %d observed_at = %q, want %q (all: %v)", id, got[id], at, got)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	var windows int
	if err := check.QueryRow(`SELECT COUNT(*) FROM usage_allowance_windows`).Scan(&windows); err != nil || windows != 1 {
		t.Fatalf("allowance windows = %d, err=%v; want only the kept snapshot's", windows, err)
	}
	var snapshotID int64
	var remaining float64
	if err := check.QueryRow(`SELECT snapshot_id,remaining FROM usage_allowance_windows`).Scan(&snapshotID, &remaining); err != nil || snapshotID != 3 || remaining != .7 {
		t.Fatalf("window for %d, remaining %v, error %v", snapshotID, remaining, err)
	}

}

func TestLegacySnapshotIdentityKeepsNewerOffsetRow(t *testing.T) {
	for _, v := range []int{23, 25} {
		t.Run(strconv.Itoa(v), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "history.db")
			fresh, err := store.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			fresh.Close()
			raw, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()
			if _, err = raw.Exec("DELETE FROM schema_migrations WHERE version > ?", v); err != nil {
				t.Fatal(err)
			}
			if _, err = raw.Exec(`
 DROP INDEX idx_usage_snapshots_identity;
 CREATE UNIQUE INDEX idx_usage_snapshots_identity ON usage_snapshots(provider,observed_at,source);
 INSERT INTO usage_snapshots(id,provider,observed_at,weekly_remaining,weekly_resets_at,source) VALUES
 (1,'claude','2026-01-02T01:00:00.000000000Z',.9,'2026-01-08T00:00:00Z','s'),
 (2,'claude','2026-01-02T01:00:00Z',.8,'2026-01-08T00:00:00Z','other'),
 (3,'claude','2026-01-02T06:00:00+05:00',.7,'2026-01-08T00:00:00Z','s');`); err != nil {
				t.Fatal(err)
			}
			raw.Close()
			for range 2 {
				db, err := store.Open(path)
				if err != nil {
					t.Fatal(err)
				}
				db.Close()
			}
			check, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer check.Close()
			var ids string
			if err := check.QueryRow(`SELECT group_concat(id) FROM (SELECT id FROM usage_snapshots WHERE observed_at='2026-01-02T01:00:00.000000000Z' ORDER BY id)`).Scan(&ids); err != nil || ids != "2,3" {
				t.Fatalf("ids %q, err %v", ids, err)
			}
		})
	}
}

func TestLegacySnapshotUnknownIdentityRollsBack(t *testing.T) {
	for name, definition := range map[string]string{
		"other":      "(observed_at)",
		"partial":    "(provider,observed_at,source) WHERE provider = 'claude'",
		"expression": "(provider,observed_at,source,lower(provider))",
		"collation":  "(provider COLLATE NOCASE,observed_at,source)",
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "legacy.db")
			fresh, err := store.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			fresh.Close()
			raw, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()
			if _, err = raw.Exec(`
 DELETE FROM schema_migrations WHERE version >= 24;
 DROP INDEX idx_usage_snapshots_identity;
 CREATE UNIQUE INDEX idx_usage_snapshots_identity ON usage_snapshots` + definition + `;
 INSERT INTO usage_snapshots(id,provider,observed_at,weekly_remaining,weekly_resets_at,source) VALUES
 (1,'claude','2026-01-02T01:00:00Z',.9,'2026-01-08T00:00:00Z','s'),
 (2,'claude','2026-01-02T06:00:00+05:00',.7,'2026-01-08T00:00:00Z','s');`); err != nil {
				t.Fatal(err)
			}
			if db, err := store.Open(path); err == nil {
				db.Close()
				t.Fatal("accepted an unknown identity index")
			}
			var count, version int
			if err := raw.QueryRow(`SELECT count(*),(SELECT MAX(version) FROM schema_migrations) FROM usage_snapshots WHERE observed_at IN ('2026-01-02T01:00:00Z','2026-01-02T06:00:00+05:00')`).Scan(&count, &version); err != nil || count != 2 || version != 23 {
				t.Fatalf("count=%d version=%d err=%v", count, version, err)
			}
		})
	}
}
