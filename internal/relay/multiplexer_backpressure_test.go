package relay

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	core "github.com/croutoncreations/redline/mobile/core"
	"github.com/flynn/noise"
)

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// stalledAPI is an in-memory local API whose /slow requests stay in flight until
// released or canceled, so it works inside a synctest bubble.
type stalledAPI struct {
	release  chan struct{}
	slow     atomic.Int32
	canceled atomic.Int32
}

func (a *stalledAPI) forwarder() *Forwarder {
	return NewForwarder("http://local.invalid", &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/slow" {
			a.slow.Add(1)
			select {
			case <-a.release:
			case <-r.Context().Done():
				a.canceled.Add(1)
				return nil, r.Context().Err()
			}
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(r.URL.Path))}, nil
	})})
}

func pairChannel(t *testing.T, mux *sessionMultiplexer, keypair noise.DHKey, responses <-chan []byte, channel relayChannel) *core.NoiseSession {
	t.Helper()
	phone, err := core.NewInitiatorSession(core.DesktopPublicKey(keypair))
	if err != nil {
		t.Fatal(err)
	}
	opening, err := phone.StartHandshake()
	if err != nil {
		t.Fatal(err)
	}
	if err := mux.Dispatch(append(channel[:], opening...)); err != nil {
		t.Fatal(err)
	}
	synctest.Wait()
	if err := phone.FinishHandshake(nextPayload(t, responses, channel)); err != nil {
		t.Fatal(err)
	}
	return phone
}

func sealedRequest(t *testing.T, phone *core.NoiseSession, channel relayChannel, path string) []byte {
	t.Helper()
	request, err := EncodeRequestParts(http.MethodGet, path, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := phone.Seal(request)
	if err != nil {
		t.Fatal(err)
	}
	return append(channel[:], sealed...)
}

// nextPayload returns the response already written for channel. Callers must
// synctest.Wait first, so a missing response fails at once.
func nextPayload(t *testing.T, responses <-chan []byte, channel relayChannel) []byte {
	t.Helper()
	select {
	case frame := <-responses:
		if got := relayChannel(frame[:relayChannelBytes]); got != channel {
			t.Fatalf("response on channel %x, want %x", got, channel)
		}
		return frame[relayChannelBytes:]
	default:
		t.Fatalf("no response on channel %x", channel)
		return nil
	}
}

func assertResponseBody(t *testing.T, phone *core.NoiseSession, payload []byte, body string) {
	t.Helper()
	opened, err := phone.Open(payload)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeResponse(opened)
	if err != nil || decoded.Status != http.StatusOK || string(decoded.Body) != body {
		t.Fatalf("response=%#v err=%v, want 200 %q", decoded, err, body)
	}
}

// The host reader is shared by every phone, so a channel that outruns its queue
// must be dropped rather than waited on.
func TestMultiplexerDropsOnlyTheFloodingChannelWithoutBlockingTheReader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		keypair := mustTestKeypair(t)
		api := &stalledAPI{release: make(chan struct{})}
		responses := make(chan []byte, 8)
		mux := newSessionMultiplexer(context.Background(), keypair, api.forwarder(), func(_ context.Context, frame []byte) error {
			responses <- append([]byte(nil), frame...)
			return nil
		})
		defer mux.Close()

		flooding, healthy := relayChannel{1}, relayChannel{2}
		floodPhone := pairChannel(t, mux, keypair, responses, flooding)
		healthyPhone := pairChannel(t, mux, keypair, responses, healthy)

		if err := mux.Dispatch(sealedRequest(t, floodPhone, flooding, "/slow")); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		mux.mu.Lock()
		entry := mux.sessions[flooding]
		mux.mu.Unlock()

		// Fill the queue behind the in-flight request.
		for range cap(entry.frames) {
			if err := mux.Dispatch(sealedRequest(t, floodPhone, flooding, "/queued")); err != nil {
				t.Fatal(err)
			}
		}
		if !mux.active(flooding, entry) {
			t.Fatal("channel was dropped before its queue overflowed")
		}

		overflow := sealedRequest(t, floodPhone, flooding, "/overflow")
		dispatched := make(chan error, 1)
		go func() { dispatched <- mux.Dispatch(overflow) }()
		synctest.Wait()
		select {
		case err := <-dispatched:
			if err != nil {
				t.Fatalf("overflow must not fail the host connection: %v", err)
			}
		default:
			<-entry.frames // unblock the sender so cleanup can run
			t.Fatal("a full channel queue blocked the shared host reader")
		}
		if mux.active(flooding, entry) || mux.count() != 1 {
			t.Fatalf("flooding channel not dropped alone; count=%d", mux.count())
		}
		if api.canceled.Load() != 1 {
			t.Fatalf("in-flight request of the dropped channel was not canceled: %d", api.canceled.Load())
		}
		if api.slow.Load() != 1 || len(responses) != 0 {
			t.Fatalf("dropped channel still produced work: forwards=%d responses=%d", api.slow.Load(), len(responses))
		}

		if err := mux.Dispatch(sealedRequest(t, healthyPhone, healthy, "/healthy")); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		assertResponseBody(t, healthyPhone, nextPayload(t, responses, healthy), "/healthy")

		// The dropped phone can start over on the same channel.
		fresh := pairChannel(t, mux, keypair, responses, flooding)
		if err := mux.Dispatch(sealedRequest(t, fresh, flooding, "/again")); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		assertResponseBody(t, fresh, nextPayload(t, responses, flooding), "/again")
	})
}

// A phone waiting on the local API sends nothing, which must not count as idle.
// Once the reply is sent the idle clock starts again.
func TestMultiplexerKeepsAChannelWhoseRequestOutlastsTheIdleTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		keypair := mustTestKeypair(t)
		api := &stalledAPI{release: make(chan struct{})}
		responses := make(chan []byte, 4)
		mux := newSessionMultiplexer(context.Background(), keypair, api.forwarder(), func(_ context.Context, frame []byte) error {
			responses <- append([]byte(nil), frame...)
			return nil
		})
		defer mux.Close()

		channel := relayChannel{1}
		phone := pairChannel(t, mux, keypair, responses, channel)
		if err := mux.Dispatch(sealedRequest(t, phone, channel, "/slow")); err != nil {
			t.Fatal(err)
		}

		// The bubble's fake clock drives the multiplexer's real idle timer.
		time.Sleep(2*idleTimeout + time.Second)
		synctest.Wait()
		if mux.count() != 1 || api.canceled.Load() != 0 {
			t.Fatalf("in-flight request treated as idle: count=%d canceled=%d", mux.count(), api.canceled.Load())
		}

		close(api.release)
		synctest.Wait()
		assertResponseBody(t, phone, nextPayload(t, responses, channel), "/slow")

		time.Sleep(idleTimeout - time.Second)
		synctest.Wait()
		if mux.count() != 1 {
			t.Fatal("channel evicted before a full idle period after its reply")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if mux.count() != 0 {
			t.Fatal("idle channel was never evicted after its slow request finished")
		}
	})
}
