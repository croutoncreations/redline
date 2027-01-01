package mobiledemo

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/croutoncreations/redline/internal/relay"
	core "github.com/croutoncreations/redline/mobile/core"
)

func TestBrokerIsolationPairingAndReleaseThroughEncryptedRelay(t *testing.T) {
	b, _ := newTestBroker(t, func(c *Config) { c.MaxSessions = 2 })
	one, status := createLease(t, b)
	if status != 201 {
		t.Fatalf("create: %d", status)
	}
	two, status := createLease(t, b)
	if status != 201 || one.PairingURL == two.PairingURL {
		t.Fatalf("sessions must be independent: %d", status)
	}
	first, firstRelay := pairedClient(t, one)
	defer firstRelay.Close()
	second, secondRelay := pairedClient(t, two)
	defer secondRelay.Close()
	view := usage(t, first)
	id := view.Providers[0].ID
	if err := first.ControlProvider(id, "pause"); err != nil {
		t.Fatal(err)
	}
	if !usage(t, first).Providers[0].Paused {
		t.Fatal("first session did not apply synthetic pause")
	}
	if usage(t, second).Providers[0].Paused {
		t.Fatal("one demo changed another demo's state")
	}
	if _, err := first.FetchQueue(id); err != nil {
		t.Fatal(err)
	}
	if _, err := first.FetchRuns(); err != nil {
		t.Fatal(err)
	}
	if _, err := first.FetchAccounts(); err == nil {
		t.Fatal("demo must refuse account discovery/management surfaces")
	}
	request := httptest.NewRequest("DELETE", "https://demo.example.com"+SessionPath, nil)
	request.Header.Set("Authorization", "Bearer "+one.ReleaseToken)
	response := httptest.NewRecorder()
	b.ServeHTTP(response, request)
	if response.Code != 204 {
		t.Fatalf("release: %d", response.Code)
	}
	if _, err := first.FetchUsage(); err == nil {
		t.Fatal("released desktop remained usable")
	}
	if !usage(t, second).Relayed {
		t.Fatal("second demo must stay reachable through the relay")
	}
	response = httptest.NewRecorder()
	b.ServeHTTP(response, request)
	if response.Code != 204 {
		t.Fatal("release must be idempotent")
	}
}

func TestSyntheticWorkIsBoundedWithoutPreventingReadsOrASeparateSession(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	one := limitedDemoHandler(next, time.Now().Add(time.Minute))
	call := func(handler http.Handler, method, path string) int {
		t.Helper()
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(method, "https://demo.example.com"+path, nil))
		return response.Code
	}
	for i := 0; i < 32; i++ {
		if status := call(one, "POST", "/v1/tasks/synthetic/dispatch"); status != 204 {
			t.Fatalf("dispatch %d: %d", i, status)
		}
	}
	if status := call(one, "POST", "/v1/tasks/synthetic/dispatch"); status != 429 {
		t.Fatalf("work not bounded: %d", status)
	}
	if status := call(one, "GET", "/v1/runs"); status != 204 {
		t.Fatalf("reads blocked after job budget: %d", status)
	}
	two := limitedDemoHandler(next, time.Now().Add(time.Minute))
	if status := call(two, "POST", "/v1/tasks/synthetic/dispatch"); status != 204 {
		t.Fatalf("one session exhausted another: %d", status)
	}
	if status := call(two, "GET", "/v1/accounts"); status != 403 {
		t.Fatalf("discovery allowed: %d", status)
	}
}

