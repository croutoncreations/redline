package api_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/api"
	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/store/storetest"
)

// The service composes the pairing QR itself, so every surface that shows one
// -- the CLI, the menu bar, later iOS -- renders the same code.
//
// The menu-bar app built its own URL from the trusted host and the token, and
// nothing else. When the QR grew relay fields the CLI got them and the sheet
// did not, so every phone paired from the desktop app had no relay and no way
// to know. Two builders of one format is one too many; the service is the
// place that already holds the config, the identity and the token.

func pairingHandler(t *testing.T, cfg config.Config) http.Handler {
	t.Helper()
	return pairingHandlerWithRuntime(t, cfg, config.NewRelayCoordinator(config.ResolvedRelay{
		RelayManagedState: config.RelayManagedState{Mode: config.RelayModeOff},
		Readiness:         config.RelayReadinessOff,
	}))
}

func pairingHandlerWithRuntime(t *testing.T, cfg config.Config, runtime config.RelayRuntime) http.Handler {
	t.Helper()
	db, err := storetest.Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return api.NewServerWithRelayRuntime(cfg, db, func() time.Time { return apiNow }, runtime)
}

func createPairing(t *testing.T, handler http.Handler, cfg config.Config, query string) (int, map[string]any) {
	t.Helper()
	recorder := httptest.NewRecorder()
	// Over loopback, the way the menu-bar app reaches the service. A desktop
	// with no trusted host at all can still mint a code this way, which is the
	// relay-only user's whole situation.
	request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:7436/v1/pairing"+query, nil)
	request.Header.Set("Authorization", "Bearer "+cfg.APIToken)
	request.RemoteAddr = "127.0.0.1:54321"
	handler.ServeHTTP(recorder, request)
	var body map[string]any
	if recorder.Body.Len() > 0 {
		if err := json.NewDecoder(recorder.Body).Decode(&body); err != nil {
			t.Fatalf("decode: %v (%s)", err, recorder.Body.String())
		}
	}
	return recorder.Code, body
}

func fragmentOf(t *testing.T, raw string) url.Values {
	t.Helper()
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	values, err := url.ParseQuery(parsed.EscapedFragment())
	if err != nil {
		t.Fatal(err)
	}
	return values
}

func TestPairingResponseCarriesTheURLForATailnetOnlyDesktop(t *testing.T) {
	cfg := testConfig("http://unused")
	cfg.API.TrustedHosts = []string{"macbook.example.ts.net:8443"}
	cfg.APIToken = "test-token-that-is-at-least-thirty-two-characters"
	handler := pairingHandler(t, cfg)

	code, body := createPairing(t, handler, cfg, "")
	if code != http.StatusCreated {
		t.Fatalf("status = %d body = %v", code, body)
	}
	pairingURL, _ := body["pairing_url"].(string)
	if !strings.HasPrefix(pairingURL, "https://macbook.example.ts.net:8443/pair#") {
		t.Fatalf("pairing_url = %q", pairingURL)
	}
	fragment := fragmentOf(t, pairingURL)
	if fragment.Get("pairing_token") != body["pairing_token"] {
		t.Errorf("the URL must carry the same token the response does")
	}
	if fragment.Has("relay") {
		t.Errorf("no relay is configured, so none may be published")
	}
	routes, _ := body["routes"].([]any)
	if len(routes) != 1 || routes[0] != "direct" {
		t.Errorf("routes = %v, want [direct]", routes)
	}
}

