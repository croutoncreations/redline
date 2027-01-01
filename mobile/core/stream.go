package core

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Connection states the UI can show. Strings rather than an enum because
// gomobile binds only simple types across the FFI boundary.
const (
	// StreamStateConnecting means an attempt is in progress.
	StreamStateConnecting = "connecting"
	// StreamStateLive means frames are arriving.
	StreamStateLive = "live"
	// StreamStateReconnecting means the connection dropped and will be retried.
	StreamStateReconnecting = "reconnecting"
	// StreamStateUnauthorized means the credential was rejected. Terminal:
	// retrying would hammer the desktop and never succeed.
	StreamStateUnauthorized = "unauthorized"
	// StreamStateFailed means the stream cannot work as configured, such as a
	// frame too large to read. Terminal for the same reason: the next attempt
	// would hit exactly the same wall, and sitting on "reconnecting" forever
	// would never explain why nothing arrives.
	StreamStateFailed = "failed"
	// StreamStateRelayed means the desktop is reachable only through the relay,
	// which cannot carry a long-lived event stream: the tunnel is
	// request/response, and holding it open for an endless response would pin a
	// Durable Object and bill for every idle minute.
	//
	// Terminal, and not a failure. The UI polls instead, so the screen keeps
	// updating at the slower relayed cadence rather than sitting on
	// "reconnecting" promising a live connection that cannot arrive.
	StreamStateRelayed = "relayed"
	// StreamStateStopped means the caller stopped the stream.
	StreamStateStopped = "stopped"
)

// defaultReconnectDelayMillis is how long to wait before retrying a dropped
// connection. A desktop that sleeps and wakes is the normal case, so this is
// short enough to feel immediate without spinning while it is away.
const defaultReconnectDelayMillis = 2000

// maxReconnectDelayMillis caps the backoff.
//
// A desktop that is reachable but erroring should not be retried at a fixed
// rate forever: that drains the phone and loads the machine that is already
// unwell. The delay grows to this ceiling and stays there, so a desktop that
// recovers is still picked up within half a minute.
const maxReconnectDelayMillis = 30000

// The desktop sends a snapshot every five seconds. Allow four intervals for
// jitter or a slow desktop before switching back to refresh and reconnect.
const usageFrameTimeout = 20 * time.Second

// UsageStreamSink receives rendered views and connection state.
//
// Implemented on the platform side; gomobile turns this into a Java interface.
//
// Callbacks run on the stream's own goroutine, so they must return promptly and
// must not call [UsageStream.Stop]: Stop waits for that goroutine to finish, so
// stopping from inside a callback would wait for itself. Hand the value to the
// UI and return.
type UsageStreamSink interface {
	// OnUsage receives a rendered UsageView as JSON, the same shape FetchUsage
	// returns, so the UI has one thing to render rather than two.
	OnUsage(payload string)
	// OnState receives one of the StreamState constants.
	OnState(state string)
}

// UsageStream is a running subscription.
type UsageStream struct {
	cancel context.CancelFunc
	done   chan struct{}
	once   sync.Once
}

// Stop ends the stream and any pending reconnection.
//
// Safe to call more than once, because a screen can be torn down along more
// than one path. Blocks until the stream's goroutine has exited, so it must not
// be called from a [UsageStreamSink] callback, which runs on that goroutine.
func (s *UsageStream) Stop() {
	s.once.Do(func() {
		s.cancel()
		<-s.done
	})
}

// StreamUsage subscribes to live capacity updates.
func (c *Client) StreamUsage(sink UsageStreamSink) *UsageStream {
	return c.StreamUsageWithBackoff(sink, defaultReconnectDelayMillis)
}