func TestDemoOperationalRoutesStayLimitedToSyntheticTaskAndReadControls(t *testing.T) {
	handler := limitedDemoHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }), time.Now().Add(time.Minute))
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{"POST", "/v1/tasks/demo/enable", 204}, {"POST", "/v1/tasks/demo/disable", 204},
		{"POST", "/v1/runs/demo/read", 204}, {"POST", "/v1/runs/read-all", 204},
		{"POST", "/v1/tasks", 403}, {"PATCH", "/v1/tasks/demo", 403},
		{"POST", "/v1/firesales", 403}, {"DELETE", "/v1/firesales/demo", 403},
		{"POST", "/v1/tasks/demo/delete", 403}, {"POST", "/v1/accounts/discover", 403},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(tc.method, "https://demo.example.com"+tc.path, nil))
			if response.Code != tc.status {
				t.Fatalf("status = %d, want %d", response.Code, tc.status)
			}
		})
	}
}

func TestBrokerCapacityExpiryAndCleanup(t *testing.T) {
	b, root := newTestBroker(t, func(c *Config) { c.MaxSessions = 1 })
	// The test ends the lease itself. A lifetime short enough to wait out would
	// also limit startup, which can take seconds on a loaded machine.
	var lease context.Context
	var expire context.CancelFunc
	leaseContext := b.leaseContext
	b.leaseContext = func(parent context.Context, deadline time.Time) (context.Context, context.CancelFunc) {
		ctx, cancel := leaseContext(parent, deadline)
		lease, expire = ctx, cancel
		return ctx, cancel
	}
	one, status := createLease(t, b)
	if status != 201 {
		t.Fatalf("create: %d", status)
	}
	if deadline, ok := lease.Deadline(); !ok || !deadline.Equal(one.ExpiresAt) {
		t.Fatalf("lease deadline = %v, want the advertised expiry %v", deadline, one.ExpiresAt)
	}
	expireFirst := expire
	if _, status := createLease(t, b); status != 503 {
		t.Fatalf("capacity not enforced: %d", status)
	}
	expireFirst()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		b.mu.Lock()
		remaining := len(b.sessions)
		b.mu.Unlock()
		if remaining == 0 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("expired session did not finish cleanup")
		case <-time.After(10 * time.Millisecond):
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatal("expired synthetic state was retained")
	}
	if _, status := createLease(t, b); status != 201 {
		t.Fatalf("capacity was not reclaimed: %d", status)
	}
}

func TestBrokerRateLimitDoesNotTrustSpoofedForwardedAddresses(t *testing.T) {
	b, _ := newTestBroker(t, func(c *Config) { c.CreationsPerWindow = 1 })
	if _, status := createLease(t, b); status != 201 {
		t.Fatalf("create: %d", status)
	}
	request := httptest.NewRequest("POST", "https://demo.example.com"+SessionPath, nil)
	request.Header.Set("CF-Connecting-IP", "203.0.113.99")
	request.Header.Set("X-Forwarded-For", "203.0.113.99")
	response := httptest.NewRecorder()
	b.ServeHTTP(response, request)
	if response.Code != 429 || response.Header().Get("Retry-After") == "" {
		t.Fatalf("rate limit bypassed: %d", response.Code)
	}
}

func TestOneClientCannotHoldEveryDemoSlot(t *testing.T) {
	b, _ := newTestBroker(t, func(c *Config) { c.MaxSessions = 4; c.SessionsPerClient = 2 })
	var first Lease
	for i := range 2 {
		lease, status := createLease(t, b)
		if status != 201 {
			t.Fatalf("create %d: %d", i, status)
		}
		if i == 0 {
			first = lease
		}
	}
	// Free slots remain for other clients, but this one is at its live cap.
	if _, status := createLease(t, b); status != 429 {
		t.Fatalf("third live session for one client: %d, want 429", status)
	}
	release := httptest.NewRequest("DELETE", "https://demo.example.com"+SessionPath, nil)
	release.Header.Set("Authorization", "Bearer "+first.ReleaseToken)
	b.ServeHTTP(httptest.NewRecorder(), release)
	if _, status := createLease(t, b); status != 201 {
		t.Fatalf("released slot was not returned to its client: %d", status)
	}
}

