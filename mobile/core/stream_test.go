package core

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// recorder captures what the stream hands back, standing in for the UI.
type recorder struct {
	mu       sync.Mutex
	payloads []string
	states   []string
}

func (r *recorder) OnUsage(payload string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.payloads = append(r.payloads, payload)
}

func (r *recorder) OnState(state string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.states = append(r.states, state)
}

func (r *recorder) snapshot() ([]string, []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.payloads...), append([]string(nil), r.states...)
}

func (r *recorder) waitForPayloads(t *testing.T, count int) []string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		payloads, _ := r.snapshot()
		if len(payloads) >= count {
			return payloads
		}
		time.Sleep(10 * time.Millisecond)
	}
	payloads, states := r.snapshot()
	t.Fatalf("timed out waiting for %d payloads; got %d, states %v", count, len(payloads), states)
	return nil
}

func (r *recorder) waitForState(t *testing.T, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_, states := r.snapshot()
		for _, state := range states {
			if state == want {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	_, states := r.snapshot()
	t.Fatalf("never saw state %q; saw %v", want, states)
}

// usageFrame builds one SSE data payload.
//
// Deliberately a single line: SSE delimits fields by newline, so a payload
// containing a literal newline would be read as the end of the frame and the
// rest as a new field. Wrapping this JSON for readability silently breaks the
// protocol, which is a mistake worth not repeating.
func usageFrame(now time.Time, remaining float64) string {
	return fmt.Sprintf(
		`{"generated_at":%q,"scheduler":{"enabled":true},"providers":[{"id":"claude-main","provider":"claude",`+
			`"usage_source":{"active":"openusage"},"active_runs":0,"max_concurrent_runs":1,`+
			`"snapshot":{"provider":"claude","observed_at":%q,"source":"openusage",`+
			`"weekly":{"remaining":%v,"resets_at":%q}}}]}`,
		now.Format(time.RFC3339), now.Format(time.RFC3339), remaining,
		now.Add(48*time.Hour).Format(time.RFC3339))
}

// The stream must deliver the same rendered shape the polling path produces, so
// the UI has one thing to render rather than two.
func TestStreamUsageDeliversRenderedViews(t *testing.T) {
	now := time.Date(2026, 9, 2, 12, 0, 0, 0, time.UTC)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The stream re-sends the whole read model repeatedly, so trimming is
		// where the saving compounds.
		if got := r.URL.Query().Get("fields"); got != "providers,health,cursor_usage,scheduler" {
			t.Errorf("fields = %q, want providers,health,cursor_usage,scheduler", got)
		}
		flusher := w.(http.Flusher)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "event: dashboard\ndata: %s\n\n", usageFrame(now, 0.8))
		flusher.Flush()
		fmt.Fprintf(w, "event: dashboard\ndata: %s\n\n", usageFrame(now, 0.6))
		flusher.Flush()
		<-r.Context().Done()
	}))
	defer server.Close()

	client := NewClientWithClock(server.URL, "token", fixedClock(now))
	sink := &recorder{}
	stream := client.StreamUsage(sink)
	defer stream.Stop()

	payloads := sink.waitForPayloads(t, 2)

	var first UsageView
	if err := json.Unmarshal([]byte(payloads[0]), &first); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if first.SchedulingEnabled == nil || !*first.SchedulingEnabled {
		t.Fatal("stream dropped the enabled scheduler")
	}
	if first.Providers[0].Weekly.RemainingPercent != 80 {
		t.Errorf("first frame = %d%%", first.Providers[0].Weekly.RemainingPercent)
	}

	var second UsageView
	_ = json.Unmarshal([]byte(payloads[1]), &second)
	if second.Providers[0].Weekly.RemainingPercent != 60 {
		t.Errorf("second frame = %d%%", second.Providers[0].Weekly.RemainingPercent)
	}
}

// A live connection is only useful if the UI can say whether it is live. The
// web dashboard shows exactly this as a pill.
func TestStreamUsageReportsConnectionState(t *testing.T) {
	now := time.Date(2026, 9, 2, 12, 0, 0, 0, time.UTC)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher := w.(http.Flusher)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "event: dashboard\ndata: %s\n\n", usageFrame(now, 0.8))
		flusher.Flush()
		<-r.Context().Done()
	}))
	defer server.Close()

	client := NewClientWithClock(server.URL, "token", fixedClock(now))
	sink := &recorder{}
	stream := client.StreamUsage(sink)
	defer stream.Stop()

	sink.waitForState(t, StreamStateLive)
}

