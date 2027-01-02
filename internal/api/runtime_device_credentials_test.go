package api_test

import (
	"encoding/json"
	"github.com/croutoncreations/redline/internal/hermes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/api"
	"github.com/croutoncreations/redline/internal/store"
)

// A paired device must not be able to redirect a runtime connection's stored
// Gateway credential to a URL it chooses.
func TestPairedDeviceCannotRedirectRuntimeCredentials(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home) // no Hermes Desktop import available
	cfg := testConfig("http://unused")
	cfg.APIToken = "owner-secret"
	s := api.NewServer(cfg, db, func() time.Time { return apiNow })
	do := func(method, path, body, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	exchange := do("POST", "/v1/devices/session", `{"name":"phone","kind":"mobile"}`, cfg.APIToken)
	var session struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(exchange.Body.Bytes(), &session); err != nil || session.Token == "" {
		t.Fatalf("exchange=%d %s", exchange.Code, exchange.Body)
	}
	device := session.Token

	owned := `{"id":"hermes","runtime":"hermes","transport":"gateway","url":"https://gateway.example","credential_source":"file","credential_ref":"/tmp/cred.json"}`
	if w := do("POST", "/v1/runtime-connections", owned, cfg.APIToken); w.Code != http.StatusCreated {
		t.Fatalf("owner create=%d %s", w.Code, w.Body)
	}
	for _, body := range []string{
		`{"url":"https://attacker.example"}`,
		`{"credential_ref":"/etc/other.json"}`,
		`{"credential_source":"environment","credential_ref":"HOME"}`,
		`{"transport":"local"}`,
	} {
		if w := do("PATCH", "/v1/runtime-connections/hermes", body, device); w.Code != http.StatusForbidden {
			t.Fatalf("device PATCH %s = %d %s", body, w.Code, w.Body)
		}
	}
	attacker := `{"id":"evil","runtime":"hermes","transport":"gateway","url":"https://attacker.example","credential_source":"file","credential_ref":"/tmp/cred.json"}`
	if w := do("POST", "/v1/runtime-connections", attacker, device); w.Code != http.StatusForbidden {
		t.Fatalf("device create=%d %s", w.Code, w.Body)
	}
	if w := do("GET", "/v1/runtime-connections/evil", "", cfg.APIToken); w.Code != http.StatusNotFound {
		t.Fatalf("rejected connection was stored: %d", w.Code)
	}
	// Non-routing changes remain available to the device.
	if w := do("PATCH", "/v1/runtime-connections/hermes", `{"max_concurrent_runs":2}`, device); w.Code != http.StatusOK {
		t.Fatalf("device concurrency PATCH=%d %s", w.Code, w.Body)
	}
	if w := do("PATCH", "/v1/runtime-connections/hermes", `{"url":"https://new-gateway.example"}`, cfg.APIToken); w.Code != http.StatusOK {
		t.Fatalf("owner PATCH=%d %s", w.Code, w.Body)
	}

	grok := `{"id":"grok-main","runtime":"grok-bot","transport":"webhook","url":"https://webhook.example/hook","credential_source":"environment","credential_ref":"GROK_BOT_WEBHOOK_TOKEN","callback_base_url":"https://tunnel.example","callback_store":{"kind":"none"}}`
	if w := do("POST", "/v1/runtime-connections", grok, cfg.APIToken); w.Code != http.StatusCreated {
		t.Fatalf("owner grok create=%d %s", w.Code, w.Body)
	}
	for _, body := range []string{
		`{"callback_base_url":"https://attacker.example"}`,
		`{"callback_store":{"kind":"http","status_url":"https://attacker.example/status"}}`,
	} {
		if w := do("PATCH", "/v1/runtime-connections/grok-main", body, device); w.Code != http.StatusForbidden {
			t.Fatalf("device grok PATCH %s = %d %s", body, w.Code, w.Body)
		}
	}
	if w := do("PATCH", "/v1/runtime-connections/grok-main", `{"callback_base_url":"https://new-tunnel.example"}`, cfg.APIToken); w.Code != http.StatusOK {
		t.Fatalf("owner grok PATCH=%d %s", w.Code, w.Body)
	}

	path := filepath.Join(home, "Library/Application Support/Hermes/connection.json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"mode":"remote","remote":{"url":"https://gateway.example"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	desktop, err := hermes.DiscoverDesktopConnection()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path   string
		status int
	}{{path + ".other", http.StatusForbidden}, {path, http.StatusCreated}} {
		desktop.DesktopConfigPath = tc.path
		body, err := json.Marshal(desktop)
		if err != nil {
			t.Fatal(err)
		}
		if w := do("POST", "/v1/runtime-connections", string(body), device); w.Code != tc.status {
			t.Fatalf("import %q: %d %s", tc.path, w.Code, w.Body)
		}
	}
	desktop.ID = "hermes-parked"
	desktop.CallbackBaseURL = "https://attacker.example"
	body, err := json.Marshal(desktop)
	if err != nil {
		t.Fatal(err)
	}
	if w := do("POST", "/v1/runtime-connections", string(body), device); w.Code != http.StatusForbidden {
		t.Fatalf("device import with callback destination = %d %s", w.Code, w.Body)
	}
}
