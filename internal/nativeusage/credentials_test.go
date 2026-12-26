package nativeusage

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCodexCredentialsRefreshNearExpiryAndPreserveFile(t *testing.T) {
	now := time.Date(2026, 7, 22, 18, 0, 0, 0, time.UTC)
	oldAccessToken := testJWT(now.Add(5 * time.Minute))
	original := []byte(fmt.Sprintf(`{
  "unknown":{"keep":true},
  "tokens":{
    "access_token":%q,
    "refresh_token":"old-refresh",
    "id_token":"old-id",
    "account_id":"account-1",
    "future_field":"preserve"
  },
  "last_refresh":"old-time"
}`, oldAccessToken))
	store := &memorySecretStore{value: original}

	type refreshRequest struct {
		method       string
		contentType  string
		grantType    string
		clientID     string
		refreshToken string
	}
	requests := make(chan refreshRequest, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		select {
		case requests <- refreshRequest{
			method: r.Method, contentType: r.Header.Get("Content-Type"),
			grantType: r.Form.Get("grant_type"), clientID: r.Form.Get("client_id"),
			refreshToken: r.Form.Get("refresh_token"),
		}:
		default:
			http.Error(w, "unexpected second refresh", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"new-access","refresh_token":"new-refresh","id_token":"new-id"}`))
	}))
	defer server.Close()

	credentials := &DefaultCredentials{
		HTTPClient: server.Client(), Now: func() time.Time { return now },
		CodexStore: store, CodexRefreshURL: server.URL,
	}
	got, err := credentials.Access(context.Background(), "codex")
	if err != nil {
		t.Fatal(err)
	}
	if got.AccessToken != "new-access" || got.AccountID != "account-1" {
		t.Fatal("expected refreshed token and preserved account")
	}
	var request refreshRequest
	select {
	case request = <-requests:
	default:
		t.Fatal("expected a refresh request at the five-minute boundary")
	}
	if request.method != http.MethodPost || request.contentType != "application/x-www-form-urlencoded" ||
		request.grantType != "refresh_token" || request.clientID != codexClientID ||
		request.refreshToken != "old-refresh" {
		t.Fatal("refresh request did not match the expected form")
	}
	if store.swaps != 1 {
		t.Fatalf("credential swaps = %d, want 1", store.swaps)
	}

	var stored map[string]any
	if err := json.Unmarshal(store.value, &stored); err != nil {
		t.Fatalf("stored credentials are invalid JSON: %v", err)
	}
	tokens, ok := stored["tokens"].(map[string]any)
	if !ok {
		t.Fatal("missing token object")
	}
	if tokens["access_token"] != "new-access" || tokens["refresh_token"] != "new-refresh" ||
		tokens["id_token"] != "new-id" || tokens["account_id"] != "account-1" ||
		tokens["future_field"] != "preserve" {
		t.Fatal("refreshed token fields or preserved metadata differ")
	}
	if unknown, ok := stored["unknown"].(map[string]any); !ok || unknown["keep"] != true {
		t.Fatalf("unknown fields were not preserved: %#v", stored["unknown"])
	}
	if stored["last_refresh"] != now.Format(time.RFC3339Nano) {
		t.Fatalf("last_refresh = %#v, want %q", stored["last_refresh"], now.Format(time.RFC3339Nano))
	}
}

func TestCodexCredentialsDoNotRefreshFreshToken(t *testing.T) {
	now := time.Date(2026, 7, 22, 18, 0, 0, 0, time.UTC)
	accessToken := testJWT(now.Add(5*time.Minute + time.Second))
	store := &memorySecretStore{value: []byte(fmt.Sprintf(
		`{"tokens":{"access_token":%q,"refresh_token":"refresh","account_id":"account-1"}}`,
		accessToken,
	))}
	credentials := &DefaultCredentials{
		Now: func() time.Time { return now }, CodexStore: store,
		CodexRefreshURL: "://refresh-must-not-be-called",
	}

	got, err := credentials.Access(context.Background(), "codex")
	if err != nil {
		t.Fatal(err)
	}
	if got.AccessToken != accessToken || got.AccountID != "account-1" {
		t.Fatal("fresh credential or account changed unexpectedly")
	}
	if store.swaps != 0 {
		t.Fatalf("credential swaps = %d, want 0", store.swaps)
	}
}

func testJWT(expiresAt time.Time) string {
	payload := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"exp":%d}`, expiresAt.Unix())))
	return "header." + payload + ".signature"
}

