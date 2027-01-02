package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const defaultTimeout = 20 * time.Second

// directGiveUp caps the direct dial and TLS handshake when a relay is
// available. Reads also use this limit while waiting for response headers.
const directGiveUp = 5 * time.Second

// relayAwareTransport is used once a relay fallback is installed.
func relayAwareTransport(headerTimeout time.Duration) *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: directGiveUp, KeepAlive: 30 * time.Second}).DialContext
	transport.TLSHandshakeTimeout = directGiveUp
	transport.ResponseHeaderTimeout = headerTimeout
	return transport
}

// Only time-boxed push calls set this key. Their direct attempt must leave
// enough of the overall deadline for a relay fallback; other callers keep the
// existing timeout and synchronous bridge path.
type directAttemptTimeoutKey struct{}

// EnableIOSScope must be called before the first request. It applies to
// both direct and relay connections. Never retry on the unfiltered routes.
func (c *Client) EnableIOSScope() { c.iosScope = true }

var errIOSUpgrade = errors.New("Update Redline on your Mac to use this version of the iPhone app.")

func IsIOSUpgradeRequired(err error) bool { return errors.Is(err, errIOSUpgrade) }

var errAndroidUpgrade = errors.New("Update Redline on your computer to use this version of the Android app.")

// IsAndroidUpgradeRequired distinguishes a missing desktop API from a network outage.
func IsAndroidUpgradeRequired(err error) bool { return errors.Is(err, errAndroidUpgrade) }

// EnableAndroidScope must be called before making requests.
func (c *Client) EnableAndroidScope() { c.androidScope = true }

// EnableAndroidFullView shows every desktop account, for personal and internal
// builds. Alerts stay on the Android route: the desktop sends wakes only for
// those, so any others would pile up unseen and then all post at once.
// It must be called before making requests, instead of EnableAndroidScope.
func (c *Client) EnableAndroidFullView() { c.androidFullView = true }

func (c *Client) scopedPath(path string) string {
	if c.androidFullView {
		if endpoint, _, _ := strings.Cut(path, "?"); endpoint == "/v1/notifications" {
			return "/v1/android/" + strings.TrimPrefix(path, "/v1/")
		}
		return path
	}
	if c.androidScope {
		endpoint, _, _ := strings.Cut(path, "?")
		if endpoint == "/v1/accounts" || strings.HasPrefix(endpoint, "/v1/accounts/") ||
			strings.HasPrefix(endpoint, "/v1/firesales/") ||
			(strings.HasPrefix(endpoint, "/v1/tasks/") && strings.HasSuffix(endpoint, "/dispatch")) ||
			(strings.HasPrefix(endpoint, "/v1/providers/") && (strings.HasSuffix(endpoint, "/refresh") || strings.HasSuffix(endpoint, "/candidates"))) {
			return "/v1/android/" + strings.TrimPrefix(path, "/v1/")
		}
		switch endpoint {
		case "/v1/scheduler/enable", "/v1/scheduler/disable", "/v1/firesales", "/v1/dashboard", "/v1/dashboard/events", "/v1/notifications", "/v1/metrics/efficiency", "/v1/resets":
			return "/v1/android/" + strings.TrimPrefix(path, "/v1/")
		}
	}
	if c.iosScope {
		return "/v1/ios/" + strings.TrimPrefix(path, "/v1/")
	}
	return path
}

// Client talks to a Redline service.
//
// It is the gomobile entry point, so it is constructed by function rather than
// struct literal and holds no exported fields: gomobile binds methods, not
// struct internals.
type Client struct {
	androidScope    bool
	androidFullView bool
	iosScope        bool
	baseURL         string
	token           string
	httpClient      *http.Client
	writeTransport  *http.Transport
	clock           func() time.Time
	// relay carries requests when the direct route is unreachable. Nil means
	// direct only, which is every desktop paired before relays existed.
	relay RelayFallback
	// relayFull is the same fallback when it was installed as the
	// header-preserving kind. Recorded at install time from the setter's
	// declared type, never rediscovered by asserting on relay: a value that
	// crossed gomobile is a proxy for what it was declared as, and an
	// assertion to anything wider fails on a phone while passing in every Go
	// test whose fake implements both.
	relayFull RelayFallbackFull
}

