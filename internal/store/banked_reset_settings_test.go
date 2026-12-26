package store_test

import (
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/store"
	"github.com/croutoncreations/redline/internal/store/storetest"
)

func TestBankedResetSettingsSurviveReopenAndClear(t *testing.T) {
	path := filepath.Join(t.TempDir(), "redline.db")
	db, err := storetest.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.BankedResetSettings(t.Context(), "main"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unsaved settings: %v", err)
	}
	at := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	for _, saved := range []store.BankedResetSettings{
		{ProviderAccountID: "main", Login: "default:claude", OnExpiry: "redeem", RedeemLead: "1h", RemindBefore: []string{"24h"}, UpdatedAt: at},
		{ProviderAccountID: "main", Login: "default:claude", OnExpiry: "off", RedeemLead: "2h", UpdatedAt: at.Add(time.Minute)},
	} {
		if err := db.SaveBankedResetSettings(t.Context(), saved); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if db, err = storetest.Open(path); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err := db.BankedResetSettings(t.Context(), "main")
	// No reminders must read back as none, not as unset (the 24h default).
	if err != nil || got.Login != "default:claude" || got.OnExpiry != "off" || got.RedeemLead != "2h" || got.RemindBefore == nil || !slices.Equal(got.RemindBefore, []string{}) || !got.UpdatedAt.Equal(at.Add(time.Minute)) {
		t.Fatalf("settings=%+v err=%v", got, err)
	}
	for range 2 {
		if err := db.ClearBankedResetSettings(t.Context(), "main"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.BankedResetSettings(t.Context(), "main"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("cleared settings: %v", err)
	}
}

// Another branch may already have stamped 52 on an installed database.
func TestBankedResetSettingsMigrationUpgrades(t *testing.T) {
	for _, stamped := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "redline.db")
		db, err := store.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		at := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
		if err := db.CreateDeviceSession(t.Context(), store.DeviceSession{ID: "old", Name: "Browser", Kind: "browser", CreatedAt: at, LastUsedAt: at}, "hash", "issuer"); err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		raw, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		defer raw.Close()
		if _, err := raw.Exec(`DROP TABLE banked_reset_settings; ALTER TABLE device_sessions DROP COLUMN local_dashboard`); err != nil {
			t.Fatal(err)
		}
		if !stamped {
			if _, err := raw.Exec(`DELETE FROM schema_migrations WHERE version >= 52`); err != nil {
				t.Fatal(err)
			}
		}
		if db, err = store.Open(path); err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if err := db.SaveBankedResetSettings(t.Context(), store.BankedResetSettings{ProviderAccountID: "main", Login: "default:claude", OnExpiry: "notify", RedeemLead: "1h", UpdatedAt: at}); err != nil {
			t.Fatal(err)
		}
		if local, err := db.IsLocalDashboardSession(t.Context(), "old"); err != nil || local {
			t.Fatalf("an existing session gained local access: %v %v", local, err)
		}
		var stamps int
		if err := raw.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = 52`).Scan(&stamps); err != nil || stamps != 1 {
			t.Fatalf("stamps=%d err=%v", stamps, err)
		}
	}
}