func TestPairingResponseCarriesTheRelayWhenEnabled(t *testing.T) {
	cfg := testConfig("http://unused")
	cfg.Database = filepath.Join(t.TempDir(), "redline.db")
	cfg.API.TrustedHosts = []string{"macbook.example.ts.net:8443"}
	cfg.APIToken = "test-token-that-is-at-least-thirty-two-characters"
	resolved := config.ResolvedRelay{
		RelayManagedState: config.RelayManagedState{Mode: config.RelayModeSelfHosted, URL: "https://relay.example", SessionID: "session-0123456789abcdefghijklmnop"},
		Readiness:         config.RelayReadinessSelfHosted,
		Dial:              true,
		Connected:         true,
	}
	handler := pairingHandlerWithRuntime(t, cfg, config.NewRelayCoordinator(resolved))

	code, body := createPairing(t, handler, cfg, "")
	if code != http.StatusCreated {
		t.Fatalf("status = %d body = %v", code, body)
	}
	fragment := fragmentOf(t, body["pairing_url"].(string))
	if fragment.Get("relay") != "https://relay.example" {
		t.Errorf("relay = %q", fragment.Get("relay"))
	}
	if fragment.Get("session") != resolved.SessionID {
		t.Errorf("session = %q", fragment.Get("session"))
	}
	if fragment.Has("entitlement") {
		t.Errorf("host entitlement leaked into pairing URL: %q", fragment.Get("entitlement"))
	}
	if key := fragment.Get("key"); len(key) != 44 {
		t.Errorf("key should be a base64 32-byte public key, got %q", key)
	}
	routes, _ := body["routes"].([]any)
	if len(routes) != 2 || routes[0] != "direct" || routes[1] != "relay" {
		t.Errorf("routes = %v, want [direct relay]", routes)
	}
}

// A desktop with no trusted host and a relay is the whole point: a user who
// never set up Tailscale.
func TestPairingResponseIsRelayOnlyWithoutATrustedHost(t *testing.T) {
	cfg := testConfig("http://unused")
	cfg.Database = filepath.Join(t.TempDir(), "redline.db")
	cfg.API.TrustedHosts = nil
	cfg.APIToken = "test-token-that-is-at-least-thirty-two-characters"
	resolved := config.ResolvedRelay{
		RelayManagedState: config.RelayManagedState{Mode: config.RelayModeSelfHosted, URL: "https://relay.example", SessionID: "session-0123456789abcdefghijklmnop"},
		Readiness:         config.RelayReadinessSelfHosted,
		Dial:              true,
		Connected:         true,
	}
	handler := pairingHandlerWithRuntime(t, cfg, config.NewRelayCoordinator(resolved))

	code, body := createPairing(t, handler, cfg, "")
	if code != http.StatusCreated {
		t.Fatalf("status = %d body = %v", code, body)
	}
	pairingURL := body["pairing_url"].(string)
	if !strings.HasPrefix(pairingURL, "https://relay/pair#") {
		t.Errorf("a relay-only code uses the sentinel host, got %q", pairingURL)
	}
	routes, _ := body["routes"].([]any)
	if len(routes) != 1 || routes[0] != "relay" {
		t.Errorf("routes = %v, want [relay]", routes)
	}
}

// ?relay_only=1 lets the desktop app offer a "pair over the relay only" choice
// for a user who is on the tailnet now but wants to test the path they will
// use away from home.
func TestPairingResponseHonoursRelayOnly(t *testing.T) {
	cfg := testConfig("http://unused")
	cfg.Database = filepath.Join(t.TempDir(), "redline.db")
	cfg.API.TrustedHosts = []string{"macbook.example.ts.net:8443"}
	cfg.APIToken = "test-token-that-is-at-least-thirty-two-characters"
	resolved := config.ResolvedRelay{
		RelayManagedState: config.RelayManagedState{Mode: config.RelayModeSelfHosted, URL: "https://relay.example", SessionID: "session-0123456789abcdefghijklmnop"},
		Readiness:         config.RelayReadinessSelfHosted,
		Dial:              true,
		Connected:         true,
	}
	handler := pairingHandlerWithRuntime(t, cfg, config.NewRelayCoordinator(resolved))

	_, body := createPairing(t, handler, cfg, "?relay_only=1")
	if !strings.HasPrefix(body["pairing_url"].(string), "https://relay/pair#") {
		t.Errorf("relay_only was ignored: %q", body["pairing_url"])
	}
}

