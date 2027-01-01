package store

import (
	"path/filepath"
	"testing"
	"time"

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
