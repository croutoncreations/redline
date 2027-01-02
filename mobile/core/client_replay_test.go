package core

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// lateListener picks up each connection late, as a loaded CI runner does. The
// client's connect still succeeds at once.
type lateListener struct{ net.Listener }

func (l lateListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	time.Sleep(150 * time.Millisecond)
	return conn, err
}

// The Mac can commit a change before the phone sees response headers. A
// timeout at that point must not turn one tap into a second command.
func TestDirectTimeoutOnlyReplaysReads(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			var received atomic.Int32
			arrived := make(chan struct{}, 1)
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				received.Add(1)
				select {
				case arrived <- struct{}{}:
				default:
				}
				<-r.Context().Done()
			}))
			server.Listener = lateListener{server.Listener}
			server.Start()
			defer server.Close()
			client := NewClient(server.URL, "token")
			relayed := 0
			client.SetRelayFallback(RelayFallbackWithStatus(func(method, path, body string) (int, string, error) {
				relayed++
				return http.StatusOK, "{}", nil
			}))
			// Time out waiting for the reply, not the whole request: a short
			// overall timeout can expire before a busy runner has connected,
			// when replaying a write is allowed.
			transport := client.writeTransport
			if method == http.MethodGet {
				transport = client.httpClient.Transport.(*http.Transport)
			}
			transport.ResponseHeaderTimeout = 100 * time.Millisecond
			var body any
			if method == http.MethodPut {
				body = map[string]string{"name": "test"}
			}
			err := client.do(context.Background(), method, "/v1/tasks/example/dispatch", body, nil)
			// The client can give up before the server has read the request.
			select {
			case <-arrived:
			case <-time.After(5 * time.Second):
			}
			if received.Load() != 1 {
				t.Fatalf("direct requests = %d, want 1", received.Load())
			}
			if method == http.MethodGet {
				if err != nil || relayed != 1 {
					t.Errorf("read failed to fall back: err=%v relayed=%d", err, relayed)
				}
			} else if err == nil || relayed != 0 {
				t.Errorf("ambiguous mutation must fail without replay: err=%v relayed=%d", err, relayed)
			}
		})
	}
}

func TestDispatchLostReplyDoesNotBecomeARelayedRefusal(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic(http.ErrAbortHandler) // The desktop accepted the dispatch but lost the connection.
	}))
	defer server.Close()
	client := NewClient(server.URL, "token")
	client.SetRelayFallback(RelayFallbackWithStatus(func(method, path, body string) (int, string, error) {
		t.Error("replayed a dispatch after losing the reply")
		return http.StatusConflict, "{}", nil
	}))
	if result, err := client.DispatchTask("example"); err == nil {
		t.Fatalf("ambiguous dispatch returned a definitive answer: %s", result)
	}
}

func TestMutationDoesNotFollowRedirect(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/second" {
			t.Error("replayed a mutation on redirect")
			return
		}
		http.Redirect(w, r, "/second", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	client := NewClient(server.URL, "token")
	if _, err := client.DispatchTask("example"); err == nil {
		t.Fatal("expected a redirect error")
	}
}

// Once connected, a mutation cannot use the relay. A valid direct answer
// after the short read fallback window should still reach the caller.
func TestDispatchWaitsPastReadFallbackWindow(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(directGiveUp + 150*time.Millisecond)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	client := NewClient(server.URL, "token")
	client.SetRelayFallback(RelayFallbackWithStatus(func(method, path, body string) (int, string, error) {
		t.Error("replayed a slow dispatch")
		return http.StatusConflict, "{}", nil
	}))
	result, err := client.DispatchTask("slow")
	if err != nil || !strings.Contains(result, `"started":true`) {
		t.Fatalf("lost slow dispatch result: %s, %v", result, err)
	}
}

// A cached socket from before a network change would suppress fallback even
// though a fresh dial could prove the direct route was unavailable.
func TestWriteRedialsAfterRouteChange(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusAccepted) }))
	defer server.Close()
	client := NewClient(server.URL, "token")
	relayed := 0
	client.SetRelayFallback(RelayFallbackWithStatus(func(method, path, body string) (int, string, error) { relayed++; return http.StatusAccepted, "{}", nil }))
	if _, err := client.DispatchTask("first"); err != nil {
		t.Fatal(err)
	}
	server.Listener.Close() // Existing keep-alive connections could still answer.
	if _, err := client.DispatchTask("second"); err != nil {
		t.Fatal(err)
	}
	if relayed != 1 {
		t.Fatalf("relay calls = %d, want 1", relayed)
	}
}
