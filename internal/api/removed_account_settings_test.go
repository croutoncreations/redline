package api

import (
	"net/http"
	"strings"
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