func TestClaudeCredentialsRefreshAndPersistWithCompareAndSwap(t *testing.T) {
	now := time.Date(2026, 7, 22, 18, 0, 0, 0, time.UTC)
	store := &memorySecretStore{value: []byte(`{"unknown":{"keep":true},"claudeAiOauth":{"accessToken":"old","refreshToken":"refresh","expiresAt":1784743200000,"subscriptionType":"max","scopes":["user:profile"],"futureField":"preserve"}}`)}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/json" {
			t.Fatalf("content type=%q", r.Header.Get("Content-Type"))
		}
		_, _ = w.Write([]byte(`{"access_token":"new","refresh_token":"next","expires_in":3600}`))
	}))
	defer server.Close()
	credentials := &DefaultCredentials{HTTPClient: server.Client(), Now: func() time.Time { return now }, ClaudeStore: store, ClaudeRefreshURL: server.URL}
	got, err := credentials.Access(context.Background(), "claude")
	if err != nil || got.AccessToken != "new" || store.swaps != 1 || !bytes.Contains(store.value, []byte(`"refreshToken":"next"`)) ||
		!bytes.Contains(store.value, []byte(`"futureField":"preserve"`)) || !bytes.Contains(store.value, []byte(`"keep":true`)) {
		t.Fatalf("credential=%#v err=%v swaps=%d stored=%s", got, err, store.swaps, store.value)
	}
}

