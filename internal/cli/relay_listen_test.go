package cli

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/croutoncreations/redline/internal/api"
	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/relay"
	"github.com/croutoncreations/redline/internal/store/storetest"
	core "github.com/croutoncreations/redline/mobile/core"
)

// A service started with a wildcard --listen reports an unspecified listener
// address. Relayed phone requests must not carry it as their Host, which the
// API does not trust.
func TestRelayDialerReachesAPIOnWildcardListenAddress(t *testing.T) {
	for _, test := range []struct{ name, loopback, unspecified string }{
		{"IPv4", "127.0.0.1", "0.0.0.0"},
		{"IPv6", "::1", "::"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Only loopback is bound, so the test never listens on the network.
			// The dialer is given the address a wildcard listener would report.
			listener, err := net.Listen("tcp", net.JoinHostPort(test.loopback, "0"))
			if err != nil {
				t.Skipf("no %s loopback: %v", test.name, err)
			}
			database, err := storetest.Open(filepath.Join(t.TempDir(), "redline.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = database.Close() })
			service := httptest.NewUnstartedServer(api.NewServer(config.Config{}, database, time.Now))
			_ = service.Listener.Close()
			service.Listener = listener
			service.Start()
			defer service.Close()
			_, port, err := net.SplitHostPort(listener.Addr().String())
			if err != nil {
				t.Fatal(err)
			}

			keypairPath := filepath.Join(t.TempDir(), "keypair")
			keypair, err := relay.LoadOrCreateKeypair(keypairPath)
			if err != nil {
				t.Fatal(err)
			}
			responses := make(chan relay.TunnelResponse, 1)
			failures := make(chan error, 1)
			fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					failures <- err
					return
				}
				defer conn.CloseNow()
				response, err := relayPhoneRequest(r.Context(), conn, core.DesktopPublicKey(keypair), "/v1/health")
				if err != nil {
					failures <- err
					return
				}
				responses <- response
				_, _, _ = conn.Read(r.Context())
			}))
			defer fake.Close()

			cfg := config.Config{}
			cfg.Relay.KeypairPath = keypairPath
			dialer, err := newRelayDialer(cfg, config.ResolvedRelay{
				RelayManagedState: config.RelayManagedState{URL: fake.URL, SessionID: "session-wildcard-1234"},
			}, func() string { return "" }, net.JoinHostPort(test.unspecified, port), nil, nil, t.Logf)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			done := make(chan struct{})
			go func() { dialer.Run(ctx); close(done) }()
			defer func() { cancel(); <-done }()

			select {
			case response := <-responses:
				if response.Status != http.StatusOK {
					t.Fatalf("relayed request = %d %s, want 200", response.Status, response.Body)
				}
			case err := <-failures:
				t.Fatal(err)
			case <-ctx.Done():
				t.Fatal("relayed request got no response")
			}
		})
	}
}

// relayPhoneRequest plays a paired phone on one relay channel: it completes
// the Noise handshake with the desktop and sends a single GET.
func relayPhoneRequest(ctx context.Context, conn *websocket.Conn, desktopKey, path string) (relay.TunnelResponse, error) {
	var none relay.TunnelResponse
	phone, err := core.NewInitiatorSession(desktopKey)
	if err != nil {
		return none, err
	}
	channel := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	exchange := func(payload []byte) ([]byte, error) {
		if err := conn.Write(ctx, websocket.MessageBinary, append(append([]byte(nil), channel...), payload...)); err != nil {
			return nil, err
		}
		_, reply, err := conn.Read(ctx)
		if err != nil {
			return nil, err
		}
		return reply[len(channel):], nil
	}
	opening, err := phone.StartHandshake()
	if err != nil {
		return none, err
	}
	reply, err := exchange(opening)
	if err != nil {
		return none, err
	}
	if err := phone.FinishHandshake(reply); err != nil {
		return none, err
	}
	request, err := relay.EncodeRequestParts(http.MethodGet, path, nil, nil)
	if err != nil {
		return none, err
	}
	sealed, err := phone.Seal(request)
	if err != nil {
		return none, err
	}
	if reply, err = exchange(sealed); err != nil {
		return none, err
	}
	opened, err := phone.Open(reply)
	if err != nil {
		return none, err
	}
	return relay.DecodeResponse(opened)
}
