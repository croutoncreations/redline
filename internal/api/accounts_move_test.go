package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/store"
	"github.com/croutoncreations/redline/internal/store/storetest"
)

// An account first defined in redline.yaml keeps its banked-reset settings
// through the move, saved override included, and can then be edited like any
// other without losing the settings the API does not show.
func TestMovedAccountKeepsResetSettingsAndIsEditable(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "redline.yaml")
	if err := os.WriteFile(path, []byte(`database: `+filepath.Join(directory, "redline.db")+`
active_policy: standard
usage_monitor: {enabled: true}
providers:
  claude-main:
    provider: claude
    usage_source: native
    window_weekly_cost: 0.08
    model_groups: {fable: {aliases: [fable, custom]}}
    banked_resets: {on_expiry: redeem, redeem_lead: 1h}
  codex-main:
    provider: codex
    usage_source: native
    window_weekly_cost: 0.10
    banked_resets: {on_expiry: redeem, redeem_lead: 1h}
policies:
  standard: {trigger_margin: 0.02, rolling_reserve: 0.25}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, now := context.Background(), func() time.Time { return time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC) }
	before, err := config.LoadForService(path)
	if err != nil {
		t.Fatal(err)
	}
	db, err := storetest.Open(before.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SaveBankedResetSettings(ctx, store.BankedResetSettings{ProviderAccountID: "codex-main",
		Login: config.MeteringIdentity(before.Providers["codex-main"]), OnExpiry: "redeem", RedeemLead: "4h", UpdatedAt: now()}); err != nil {
		t.Fatal(err)
	}
	check := func(server *Server) {
		t.Helper()
		for id, want := range map[string]struct {
			lead   time.Duration
			source string
		}{"claude-main": {time.Hour, bankedResetsFromConfig}, "codex-main": {4 * time.Hour, bankedResetsFromOverride}} {
			got, source, err := server.effectiveBankedResets(ctx, id, server.config.Providers[id])
			if err != nil || source != want.source || got.BankedResetOnExpiry() != "redeem" || got.BankedResetRedeemLead() != want.lead {
				t.Fatalf("%s: %+v from %q, %v", id, got.BankedResets, source, err)
			}
		}
	}
	check(NewServer(before, db, now))

	if _, err := config.MoveConfigAccounts(path, now()); err != nil {
		t.Fatal(err)
	}
	after, err := config.LoadForService(path)
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(after, db, now)
	check(server)

	send := func(method, target, body string) {
		t.Helper()
		request := httptest.NewRequest(method, "http://127.0.0.1"+target, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s %s = %d %s", method, target, recorder.Code, recorder.Body)
		}
	}
	send(http.MethodPatch, "/v1/accounts/claude-main", `{"label":"Personal"}`)
	send(http.MethodPatch, "/v1/accounts/claude-main", `{"disabled":true}`)
	send(http.MethodPatch, "/v1/accounts/claude-main", `{"disabled":false}`)
	send(http.MethodDelete, "/v1/accounts/codex-main", "")
	edited, err := config.LoadForService(path)
	if err != nil {
		t.Fatal(err)
	}
	claude := edited.Providers["claude-main"]
	if len(edited.Providers) != 1 || claude.Label != "Personal" {
		t.Fatalf("providers = %+v", edited.Providers)
	}
	claude.Label = ""
	if !config.SameAccountSettings(claude, before.Providers["claude-main"]) {
		t.Fatalf("editing lost settings: %+v", claude)
	}
}