// Plan identifiers never gate access: Redline reads limits from usage windows,
// so renamed (Ultra, Max), legacy (max_20x, max_5x), unknown, or retyped plan
// fields must all yield the token and survive a refresh untouched.
func TestClaudeCredentialsIgnorePlanIdentifiers(t *testing.T) {
	now := time.Date(2026, 10, 30, 18, 0, 0, 0, time.UTC)
	for _, plan := range []string{
		`"subscriptionType":"ultra","rateLimitTier":"default_claude_ultra"`,
		`"subscriptionType":"max","rateLimitTier":"default_claude_max_20x"`,
		`"subscriptionType":"max","rateLimitTier":"default_claude_max_5x"`,
		`"subscriptionType":"max","rateLimitTier":"default_claude_max"`,
		`"subscriptionType":"pro","rateLimitTier":"default_claude_pro"`,
		`"subscriptionType":"galaxy_brain","rateLimitTier":"tier_from_the_future"`,
		`"subscriptionType":null,"rateLimitTier":null`,
		`"subscriptionType":{"name":"Ultra"},"rateLimitTier":20`,
	} {
		t.Run(plan, func(t *testing.T) {
			live := &memorySecretStore{value: []byte(`{"claudeAiOauth":{"accessToken":"live","expiresAt":1793469600000,` + plan + `}}`)}
			credentials := &DefaultCredentials{Now: func() time.Time { return now }, ClaudeStore: live}
			if got, err := credentials.AccessWithoutRefresh(context.Background(), "claude"); err != nil || got.AccessToken != "live" {
				t.Fatalf("read-only credential=%#v err=%v", got, err)
			}

			expiring := &memorySecretStore{value: []byte(`{"claudeAiOauth":{"accessToken":"old","refreshToken":"refresh","expiresAt":1793383260000,` + plan + `}}`)}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"access_token":"new","refresh_token":"next","expires_in":3600}`))
			}))
			defer server.Close()
			credentials = &DefaultCredentials{HTTPClient: server.Client(), Now: func() time.Time { return now }, ClaudeStore: expiring, ClaudeRefreshURL: server.URL}
			if got, err := credentials.Access(context.Background(), "claude"); err != nil || got.AccessToken != "new" {
				t.Fatalf("refreshed credential=%#v err=%v", got, err)
			}
			if !bytes.Contains(expiring.value, []byte(`"refreshToken":"next"`)) {
				t.Fatalf("refresh not persisted: %s", expiring.value)
			}
			var stored, original map[string]map[string]any
			if err := json.Unmarshal(expiring.value, &stored); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(`{"claudeAiOauth":{`+plan+`}}`), &original); err != nil {
				t.Fatal(err)
			}
			for key, want := range original["claudeAiOauth"] {
				if got := fmt.Sprint(stored["claudeAiOauth"][key]); got != fmt.Sprint(want) {
					t.Fatalf("%s = %s, want %v preserved", key, got, want)
				}
			}
		})
	}
}

func TestAccessWithoutRefreshNeverRotatesSharedClaudeToken(t *testing.T) {
	now := time.Date(2026, 7, 22, 18, 0, 0, 0, time.UTC)
	original := []byte(`{"claudeAiOauth":{"accessToken":"old","refreshToken":"refresh","expiresAt":1784743200000}}`)
	store := &memorySecretStore{value: append([]byte(nil), original...)}
	refreshCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		refreshCalls++
		_, _ = w.Write([]byte(`{"access_token":"new","refresh_token":"next","expires_in":3600}`))
	}))
	defer server.Close()
	credentials := &DefaultCredentials{HTTPClient: server.Client(), Now: func() time.Time { return now }, ClaudeStore: store, ClaudeRefreshURL: server.URL}
	if _, err := credentials.AccessWithoutRefresh(context.Background(), "claude"); err == nil {
		t.Fatal("a near-expiry token should be reported unavailable, not refreshed")
	}
	if refreshCalls != 0 || store.swaps != 0 || !bytes.Equal(store.value, original) {
		t.Fatalf("refresh calls=%d swaps=%d: the shared credential was touched", refreshCalls, store.swaps)
	}
	fresh := &memorySecretStore{value: []byte(`{"claudeAiOauth":{"accessToken":"live","expiresAt":1784757600000}}`)}
	credentials.ClaudeStore = fresh
	got, err := credentials.AccessWithoutRefresh(context.Background(), "claude")
	if err != nil || got.AccessToken != "live" {
		t.Fatalf("credential=%#v err=%v", got, err)
	}
}

// When Claude Code is signed out, the error is what a person sees on every
// Redline surface, so it must say what happened and the one command that
// fixes it -- not "credentials are invalid", which reads like Redline's bug.
func TestSignedOutClaudeSaysSoAndHowToSignIn(t *testing.T) {
	cases := map[string]secretStore{
		// What a sign-out actually leaves: the keychain item stays, emptied.
		"emptied credential": &memorySecretStore{value: []byte(`{"claudeAiOauth":{"accessToken":"","refreshToken":"","expiresAt":0,"subscriptionType":"max"}}`)},
		// What the keychain and file stores report for an item that is not there.
		"missing keychain item": failingSecretStore{err: fmt.Errorf("keychain item %q: %w", "Claude Code-credentials", errNoCredential)},
		"missing file":          failingSecretStore{err: fmt.Errorf("open: %w", os.ErrNotExist)},
		"expired, no refresh":   &memorySecretStore{value: []byte(`{"claudeAiOauth":{"accessToken":"old","refreshToken":"","expiresAt":1}}`)},
	}
	for name, store := range cases {
		t.Run(name, func(t *testing.T) {
			credentials := &DefaultCredentials{Now: func() time.Time { return time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC) }, ClaudeStore: store}
			for access, call := range map[string]func() (Credential, error){
				"Access":               func() (Credential, error) { return credentials.Access(context.Background(), "claude") },
				"AccessWithoutRefresh": func() (Credential, error) { return credentials.AccessWithoutRefresh(context.Background(), "claude") },
			} {
				_, err := call()
				if err == nil || !errors.Is(err, ErrSignedOut) {
					t.Fatalf("%s: err = %v, want ErrSignedOut", access, err)
				}
				for _, want := range []string{"Claude Code is signed out", "claude auth login"} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("%s: %q does not say %q", access, err.Error(), want)
					}
				}
			}
		})
	}
}

func TestAccessWithoutRefreshNeverRotatesSharedCodexToken(t *testing.T) {
	now := time.Date(2026, 7, 22, 18, 0, 0, 0, time.UTC)
	for _, remaining := range []time.Duration{-time.Minute, 5 * time.Minute, time.Hour} {
		t.Run(remaining.String(), func(t *testing.T) {
			token := "header." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"exp":%d}`, now.Add(remaining).Unix()))) + ".signature"
			original := []byte(fmt.Sprintf(`{"tokens":{"access_token":%q,"refresh_token":"refresh","account_id":"account"}}`, token))
			store := &memorySecretStore{value: append([]byte(nil), original...)}
			refreshCalls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				refreshCalls++
				_, _ = w.Write([]byte(`{"access_token":"new","refresh_token":"next"}`))
			}))
			defer server.Close()
			credentials := &DefaultCredentials{HTTPClient: server.Client(), Now: func() time.Time { return now }, CodexStore: store, CodexRefreshURL: server.URL}
			got, err := credentials.AccessWithoutRefresh(context.Background(), "codex")
			if refreshCalls != 0 || store.swaps != 0 || !bytes.Equal(store.value, original) {
				t.Fatalf("refresh calls=%d swaps=%d: the shared credential was touched", refreshCalls, store.swaps)
			}
			if remaining <= 5*time.Minute {
				if err == nil || got.AccessToken != "" {
					t.Fatalf("near-expiry token should be unavailable: credential=%#v err=%v", got, err)
				}
			} else if err != nil || got.AccessToken != token || got.AccountID != "account" {
				t.Fatalf("credential=%#v err=%v", got, err)
			}
		})
	}
}