// A dropped desktop must not leave the phone showing numbers as though they
// were current, and it must not give up: the desktop coming back is the normal
// case, not an exception.
func TestStreamUsageReconnectsAfterADrop(t *testing.T) {
	now := time.Date(2026, 9, 2, 12, 0, 0, 0, time.UTC)
	var connections int
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		connections++
		attempt := connections
		mu.Unlock()

		flusher := w.(http.Flusher)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "event: dashboard\ndata: %s\n\n", usageFrame(now, 0.8))
		flusher.Flush()
		if attempt == 1 {
			// Drop the first connection to force a reconnect.
			return
		}
		<-r.Context().Done()
	}))
	defer server.Close()

	client := NewClientWithClock(server.URL, "token", fixedClock(now))
	sink := &recorder{}
	stream := client.StreamUsageWithBackoff(sink, 10)
	defer stream.Stop()

	// Two payloads means it reconnected and resumed delivering.
	sink.waitForPayloads(t, 2)
	sink.waitForState(t, StreamStateReconnecting)

	mu.Lock()
	defer mu.Unlock()
	if connections < 2 {
		t.Errorf("expected a reconnect, got %d connections", connections)
	}
}

// Stopping must actually stop: a stream that keeps reconnecting after the
// screen is gone would drain the battery for nothing.
func TestStreamStopEndsReconnection(t *testing.T) {
	now := time.Date(2026, 9, 2, 12, 0, 0, 0, time.UTC)
	var connections int
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		connections++
		mu.Unlock()
		// Always drop, so an unstopped stream would reconnect forever.
	}))
	defer server.Close()

	client := NewClientWithClock(server.URL, "token", fixedClock(now))
	stream := client.StreamUsageWithBackoff(&recorder{}, 10)

	time.Sleep(120 * time.Millisecond)
	// Stop blocks until the reconnect goroutine has exited, so anything that
	// arrives afterwards would be a leak rather than a race.
	stream.Stop()

	// A request already on the wire when Stop was called can still reach the
	// handler, so settle before taking the baseline. Measuring immediately
	// would count that in-flight request as a post-stop reconnect.
	time.Sleep(150 * time.Millisecond)
	mu.Lock()
	afterStop := connections
	mu.Unlock()

	// The retry delay is 10ms, so this window would fit many reconnects if the
	// goroutine were still running.
	time.Sleep(300 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	if connections > afterStop {
		t.Errorf("stream kept reconnecting after Stop: %d -> %d", afterStop, connections)
	}
}

// A rejected credential is not a transport hiccup: reconnecting forever would
// hammer the desktop and never recover, so the stream stops and says why.
func TestStreamUsageStopsOnUnauthorized(t *testing.T) {
	now := time.Date(2026, 9, 2, 12, 0, 0, 0, time.UTC)
	var connections int
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		connections++
		mu.Unlock()
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
	}))
	defer server.Close()

	client := NewClientWithClock(server.URL, "bad", fixedClock(now))
	sink := &recorder{}
	stream := client.StreamUsageWithBackoff(sink, 10)
	defer stream.Stop()

	sink.waitForState(t, StreamStateUnauthorized)

	time.Sleep(200 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if connections > 1 {
		t.Errorf("a rejected credential must not be retried, got %d attempts", connections)
	}
}

// A malformed frame must not kill the stream: one bad payload is not a reason
// to stop showing everything after it.
func TestStreamUsageSkipsMalformedFrames(t *testing.T) {
	now := time.Date(2026, 9, 2, 12, 0, 0, 0, time.UTC)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher := w.(http.Flusher)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: dashboard\ndata: {not json\n\n")
		flusher.Flush()
		fmt.Fprintf(w, "event: dashboard\ndata: %s\n\n", usageFrame(now, 0.7))
		flusher.Flush()
		<-r.Context().Done()
	}))
	defer server.Close()

	client := NewClientWithClock(server.URL, "token", fixedClock(now))
	sink := &recorder{}
	stream := client.StreamUsage(sink)
	defer stream.Stop()

	payloads := sink.waitForPayloads(t, 1)
	var view UsageView
	if err := json.Unmarshal([]byte(payloads[0]), &view); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if view.Providers[0].Weekly.RemainingPercent != 70 {
		t.Errorf("the good frame after a bad one must still arrive, got %d%%",
			view.Providers[0].Weekly.RemainingPercent)
	}
}