// A rule for every interface in this file that crosses gomobile:
//
// A value handed in from Kotlin or Swift arrives as a proxy for the parameter
// type as DECLARED, and nothing more. Asserting it to a wider interface at
// runtime always fails on a real phone, and always passes in a Go test whose
// fake happens to implement both. If a function needs the wider type, it must
// declare the wider type. RedeemPairingVia learned this by dropping the
// credential on every phone while every test stayed green.
//
// RelayFallbackFull is RelayFallback extended with header-preserving transport.
//
// Most endpoints only need the status and body, which the compact
// "<status> <body>" encoding covers. Pairing is the exception: the credential
// arrives as a Set-Cookie header, which the compact encoding drops. A fallback
// that implements this interface hands back a JSON envelope that includes
// headers so RedeemPairingVia can find the cookie. Every other path uses Do.
type RelayFallbackFull interface {
	RelayFallback
	// DoFull performs the request and returns a JSON-encoded tunnelResponse
	// {"status":N,"header":{...},"body":"..."}.
	DoFull(method, path, body string) (string, error)
}

// RelayFallback carries one request over a relayed tunnel.
//
// An interface rather than a func type because gomobile binds interfaces but
// not function values, and the Android implementation lives in Kotlin.
//
// Status is part of the contract, not an extra. The desktop's own code has to
// survive the tunnel or every relayed answer reads as a flat success: a
// dispatch refused with 409 would come back as neither started nor refused,
// and a 401 could never prompt a re-pair.
// The status travels with the body, encoded into one string, because gomobile
// binds neither multiple return values nor a proxied method returning a
// struct -- and when it cannot bind something it skips the whole file,
// silently, leaving the AAR without every type in it.
//
// An earlier version read the status back through a second call. That is two
// operations on shared state, and it raced: one shared client serves three
// view models on the phone, each refreshing on its own thread, so a dispatch
// could report the status of a usage refresh that finished between the calls.
// A probe crossed 4 of 200 concurrent dispatches and -race confirmed it.
// Returning both together leaves nothing to interleave.
type RelayFallback interface {
	// Do performs the request and returns "<status> <body>": the decimal
	// status, one space, then the raw body.
	//
	// A non-2xx status is NOT an error here -- it is the desktop's own answer.
	// An error means the relay itself failed.
	Do(method, path, body string) (string, error)
}

// splitRelayAnswer separates the status from the body.
//
// A malformed prefix is an error rather than an assumed 200. FormatRelayAnswer
// is the only producer and always emits a valid decimal, so a prefix that will
// not parse means the encoding itself broke -- and calling that success would
// hand the UI a body it would try to render as data. A failure that looks like
// success is the exact shape of bug this code has been bitten by repeatedly,
// and it costs nothing to make this one loud.
//
// Only the first space is consumed, so a body that itself begins with
// something status-shaped is returned intact.
func splitRelayAnswer(answer string) (int, string, error) {
	space := strings.IndexByte(answer, ' ')
	if space <= 0 {
		return 0, "", fmt.Errorf("relay answer has no status prefix")
	}
	status, err := strconv.Atoi(answer[:space])
	if err != nil {
		return 0, "", fmt.Errorf("relay answer has an unreadable status")
	}
	if status < 100 || status > 599 {
		return 0, "", fmt.Errorf("relay answer has an out-of-range status %d", status)
	}
	return status, answer[space+1:], nil
}

// FormatRelayAnswer builds the "<status> <body>" string a RelayFallback returns.
//
// Exported so the phone's implementation cannot get the encoding subtly wrong
// in a way that silently reads every answer as 200.
func FormatRelayAnswer(status int, body string) string {
	return strconv.Itoa(status) + " " + body
}

// RelayFallbackWithStatus adapts a function to RelayFallback, for tests and
// for Go callers with no object to hang the method on.
func RelayFallbackWithStatus(f func(method, path, body string) (int, string, error)) RelayFallback {
	return relayFallbackFunc(func(method, path, body string) (string, error) {
		status, answer, err := f(method, path, body)
		if err != nil {
			return "", err
		}
		return FormatRelayAnswer(status, answer), nil
	})
}

type relayFallbackFunc func(method, path, body string) (string, error)

func (f relayFallbackFunc) Do(method, path, body string) (string, error) {
	return f(method, path, body)
}

// RelayFallbackRaw adapts a function that returns the encoded answer itself.
//
// For tests that need to produce a malformed answer on purpose; real callers
// should use RelayFallbackWithStatus, which cannot get the encoding wrong.
func RelayFallbackRaw(f func(method, path, body string) (string, error)) RelayFallback {
	return relayFallbackFunc(f)
}

