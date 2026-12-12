package core

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// The Mac can commit a change before the phone sees response headers. A
// timeout at that point must not turn one tap into a second command.
func TestDirectHeaderTimeoutOnlyReplaysReads(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			var received atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				received.Add(1)
				<-r.Context().Done()
			}))
			defer server.Close()
			client := NewClient(server.URL, "token")
			relayed := 0
			client.SetRelayFallback(RelayFallbackWithStatus(func(method, path, body string) (int, string, error) {
				relayed++
				return http.StatusOK, "{}", nil
			}))
			client.httpClient.Transport.(*http.Transport).ResponseHeaderTimeout = 100 * time.Millisecond
			var body any
			if method == http.MethodPut {
				body = map[string]string{"name": "test"}
			}
			err := client.do(context.Background(), method, "/v1/tasks/example/dispatch", body, nil)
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