// A desktop that is reachable but erroring must not be hammered at a fixed
// rate forever. Retrying every two seconds indefinitely is a battery and data
// drain, and it puts load on the very machine that is already unwell.
func TestStreamUsageBacksOffBetweenAttempts(t *testing.T) {
	// A fake clock and an in-memory transport, so the gaps are the retry delays
	// alone. On a real clock the first gap also held connection setup, which on
	// a busy machine outlasted the later delays.
	synctest.Test(t, func(t *testing.T) {
		client := NewClient("https://desktop.test", "token")
		var attempts []time.Time
		client.httpClient.Transport = streamTransport(func(*http.Request) (*http.Response, error) {
			attempts = append(attempts, time.Now())
			return &http.Response{StatusCode: http.StatusInternalServerError, Body: http.NoBody}, nil
		})
		stream := client.StreamUsageWithBackoff(&recorder{}, 20)
		defer stream.Stop()

		// Long enough for the first three delays and no more.
		time.Sleep(140 * time.Millisecond)
		synctest.Wait()

		if len(attempts) != 4 {
			t.Fatalf("attempts = %d, want 4", len(attempts))
		}
		for i, want := range []time.Duration{20 * time.Millisecond, 40 * time.Millisecond, 80 * time.Millisecond} {
			if got := attempts[i+1].Sub(attempts[i]); got != want {
				t.Errorf("delay before attempt %d = %s, want %s", i+2, got, want)
			}
		}
	})
}

// A frame the reader cannot buffer will be just as unreadable next time, so
// reconnecting forever makes no progress and never tells anyone why. The pill
// would sit on "reconnecting" indefinitely over a stream that can never work.
func TestStreamUsageStopsOnAnUnreadableFrame(t *testing.T) {
	now := time.Date(2026, 9, 2, 12, 0, 0, 0, time.UTC)
	var connections int
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		connections++
		mu.Unlock()
		flusher := w.(http.Flusher)
		w.Header().Set("Content-Type", "text/event-stream")
		// One line far larger than the reader's buffer.
		fmt.Fprint(w, "data: ")
		fmt.Fprint(w, strings.Repeat("x", 6*1024*1024))
		fmt.Fprint(w, "\n\n")
		flusher.Flush()
		<-r.Context().Done()
	}))
	defer server.Close()

	client := NewClientWithClock(server.URL, "token", fixedClock(now))
	sink := &recorder{}
	stream := client.StreamUsageWithBackoff(sink, 10)
	defer stream.Stop()

	sink.waitForState(t, StreamStateFailed)

	time.Sleep(200 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if connections > 1 {
		t.Errorf("an unreadable frame must not be retried forever, got %d attempts", connections)
	}
}

// A relayed session cannot carry the event stream.
//
// consumeUsageStream opens its own long-lived connection rather than going
// through send(), so it never falls back. Left as it was, the stream sat on
// "reconnecting" forever whenever the tailnet was gone -- which is exactly the
// symptom the relay was meant to cure, showing on the screen that has the live
// pill.
//
// The honest behaviour is to stop trying and say so, letting the UI fall back
// to polling over the relay. Sitting on "reconnecting" claims a recovery that
// cannot happen.
func TestStreamReportsRelayedRatherThanReconnectingForever(t *testing.T) {
	client := NewClient("http://127.0.0.1:1", "token")
	client.SetRelayFallback(RelayFallbackWithStatus(
		func(method, path, body string) (int, string, error) {
			return 200, `{"providers":[]}`, nil
		}))

	states := make(chan string, 8)
	stream := client.StreamUsage(stateRecorder{states: states})
	defer stream.Stop()

	deadline := time.After(5 * time.Second)
	for {
		select {
		case state := <-states:
			if state == StreamStateRelayed {
				return // The stream said it cannot run live over the relay.
			}
			if state == StreamStateReconnecting {
				t.Fatal("the stream must not sit on reconnecting when only a relay is available")
			}
		case <-deadline:
			t.Fatal("the stream never reported a terminal state")
		}
	}
}

