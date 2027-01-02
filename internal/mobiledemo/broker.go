// Package mobiledemo hosts short-lived, isolated synthetic desktops behind the
// normal Noise relay. It never opens an installed Redline config or database.
package mobiledemo

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/croutoncreations/redline/internal/api"
	"github.com/croutoncreations/redline/internal/demo"
	"github.com/croutoncreations/redline/internal/pairing"
	"github.com/croutoncreations/redline/internal/relay"
	core "github.com/croutoncreations/redline/mobile/core"
)

const SessionPath = "/v1/mobile/demo/session"

// ReviewAccount occupies one stable activation. Never use a personal desktop session.
type ReviewAccount struct {
	Issuer     *relay.IssuerClient
	Credential relay.Secret
	Session    string
}

type Config struct {
	Account  *ReviewAccount
	RelayURL string
	// StateRoot must be a dedicated, empty directory. All session state is removed
	// on expiry, release, startup failure, or Close. No normal Redline paths are used.
	StateRoot          string
	PublicHost         string
	Lifetime           time.Duration
	StartupTimeout     time.Duration
	MaxSessions        int
	CreationsPerWindow int
	// SessionsPerClient caps one client's live sessions, so one address cannot
	// hold every slot by re-creating leases as they expire.
	SessionsPerClient int
	RateWindow        time.Duration
	// Optional trusted ingress proxies. Forwarded addresses are ignored otherwise.
	TrustedProxies []netip.Prefix
	// SignHost mints a session-bound host entitlement, never returned to a phone.
	SignHost        func(sessionID string, expiresAt time.Time) (string, error)
	AllowUnentitled bool
	HTTPClient      *http.Client
}

type Broker struct {
	config     Config
	ctx        context.Context
	cancel     context.CancelFunc
	mu         sync.Mutex
	closed     bool
	sessions   map[[32]byte]*session
	rates      map[string]rate
	rateSecret [32]byte
	wg         sync.WaitGroup
	// leaseContext bounds one session, startup included. It is
	// context.WithDeadline except in tests, which end a lease on demand.
	leaseContext func(context.Context, time.Time) (context.Context, context.CancelFunc)
}

type rate struct {
	count int
	until time.Time
}
type session struct {
	cancel   context.CancelFunc
	deadline time.Time
	done     chan struct{}
	client   string
}

type Lease struct {
	PairingURL   string    `json:"pairing_url"`
	ExpiresAt    time.Time `json:"expires_at"`
	ReleaseToken string    `json:"release_token"`
}

func New(config Config) (*Broker, error) {
	if err := core.ValidateRelayURL(config.RelayURL); err != nil {
		return nil, errors.New("a valid HTTPS relay URL is required")
	}
	if a := config.Account; a != nil {
		if a.Issuer == nil || a.Credential.Value() == "" || relay.ValidateSessionID(a.Session) != nil || config.SignHost != nil || config.AllowUnentitled {
			return nil, errors.New("invalid or conflicting review account settings")
		}
		// Admission holds the slot through cleanup, including host disconnection.
		config.MaxSessions, config.SessionsPerClient = 1, 1
	} else if config.SignHost == nil && !config.AllowUnentitled {
		return nil, errors.New("host entitlement signer or explicit self-hosted mode is required")
	}
	if host, err := ValidPublicURL("https://" + config.PublicHost); err != nil || host != config.PublicHost {
		return nil, errors.New("public host is required")
	}
	if config.Lifetime == 0 {
		config.Lifetime = 30 * time.Minute
	}
	if config.Lifetime < time.Second || config.Lifetime > time.Hour {
		return nil, errors.New("session lifetime must be between one second and one hour")
	}
	if config.StartupTimeout == 0 {
		config.StartupTimeout = 10 * time.Second
	}
	if config.StartupTimeout < time.Millisecond || config.StartupTimeout > 30*time.Second {
		return nil, errors.New("startup timeout is invalid")
	}
	if config.MaxSessions == 0 {
		config.MaxSessions = 8
	}
	if config.MaxSessions < 1 || config.MaxSessions > 64 {
		return nil, errors.New("session limit must be between 1 and 64")
	}
	if config.CreationsPerWindow == 0 {
		config.CreationsPerWindow = 5
	}
	if config.CreationsPerWindow < 1 || config.CreationsPerWindow > 100 {
		return nil, errors.New("creation rate limit is invalid")
	}
	if config.SessionsPerClient == 0 {
		config.SessionsPerClient = min(2, config.MaxSessions)
	}
	if config.SessionsPerClient < 1 || config.SessionsPerClient > config.MaxSessions {
		return nil, errors.New("per-client session limit is invalid")
	}
	if config.RateWindow == 0 {
		config.RateWindow = 10 * time.Minute
	}
	if config.RateWindow < time.Millisecond {
		return nil, errors.New("rate window is invalid")
	}
	root, err := filepath.Abs(config.StateRoot)
	if err != nil || config.StateRoot == "" {
		return nil, errors.New("dedicated state directory is required")
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("state directory must be a private directory")
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		return nil, errors.New("state directory must be empty")
	}
	config.StateRoot = root
	ctx, cancel := context.WithCancel(context.Background())
	var secret [32]byte
	rand.Read(secret[:])
	return &Broker{rateSecret: secret, config: config, ctx: ctx, cancel: cancel, sessions: make(map[[32]byte]*session), rates: make(map[string]rate), leaseContext: context.WithDeadline}, nil
}

