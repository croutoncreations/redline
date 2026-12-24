package tokenlog_test

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/tokenlog"
)

// A Gatepost database under a directory whose name contains URI characters
// ("?" starts SQLite's query string) must still be read from that path.
func TestLoadGatepostReadsDatabaseWhosePathHasQuestionMark(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "what? data")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "viewer.db")
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: path}).String())
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE sessions (id TEXT PRIMARY KEY, agent TEXT NOT NULL);
CREATE TABLE messages (session_id TEXT, ordinal INTEGER, role TEXT, ts INTEGER, model TEXT, context_tokens INTEGER, output_tokens INTEGER);
INSERT INTO sessions VALUES ('s1', 'claude');
INSERT INTO messages VALUES ('s1', 2, 'assistant', 1784300001000, 'opus', 120, 30);`)
	if err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	got, err := tokenlog.LoadGatepost(context.Background(), path, "claude", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].InputTokens != 120 {
		t.Fatalf("observations = %#v", got)
	}
}