// routeKey marks the context value carrying how one request was served.
//
// Per-request rather than per-client: three view models share one client, so a
// field on the client is last-write-wins, and a Runs refresh going direct
// would clear what a Usage refresh had just set. The request that took the
// route is the only thing that can truthfully report it.
type routeKey struct{}

// routeRecorder collects the route for one request.
type routeRecorder struct{ relayed bool }

// withRoute returns a context that records how its request was served.
func withRoute(ctx context.Context) (context.Context, *routeRecorder) {
	recorder := &routeRecorder{}
	return context.WithValue(ctx, routeKey{}, recorder), recorder
}

// markRelayed records that this request crossed the relay. A request with no
// recorder -- every caller that does not care -- is unaffected.
func markRelayed(ctx context.Context) {
	if recorder, ok := ctx.Value(routeKey{}).(*routeRecorder); ok {
		recorder.relayed = true
	}
}

// SetRelayFallback installs the route used when the direct one fails.
//
// Set at the client rather than at each call site: every request already
// funnels through send, so one place covers all ~65 endpoints. The earlier
// attempt wired fallback into individual screens, which meant each had to
// reproduce its own request shape and anything missed kept failing silently.
func (c *Client) SetRelayFallback(fallback RelayFallback) {
	c.relay = fallback
	c.relayFull = nil
	c.boundDirectAttempts()
}

// boundDirectAttempts makes a silent direct route give way to the relay
// quickly. A transport a test injected is left alone.
func (c *Client) boundDirectAttempts() {
	if c.httpClient.Transport == nil {
		c.httpClient.Transport = relayAwareTransport(directGiveUp)
		// A connected write cannot fall back. Let it use the full request
		// deadline, with a separate pool so concurrent reads stay bounded.
		c.writeTransport = relayAwareTransport(0)
		// A stale socket from a prior network would count as connected and
		// suppress safe fallback. Establish a fresh route for each command.
		c.writeTransport.DisableKeepAlives = true
	}
}

// SetRelayFallbackFull installs a fallback that carries the desktop's headers
// as well as its body. The one caller that needs it is pairing, whose
// credential arrives as a Set-Cookie; every data endpoint is served by the
// compact kind. Declared as its own setter so the choice of route is made by
// the parameter type, which survives gomobile, and not by a runtime
// assertion, which does not.
func (c *Client) SetRelayFallbackFull(fallback RelayFallbackFull) {
	c.relay = fallback
	c.relayFull = fallback
	c.boundDirectAttempts()
}

// NewClient returns a client for the given Redline base URL and bearer token.
func NewClient(baseURL, token string) *Client {
	return NewClientWithClock(baseURL, token, time.Now)
}

// NewClientWithClock is NewClient with an injectable clock, so countdowns can
// be asserted deterministically in tests.
func NewClientWithClock(baseURL, token string, clock func() time.Time) *Client {
	if clock == nil {
		clock = time.Now
	}
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		// Tokens are pasted, read from files, and scanned from QR codes, so
		// they arrive with stray whitespace. A trailing newline makes an
		// invalid header value, which fails as a confusing transport error
		// rather than as an auth problem.
		token:      strings.TrimSpace(token),
		httpClient: &http.Client{Timeout: defaultTimeout},
		clock:      clock,
	}
}

// BaseURL reports the service this client targets, for display.
func (c *Client) BaseURL() string { return c.baseURL }

// now reads the injected clock. Every constructor path substitutes time.Now
// for a nil clock, so this does not need its own nil guard.
func (c *Client) now() time.Time { return c.clock() }

// get issues an authenticated GET and decodes a JSON response.
func (c *Client) get(ctx context.Context, path string, output any) error {
	return c.do(ctx, http.MethodGet, path, nil, output)
}

// postNoBody issues an authenticated POST with no request body and reports the
// response status alongside the decoded body.
//
// The status is returned because some endpoints distinguish outcomes by code
// rather than by payload: task dispatch uses 202 for "a run started" and 200
// for "considered and held back", which are opposite answers with similar
// bodies.
func (c *Client) postNoBody(ctx context.Context, path string, output any) (int, error) {
	return c.doWithStatus(ctx, http.MethodPost, path, nil, output)
}

// doCapturingResponse issues a request and hands back the response itself
// rather than a decoded body.
//
// Pairing needs this because its result arrives as a Set-Cookie header, not as
// JSON. The response body is drained and closed before returning, so the caller
// only inspects headers.
func (c *Client) doCapturingResponse(
	ctx context.Context, method, path string, body any,
) (*http.Response, error) {
	response, err := c.send(ctx, method, path, body)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, c.errorFromResponse(response)
	}
	return response, nil
}