func (b *Broker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Host != b.config.PublicHost {
		problem(w, 421, "untrusted_host")
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != "https://"+b.config.PublicHost {
		problem(w, 403, "origin_refused")
		return
	}
	if r.URL.Path == "/health" && r.Method == "GET" {
		b.mu.Lock()
		closed := b.closed
		b.mu.Unlock()
		if closed {
			problem(w, 503, "unavailable")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
		return
	}
	if r.URL.Path != SessionPath || r.URL.RawQuery != "" {
		problem(w, 404, "not_found")
		return
	}
	switch r.Method {
	case "POST":
		b.create(w, r)
	case "DELETE":
		b.release(w, r)
	default:
		w.Header().Set("Allow", "POST, DELETE")
		problem(w, 405, "method_not_allowed")
	}
}

func (b *Broker) create(w http.ResponseWriter, r *http.Request) {
	// There is no user-supplied configuration, destination, or credential input.
	body, err := io.ReadAll(io.LimitReader(r.Body, 1))
	if err != nil || len(body) != 0 {
		problem(w, 400, "body_not_allowed")
		return
	}
	releaseToken, err := randomToken()
	if err != nil {
		problem(w, 503, "unavailable")
		return
	}
	key := sha256.Sum256([]byte(releaseToken))
	deadline := time.Now().Add(b.config.Lifetime)
	ctx, cancel := b.leaseContext(b.ctx, deadline)
	client := b.clientKey(r)
	s := &session{cancel: cancel, deadline: deadline, done: make(chan struct{}), client: client}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		cancel()
		problem(w, 503, "unavailable")
		return
	}
	// Capacity checks come first so a refused request never spends the
	// caller's creation quota.
	if len(b.sessions) >= b.config.MaxSessions {
		b.mu.Unlock()
		cancel()
		w.Header().Set("Retry-After", "60")
		problem(w, 503, "demo_busy")
		return
	}
	if b.liveSessionsLocked(client) >= b.config.SessionsPerClient {
		b.mu.Unlock()
		cancel()
		w.Header().Set("Retry-After", "60")
		problem(w, 429, "rate_limited")
		return
	}
	if !b.admitRateLocked(client, time.Now()) {
		b.mu.Unlock()
		cancel()
		w.Header().Set("Retry-After", "60")
		problem(w, 429, "rate_limited")
		return
	}
	b.sessions[key] = s
	b.wg.Add(1)
	b.mu.Unlock()
	leaseURL, cleanup, err := b.start(ctx, r.Context(), deadline, cancel)
	if err != nil {
		cancel()
		if cleanup != nil {
			cleanup()
		}
		b.finish(key, s)
		problem(w, 503, "demo_unavailable")
		return
	}
	go func() { <-ctx.Done(); cleanup(); b.finish(key, s) }()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(Lease{PairingURL: leaseURL, ExpiresAt: deadline, ReleaseToken: releaseToken})
}

func (b *Broker) start(ctx, requestCtx context.Context, deadline time.Time, cancelLease context.CancelFunc) (string, func(), error) {
	root, err := os.MkdirTemp(b.config.StateRoot, "session-")
	if err != nil {
		return "", nil, err
	}
	cleanupRoot := func() { _ = os.RemoveAll(root) }
	env, err := demo.Create(ctx, "multi-account", root, time.Now())
	if err != nil {
		cleanupRoot()
		return "", nil, err
	}
	owner, err := randomToken()
	if err != nil {
		env.Close()
		cleanupRoot()
		return "", nil, err
	}
	env.Config.APIToken = owner
	// Synthetic snapshots are intentionally fixed for the duration of a lease.
	env.Config.MaxSnapshotAge = "2h"
	service := api.NewDemoServer(env.Config, env.Database, time.Now, env.Snapshots, demo.Discoverer{Now: time.Now},
		demo.Executor{Store: env.Database, Root: root, Now: time.Now, Shutdown: ctx.Done()})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		env.Close()
		cleanupRoot()
		return "", nil, err
	}
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx },
		Handler:     limitedDemoHandler(service, deadline)}
	serveDone := make(chan struct{})
	go func() { defer close(serveDone); _ = server.Serve(listener) }()
	var hostDone chan struct{}
	cleanup := func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if server.Shutdown(shutdown) != nil {
			_ = server.Close()
		}
		<-serveDone
		if hostDone != nil {
			<-hostDone
		}
		service.Wait()
		env.Close()
		cleanupRoot()
	}
	sessionID, err := relay.NewSessionID()
	if err != nil {
		return "", cleanup, err
	}
	keypair, err := core.NewDesktopKeypair()
	if err != nil {
		return "", cleanup, err
	}
	token := ""
	if a := b.config.Account; a != nil {
		sessionID = a.Session
		authCtx, cancel := context.WithTimeout(ctx, b.config.StartupTimeout)
		stop := context.AfterFunc(requestCtx, cancel)
		grant, err := a.Issuer.Entitlement(authCtx, a.Credential.Value(), relay.SessionSID(sessionID), "Redline review demo")
		stop()
		cancel()
		if err != nil || !time.Unix(grant.Exp, 0).After(deadline) {
			return "", cleanup, errors.New("review host authorization failed")
		}
		token = grant.Token.Value()
	} else if b.config.SignHost != nil {
		token, err = b.config.SignHost(sessionID, deadline)
		if err != nil || token == "" {
			return "", cleanup, errors.New("host authorization failed")
		}
	}
	var desktopClient *http.Client
	if b.config.Account != nil {
		desktopClient = &http.Client{Transport: reviewTransport(ctx, cancelLease, http.DefaultTransport)}
	}
	ready := make(chan struct{}, 1)
	dialer := relay.NewDialer(relay.DialerOptions{RelayURL: b.config.RelayURL, SessionID: sessionID, Keypair: keypair,
		Forwarder: relay.NewForwarder("http://"+listener.Addr().String(), desktopClient), HTTPClient: b.config.HTTPClient,
		EntitlementTokenSource: func() string { return token },
		ConnectionState: func(connected bool) {
			if connected {
				select {
				case ready <- struct{}{}:
				default:
				}
			}
		},
	})
	hostDone = make(chan struct{})
	go func() { defer close(hostDone); dialer.Run(ctx) }()
	timer := time.NewTimer(b.config.StartupTimeout)
	defer timer.Stop()
	select {
	case <-ready:
	case <-ctx.Done():
		return "", cleanup, ctx.Err()
	case <-requestCtx.Done():
		return "", cleanup, requestCtx.Err()
	case <-timer.C:
		return "", cleanup, errors.New("host startup timed out")
	}
	request := httptest.NewRequest("POST", "http://"+listener.Addr().String()+"/v1/pairing", nil)
	request.Header.Set("Authorization", "Bearer "+owner)
	response := httptest.NewRecorder()
	// Mint privately, bypassing the phone-facing route allowlist.
	service.ServeHTTP(response, request)
	var result struct {
		Token string `json:"pairing_token"`
	}
	if response.Code != 201 || json.Unmarshal(response.Body.Bytes(), &result) != nil || result.Token == "" {
		return "", cleanup, errors.New("could not mint pairing code")
	}
	return pairing.URL(core.RelayOnlyHost, 443, result.Token, b.config.RelayURL, core.DesktopPublicKey(keypair), sessionID), cleanup, nil
}

