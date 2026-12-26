package mobiledemo

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/relay"
)

type checkedTransport func(*http.Request) (*http.Response, error)

func (check checkedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return check(r)
}

func TestReviewAccountReusesSeatButRotatesPairing(t *testing.T) {
	session, _ := relay.NewSessionID()
	sign, _ := HostSignerFromSeed(base64.StdEncoding.EncodeToString(make([]byte, ed25519.SeedSize)))
	exp := time.Now().Add(45 * time.Minute)
	token, err := sign(session, exp)
	if err != nil {
		t.Fatal(err)
	}
	issuer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]string
		if r.Method != "POST" || r.URL.Path != "/v1/entitlement" || json.NewDecoder(r.Body).Decode(&req) != nil || req["license_key"] != "private-test-key" || req["sid"] != relay.SessionSID(session) {
			t.Error("wrong account request")
			w.WriteHeader(401)
			return
		}
		json.NewEncoder(w).Encode(relay.Entitlement{Token: relay.NewSecret(token), Exp: exp.Unix(), Seats: 1, SeatsUsed: 1, MaxClients: 1})
	}))
	defer issuer.Close()
	client, _ := relay.NewIssuerClient(issuer.URL, issuer.Client())
	b, _ := newTestBroker(t, func(c *Config) {
		base := c.HTTPClient.Transport
		c.HTTPClient.Transport = checkedTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != "/v1/session/"+session || r.Header.Get("X-Redline-Entitlement") != token {
				t.Error("host did not forward the issuer grant on its assigned session")
				return &http.Response{StatusCode: 403, Body: http.NoBody, Request: r}, nil
			}
			return base.RoundTrip(r)
		})
		c.AllowUnentitled = false
		c.Account = &ReviewAccount{Issuer: client, Credential: relay.NewSecret("private-test-key"), Session: session}
	})
	one, status := createLease(t, b)
	if status != 201 || strings.Contains(one.PairingURL, "private-test-key") {
		t.Fatalf("first lease: %d", status)
	}
	phone, conn := pairedClient(t, one)
	defer conn.Close()
	id := usage(t, phone).Providers[0].ID
	if err := phone.ControlProvider(id, "pause"); err != nil {
		t.Fatal(err)
	}
	if _, status = createLease(t, b); status != 503 {
		t.Fatal("overlapping leases")
	}
	request := httptest.NewRequest("DELETE", "https://demo.example.com"+SessionPath, nil)
	request.Header.Set("Authorization", "Bearer "+one.ReleaseToken)
	b.ServeHTTP(httptest.NewRecorder(), request)
	two, status := createLease(t, b)
	if status != 201 || one.PairingURL == two.PairingURL {
		t.Fatalf("second lease: %d", status)
	}
	other, socket := pairedClient(t, two)
	defer socket.Close()
	if usage(t, other).Providers[0].Paused {
		t.Fatal("previous state survived")
	}
	if _, err := phone.FetchUsage(); err == nil {
		t.Fatal("prior phone still authorized")
	}
}

func TestReviewAccountFailsClosed(t *testing.T) {
	session, _ := relay.NewSessionID()
	issuer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "private-test-key", http.StatusPaymentRequired)
	}))
	defer issuer.Close()
	client, _ := relay.NewIssuerClient(issuer.URL, issuer.Client())
	a := &ReviewAccount{Issuer: client, Credential: relay.NewSecret("private-test-key"), Session: session}
	if _, err := New(Config{RelayURL: "https://example.com", PublicHost: "demo.example.com", StateRoot: privateRoot(t), Account: a, AllowUnentitled: true}); err == nil {
		t.Fatal("accepted self-hosted fallback")
	}
	b, _ := newTestBroker(t, func(c *Config) { c.AllowUnentitled = false; c.Account = a })
	for range 2 {
		w := httptest.NewRecorder()
		b.ServeHTTP(w, httptest.NewRequest("POST", "https://demo.example.com"+SessionPath, nil))
		if w.Code != 503 || strings.Contains(w.Body.String(), "private-test-key") || !strings.Contains(w.Body.String(), "demo_unavailable") {
			t.Fatal("issuer failure exposed or capacity leaked")
		}
	}
}