func (c *Client) do(ctx context.Context, method, path string, body, output any) error {
	_, err := c.doWithStatus(ctx, method, path, body, output)
	return err
}

// send builds and issues one authenticated request. The caller closes the body.
//
// When baseURL is empty the client has no tailnet address to dial, and going
// straight to the relay avoids the 20-second default dial timeout that would
// otherwise fire before every relayed call. This is the case for a phone that
// paired from a relay-only QR.
func (c *Client) send(ctx context.Context, method, path string, body any) (*http.Response, error) {
	path = c.scopedPath(path)
	// Relay-only mode: no direct endpoint, skip straight to the fallback.
	if c.baseURL == "" {
		if c.relay == nil {
			return nil, errors.New("no direct endpoint and no relay configured")
		}
		relayed, err := c.relayRequestWithContext(ctx, method, path, body)
		if err != nil {
			return nil, err
		}
		markRelayed(ctx)
		return relayed, nil
	}

	var reader *strings.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("encode request: %w", err)
		}
		reader = strings.NewReader(string(encoded))
	}

	var request *http.Request
	var err error
	if reader != nil {
		request, err = http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	} else {
		request, err = http.NewRequestWithContext(ctx, method, c.baseURL+path, nil)
	}
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		request.Header.Set("Authorization", "Bearer "+c.token)
	}

	// Keep per-request timeout and redirect policies off the shared client.
	httpClient := *c.httpClient
	if timeout, ok := ctx.Value(directAttemptTimeoutKey{}).(time.Duration); ok {
		httpClient.Timeout = timeout
	}
	readOnly := method == http.MethodGet || method == http.MethodHead
	if !readOnly || c.iosScope || c.androidScope {
		// A redirected GET could leave the scoped namespace. Redirected writes
		// could also cause a 307/308 replay.
		httpClient.CheckRedirect = refuseRedirect
	}
	var acquiring, connected atomic.Bool
	if !readOnly {
		if c.writeTransport != nil {
			httpClient.Transport = c.writeTransport
		}
		if c.relay != nil {
			// GotConn runs before any request bytes can be sent. Waiting for
			// WroteRequest would miss partial writes and late callbacks. Require
			// GetConn too so an untraced transport fails closed.
			trace := &httptrace.ClientTrace{
				GetConn: func(string) { acquiring.Store(true) },
				GotConn: func(httptrace.GotConnInfo) { connected.Store(true) },
			}
			request = request.WithContext(httptrace.WithClientTrace(request.Context(), trace))
		}
	}
	response, err := httpClient.Do(request)
	if err != nil {
		// Once connected the desktop may have committed the change even if
		// its response timed out. Only reads can safely retry in that case.
		if c.relay != nil && ctx.Err() == nil && (readOnly || (acquiring.Load() && !connected.Load())) {
			if relayed, relayErr := c.relayRequestWithContext(ctx, method, path, body); relayErr == nil {
				markRelayed(ctx)
				return relayed, nil
			} else {
				// Preserve both routes. In particular ErrEntitlementRefused must
				// survive so the app asks for renewal rather than diagnosing wifi.
				return nil, fmt.Errorf("direct and relay routes failed: %w", errors.Join(err, relayErr))
			}
		}
		// Transport failures are reachability problems, never auth problems;
		// keeping them distinct is what lets the UI say "desktop unreachable"
		// rather than "please pair again".
		return nil, fmt.Errorf("reach redline at %s: %w", c.baseURL, err)
	}
	return response, nil
}