func TestInvalidPairingOverridesDoNotCreateRelayIdentity(t *testing.T) {
	cases := []struct {
		name       string
		query      string
		body       string
		readyRelay bool
	}{
		{name: "host", body: `{"host":"attacker.example.com"}`, readyRelay: true},
		{name: "port", body: `{"port":70000}`, readyRelay: true},
		{name: "relay only without ready relay", query: "?relay_only=1"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			cfg := testConfig("http://unused")
			cfg.Database = filepath.Join(root, "redline.db")
			cfg.Relay.KeypairPath = filepath.Join(root, "relay-identity.json")
			cfg.API.TrustedHosts = []string{"macbook.example.ts.net"}
			cfg.APIToken = "test-token-that-is-at-least-thirty-two-characters"
			runtime := config.ResolvedRelay{
				RelayManagedState: config.RelayManagedState{Mode: config.RelayModeOff},
				Readiness:         config.RelayReadinessOff,
			}
			if tt.readyRelay {
				runtime = config.ResolvedRelay{
					RelayManagedState: config.RelayManagedState{Mode: config.RelayModeSelfHosted, URL: "https://relay.example", SessionID: "session-0123456789abcdefghijklmnop"},
					Readiness:         config.RelayReadinessSelfHosted,
					Dial:              true,
					Connected:         true,
				}
			}
			handler := pairingHandlerWithRuntime(t, cfg, config.NewRelayCoordinator(runtime))
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:7436/v1/pairing"+tt.query, bytes.NewBufferString(tt.body))
			request.Header.Set("Authorization", "Bearer "+cfg.APIToken)
			if tt.body != "" {
				request.Header.Set("Content-Type", "application/json")
			}
			handler.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
			}
			if _, err := os.Stat(cfg.Relay.KeypairPath); !os.IsNotExist(err) {
				t.Fatalf("identity file was created: %v", err)
			}
		})
	}
}

func TestPairingIdentityFailuresAreInternalAndMintNothing(t *testing.T) {
	root := t.TempDir()
	cfg := testConfig("http://unused")
	cfg.Database = filepath.Join(root, "redline.db")
	cfg.Relay.KeypairPath = filepath.Join(root, "relay-identity.json")
	cfg.APIToken = "test-token-that-is-at-least-thirty-two-characters"
	if err := os.WriteFile(cfg.Relay.KeypairPath, []byte("not a keypair"), 0o600); err != nil {
		t.Fatal(err)
	}
	runtime := config.NewRelayCoordinator(config.ResolvedRelay{
		RelayManagedState: config.RelayManagedState{Mode: config.RelayModeSelfHosted, URL: "https://relay.example", SessionID: "session-0123456789abcdefghijklmnop"},
		Readiness:         config.RelayReadinessSelfHosted,
		Dial:              true,
		Connected:         true,
	})
	handler := pairingHandlerWithRuntime(t, cfg, runtime)

	code, body := createPairing(t, handler, cfg, "?relay_only=1")
	if code != http.StatusInternalServerError || !strings.Contains(body["error"].(string), "pairing identity") {
		t.Fatalf("status=%d body=%v", code, body)
	}
}

func TestRelayRuntimeUpdateIsUsedConsistentlyByPairing(t *testing.T) {
	cfg := testConfig("http://unused")
	cfg.Database = filepath.Join(t.TempDir(), "redline.db")
	cfg.APIToken = "test-token-that-is-at-least-thirty-two-characters"
	runtime := config.NewRelayCoordinator(config.ResolvedRelay{
		RelayManagedState: config.RelayManagedState{Mode: config.RelayModeHosted, URL: config.DefaultHostedRelayURL, SessionID: "session-0123456789abcdefghijklmnop"},
		Readiness:         config.RelayReadinessNeedsLicense,
	})
	handler := pairingHandlerWithRuntime(t, cfg, runtime)
	runtime.Update(config.ResolvedRelay{
		RelayManagedState: config.RelayManagedState{Mode: config.RelayModeSelfHosted, URL: "https://relay.example", SessionID: "session-0123456789abcdefghijklmnop"},
		Readiness:         config.RelayReadinessSelfHosted,
		Dial:              true,
		Connected:         true,
	})

	code, body := createPairing(t, handler, cfg, "?relay_only=1")
	if code != http.StatusCreated || body["relay_status"] != string(config.RelayReadinessSelfHosted) {
		t.Fatalf("status=%d body=%v", code, body)
	}
	fragment := fragmentOf(t, body["pairing_url"].(string))
	if fragment.Get("relay") != "https://relay.example" || fragment.Get("session") != "session-0123456789abcdefghijklmnop" {
		t.Fatalf("pairing fragment=%v", fragment)
	}
}

