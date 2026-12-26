package api

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/store"
)

// Removing an account says Redline forgets it and its settings. An account
// added again under the same ID must not start pinging, or spending banked
// resets, on settings saved for the removed one.
func TestRemovingAnAccountForgetsItsSavedSettings(t *testing.T) {
	s, db, _ := liveServer(t)
	expect := func(method, path, body string, code int) string {
		t.Helper()
		response := send(t, s, method, path, body)
		if response.Code != code {
			t.Fatalf("%s %s = %d %s", method, path, response.Code, response.Body)
		}
		return response.Body.String()
	}
	const primer, resets = "/v1/providers/main/primer", "/v1/providers/main/banked-resets/settings"
	expect(http.MethodPatch, primer, `{"enabled":true}`, http.StatusOK)
	// Saved through the store: the endpoint needs owner credentials.
	if err := db.SaveBankedResetSettings(t.Context(), store.BankedResetSettings{ProviderAccountID: "main",
		Login: config.MeteringIdentity(s.cfg().Providers["main"]), OnExpiry: "redeem", RedeemLead: "3h", UpdatedAt: s.now()}); err != nil {
		t.Fatal(err)
	}

	// Switching the account off keeps them.
	expect(http.MethodPatch, "/v1/accounts/main", `{"disabled":true}`, http.StatusOK)
	expect(http.MethodPatch, "/v1/accounts/main", `{"disabled":false}`, http.StatusOK)
	if body := expect(http.MethodGet, primer, "", http.StatusOK); !strings.Contains(body, `"configured":true`) {
		t.Fatalf("switching off dropped the primer settings: %s", body)
	}
	if body := expect(http.MethodGet, resets, "", http.StatusOK); !strings.Contains(body, `"source":"override"`) {
		t.Fatalf("switching off dropped the reset settings: %s", body)
	}

	// Removing it does not.
	expect(http.MethodDelete, "/v1/accounts/main", "", http.StatusOK)
	expect(http.MethodPost, "/v1/accounts", `{"id":"main","provider":"claude","usage_source":"native"}`, http.StatusCreated)
	if body := expect(http.MethodGet, primer, "", http.StatusOK); !strings.Contains(body, `"configured":false`) || !strings.Contains(body, `"enabled":false`) {
		t.Errorf("the removed account's primer settings came back: %s", body)
	}
	if body := expect(http.MethodGet, resets, "", http.StatusOK); strings.Contains(body, `"source":"override"`) {
		t.Errorf("the removed account's reset settings came back: %s", body)
	}
}

func TestRemovedDisabledAccountSettingsStayGoneAfterRestart(t *testing.T) {
	s, db, path := liveServer(t)
	if r := send(t, s, "PATCH", "/v1/providers/main/primer", `{"enabled":true}`); r.Code != 200 {
		t.Fatal(r.Body)
	}
	if r := send(t, s, "PATCH", "/v1/accounts/main", `{"disabled":true}`); r.Code != 200 {
		t.Fatal(r.Body)
	}
	if err := config.WriteManagedAccounts(path, []config.ManagedAccount{{ID: "other", Provider: "codex", UsageSource: "native"}}); err != nil {
		t.Fatal(err)
	}
	if r := send(t, s, "POST", "/v1/accounts/reload", ""); r.Code != 200 {
		t.Fatal(r.Body)
	}
	if _, err := db.PrimerSettings(t.Context(), "main"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("disabled account retained settings: %v", err)
	}
	restarted := NewServerWithDependencies(s.cfg(), db, s.now, nil, nil)
	if r := send(t, restarted, "POST", "/v1/accounts", `{"id":"main","provider":"claude","usage_source":"native"}`); r.Code != 201 {
		t.Fatal(r.Body)
	}
	if _, configured, err := restarted.primer.Settings(t.Context(), "main"); err != nil || configured {
		t.Fatalf("configured=%v err=%v", configured, err)
	}
}

func TestAccountAdditionDiscardsOrphanSettings(t *testing.T) {
	s, db, _ := liveServer(t)
	if r := send(t, s, "DELETE", "/v1/accounts/main", ""); r.Code != 200 {
		t.Fatal(r.Body)
	}
	// Simulate a row left behind after an offline edit or failed cleanup.
	if err := db.SaveBankedResetSettings(t.Context(), store.BankedResetSettings{ProviderAccountID: "main", Login: "old", OnExpiry: "redeem", RedeemLead: "1h", UpdatedAt: s.now()}); err != nil {
		t.Fatal(err)
	}
	if r := send(t, s, "POST", "/v1/accounts", `{"id":"main","provider":"claude","usage_source":"native"}`); r.Code != 201 {
		t.Fatal(r.Body)
	}
	if _, err := db.BankedResetSettings(t.Context(), "main"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("old override survived: %v", err)
	}
}

func TestAccountAdditionRequiresSuccessfulSettingsCleanup(t *testing.T) {
	s, db, path := liveServer(t)
	if r := send(t, s, "DELETE", "/v1/accounts/main", ""); r.Code != 200 {
		t.Fatal(r.Body)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if r := send(t, s, "POST", "/v1/accounts", `{"id":"main","provider":"claude","usage_source":"native"}`); r.Code < 500 {
		t.Fatalf("got %d %s", r.Code, r.Body)
	}
	saved, err := config.ReadManagedAccounts(path)
	if err != nil || len(saved) != 1 || saved[0].ID != "other" || len(s.cfg().Providers) != 1 {
		t.Fatalf("failed add changed accounts: %v, %v", saved, err)
	}
}

type duringSettingsRead struct {
	io.Reader
	once   sync.Once
	change func()
}

func (b *duringSettingsRead) Read(p []byte) (int, error) {
	b.once.Do(b.change)
	return b.Reader.Read(p)
}

func TestSlowSettingsWriteCannotReachReplacementAccount(t *testing.T) {
	for _, tc := range []struct{ method, path, body string }{
		{"PATCH", "primer", `{"enabled":true}`},
		{"PUT", "banked-resets/settings", `{"on_expiry":"notify","redeem_lead":"1h","remind_before":[]}`},
	} {
		t.Run(tc.path, func(t *testing.T) {
			s, _, _ := liveServer(t)
			s.redemptionDisabled = true
			body := &duringSettingsRead{Reader: strings.NewReader(tc.body), change: func() {
				if r := send(t, s, "DELETE", "/v1/accounts/main", ""); r.Code != 200 {
					t.Fatal(r.Body)
				}
				if r := send(t, s, "POST", "/v1/accounts", `{"id":"main","provider":"claude","usage_source":"native"}`); r.Code != 201 {
					t.Fatal(r.Body)
				}
			}}
			r := httptest.NewRequest(tc.method, "http://127.0.0.1/v1/providers/main/"+tc.path, body)
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			if w.Code != http.StatusConflict {
				t.Fatalf("got %d %s", w.Code, w.Body)
			}
		})
	}
}