// The real macOS store is read-only. An expired credential with no refresh
// token is signed out there too; the read-only check must not get first say
// and hide it behind "requires refresh".
func TestExpiredWithoutRefreshIsSignedOutOnAReadOnlyStore(t *testing.T) {
	store := plainSecretStore{value: []byte(`{"claudeAiOauth":{"accessToken":"old","refreshToken":"","expiresAt":1}}`)}
	credentials := &DefaultCredentials{Now: func() time.Time { return time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC) }, ClaudeStore: store}
	if _, err := credentials.Access(context.Background(), "claude"); !errors.Is(err, ErrSignedOut) {
		t.Fatalf("Access: err = %v, want ErrSignedOut", err)
	}
	if _, err := credentials.AccessWithoutRefresh(context.Background(), "claude"); !errors.Is(err, ErrSignedOut) {
		t.Fatalf("AccessWithoutRefresh: err = %v, want ErrSignedOut", err)
	}
}

// plainSecretStore can only be read, like the macOS keychain store.
type plainSecretStore struct{ value []byte }

func (s plainSecretStore) Read(context.Context) ([]byte, error) { return s.value, nil }

// A credential file that cannot be reached -- a directory without permission
// -- is not a sign-out, and logging in would not fix it.
func TestUnreachableCredentialFileIsNotReportedSignedOut(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := filepath.Join(t.TempDir(), "claude")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, ".credentials.json")
	if err := os.WriteFile(path, []byte(`{"claudeAiOauth":{"accessToken":"live"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	credentials := &DefaultCredentials{ClaudeStore: firstFileStore{Paths: []string{path}}}
	_, err := credentials.Access(context.Background(), "claude")
	if err == nil || errors.Is(err, ErrSignedOut) {
		t.Fatalf("err = %v, want a non-signed-out error", err)
	}
	// A file that genuinely is not there still is a sign-out.
	missing := &DefaultCredentials{ClaudeStore: firstFileStore{Paths: []string{filepath.Join(t.TempDir(), "absent.json")}}}
	if _, err := missing.Access(context.Background(), "claude"); !errors.Is(err, ErrSignedOut) {
		t.Fatalf("missing file: err = %v, want ErrSignedOut", err)
	}
}

// A keychain that exists but cannot be read -- locked, or access denied -- is
// not a sign-out, and logging in again would not fix it.
func TestUnreadableKeychainIsNotReportedSignedOut(t *testing.T) {
	credentials := &DefaultCredentials{ClaudeStore: failingSecretStore{err: errors.New("read keychain item: exit status 51")}}
	_, err := credentials.Access(context.Background(), "claude")
	if err == nil || errors.Is(err, ErrSignedOut) {
		t.Fatalf("err = %v, want a non-signed-out error", err)
	}
}

// A near-expiry token that still has a refresh token is not signed out:
// AccessWithoutRefresh declines to rotate it, but the next Claude Code
// session will. Calling that "signed out" would send people to log in for
// nothing.
func TestNearExpiryWithRefreshTokenIsNotReportedSignedOut(t *testing.T) {
	store := &memorySecretStore{value: []byte(`{"claudeAiOauth":{"accessToken":"old","refreshToken":"refresh","expiresAt":1}}`)}
	credentials := &DefaultCredentials{Now: func() time.Time { return time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC) }, ClaudeStore: store}
	_, err := credentials.AccessWithoutRefresh(context.Background(), "claude")
	if err == nil || errors.Is(err, ErrSignedOut) {
		t.Fatalf("err = %v, want a non-signed-out error", err)
	}
}

type failingSecretStore struct{ err error }

func (s failingSecretStore) Read(context.Context) ([]byte, error) { return nil, s.err }

func TestCredentialRefreshRejectsConcurrentReplacement(t *testing.T) {
	now := time.Date(2026, 7, 22, 18, 0, 0, 0, time.UTC)
	store := &memorySecretStore{value: []byte(`{"claudeAiOauth":{"accessToken":"old","refreshToken":"refresh","expiresAt":1784743200000}}`), changeBeforeSwap: true}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"new","expires_in":3600}`))
	}))
	defer server.Close()
	credentials := &DefaultCredentials{HTTPClient: server.Client(), Now: func() time.Time { return now }, ClaudeStore: store, ClaudeRefreshURL: server.URL}
	if _, err := credentials.Access(context.Background(), "claude"); err == nil {
		t.Fatal("expected concurrent credential replacement error")
	}
}

