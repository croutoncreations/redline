package nativeusage

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A token refresh rewrites the login file that Claude Code or Codex itself
// uses, so these tests run it against a real file and check what is left there.

var refreshTestNow = time.Date(2026, 7, 22, 18, 0, 0, 0, time.UTC)

// expiredLogin writes a provider login that is due for refresh and returns
// credentials that refresh it against endpoint.
func expiredLogin(t *testing.T, provider, endpoint string) (*DefaultCredentials, string, []byte) {
	t.Helper()
	var login string
	switch provider {
	case "claude":
		login = fmt.Sprintf(`{"claudeAiOauth":{"accessToken":"old-access","refreshToken":"old-refresh","expiresAt":%d}}`,
			refreshTestNow.UnixMilli())
	case "codex":
		login = fmt.Sprintf(`{"tokens":{"access_token":%q,"refresh_token":"old-refresh","id_token":"old-id","account_id":"account-1"}}`,
			testJWT(refreshTestNow))
	default:
		t.Fatalf("unknown provider %q", provider)
	}
	path := filepath.Join(t.TempDir(), "login.json")
	if err := os.WriteFile(path, []byte(login), 0o600); err != nil {
		t.Fatal(err)
	}
	store := firstFileStore{Paths: []string{path}}
	return &DefaultCredentials{
		Now:         func() time.Time { return refreshTestNow },
		ClaudeStore: store, ClaudeRefreshURL: endpoint,
		CodexStore: store, CodexRefreshURL: endpoint,
	}, path, []byte(login)
}

func TestFailedTokenRefreshLeavesTheLoginUntouched(t *testing.T) {
	responses := []struct {
		name   string
		status int
		body   string
	}{
		{"rejected refresh token", http.StatusBadRequest, `{"error":"invalid_grant"}`},
		// The status decides, even when the body looks like a token response.
		{"error status with tokens", http.StatusInternalServerError, `{"access_token":"bad-access","refresh_token":"bad-refresh"}`},
		{"success status with an error body", http.StatusOK, `{"error":"temporarily_unavailable"}`},
		{"success status with a web page", http.StatusOK, `<html>Sign in to this network</html>`},
		{"truncated response", http.StatusOK, `{"access_token":"bad-access","refresh_token":"bad-`},
		{"empty access token", http.StatusOK, `{"access_token":"","refresh_token":"bad-refresh"}`},
	}
	for _, provider := range []string{"claude", "codex"} {
		for _, response := range responses {
			t.Run(provider+"/"+response.name, func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(response.status)
					_, _ = w.Write([]byte(response.body))
				}))
				defer server.Close()
				credentials, path, original := expiredLogin(t, provider, server.URL)

				got, err := credentials.Access(t.Context(), provider)
				if err == nil {
					t.Fatal("expected the refresh to fail")
				}
				if got != (Credential{}) {
					t.Fatal("a failed refresh must not hand out a credential")
				}
				if strings.Contains(err.Error(), "old-refresh") {
					t.Fatalf("error quotes the refresh token: %v", err)
				}
				stored, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(stored, original) {
					t.Fatalf("login was rewritten: %s", stored)
				}
			})
		}
	}
}

// A server may renew only the access token. The tokens it leaves out are still
// the user's login and must be kept, not overwritten with empty strings.
func TestTokenRefreshKeepsTokensTheResponseOmits(t *testing.T) {
	for provider, kept := range map[string][]string{
		"claude": {`"refreshToken":"old-refresh"`},
		"codex":  {`"refresh_token": "old-refresh"`, `"id_token": "old-id"`},
	} {
		t.Run(provider, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"access_token":"new-access","expires_in":3600}`))
			}))
			defer server.Close()
			credentials, path, _ := expiredLogin(t, provider, server.URL)

			got, err := credentials.Access(t.Context(), provider)
			if err != nil {
				t.Fatal(err)
			}
			if got.AccessToken != "new-access" {
				t.Fatalf("access token = %q", got.AccessToken)
			}
			stored, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range append(kept, "new-access") {
				if !bytes.Contains(stored, []byte(want)) {
					t.Fatalf("stored login is missing %s: %s", want, stored)
				}
			}
		})
	}
}