func (b *Broker) finish(key [32]byte, s *session) {
	b.mu.Lock()
	delete(b.sessions, key)
	b.mu.Unlock()
	close(s.done)
	b.wg.Done()
}

func (b *Broker) release(w http.ResponseWriter, r *http.Request) {
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) != 2 || parts[0] != "Bearer" || len(parts[1]) > 256 {
		problem(w, 401, "unauthorized")
		return
	}
	key := sha256.Sum256([]byte(parts[1]))
	b.mu.Lock()
	s := b.sessions[key]
	b.mu.Unlock()
	if s != nil {
		s.cancel()
		select {
		case <-s.done:
		case <-r.Context().Done():
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (b *Broker) Close() {
	b.mu.Lock()
	b.closed = true
	b.cancel()
	b.mu.Unlock()
	b.wg.Wait()
}

func (b *Broker) liveSessionsLocked(client string) int {
	live := 0
	for _, s := range b.sessions {
		if s.client == client {
			live++
		}
	}
	return live
}

func (b *Broker) admitRateLocked(client string, now time.Time) bool {
	for key, value := range b.rates {
		if !now.Before(value.until) {
			delete(b.rates, key)
		}
	}
	value, exists := b.rates[client]
	if !exists {
		if len(b.rates) >= 2048 {
			return false
		}
		value.until = now.Add(b.config.RateWindow)
		// One timer per window, bounded by the map size. A delayed callback
		// must not remove a newer window for the same client.
		until := value.until
		time.AfterFunc(time.Until(until), func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			if b.rates[client].until == until {
				delete(b.rates, client)
			}
		})
	}
	if value.count >= b.config.CreationsPerWindow {
		return false
	}
	value.count++
	b.rates[client] = value
	return true
}

// Group requests within this broker lifetime without retaining readable
// addresses or exposing a stable cross-restart identifier.
func (b *Broker) clientKey(r *http.Request) string {
	mac := hmac.New(sha256.New, b.rateSecret[:])
	mac.Write([]byte(b.clientIP(r)))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (b *Broker) clientIP(r *http.Request) string {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return "unknown"
	}
	ip = ip.Unmap()
	for _, trusted := range b.config.TrustedProxies {
		if trusted.Contains(ip) {
			// Only a single canonical address from an explicitly trusted ingress.
			if forwarded, err := netip.ParseAddr(r.Header.Get("CF-Connecting-IP")); err == nil {
				ip = forwarded.Unmap()
			}
			break
		}
	}
	if ip.Is6() {
		return netip.PrefixFrom(ip, 64).Masked().String()
	}
	return ip.String()
}

func allowedDemoRoute(r *http.Request) bool {
	// Check the same narrow allowlist for the scoped phone routes, without
	// dropping the scope on the actual request forwarded to the desktop.
	path := r.URL.Path
	if strings.HasPrefix(path, "/v1/android/") {
		path = "/v1/" + strings.TrimPrefix(path, "/v1/android/")
	} else if strings.HasPrefix(path, "/v1/ios/") {
		path = "/v1/" + strings.TrimPrefix(path, "/v1/ios/")
	}
	if r.Method == "GET" {
		switch path {
		case "/v1/dashboard", "/v1/health", "/v1/tasks", "/v1/runs", "/v1/notifications", "/v1/firesales", "/v1/resets":
			return true
		}
		parts := strings.Split(strings.Trim(path, "/"), "/")
		return len(parts) == 4 && parts[0] == "v1" &&
			((parts[1] == "providers" && parts[3] == "candidates") || (parts[1] == "runs" && (parts[3] == "logs" || parts[3] == "events")))
	}
	if r.Method == "POST" {
		if path == "/v1/pairing/redeem" || path == "/v1/runs/read-all" {
			return true
		}
		parts := strings.Split(strings.Trim(path, "/"), "/")
		return len(parts) == 4 && parts[0] == "v1" &&
			((parts[1] == "tasks" && (parts[3] == "dispatch" || parts[3] == "enable" || parts[3] == "disable")) ||
				(parts[1] == "runs" && parts[3] == "read") ||
				(parts[1] == "providers" && (parts[3] == "pause" || parts[3] == "resume" || parts[3] == "refresh")))
	}
	return false
}

func limitedDemoHandler(next http.Handler, deadline time.Time) http.Handler {
	var mutations, dispatches atomic.Uint32
	inflight := make(chan struct{}, 16)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !time.Now().Before(deadline) {
			problem(w, 401, "demo_expired")
			return
		}
		if !allowedDemoRoute(r) {
			problem(w, 403, "demo_operation_refused")
			return
		}
		select {
		case inflight <- struct{}{}:
			defer func() { <-inflight }()
		default:
			problem(w, 429, "demo_busy")
			return
		}
		if r.Method == "POST" {
			if mutations.Add(1) > 256 || (strings.HasSuffix(r.URL.Path, "/dispatch") && dispatches.Add(1) > 32) {
				problem(w, 429, "demo_action_limit")
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		}
		next.ServeHTTP(w, r)
	})
}

func randomToken() (string, error) {
	var value [32]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(value[:]), nil
}
func problem(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"code": code})
}

// ValidPublicURL validates an operator-supplied broker origin without returning
// caller-controlled URLs in HTTP errors.
func ValidPublicURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", errors.New("public URL must be an HTTPS origin")
	}
	return u.Host, nil
}