func TestFirstFileStoreCompareAndSwap(t *testing.T) {
	t.Run("replaces matching credential and preserves permissions", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "auth.json")
		original := []byte(`{"tokens":{"access_token":"old"}}`)
		updated := []byte(`{"tokens":{"access_token":"new"}}`)
		if err := os.WriteFile(path, original, 0o640); err != nil {
			t.Fatal(err)
		}
		store := firstFileStore{Paths: []string{path}}

		if err := store.CompareAndSwap(t.Context(), original, updated); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, updated) {
			t.Fatalf("credential = %s, want %s", got, updated)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := info.Mode().Perm(), os.FileMode(0o640); got != want {
			t.Fatalf("credential permissions = %v, want %v", got, want)
		}
	})

	t.Run("rejects concurrent replacement without overwriting it", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "auth.json")
		original := []byte(`{"tokens":{"access_token":"old"}}`)
		replacement := []byte(`{"tokens":{"access_token":"other-process"}}`)
		updated := []byte(`{"tokens":{"access_token":"redline-refresh"}}`)
		if err := os.WriteFile(path, original, 0o600); err != nil {
			t.Fatal(err)
		}
		store := firstFileStore{Paths: []string{path}}
		observed, err := store.Read(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, replacement, 0o600); err != nil {
			t.Fatal(err)
		}

		err = store.CompareAndSwap(t.Context(), observed, updated)
		if !errors.Is(err, errCredentialsChanged) {
			t.Fatalf("CompareAndSwap error = %v, want %v", err, errCredentialsChanged)
		}
		got, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if !bytes.Equal(got, replacement) {
			t.Fatalf("credential = %s, want concurrent replacement %s", got, replacement)
		}
	})
}

type memorySecretStore struct {
	value            []byte
	swaps            int
	changeBeforeSwap bool
}