// relayRequestWithContext bounds time-boxed push calls by their original
// deadline. The gomobile callback cannot be cancelled, so a late result is
// dropped. Buffering lets its goroutine exit even after the caller has left.
func (c *Client) relayRequestWithContext(ctx context.Context, method, path string, body any) (*http.Response, error) {
	if ctx.Value(directAttemptTimeoutKey{}) == nil {
		return c.relayRequest(method, path, body)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	type result struct {
		response *http.Response
		err      error
	}
	answer := make(chan result, 1)
	go func() {
		response, err := c.relayRequest(method, path, body)
		answer <- result{response, err}
	}()
	select {
	case got := <-answer:
		if err := ctx.Err(); err != nil {
			if got.response != nil {
				got.response.Body.Close()
			}
			return nil, err
		}
		return got.response, got.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// relayRequest replays one request through the relay and shapes the answer
// like an http.Response so callers cannot tell the routes apart.
//
// When the fallback implements RelayFallbackFull, the full response envelope
// (including headers) is decoded so response.Cookies() works. The compact
// path is the default: every endpoint except pairing redeem only needs the
// body.
func (c *Client) relayRequest(method, path string, body any) (*http.Response, error) {
	encoded := ""
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("encode request: %w", err)
		}
		encoded = string(raw)
	}

	// The full route only when it was installed as such. Not an assertion on
	// c.relay: see relayFull.
	if c.relayFull != nil {
		return c.relayRequestFull(c.relayFull, method, path, encoded)
	}

	answer, err := c.relay.Do(method, path, encoded)
	if err != nil {
		return nil, err
	}
	status, decoded, err := splitRelayAnswer(answer)
	if err != nil {
		return nil, err
	}
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(decoded)),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
	}, nil
}

// relayRequestFull uses the header-preserving DoFull path, populating
// http.Response.Header so the caller can read cookies and other headers.
func (c *Client) relayRequestFull(full RelayFallbackFull, method, path, encoded string) (*http.Response, error) {
	answer, err := full.DoFull(method, path, encoded)
	if err != nil {
		return nil, err
	}
	var env tunnelResponse
	if err := json.Unmarshal([]byte(answer), &env); err != nil {
		return nil, fmt.Errorf("decode full relay response: %w", err)
	}
	if env.Status < 100 || env.Status > 599 {
		return nil, fmt.Errorf("relay full response has invalid status %d", env.Status)
	}
	// Only the headers that still mean something after the trip. The body
	// was re-serialised into a JSON envelope, so the desktop's Content-Length
	// is a lie; Transfer-Encoding and Connection describe a hop that does not
	// exist here. An allowlist rather than a hop-by-hop blocklist, because
	// the one consumer needs exactly one header and a future one that wants
	// more should have to say so.
	hdr := http.Header{}
	for _, name := range relayedResponseHeaders {
		if values := env.Header.Values(name); len(values) > 0 {
			hdr[name] = values
		}
	}
	if hdr.Get("Content-Type") == "" {
		hdr.Set("Content-Type", "application/json")
	}
	return &http.Response{
		StatusCode: env.Status,
		Body:       io.NopCloser(strings.NewReader(string(env.Body))),
		Header:     hdr,
	}, nil
}

// relayedResponseHeaders is what a relayed reply may carry back to a caller.
// Set-Cookie is how pairing delivers the credential; Content-Type tells the
// decoder what the body is.
var relayedResponseHeaders = []string{"Set-Cookie", "Content-Type"}

// errorFromResponse turns a non-2xx into an apiError carrying the service's own
// explanation, so the UI can show why rather than a bare status code.
func (c *Client) errorFromResponse(response *http.Response) error {
	var problem struct {
		Error string `json:"error"`
	}
	_ = json.NewDecoder(response.Body).Decode(&problem)
	if problem.Error == "" {
		// Not response.Status: it already starts with the code apiError
		// prints, and a relayed answer has none at all.
		problem.Error = http.StatusText(response.StatusCode)
		if problem.Error == "" {
			problem.Error = "unexpected status"
		}
	}
	return &apiError{StatusCode: response.StatusCode, Message: problem.Error}
}

func (c *Client) doWithStatus(ctx context.Context, method, path string, body, output any) (int, error) {
	response, err := c.send(ctx, method, path, body)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		if c.androidScope && response.StatusCode == http.StatusNotFound && strings.HasPrefix(path, "/v1/dashboard?") {
			return response.StatusCode, errAndroidUpgrade
		}
		if c.iosScope && response.StatusCode == http.StatusNotFound && strings.HasPrefix(path, "/v1/dashboard?") {
			return response.StatusCode, errIOSUpgrade
		}
		return response.StatusCode, c.errorFromResponse(response)
	}

	if output != nil {
		err := json.NewDecoder(response.Body).Decode(output)
		// An empty body is a legitimate answer for a status that carries its
		// own meaning, such as 202 for "accepted". Treating the absent body as
		// a decode failure would report a successful request as an error.
		if err != nil && !errors.Is(err, io.EOF) {
			return response.StatusCode, fmt.Errorf("decode response: %w", err)
		}
	}
	return response.StatusCode, nil
}

func refuseRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
