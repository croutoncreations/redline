// Package push sends content-free wake hints through an optional transport.
package push

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"
)

var ErrNotConfigured = errors.New("push not configured")
var ErrUnregistered = errors.New("push registration unregistered")
var errRelay = errors.New("push relay request failed")

type WakeHint struct {
	DeliveryID int64  `json:"delivery_id"`
	Kind       string `json:"kind"`
}
type Wake struct {
	Provider string   `json:"provider"`
	Token    string   `json:"token"`
	Platform string   `json:"platform"`
	Hint     WakeHint `json:"hint"`
}

// Transport sends one wake. The dispatcher logs Wake's errors verbatim, so they
// must never contain device tokens, shared secrets, or response content.
type Transport interface {
	Wake(context.Context, Wake) error
}

// Disabled is the transport used when there is no relay to call. Reason, when
// set, is logged so an operator can tell why no device is being woken.
type Disabled struct{ Reason string }

func (d Disabled) Wake(context.Context, Wake) error {
	if d.Reason == "" {
		return ErrNotConfigured
	}
	return fmt.Errorf("%w: %s", ErrNotConfigured, d.Reason)
}

// RelayTransport errors name the relay host, the HTTP status, and causes written
// here. They deliberately never include response bodies, request URLs, or HTTP
// error strings: any of them could reflect tokens or credentials.
type RelayTransport struct {
	BaseURL   string
	AuthToken string
	mu        sync.Mutex
	// backoffs is keyed by push provider: the relay holds each provider's
	// secrets separately and reports only the one it lacks. Guarded by mu.
	backoffs map[string]relayBackoff
}

type relayBackoff struct {
	until time.Time
	err   error // explains the backoff
}

func (t *RelayTransport) Wake(ctx context.Context, wake Wake) error {
	t.mu.Lock()
	backoff := t.backoffs[wake.Provider]
	t.mu.Unlock()
	if time.Now().Before(backoff.until) {
		return backoff.err
	}
	payload, err := json.Marshal(wake)
	if err != nil {
		return t.failure(errRelay, "could not encode the wake payload")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(t.BaseURL, "/")+"/v1/push", bytes.NewReader(payload))
	if err != nil {
		return t.failure(errRelay, "could not build the request; check push.relay_url")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+t.AuthToken)
	// Never forward a shared secret or device token through a redirect.
	client := http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(req)
	if err != nil {
		return t.failure(errRelay, describeSendError(err))
	}
	defer response.Body.Close()
	if response.StatusCode == 404 || response.StatusCode == 501 {
		return t.backOff(wake.Provider, response.StatusCode)
	}
	if response.StatusCode == 410 {
		return ErrUnregistered
	}
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		return nil
	}
	detail := fmt.Sprintf("HTTP %d: %s", response.StatusCode, statusRemedy(response.StatusCode))
	var body struct {
		Code  string          `json:"code"`
		Error json.RawMessage `json:"error"`
	}
	if json.NewDecoder(io.LimitReader(response.Body, 8192)).Decode(&body) == nil {
		var code string
		_ = json.Unmarshal(body.Error, &code)
		var nested struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(body.Error, &nested)
		if body.Code == "unregistered" || code == "unregistered" || nested.Code == "unregistered" {
			return ErrUnregistered
		}
		for _, candidate := range []string{body.Code, code, nested.Code} {
			// Only a code listed here is repeated; other response text is not.
			if remedy, known := relayCodeRemedy(wake.Provider, candidate); known {
				detail = fmt.Sprintf("HTTP %d (%s): %s", response.StatusCode, candidate, remedy)
				break
			}
		}
	}
	return t.failure(errRelay, detail)
}

// failure names the endpoint by host alone, leaving out any configured path.
func (t *RelayTransport) failure(kind error, detail string) error {
	host := "the push.relay_url host"
	if parsed, err := url.Parse(t.BaseURL); err == nil && parsed.Host != "" {
		host = parsed.Host
	}
	return fmt.Errorf("%w: POST /v1/push on %s: %s", kind, host, detail)
}