// StreamUsageWithBackoff is StreamUsage with a configurable retry delay, so
// tests do not have to wait seconds.
func (c *Client) StreamUsageWithBackoff(sink UsageStreamSink, reconnectDelayMillis int) *UsageStream {
	if reconnectDelayMillis <= 0 {
		reconnectDelayMillis = defaultReconnectDelayMillis
	}
	ctx, cancel := context.WithCancel(context.Background())
	stream := &UsageStream{cancel: cancel, done: make(chan struct{})}

	go func() {
		defer close(stream.done)
		baseDelay := time.Duration(reconnectDelayMillis) * time.Millisecond
		maxDelay := time.Duration(maxReconnectDelayMillis) * time.Millisecond
		if baseDelay > maxDelay {
			maxDelay = baseDelay
		}
		delay := baseDelay
		fields := usageFields

		for {
			if ctx.Err() != nil {
				sink.OnState(StreamStateStopped)
				return
			}

			sink.OnState(StreamStateConnecting)
			// A connection that delivers resets the backoff, so a desktop that
			// flaps briefly is not punished with an ever-growing delay.
			err := c.consumeUsageStream(ctx, sink, fields, func() { delay = baseDelay })
			if isUnknownFieldError(err) && fields != legacyUsageFields {
				// An older desktop: ask again at once for what it knows.
				fields = legacyUsageFields
				continue
			}

			switch {
			case ctx.Err() != nil:
				sink.OnState(StreamStateStopped)
				return
			case IsUnauthorized(err):
				// The credential will not become valid by trying again, and
				// retrying would hammer the desktop forever.
				sink.OnState(StreamStateUnauthorized)
				return
			case errors.Is(err, bufio.ErrTooLong):
				// The next frame would be just as unreadable, so retrying
				// makes no progress and never says why.
				sink.OnState(StreamStateFailed)
				return
			case errors.Is(err, errStreamRelayed):
				// Only the relay is reachable, and it cannot carry a stream.
				// Terminal so the UI switches to polling rather than promising
				// a live connection that cannot arrive.
				sink.OnState(StreamStateRelayed)
				return
			}

			// Any other end is a dropped connection: a sleeping desktop, a
			// dropped network, a restart. All are recoverable and all are
			// normal, so the stream waits and tries again.
			sink.OnState(StreamStateReconnecting)
			select {
			case <-ctx.Done():
				sink.OnState(StreamStateStopped)
				return
			case <-time.After(delay):
			}
			// Back off toward the cap so a desktop that is down for a while is
			// not polled at full rate the entire time.
			if delay < maxDelay {
				delay *= 2
				if delay > maxDelay {
					delay = maxDelay
				}
			}
		}
	}()

	return stream
}

// errStreamRelayed marks a stream that cannot run because only the relay is
// reachable. Distinct from a dropped connection: retrying cannot help, and the
// UI has a working alternative in polling.
var errStreamRelayed = errors.New("stream unavailable over the relay")

// consumeUsageStream reads one connection to exhaustion, returning why it
// ended.
//
// onLive runs once the connection is established and delivering, so the caller
// can treat a working connection as a fresh start.
func (c *Client) consumeUsageStream(
	ctx context.Context, sink UsageStreamSink, fields string, onLive func(),
) error {
	// A network change can silently strand even an established connection.
	// Cancel only this attempt so the outer loop reports a drop and retries.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	deadline := time.AfterFunc(usageFrameTimeout, cancel)
	defer deadline.Stop()

	request, err := http.NewRequestWithContext(
		ctx, http.MethodGet,
		// The stream re-sends the whole read model every few seconds, so
		// trimming it to what the screen renders is where the saving compounds.
		c.baseURL+c.scopedPath("/v1/dashboard/events?fields="+fields), nil,
	)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "text/event-stream")
	if c.token != "" {
		request.Header.Set("Authorization", "Bearer "+c.token)
	}

	// A streaming response never completes, so the client's overall timeout
	// must not apply. Only valid dashboard frames extend this attempt.
	streamClient := &http.Client{Transport: c.httpClient.Transport}
	if c.iosScope || c.androidScope {
		streamClient.CheckRedirect = refuseRedirect
	}
	response, err := streamClient.Do(request)
	if err != nil {
		// The direct route is gone. Unlike every other request, this one cannot
		// fall back: the tunnel carries one request and one response, so an
		// endless stream would never complete.
		//
		// Reported rather than retried. Reconnecting forever was the observed
		// behaviour with the tailnet down, and it promised a recovery that
		// could not happen while the relay sat available for polling.
		if c.relay != nil {
			return errStreamRelayed
		}
		return err
	}
	defer response.Body.Close()

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return c.errorFromResponse(response)
	}

	live := false

	scanner := bufio.NewScanner(response.Body)
	// Frames carry a whole dashboard payload, which is far larger than the
	// default 64KB line limit even after trimming.
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	var data strings.Builder
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "data:"):
			data.WriteString(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		case line == "":
			// A blank line ends an event.
			if data.Len() > 0 {
				rendered, ok := c.renderUsageFrame(data.String())
				data.Reset()
				if !ok {
					continue
				}
				if !deadline.Stop() {
					return context.DeadlineExceeded
				}
				deadline.Reset(usageFrameTimeout)
				if !live {
					live = true
					sink.OnState(StreamStateLive)
					if onLive != nil {
						onLive()
					}
				}
				sink.OnUsage(rendered)
			}
		}
		// Other fields (event:, id:, retry:) are ignored: there is one event
		// type on this endpoint.
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return errors.New("stream ended")
}

// renderUsageFrame renders a dashboard event for the sink.
//
// A malformed frame is skipped rather than fatal: one bad payload is not a
// reason to stop showing every frame after it.
func (c *Client) renderUsageFrame(raw string) (string, bool) {
	var payload dashboardPayload
	if err := json.Unmarshal([]byte(raw), &payload); err != nil || payload.GeneratedAt.IsZero() || payload.Providers == nil {
		return "", false
	}
	rendered, err := json.Marshal(renderUsage(payload, c.now()))
	if err != nil {
		return "", false
	}
	return string(rendered), true
}