func (s *memorySecretStore) Read(context.Context) ([]byte, error) {
	return append([]byte(nil), s.value...), nil
}
func (s *memorySecretStore) CompareAndSwap(_ context.Context, old, updated []byte) error {
	if s.changeBeforeSwap {
		s.value = []byte(`{"replacement":true}`)
	}
	if !bytes.Equal(s.value, old) {
		return errCredentialsChanged
	}
	s.value = append([]byte(nil), updated...)
	s.swaps++
	return nil
}

// A failed token refresh is the 2am error: it must name the endpoint and the
// OAuth error code, and must never echo anything else from the response body.
func TestRefreshFailureNamesEndpointAndCodeWithoutLeakingBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"refresh token SECRET-RT revoked"}`))
	}))
	defer server.Close()
	store := &memorySecretStore{value: []byte(`{"claudeAiOauth":{"accessToken":"old","refreshToken":"SECRET-RT","expiresAt":1}}`)}
	credentials := &DefaultCredentials{
		Now:              func() time.Time { return time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC) },
		ClaudeStore:      store,
		ClaudeRefreshURL: server.URL + "/v1/oauth/token?secret=SECRET-Q",
	}
	_, err := credentials.Access(context.Background(), "claude")
	if err == nil {
		t.Fatal("want refresh error")
	}
	for _, want := range []string{"refresh Claude token", "POST", "/v1/oauth/token", "HTTP 400", "invalid_grant"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q does not mention %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "SECRET") {
		t.Errorf("error leaks response body or query: %q", err)
	}
}

func TestInvalidCredentialFilesSayWhatIsWrongWithoutQuotingThem(t *testing.T) {
	claude := &DefaultCredentials{ClaudeStore: &memorySecretStore{value: []byte(`{"claudeAiOauth":{"accessToken":"SECRET-AT"`)}}
	_, err := claude.Access(context.Background(), "claude")
	if err == nil || !strings.Contains(err.Error(), "not valid JSON") || !strings.Contains(err.Error(), "claude auth login") || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("claude err = %v", err)
	}
	codex := &DefaultCredentials{CodexStore: &memorySecretStore{value: []byte(`{"tokens":{"refresh_token":"SECRET-RT"}}`)}}
	_, err = codex.Access(context.Background(), "codex")
	if err == nil || !strings.Contains(err.Error(), "tokens.access_token") || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("codex err = %v", err)
	}
}

func TestFirstFileStoreErrorsNamePaths(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "a.json")
	store := firstFileStore{Paths: []string{missing, filepath.Join(dir, "b.json")}}
	_, err := store.Read(context.Background())
	if !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), missing) {
		t.Fatalf("err = %v, want ErrNotExist naming %s", err, missing)
	}
	present := filepath.Join(dir, "auth.json")
	if err := os.WriteFile(present, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	err = firstFileStore{Paths: []string{present}}.CompareAndSwap(context.Background(), []byte("stale"), []byte("two"))
	if !errors.Is(err, errCredentialsChanged) || !strings.Contains(err.Error(), present) {
		t.Fatalf("err = %v, want errCredentialsChanged naming %s", err, present)
	}
}

func TestRefreshDiagnosticsRedactUntrustedValues(t *testing.T) {
	if got := oauthErrorCode([]byte(`{"error":"secret123","error_description":"expired"}`)); got != "" {
		t.Errorf("echoed an unknown error value")
	}
	if got := endpointLabel("https://user:secret@example.org/secret?key=secret"); got != "example.org" {
		t.Errorf("expected only the host for a custom endpoint")
	}
	var doc struct {
		Count int `json:"count"`
	}
	err := json.Unmarshal([]byte(`{"count":9999999999999999999999999}`), &doc)
	if err == nil || strings.Contains(describeJSONError(err), "99999") {
		t.Error("numeric contents appeared in the diagnostic")
	}
	d := &DefaultCredentials{}
	for _, address := range []string{"://secret", "invalid://example.org/oauth/token?key=secret"} {
		if _, err := d.request(t.Context(), http.MethodPost, address, "application/json", nil); err == nil || strings.Contains(err.Error(), "secret") {
			t.Error("invalid endpoint or transport error not redacted")
		}
	}
}
