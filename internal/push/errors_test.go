package push

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/store"
)

// requireSafeError checks that an error names each wanted detail and never
// repeats a credential, whatever the relay sent back.
func requireSafeError(t *testing.T, err error, wants ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range wants {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
	requireNoSecrets(t, err.Error())
}

func requireNoSecrets(t *testing.T, text string) {
	t.Helper()
	for _, secret := range []string{"shared-secret", "private-token", "private-path"} {
		if strings.Contains(text, secret) {
			t.Errorf("%q leaked into %q", secret, text)
		}
	}
}

func hostOf(t *testing.T, raw string) string {
	t.Helper()
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return parsed.Host
}

func testWake() Wake {
	return Wake{Provider: "fcm", Platform: "android", Token: "private-token", Hint: WakeHint{DeliveryID: 42, Kind: "job"}}
}

func TestRelayRejectionNamesStatusCodeAndRemedy(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
		body   string
		wants  []string
	}{
		{"wrong shared secret", 401, `{"code":"unauthorized"}`, []string{"HTTP 401", "unauthorized", "push.auth_token_file", "PUSH_AUTH_TOKENS"}},
		{"unauthorized without a code", 403, `forbidden`, []string{"HTTP 403", "push.auth_token_file"}},
		{"relay FCM credentials", 502, `{"code":"push_upstream_auth"}`, []string{"HTTP 502", "push_upstream_auth", "FCM_SERVICE_ACCOUNT_JSON", "FCM_PROJECT_ID"}},
		{"FCM unavailable", 503, `{"code":"push_upstream_unavailable"}`, []string{"HTTP 503", "push_upstream_unavailable", "not retried"}},
		{"FCM rejected", 502, `{"code":"push_upstream_error"}`, []string{"HTTP 502", "push_upstream_error", "FCM"}},
		{"provider", 400, `{"code":"unsupported_provider"}`, []string{"HTTP 400", "unsupported_provider", "fcm"}},
		{"payload", 400, `{"error":{"code":"invalid_request"}}`, []string{"HTTP 400", "invalid_request"}},
		{"rate limited", 429, ``, []string{"HTTP 429", "rate limit"}},
		// A relay response is untrusted: only the relay's fixed codes are repeated.
		{"hostile code", 500, `{"code":"shared-secret private-token","error":"private-token"}`, []string{"HTTP 500", "relay logs"}},
		{"not JSON", 500, `<html>shared-secret</html>`, []string{"HTTP 500", "relay logs"}},
		{"redirect", 307, `private-token`, []string{"HTTP 307", "redirects are not followed", "push.relay_url"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Location", "/private-token")
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer relay.Close()
			transport := &RelayTransport{BaseURL: relay.URL + "/private-path", AuthToken: "shared-secret"}
			err := transport.Wake(t.Context(), testWake())
			requireSafeError(t, err, append(tt.wants, "push relay request failed", hostOf(t, relay.URL))...)
			if !errors.Is(err, errRelay) {
				t.Errorf("err %v is not errRelay", err)
			}
		})
	}
}

func TestUnconfiguredRelayNamesStatusAndBackoff(t *testing.T) {
	for status, wants := range map[int][]string{
		404: {"HTTP 404", "/v1/push", "push.relay_url"},
		501: {"HTTP 501", "PUSH_AUTH_TOKENS", "FCM_SERVICE_ACCOUNT_JSON", "FCM_PROJECT_ID"},
	} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`shared-secret private-token`))
			}))
			defer relay.Close()
			transport := &RelayTransport{BaseURL: relay.URL, AuthToken: "shared-secret"}
			first := transport.Wake(t.Context(), testWake())
			requireSafeError(t, first, append(wants, hostOf(t, relay.URL), "suppressing wakes until", "restart")...)
			if !errors.Is(first, ErrNotConfigured) {
				t.Errorf("err %v is not ErrNotConfigured", first)
			}
			// Concurrent workers can hit the backoff before the first response is
			// logged, so a suppressed wake must carry the same explanation.
			second := transport.Wake(t.Context(), testWake())
			if !errors.Is(second, ErrNotConfigured) || second.Error() != first.Error() {
				t.Errorf("suppressed wake error = %v, want %v", second, first)
			}
		})
	}
}

func TestRelayTransportFailureNamesCause(t *testing.T) {
	wake := func(t *testing.T, ctx context.Context, base string) error {
		t.Helper()
		transport := &RelayTransport{BaseURL: base + "/private-path", AuthToken: "shared-secret"}
		err := transport.Wake(ctx, testWake())
		if !errors.Is(err, errRelay) {
			t.Errorf("err %v is not errRelay", err)
		}
		return err
	}
	t.Run("connection refused", func(t *testing.T) {
		relay := httptest.NewServer(http.NotFoundHandler())
		relay.Close()
		requireSafeError(t, wake(t, t.Context(), relay.URL), hostOf(t, relay.URL), syscall.ECONNREFUSED.Error())
	})
	t.Run("timeout", func(t *testing.T) {
		release := make(chan struct{})
		relay := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
		defer relay.Close()
		defer close(release)
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		requireSafeError(t, wake(t, ctx, relay.URL), hostOf(t, relay.URL), "timed out")
	})
	t.Run("canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		requireSafeError(t, wake(t, ctx, "http://127.0.0.1:1"), "127.0.0.1:1", "canceled")
	})
	t.Run("untrusted certificate", func(t *testing.T) {
		relay := httptest.NewUnstartedServer(http.NotFoundHandler())
		relay.Config.ErrorLog = log.New(io.Discard, "", 0)
		relay.StartTLS()
		defer relay.Close()
		requireSafeError(t, wake(t, t.Context(), relay.URL), hostOf(t, relay.URL), "TLS certificate verification failed")
	})
	// net/http quotes a malformed response in its error text.
	t.Run("malformed response echoing credentials", func(t *testing.T) {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		go func() {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			// Drain the whole request so closing does not reset the connection.
			request, err := http.ReadRequest(bufio.NewReader(conn))
			if err != nil {
				return
			}
			_, _ = io.Copy(io.Discard, request.Body)
			_, _ = conn.Write([]byte("HTTP/1.1 shared-secret private-token\r\n\r\n"))
		}()
		requireSafeError(t, wake(t, t.Context(), "http://"+listener.Addr().String()), listener.Addr().String(), "no usable response", "push.relay_url")
	})
}

