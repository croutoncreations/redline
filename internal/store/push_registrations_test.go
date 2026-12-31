package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestPushRegistrationsMigrationAndActiveSessions(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	if _, err := db.db.Exec(`DROP TABLE push_registrations; INSERT OR IGNORE INTO schema_migrations(version) VALUES(42)`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var version, stamps int
	if err := db.db.QueryRow(`SELECT MAX(version), COUNT(CASE WHEN version=42 THEN 1 END) FROM schema_migrations`).Scan(&version, &stamps); err != nil || version != 55 || stamps != 1 {
		t.Fatalf("version=%d stamps=%d err=%v", version, stamps, err)
	}
	at := time.Now().UTC()
	for _, id := range []string{"active", "revoked", "rotated"} {
		issuer := "current"
		if id == "rotated" {
			issuer = "old"
		}
		if err := db.CreateDeviceSession(ctx, DeviceSession{ID: id, Name: id, Kind: "mobile", CreatedAt: at, LastUsedAt: at}, id, issuer); err != nil {
			t.Fatal(err)
		}
		if err := db.UpsertPushRegistration(ctx, PushRegistration{DeviceSessionID: id, Platform: "android", Provider: "example", Token: "original-token"}, at); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.RevokeDeviceSession(ctx, "revoked", at); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertPushRegistration(ctx, PushRegistration{DeviceSessionID: "active", Platform: "ios", Provider: "example", Token: "replacement-token", Muted: "jobs"}, at.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	registrations, err := db.ActivePushRegistrations(ctx, "current")
	if err != nil || len(registrations) != 1 || registrations[0].Token != "replacement-token" || registrations[0].Muted != "jobs" {
		t.Fatalf("active count=%d err=%v", len(registrations), err)
	}
	// The send-time lookup returns the device's current token with the same filters.
	for _, c := range []struct {
		id, token string
		want      bool
	}{
		{"active", "replacement-token", true}, // follows a refresh made while queued
		{"revoked", "", false},                // session revoked
		{"rotated", "", false},                // issued under an old master token
		{"missing", "", false},
	} {
		got, found, err := db.ActivePushRegistration(ctx, "current", c.id)
		if err != nil || found != c.want || got.Token != c.token || (found && (!got.UpdatedAt.Equal(at.Add(time.Second)) || got.Muted != "jobs" || got.Platform != "ios" || got.Provider != "example")) {
			t.Fatalf("%s: got=%+v found=%v err=%v", c.id, got, found, err)
		}
	}
	if err := db.DeletePushRegistrationToken(ctx, "active", "original-token"); err != nil {
		t.Fatal(err)
	}
	registrations, err = db.ActivePushRegistrations(ctx, "current")
	if err != nil || len(registrations) != 1 {
		t.Fatal("stale rejection deleted a replacement registration")
	}
	if err := db.DeletePushRegistration(ctx, "active"); err != nil {
		t.Fatal(err)
	}
	registrations, err = db.ActivePushRegistrations(ctx, "current")
	if err != nil || len(registrations) != 0 {
		t.Fatalf("remaining=%d err=%v", len(registrations), err)
	}
}

func TestRevokeRemovesRegistrationAndRejectsLateRefresh(t *testing.T) {
	ctx := t.Context()
	at := time.Now().UTC()
	path := filepath.Join(t.TempDir(), "redline.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, id := range []string{"active", "revoked", "legacy"} {
		if err := db.CreateDeviceSession(ctx, DeviceSession{ID: id, Name: id, Kind: "mobile", CreatedAt: at, LastUsedAt: at}, id, "current"); err != nil {
			t.Fatal(err)
		}
		if err := db.UpsertPushRegistration(ctx, PushRegistration{DeviceSessionID: id, Platform: "ios", Provider: "example", Token: "original-token"}, at); err != nil {
			t.Fatal(err)
		}
	}
	// A refresh can authenticate before the owner revokes, but reach the
	// registration write only after revocation commits.
	id, err := db.AuthenticateDeviceSession(ctx, "revoked", "current", at)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.RevokeDeviceSession(ctx, id, at); err != nil {
			t.Fatal(err)
		}
	}
	check := func(db *DB, id string, want int) {
		t.Helper()
		var n int
		if err := db.db.QueryRow(`SELECT COUNT(*) FROM push_registrations WHERE device_session_id=?`, id).Scan(&n); err != nil || n != want {
			t.Errorf("%s stored registrations=%d, want %d, err=%v", id, n, want, err)
		}
	}
	check(db, id, 0)
	if err := db.UpsertPushRegistration(ctx, PushRegistration{DeviceSessionID: id, Platform: "ios", Provider: "example", Token: "late-token"}, at); err != ErrNotFound {
		t.Errorf("late registration error=%v, want ErrNotFound", err)
	}
	check(db, id, 0)

	// Earlier desktops marked the session revoked but retained its token.
	if _, err := db.db.Exec(`UPDATE device_sessions SET revoked_at=? WHERE id='legacy'`, formatTime(at)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	check(reopened, "legacy", 0)
	check(reopened, "active", 1)
}

func TestRevokeRollsBackIfPushDeletionFails(t *testing.T) {
	ctx := t.Context()
	at := time.Now().UTC()
	db, err := Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.CreateDeviceSession(ctx, DeviceSession{ID: "phone", Kind: "mobile", CreatedAt: at, LastUsedAt: at}, "hash", "current"); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertPushRegistration(ctx, PushRegistration{DeviceSessionID: "phone", Platform: "ios", Provider: "example", Token: "test"}, at); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec(`CREATE TEMP TRIGGER reject_delete BEFORE DELETE ON push_registrations BEGIN SELECT RAISE(ABORT,'unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	if err := db.RevokeDeviceSession(ctx, "phone", at); err == nil {
		t.Fatal("revoke succeeded despite failed push deletion")
	}
	if _, active, err := db.ActivePushRegistration(ctx, "current", "phone"); err != nil || !active {
		t.Fatalf("revocation partially committed: active=%v err=%v", active, err)
	}
}