// A tailnet peer that drops off does not refuse connections: packets vanish and
// the dial hangs. Observed on an iPhone with Tailscale switched off, the app
// showed "reconnecting" for ~40s before reaching the relay. With a relay
// configured, a silent direct route must give way within a few seconds.
func TestHangingDirectRouteGivesWayToTheRelayQuickly(t *testing.T) {
	client := NewClient("http://"+hangingAddress(t), "token")
	client.SetRelayFallback(RelayFallbackWithStatus(
		func(method, path, body string) (int, string, error) {
			return 200, `{"providers":[]}`, nil
		}))
	start := time.Now()
	if _, err := client.FetchUsage(); err != nil {
		t.Fatalf("usage over the relay: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 8*time.Second {
		t.Fatalf("request reached the relay after %s, want well under the 20s request timeout", elapsed)
	}

	states := make(chan string, 8)
	stream := client.StreamUsage(stateRecorder{states: states})
	defer stream.Stop()
	deadline := time.After(8 * time.Second)
	for {
		select {
		case state := <-states:
			if state == StreamStateRelayed {
				return
			}
		case <-deadline:
			t.Fatal("stream sat on a hanging direct route instead of reporting relayed")
		}
	}
}

// hangingAddress accepts nothing and never refuses: a listener whose backlog is
// full is the portable stand-in for a peer that has left the network.
func hangingAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	// Accept connections but never answer, so the request hangs after connect.
	go func() {
		var held []net.Conn
		for {
			conn, err := listener.Accept()
			if err != nil {
				for _, c := range held {
					c.Close()
				}
				return
			}
			held = append(held, conn)
		}
	}()
	return listener.Addr().String()
}

type stateRecorder struct{ states chan string }

func (s stateRecorder) OnUsage(payload string) {}
func (s stateRecorder) OnState(state string)   { s.states <- state }

type streamTransport func(*http.Request) (*http.Response, error)

func (f streamTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A VPN drop can leave a response body open indefinitely. Headers, keepalives
// and unusable events must never establish or extend a live connection.
func TestStreamLivenessRequiresDashboardFrames(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader, writer := io.Pipe()
		defer writer.Close()
		client := NewClient("https://desktop.test", "token")
		attempts := 0
		client.httpClient.Transport = streamTransport(func(r *http.Request) (*http.Response, error) {
			attempts++
			if attempts > 1 {
				return nil, io.EOF
			}
			context.AfterFunc(r.Context(), func() { reader.CloseWithError(r.Context().Err()) })
			return &http.Response{StatusCode: http.StatusOK, Body: reader}, nil
		})
		client.SetRelayFallback(RelayFallbackWithStatus(func(string, string, string) (int, string, error) {
			return 200, `{"providers":[]}`, nil
		}))
		sink := &recorder{}
		stream := client.StreamUsage(sink)
		defer stream.Stop()
		check := func(state string, count int) {
			t.Helper()
			synctest.Wait()
			payloads, states := sink.snapshot()
			if len(states) == 0 || states[len(states)-1] != state || len(payloads) != count {
				t.Fatalf("states %v, %d payloads, want last state %q with %d payloads", states, len(payloads), state, count)
			}
		}
		check(StreamStateConnecting, 0)
		time.Sleep(10 * time.Second)
		fmt.Fprintf(writer, "data: %s\n\n", usageFrame(time.Now(), 0.5))
		check(StreamStateLive, 1)
		time.Sleep(12 * time.Second)
		fmt.Fprint(writer, ": ping\n\ndata: {bad\n\ndata: null\n\n")
		fmt.Fprintf(writer, "data: {\"generated_at\":%q}\n\n", time.Now().Format(time.RFC3339))
		check(StreamStateLive, 1)
		time.Sleep(9 * time.Second)
		check(StreamStateReconnecting, 1)
		time.Sleep(2 * time.Second)
		check(StreamStateRelayed, 1)
	})
}