// With neither a trusted host nor a relay there is nowhere to send a phone.
// The token is still minted -- the web /pair page redeems it from a browser on
// this machine -- but no URL is offered, and the caller is told why.
func TestPairingResponseOmitsTheURLWhenNoRouteExists(t *testing.T) {
	cfg := testConfig("http://unused")
	cfg.API.TrustedHosts = nil
	cfg.APIToken = "test-token-that-is-at-least-thirty-two-characters"
	handler := pairingHandler(t, cfg)

	code, body := createPairing(t, handler, cfg, "")
	if code != http.StatusCreated {
		t.Fatalf("status = %d body = %v", code, body)
	}
	if _, present := body["pairing_url"]; present {
		t.Errorf("no route means no URL, got %v", body["pairing_url"])
	}
	if body["pairing_token"] == "" {
		t.Errorf("the token itself is still useful to the web pair page")
	}
	routes, _ := body["routes"].([]any)
	if len(routes) != 0 {
		t.Errorf("routes = %v, want none", routes)
	}
}

// A trusted host may now carry a port, and requests must still match it.
//
// allowedHost stripped the port from the incoming Host header and compared
// the bare name against the configured entry verbatim -- so the moment a
// port went into the config, every request from the tailnet was refused as
// untrusted. Config validation and request matching have to agree on what an
// entry means.
func TestTrustedHostWithAPortStillAdmitsRequests(t *testing.T) {
	cfg := testConfig("http://unused")
	cfg.API.TrustedHosts = []string{"macbook.example.ts.net:8443"}
	cfg.APIToken = "test-token-that-is-at-least-thirty-two-characters"
	handler := pairingHandler(t, cfg)

	for _, hostHeader := range []string{"macbook.example.ts.net:8443", "macbook.example.ts.net"} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, "https://"+hostHeader+"/v1/dashboard", nil)
		request.Header.Set("Authorization", "Bearer "+cfg.APIToken)
		request.Header.Set("X-Forwarded-Proto", "https")
		request.RemoteAddr = "100.101.102.103:54321"
		handler.ServeHTTP(recorder, request)
		if recorder.Code == http.StatusForbidden {
			t.Errorf("Host %q was refused against trusted entry with a port: %s", hostHeader, recorder.Body.String())
		}
	}
}

// The pairing sheet asks whether its code has been used.
//
// A scanned code is spent -- the token is single-use -- so leaving the QR on
// screen after a successful scan shows a dead code and says nothing about
// whether the phone got in. The sheet polls this and swaps the code for a
// confirmation the moment the redeem lands.
func pairingStatus(t *testing.T, handler http.Handler, cfg config.Config, pairingToken string) (int, string) {
	t.Helper()
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:7436/v1/pairing/status", nil)
	request.Header.Set("Authorization", "Bearer "+cfg.APIToken)
	// In a header rather than the path or query: the token is a full-access
	// credential for the next ten minutes, and paths land in access logs.
	request.Header.Set("X-Redline-Pairing-Token", pairingToken)
	request.RemoteAddr = "127.0.0.1:54321"
	handler.ServeHTTP(recorder, request)
	var body struct {
		Status string `json:"status"`
	}
	json.Unmarshal(recorder.Body.Bytes(), &body)
	return recorder.Code, body.Status
}

func redeem(t *testing.T, handler http.Handler, pairingToken string) int {
	t.Helper()
	recorder := httptest.NewRecorder()
	body := strings.NewReader(`{"pairing_token":"` + pairingToken + `"}`)
	request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:7436/v1/pairing/redeem", body)
	request.Header.Set("Content-Type", "application/json")
	request.RemoteAddr = "127.0.0.1:54321"
	handler.ServeHTTP(recorder, request)
	return recorder.Code
}