// backOff suppresses a provider's sends for an hour after a relay reports that
// it cannot push to it. Suppressed wakes return the same explanation.
func (t *RelayTransport) backOff(provider string, status int) error {
	cause := "no push endpoint there; check that push.relay_url points at a relay with push support"
	if status == http.StatusNotImplemented {
		secrets := "FCM_SERVICE_ACCOUNT_JSON and FCM_PROJECT_ID"
		if strings.HasPrefix(provider, "apns") {
			secrets = "APNS_AUTH_KEY_P8, APNS_KEY_ID, APNS_TEAM_ID and APNS_TOPIC"
		}
		cause = "the relay has push unconfigured; set its PUSH_AUTH_TOKENS, " + secrets + " secrets"
	}
	until := time.Now().Add(time.Hour)
	err := t.failure(ErrNotConfigured, fmt.Sprintf("HTTP %d: %s; suppressing wakes until %s for provider %q, then retrying (logged once until such a wake succeeds; restart Redline to retry sooner)",
		status, cause, until.UTC().Format(time.RFC3339), provider))
	t.mu.Lock()
	if t.backoffs == nil {
		t.backoffs = map[string]relayBackoff{}
	}
	t.backoffs[provider] = relayBackoff{until: until, err: err}
	t.mu.Unlock()
	return err
}

// relayCodeRemedy explains a code for the provider that was being woken: the
// bundled relay reports FCM and APNs failures with the same upstream codes.
func relayCodeRemedy(provider, code string) (string, bool) {
	if strings.HasPrefix(provider, "apns") {
		if remedy, known := apnsCodeRemedies[code]; known {
			return remedy, true
		}
	}
	remedy, known := relayCodeRemedies[code]
	return remedy, known
}

// relayCodeRemedies covers the fixed error codes of the bundled relay.
var relayCodeRemedies = map[string]string{
	"unauthorized":              "the relay rejected the shared secret; check that the SHA-256 digest of the secret in push.auth_token_file is listed in the relay's PUSH_AUTH_TOKENS (restart Redline after changing the file)",
	"invalid_request":           "the relay rejected the wake payload; check that the relay and Redline versions are compatible",
	"unsupported_provider":      "the relay does not support this registration's provider; update the relay to a version that accepts fcm, apns and apns_sandbox",
	"push_upstream_auth":        "the relay could not authenticate to FCM; check its FCM_SERVICE_ACCOUNT_JSON and FCM_PROJECT_ID secrets",
	"push_upstream_unavailable": "FCM is unreachable or rate limiting the relay; this wake is not retried",
	"push_upstream_error":       "the relay got an unexpected answer from FCM; check its FCM_PROJECT_ID secret and its logs",
}

// apnsCodeRemedies replaces the FCM wording above for APNs wakes.
var apnsCodeRemedies = map[string]string{
	"push_upstream_auth":        "APNs refused the relay's credentials; check its APNS_AUTH_KEY_P8, APNS_KEY_ID and APNS_TEAM_ID secrets",
	"push_upstream_unavailable": "APNs is unavailable or rate limiting the relay; this wake is not retried",
	"push_upstream_error":       "the relay could not send through APNs; check that the relay can reach APNs, its APNS_AUTH_KEY_P8 and APNS_TOPIC secrets, that the token matches the APNs environment, and the relay logs",
}

// statusRemedy applies when the response carries no code listed above.
func statusRemedy(status int) string {
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return "the relay refused access; check that push.auth_token_file holds the secret the relay expects"
	case status >= 300 && status < 400:
		return "redirects are not followed; set push.relay_url to the relay's final address"
	case status == http.StatusTooManyRequests:
		return "the relay is rate limiting; this wake is not retried"
	case status >= 500:
		return "the relay failed; check the relay logs"
	default:
		return "unexpected response; check that push.relay_url points at a Redline relay"
	}
}

// describeSendError explains a request that got no response, using fixed text
// and operating system error names. The error's own string is never used:
// net/http quotes the request URL in it, and echoes a malformed response.
func describeSendError(err error) string {
	var dnsErr *net.DNSError
	var timeout net.Error
	var certificate *tls.CertificateVerificationError
	var errno syscall.Errno
	switch {
	case errors.Is(err, context.Canceled):
		return "request canceled"
	case errors.As(err, &dnsErr) && dnsErr.IsNotFound:
		return "DNS lookup found no such host; check the host in push.relay_url"
	case errors.As(err, &dnsErr):
		return "DNS lookup failed; check this machine's network and DNS"
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout()):
		return "timed out waiting for the relay"
	case errors.As(err, &certificate):
		return "TLS certificate verification failed; check the relay's certificate and this machine's clock"
	case errors.As(err, &errno):
		return errno.Error() + "; check that the relay is running and reachable from this machine"
	default:
		return "request failed with no usable response; check that push.relay_url points at a healthy relay"
	}
}