func TestBusyBrokerDoesNotSpendTheCallersCreationQuota(t *testing.T) {
	b, _ := newTestBroker(t, func(c *Config) { c.MaxSessions = 1; c.CreationsPerWindow = 2; c.SessionsPerClient = 1 })
	lease, status := createLease(t, b)
	if status != 201 {
		t.Fatalf("create: %d", status)
	}
	// The same client is at its live cap; refusals must not consume creations.
	for range 3 {
		if _, status := createLease(t, b); status == 201 {
			t.Fatal("over-capacity create succeeded")
		}
	}
	release := httptest.NewRequest("DELETE", "https://demo.example.com"+SessionPath, nil)
	release.Header.Set("Authorization", "Bearer "+lease.ReleaseToken)
	b.ServeHTTP(httptest.NewRecorder(), release)
	if _, status := createLease(t, b); status != 201 {
		t.Fatalf("refusals spent the creation quota: %d", status)
	}
}

func TestBrokerRejectsUntrustedInputWithoutCreatingState(t *testing.T) {
	b, root := newTestBroker(t, nil)
	for _, input := range []struct {
		method, target, body, origin string
		want                         int
	}{
		{"POST", "https://evil.example.com" + SessionPath, "", "", 421},
		{"POST", "https://demo.example.com" + SessionPath, "", "https://evil.example.com", 403},
		{"POST", "https://demo.example.com" + SessionPath, `{"relay_url":"https://evil.example.com"}`, "", 400},
		{"GET", "https://demo.example.com" + SessionPath, "", "", 405},
		{"POST", "https://demo.example.com" + SessionPath + "?token=secret", "", "", 404},
	} {
		r := httptest.NewRequest(input.method, input.target, strings.NewReader(input.body))
		r.Header.Set("Origin", input.origin)
		w := httptest.NewRecorder()
		b.ServeHTTP(w, r)
		if w.Code != input.want {
			t.Fatalf("%s: got %d want %d", input.target, w.Code, input.want)
		}
		if w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), "secret") {
			t.Fatal("unsafe error response")
		}
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 0 {
		t.Fatal("rejected input allocated state")
	}
}

func TestBrokerStartupFailureReturnsGenericErrorAndFreesSlot(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "secret upstream detail", 402) }))
	t.Cleanup(server.Close)
	client := mappedClient(server)
	root := privateRoot(t)
	b, err := New(Config{RelayURL: "https://example.com", StateRoot: root, PublicHost: "demo.example.com",
		AllowUnentitled: true, HTTPClient: client, StartupTimeout: 25 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	request := httptest.NewRequest("POST", "https://demo.example.com"+SessionPath, nil)
	w := httptest.NewRecorder()
	b.ServeHTTP(w, request)
	if w.Code != 503 || strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("unsafe startup failure: %s", w.Body.String())
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 0 {
		t.Fatal("startup failure retained state")
	}
	b.mu.Lock()
	count := len(b.sessions)
	b.mu.Unlock()
	if count != 0 {
		t.Fatal("startup failure retained capacity")
	}
}

func TestSignerUsesExistingRelayContractAndBindsOnePhoneToSession(t *testing.T) {
	seed := make([]byte, ed25519.SeedSize)
	_, _ = rand.Read(seed)
	path := filepath.Join(t.TempDir(), "demo-seed")
	if err := os.WriteFile(path, []byte(base64.StdEncoding.EncodeToString(seed)), 0600); err != nil {
		t.Fatal(err)
	}
	signer, err := LoadHostSigner(path)
	if err != nil {
		t.Fatal(err)
	}
	token, err := signer("test-session-0123456789", time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		t.Fatal("not the relay's claims.signature contract")
	}
	claims, _ := base64.StdEncoding.DecodeString(parts[0])
	signature, _ := base64.StdEncoding.DecodeString(parts[1])
	if !ed25519.Verify(ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey), claims, signature) {
		t.Fatal("invalid host signature")
	}
	var result struct {
		SID string `json:"sid"`
		Max int    `json:"max_clients"`
	}
	if json.Unmarshal(claims, &result) != nil || result.SID != relay.SessionSID("test-session-0123456789") || result.Max != 1 {
		t.Fatal("unbound host authority")
	}
	if _, err := signer("session", time.Now().Add(2*time.Hour)); err == nil {
		t.Fatal("unbounded host lifetime")
	}
	_ = os.Chmod(path, 0644)
	if _, err := LoadHostSigner(path); err == nil {
		t.Fatal("world-readable issuer seed accepted")
	}
}