func TestPairingStatusFollowsTheTokenThroughItsLife(t *testing.T) {
	cfg := testConfig("http://unused")
	cfg.API.TrustedHosts = []string{"macbook.example.ts.net:8443"}
	cfg.APIToken = "test-token-that-is-at-least-thirty-two-characters"
	handler := pairingHandler(t, cfg)

	_, minted := createPairing(t, handler, cfg, "")
	token := minted["pairing_token"].(string)

	if code, status := pairingStatus(t, handler, cfg, token); code != http.StatusOK || status != "pending" {
		t.Fatalf("fresh token: %d %q, want 200 pending", code, status)
	}
	if code := redeem(t, handler, token); code != http.StatusNoContent {
		t.Fatalf("redeem: %d", code)
	}
	if code, status := pairingStatus(t, handler, cfg, token); code != http.StatusOK || status != "redeemed" {
		t.Fatalf("after redeem: %d %q, want 200 redeemed", code, status)
	}
}

// A token the service never issued, or has forgotten, is reported as such --
// not as "pending", which would leave the sheet waiting forever.
func TestPairingStatusOfAnUnknownTokenIsExpired(t *testing.T) {
	cfg := testConfig("http://unused")
	cfg.API.TrustedHosts = []string{"macbook.example.ts.net:8443"}
	cfg.APIToken = "test-token-that-is-at-least-thirty-two-characters"
	handler := pairingHandler(t, cfg)

	if code, status := pairingStatus(t, handler, cfg, "never-issued"); code != http.StatusOK || status != "expired" {
		t.Fatalf("unknown token: %d %q, want 200 expired", code, status)
	}
}

// Asking about a code requires the desktop's own credential, like minting one.
// The pairing token alone must not be enough: it is meant to be spent by a
// phone, not to unlock questions on the desktop.
func TestPairingStatusRequiresTheAPIToken(t *testing.T) {
	cfg := testConfig("http://unused")
	cfg.API.TrustedHosts = []string{"macbook.example.ts.net:8443"}
	cfg.APIToken = "test-token-that-is-at-least-thirty-two-characters"
	handler := pairingHandler(t, cfg)
	_, minted := createPairing(t, handler, cfg, "")

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:7436/v1/pairing/status", nil)
	request.Header.Set("X-Redline-Pairing-Token", minted["pairing_token"].(string))
	request.RemoteAddr = "127.0.0.1:54321"
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status without the API token: %d", recorder.Code)
	}
}

// Redeemed is remembered past the token's own expiry, or a redeem in the last
// second races the sheet's next poll and reads as expired.
func TestPairingStatusRemembersARedeemAfterTheTokenWouldHaveExpired(t *testing.T) {
	cfg := testConfig("http://unused")
	cfg.API.TrustedHosts = []string{"macbook.example.ts.net:8443"}
	cfg.APIToken = "test-token-that-is-at-least-thirty-two-characters"
	db, err := storetest.Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	current := apiNow
	handler := api.NewServer(cfg, db, func() time.Time { return current })

	_, minted := createPairing(t, handler, cfg, "")
	token := minted["pairing_token"].(string)
	// Redeemed just inside the ten minutes.
	current = apiNow.Add(9*time.Minute + 59*time.Second)
	if code := redeem(t, handler, token); code != http.StatusNoContent {
		t.Fatalf("redeem: %d", code)
	}
	// The sheet polls a few seconds later, after the token's own expiry.
	current = apiNow.Add(10*time.Minute + 5*time.Second)
	if _, status := pairingStatus(t, handler, cfg, token); status != "redeemed" {
		t.Fatalf("a redeem must be remembered past expiry, got %q", status)
	}
	// But not forever.
	current = apiNow.Add(12 * time.Minute)
	if _, status := pairingStatus(t, handler, cfg, token); status != "expired" {
		t.Fatalf("a redeem is remembered for a minute, not for good; got %q", status)
	}
}
