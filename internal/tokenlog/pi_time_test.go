package tokenlog_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/tokenlog"
	_ "modernc.org/sqlite"
)

// A Pi record can be stamped on the record itself, on its message, or both, as
// RFC 3339 text or Unix milliseconds. Reading one of these wrongly either drops
// the usage without any error or files it on the wrong side of the cursor, and
// both distort the token totals that capacity calibration is built on.
func TestLoadGatepostPiReadsEveryTimestampSpelling(t *testing.T) {
	want := time.Date(2026, 7, 18, 0, 0, 3, 250_000_000, time.UTC)
	later := want.Add(time.Hour)
	millis := want.UnixMilli()
	text := func(at time.Time) string { return `"` + at.Format(time.RFC3339Nano) + `"` }

	// An empty stamp omits the field altogether.
	for name, stamps := range map[string]struct{ record, message string }{
		"record text":                   {record: text(want)},
		"record text with an offset":    {record: `"2026-07-18T02:00:03.25+02:00"`},
		"record number":                 {record: fmt.Sprint(millis)},
		"record numeric string":         {record: fmt.Sprintf(`"%d"`, millis)},
		"message number only":           {message: fmt.Sprint(millis)},
		"message text only":             {message: text(want)},
		"null record falls back":        {record: `null`, message: fmt.Sprint(millis)},
		"unreadable record falls back":  {record: `"yesterday"`, message: fmt.Sprint(millis)},
		"wrong type record falls back":  {record: `{}`, message: fmt.Sprint(millis)},
		"record wins over message time": {record: text(want), message: fmt.Sprint(later.UnixMilli())},
	} {
		t.Run(name, func(t *testing.T) {
			databasePath := writePiSession(t, piUsageLine(stamps.record, stamps.message))

			got, err := tokenlog.LoadGatepostPi(context.Background(), databasePath, "claude", want.Add(-time.Millisecond))
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || !got[0].ObservedAt.Equal(want) || got[0].ObservedAt.Location() != time.UTC {
				t.Fatalf("observations = %#v, want one observed at %s UTC", got, want)
			}

			// The same instant is what the exclusive cursor is compared with,
			// so a record already imported is not read again.
			got, err = tokenlog.LoadGatepostPi(context.Background(), databasePath, "claude", want)
			if err != nil || len(got) != 0 {
				t.Fatalf("observations at the cursor = %#v err=%v, want none", got, err)
			}
		})
	}
}

// A record with no readable time cannot be placed in an allowance window. It is
// left out rather than dated to the epoch or to now, and it must not take the
// rest of the session with it.
func TestLoadGatepostPiSkipsOnlyRecordsWithoutAReadableTime(t *testing.T) {
	databasePath := writePiSession(t,
		piUsageLine("", "")+
			piUsageLine(`null`, `null`)+
			piUsageLine(`"yesterday"`, `"soon"`)+
			piUsageLine(`1784332803250.5`, "")+
			`{"type":"message","id":"dated","timestamp":"2026-07-18T00:00:03Z","message":{"role":"assistant","provider":"anthropic-cli","usage":{"output":2}}}`+"\n")

	got, err := tokenlog.LoadGatepostPi(context.Background(), databasePath, "claude", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].SourceID != "pi:s1:dated" {
		t.Fatalf("observations = %#v, want only the dated record", got)
	}
}

// piUsageLine builds one Claude usage record with the given raw JSON timestamps.
func piUsageLine(record, message string) string {
	field := func(value string) string {
		if value == "" {
			return ""
		}
		return `"timestamp":` + value + `,`
	}
	return `{"type":"message","id":"a1",` + field(record) + `"message":{` + field(message) +
		`"role":"assistant","provider":"anthropic-cli","usage":{"output":2}}}` + "\n"
}

// writePiSession indexes one Pi session file holding data and returns the path
// of the Gatepost database.
func writePiSession(t *testing.T, data string) string {
	t.Helper()
	directory := t.TempDir()
	databasePath := filepath.Join(directory, "viewer.db")
	sessionPath := filepath.Join(directory, "pi.jsonl")
	if err := os.WriteFile(sessionPath, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE sessions (id TEXT PRIMARY KEY, agent TEXT NOT NULL, source_path TEXT, started_at INTEGER, ended_at INTEGER);
INSERT INTO sessions VALUES ('pi:s1', 'pi', ?, 1784332800000, 1784332810000);`, sessionPath); err != nil {
		t.Fatal(err)
	}
	return databasePath
}