func newTestBroker(t *testing.T, change func(*Config)) (*Broker, string) {
	t.Helper()
	server := testRelay(t)
	client := mappedClient(server)
	old := http.DefaultTransport
	http.DefaultTransport = client.Transport
	t.Cleanup(func() { http.DefaultTransport = old })
	root := privateRoot(t)
	config := Config{RelayURL: "https://example.com", StateRoot: root, PublicHost: "demo.example.com", AllowUnentitled: true, HTTPClient: client}
	if change != nil {
		change(&config)
	}
	b, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	return b, root
}
func privateRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if os.Chmod(root, 0700) != nil {
		t.Fatal("chmod")
	}
	return root
}
func mappedClient(server *httptest.Server) *http.Client {
	transport := server.Client().Transport.(*http.Transport).Clone()
	transport.TLSClientConfig = transport.TLSClientConfig.Clone()
	transport.TLSClientConfig.MinVersion = tls.VersionTLS12
	address := strings.TrimPrefix(server.URL, "https://")
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if strings.HasPrefix(addr, "example.com:") {
			addr = address
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	return &http.Client{Transport: transport, Timeout: 10 * time.Second}
}
func createLease(t *testing.T, b *Broker) (Lease, int) {
	t.Helper()
	request := httptest.NewRequest("POST", "https://demo.example.com"+SessionPath, nil)
	w := httptest.NewRecorder()
	b.ServeHTTP(w, request)
	var result Lease
	if w.Code == 201 && json.Unmarshal(w.Body.Bytes(), &result) != nil {
		t.Fatal("invalid lease")
	}
	return result, w.Code
}

type fullFallback struct{ relay *core.RelayClient }

func (f fullFallback) Do(method, path, body string) (string, error) {
	return f.relay.Answer(method, path, body)
}
func (f fullFallback) DoFull(method, path, body string) (string, error) {
	return f.relay.AnswerFull(method, path, body)
}
func pairedClient(t *testing.T, lease Lease) (*core.Client, *core.RelayClient) {
	t.Helper()
	raw, err := core.ParsePairingURL(lease.PairingURL)
	if err != nil {
		t.Fatal(err)
	}
	var request core.PairingRequest
	if json.Unmarshal([]byte(raw), &request) != nil {
		t.Fatal("invalid pairing")
	}
	conn, err := core.DialRelay(request.RelayURL, request.RelaySession, request.DesktopKey)
	if err != nil {
		t.Fatal(err)
	}
	credential, err := core.RedeemPairingVia("", request.PairingToken, fullFallback{conn})
	if err != nil {
		conn.Close()
		t.Fatal(err)
	}
	conn.SetAuthToken(credential)
	client := core.NewClient("", credential)
	client.SetRelayFallback(fullFallback{conn})
	return client, conn
}
func usage(t *testing.T, client *core.Client) core.UsageView {
	t.Helper()
	raw, err := client.FetchUsage()
	if err != nil {
		t.Fatal(err)
	}
	var view core.UsageView
	if json.Unmarshal([]byte(raw), &view) != nil {
		t.Fatal("invalid usage")
	}
	return view
}

// An opaque relay stand-in for Go unit tests; the iOS hosted test script also
// exercises the real Cloudflare Worker. This does not decrypt any frame.
func testRelay(t *testing.T) *httptest.Server {
	t.Helper()
	type host struct {
		socket  *websocket.Conn
		clients map[string]*websocket.Conn
	}
	var mu sync.Mutex
	hosts := make(map[string]*host)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/v1/session/")
		if r.URL.Query().Get("role") == "host" {
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.CloseNow()
			entry := &host{socket: conn, clients: make(map[string]*websocket.Conn)}
			mu.Lock()
			hosts[id] = entry
			mu.Unlock()
			defer func() {
				mu.Lock()
				delete(hosts, id)
				clients := make([]*websocket.Conn, 0, len(entry.clients))
				for _, c := range entry.clients {
					clients = append(clients, c)
				}
				mu.Unlock()
				for _, c := range clients {
					_ = c.CloseNow()
				}
			}()
			for {
				_, frame, err := conn.Read(r.Context())
				if err != nil {
					return
				}
				if len(frame) < 8 {
					return
				}
				mu.Lock()
				client := entry.clients[string(frame[:8])]
				mu.Unlock()
				if client != nil {
					if client.Write(r.Context(), websocket.MessageBinary, frame[8:]) != nil {
						return
					}
				}
			}
		}
		mu.Lock()
		entry := hosts[id]
		mu.Unlock()
		if entry == nil {
			http.Error(w, "no host", 423)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		var channel [8]byte
		_, _ = rand.Read(channel[:])
		mu.Lock()
		entry.clients[string(channel[:])] = conn
		mu.Unlock()
		defer func() { mu.Lock(); delete(entry.clients, string(channel[:])); mu.Unlock() }()
		for {
			_, frame, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			if entry.socket.Write(r.Context(), websocket.MessageBinary, append(channel[:], frame...)) != nil {
				return
			}
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestRateKeysAreEphemeralAndExpireWithoutTraffic(t *testing.T) {
	b, _ := newTestBroker(t, func(c *Config) { c.RateWindow = 100 * time.Millisecond })
	other, _ := newTestBroker(t, nil)
	r := httptest.NewRequest("POST", "https://demo.example.com"+SessionPath, nil)
	r.RemoteAddr = "192.0.2.42:8112"
	key := b.clientKey(r)
	if strings.Contains(key, "192.0.2.42") || key == other.clientKey(r) || key != b.clientKey(r) {
		t.Error("expected a broker-local opaque key")
	}
	r.RemoteAddr = "[2001:db8::1]:1234"
	v6 := b.clientKey(r)
	r.RemoteAddr = "[2001:db8::2]:5555"
	if v6 != b.clientKey(r) || v6 == key {
		t.Error("IPv6 rate limits must still group each /64")
	}
	b.mu.Lock()
	b.admitRateLocked(key, time.Now())
	b.mu.Unlock()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		b.mu.Lock()
		n := len(b.rates)
		b.mu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("idle broker retained expired client keys")
}

func TestIOSScopedHostedDemo(t *testing.T) {
	b, _ := newTestBroker(t, nil)
	lease, status := createLease(t, b)
	if status != 201 {
		t.Fatalf("lease status %d", status)
	}
	client, relayClient := pairedClient(t, lease)
	defer relayClient.Close()
	client.EnableIOSScope()
	view := usage(t, client)
	if len(view.Providers) != 1 || view.Providers[0].ID != "codex-main" {
		t.Fatalf("unexpected scoped demo providers: %+v", view.Providers)
	}
	for _, get := range []func() (string, error){client.FetchTasks, client.FetchRuns, func() (string, error) { return client.FetchQueue("codex-main") }} {
		raw, err := get()
		if err != nil || strings.Contains(strings.ToLower(raw), "claude") || !strings.Contains(raw, "bug-hunt") {
			t.Fatalf("unexpected scoped demo result: %.300s (%v)", raw, err)
		}
	}
	if err := client.ControlProvider("codex-main", "pause"); err != nil {
		t.Fatal(err)
	}
	if err := client.ControlTask("bug-hunt", "disable"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.FetchAccounts(); err == nil {
		t.Fatal("scoped demo accepted account management")
	}
}
