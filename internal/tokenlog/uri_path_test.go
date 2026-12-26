package tokenlog_test

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/tokenlog"
)

// A Gatepost database under a directory whose name contains URI characters
// ("?" starts SQLite's query string) must still be read from that path.
func TestLoadGatepostReadsDatabaseWhosePathHasQuestionMark(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not allow ? in directory names")
	}
	assertLoadsGatepostFromDirectory(t, "what? data")
}

// "#", "%" and spaces are URI characters that Windows also allows in names.
func TestLoadGatepostReadsDatabaseWhosePathHasFragmentAndPercent(t *testing.T) {
	assertLoadsGatepostFromDirectory(t, "100% #1 data")
}

func assertLoadsGatepostFromDirectory(t *testing.T, name string) {
	t.Helper()
	directory := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "viewer.db")
	writeGatepostDatabase(t, path)
	assertLoadsGatepostObservation(t, path)
}

// A relative gatepost_database path must open relative to the working
// directory, not become the authority of the file URI.
func TestLoadGatepostReadsDatabaseAtRelativePath(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, path := range []string{"viewer.db", filepath.Join(".", "nested", "viewer.db")} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		writeGatepostDatabase(t, path)
		assertLoadsGatepostObservation(t, path)
	}
}

func writeGatepostDatabase(t *testing.T, path string) {
	t.Helper()
	absolute, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	uriPath := filepath.ToSlash(absolute)
	if !strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: uriPath}).String())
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
}

func assertLoadsGatepostObservation(t *testing.T, path string) {
	t.Helper()
	got, err := tokenlog.LoadGatepost(context.Background(), path, "claude", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].InputTokens != 120 {
		t.Fatalf("observations = %#v", got)
	}
}

func TestLoadGatepostReadsLiveWAL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "viewer.db")
	writeGatepostDatabase(t, path)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0; UPDATE messages SET context_tokens=321"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + "-wal"); err != nil {
		t.Fatal(err)
	}
	got, err := tokenlog.LoadGatepost(t.Context(), path, "claude", time.Time{})
	if err != nil || len(got) != 1 || got[0].InputTokens != 321 {
		t.Fatalf("reading a committed WAL update returned %+v, err %v", got, err)
	}
}