func TestDescribeSendErrorDNS(t *testing.T) {
	wrap := func(dns *net.DNSError) error {
		return &url.Error{Op: "Post", URL: "https://relay.invalid/private-path", Err: &net.OpError{Op: "dial", Net: "tcp", Err: dns}}
	}
	requireSafeError(t, errors.New(describeSendError(wrap(&net.DNSError{Err: "no such host", Name: "relay.invalid", IsNotFound: true}))), "DNS lookup found no such host")
	requireSafeError(t, errors.New(describeSendError(wrap(&net.DNSError{Err: "server misbehaving", Name: "relay.invalid"}))), "DNS lookup failed")
}

type failingStore struct {
	memoryStore
	listErr, getErr, deleteErr error
}

func (s *failingStore) ActivePushRegistrations(ctx context.Context, issuer string) ([]store.PushRegistration, error) {
	if s.listErr != nil {
		return nil, s.listErr
	}
	return s.memoryStore.ActivePushRegistrations(ctx, issuer)
}
func (s *failingStore) ActivePushRegistration(ctx context.Context, issuer, id string) (store.PushRegistration, bool, error) {
	if s.getErr != nil {
		return store.PushRegistration{}, false, s.getErr
	}
	return s.memoryStore.ActivePushRegistration(ctx, issuer, id)
}
func (s *failingStore) DeletePushRegistrationToken(ctx context.Context, id, token string) error {
	if s.deleteErr != nil {
		return s.deleteErr
	}
	return s.memoryStore.DeletePushRegistrationToken(ctx, id, token)
}

type errorTransport struct{ err error }

func (e errorTransport) Wake(context.Context, Wake) error { return e.err }

func TestDispatcherLogsNameDeliveryDeviceAndCause(t *testing.T) {
	registration := store.PushRegistration{DeviceSessionID: "device-1", Provider: "fcm", Platform: "android", Token: "private-token"}
	locked := errors.New("database is locked")
	for _, tt := range []struct {
		name      string
		data      *failingStore
		transport Transport
		wants     []string
	}{
		{"wake", &failingStore{}, errorTransport{errors.New("relay said no")},
			[]string{"push wake failed", "delivery 42", "(job)", "device device-1", "fcm/android", "relay said no"}},
		{"list registrations", &failingStore{listErr: locked}, errorTransport{},
			[]string{"push wake skipped", "delivery 42", "(job)", "list push registrations", "database is locked"}},
		{"re-resolve registration", &failingStore{getErr: locked}, errorTransport{},
			[]string{"push wake failed", "delivery 42", "device device-1", "look up push registration", "database is locked"}},
		{"token unregistered", &failingStore{}, errorTransport{ErrUnregistered},
			[]string{"device device-1", "fcm/android", "unregistered", "delivery 42", "register again"}},
		{"removal", &failingStore{deleteErr: locked}, errorTransport{ErrUnregistered},
			[]string{"push registration removal failed", "device device-1", "database is locked"}},
		{"disabled with reason", &failingStore{}, Disabled{Reason: "push.relay_url is empty"},
			[]string{"push not configured: push.relay_url is empty"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.data.registrations = []store.PushRegistration{registration}
			var logs bytes.Buffer
			d := NewDispatcher(tt.data, "issuer", tt.transport, log.New(&logs, "", 0))
			d.Dispatch(t.Context(), 42, "run.failed", true)
			d.Close()
			for _, want := range tt.wants {
				if !strings.Contains(logs.String(), want) {
					t.Errorf("logs %q do not mention %q", logs.String(), want)
				}
			}
			requireNoSecrets(t, logs.String())
		})
	}
}

func TestDispatcherDropLogNamesWakeAndTotal(t *testing.T) {
	b := blockingTransport{make(chan struct{}, 8), make(chan struct{})}
	data := &memoryStore{}
	for _, device := range []string{"busy-1", "busy-2", "busy-3", "busy-4"} {
		data.registrations = append(data.registrations, store.PushRegistration{DeviceSessionID: device})
	}
	var logs bytes.Buffer
	d := NewDispatcher(data, "", b, log.New(&logs, "", 0))
	d.Dispatch(t.Context(), 1, "run.started", false)
	for range 4 {
		select {
		case <-b.entered:
		case <-time.After(time.Second):
			t.Fatal("worker not started")
		}
	}
	// With every worker blocked, fill the queue exactly and add one more.
	data.mu.Lock()
	data.registrations = nil
	for i := range cap(d.queue) {
		data.registrations = append(data.registrations, store.PushRegistration{DeviceSessionID: fmt.Sprint("queued-", i)})
	}
	data.registrations = append(data.registrations, store.PushRegistration{DeviceSessionID: "overflow"})
	data.mu.Unlock()
	d.Dispatch(t.Context(), 2, "reset.expiring", false)
	// Dispatch has returned and no worker can finish, so logs is quiet here.
	got := logs.String()
	d.Close()
	for _, want := range []string{"push queue full", "256", "delivery 2", "(reset)", "device overflow", "1 dropped since start"} {
		if !strings.Contains(got, want) {
			t.Errorf("logs %q do not mention %q", got, want)
		}
	}
}
