package store

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/resetsignal"
)

// Databases from before migration 55 only know a withdrawal by its alert.
func TestResetOutcomesMigrationCarriesOverWithdrawals(t *testing.T) {
	path := filepath.Join(t.TempDir(), "redline.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, key := range []string{"withdrawn", "restored"} {
		a := resetsignal.Announcement{Key: key, Kind: resetsignal.KindPromised}
		if _, err := db.ObserveResetAnnouncement(t.Context(), a, now.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ClaimResetAnnouncement(t.Context(), a, now.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ClaimResetAnnouncementRetraction(t.Context(), key, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ObserveResetAnnouncement(t.Context(), resetsignal.Announcement{Key: "restored", Kind: resetsignal.KindPromised}, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec(`ALTER TABLE reset_announcements DROP COLUMN withdrawn_at; ALTER TABLE reset_announcements DROP COLUMN answered_at; DELETE FROM schema_migrations WHERE version>54`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if db, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	records, err := db.ResetAnnouncementHistory(t.Context(), 10)
	if err != nil || len(records) != 2 {
		t.Fatalf("records=%+v err=%v", records, err)
	}
	for _, r := range records {
		if got := r.WithdrawnAt != nil; got != (r.Announcement.Key == "withdrawn") {
			t.Errorf("%s withdrawn = %v", r.Announcement.Key, got)
		}
	}
}

// The last reading of an hour may come from another collector, or say nothing
// about resets; the rest of that hour still counts.
func TestBankedResetHistoryReadsHoursWithoutUsableSample(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	start := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	// Longer than any short window the fill might be bounded to.
	for i := range 96 {
		for _, appServer := range []bool{true, false} {
			at := start.Add(time.Duration(i) * time.Hour)
			if !appServer {
				at = at.Add(30 * time.Minute)
			}
			s := decision.UsageSnapshot{Account: "main", Provider: "codex", Source: "native", CodexAppServer: appServer, ObservedAt: at, Weekly: decision.UsageWindow{Remaining: .5, ResetsAt: at.Add(time.Hour)}}
			if appServer && i < 3 {
				s.ApplyBankedResets(&decision.BankedResets{Available: 1, Details: []decision.BankedReset{{ID: "held", ResetsLeft: 1}}})
			} else if appServer {
				s.ApplyBankedResets(&decision.BankedResets{})
			}
			if err := db.SaveSnapshot(t.Context(), s, nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, scoped := range []bool{true, false} {
		history, err := db.BankedResetHistory(t.Context(), "main", "codex", start, scoped)
		if held := history["held"]; err != nil || held.MissingAt == nil || !held.MissingAt.Equal(start.Add(3*time.Hour)) {
			t.Fatalf("scoped=%v history=%+v err=%v", scoped, history, err)
		}
	}
}

// One collector dropping a reset must not undo another's newer sighting of it.
func TestBankedResetHistoryAppliesReadingsInTimeOrder(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	start := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	for _, reading := range []struct {
		minute int
		source string
		held   bool
	}{{0, "native", true}, {1, "openusage", true}, {70, "openusage", true}, {80, "openusage", false}, {120, "native", true}, {121, "openusage", false}} {
		at := start.Add(time.Duration(reading.minute) * time.Minute)
		s := decision.UsageSnapshot{Account: "main", Provider: "codex", Source: reading.source, ObservedAt: at, Weekly: decision.UsageWindow{Remaining: .5, ResetsAt: at.Add(time.Hour)}}
		var details []decision.BankedReset
		if reading.held {
			details = []decision.BankedReset{{ID: "shared", ResetsLeft: 1}}
		}
		s.ApplyBankedResets(&decision.BankedResets{Available: len(details), Details: details})
		if err := db.SaveSnapshot(t.Context(), s, nil); err != nil {
			t.Fatal(err)
		}
	}
	history, err := db.BankedResetHistory(t.Context(), "main", "codex", start, false)
	if got := history["shared"]; err != nil || got.MissingAt != nil || !got.LastSeenAt.Equal(start.Add(2*time.Hour)) {
		t.Fatalf("history = %+v err=%v", history, err)
	}
}

// A second collector that always reports later must neither hide the first
// one's resets nor make them look gone.
func TestBankedResetHistoryKeepsCollectorsApart(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	start := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	for i := range 6 {
		for j, source := range []string{"native", "openusage"} {
			at := start.Add(time.Duration(i)*time.Hour + time.Duration(j)*time.Minute)
			s := decision.UsageSnapshot{Account: "main", Provider: "codex", Source: source, ObservedAt: at, Weekly: decision.UsageWindow{Remaining: .5, ResetsAt: at.Add(time.Hour)}}
			details := []decision.BankedReset{{ID: source, ResetsLeft: 1}}
			if source == "native" && i >= 4 {
				details = nil
			}
			s.ApplyBankedResets(&decision.BankedResets{Available: len(details), Details: details})
			if err := db.SaveSnapshot(t.Context(), s, nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	history, err := db.BankedResetHistory(t.Context(), "main", "codex", start, false)
	if err != nil {
		t.Fatal(err)
	}
	if native := history["native"]; native.MissingAt == nil || !native.MissingAt.Equal(start.Add(4*time.Hour)) || history["openusage"].MissingAt != nil {
		t.Fatalf("history = %+v", history)
	}
}

// History is sampled hourly, but must still time a change to the reading and
// see a reset that came and went between two samples of a changed hour.
func TestBankedResetHistoryFindsExactChangeBetweenSamples(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	start := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	gone := start.Add(3*time.Hour + 10*time.Minute)
	for at := start; at.Before(start.Add(6 * time.Hour)); at = at.Add(5 * time.Minute) {
		var resets []decision.BankedReset
		if at.Before(gone) {
			resets = append(resets, decision.BankedReset{ID: "used", ResetsLeft: 1})
		}
		if at.Equal(gone) {
			resets = append(resets, decision.BankedReset{ID: "brief", ResetsLeft: 1})
		}
		s := decision.UsageSnapshot{Account: "main", Provider: "codex", Source: "native", ObservedAt: at, Weekly: decision.UsageWindow{Remaining: .5, ResetsAt: at.Add(time.Hour)}}
		s.ApplyBankedResets(&decision.BankedResets{Available: len(resets), Details: resets})
		if err := db.SaveSnapshot(t.Context(), s, nil); err != nil {
			t.Fatal(err)
		}
	}
	history, err := db.BankedResetHistory(t.Context(), "main", "codex", start, false)
	if err != nil {
		t.Fatal(err)
	}
	used, brief := history["used"], history["brief"]
	if used.MissingAt == nil || !used.MissingAt.Equal(gone) || brief.MissingAt == nil || !brief.MissingAt.Equal(gone.Add(5*time.Minute)) {
		t.Fatal(fmt.Sprintf("history = %+v", history))
	}
}
