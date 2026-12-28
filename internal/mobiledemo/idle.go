package mobiledemo

import (
	"context"
	"net/http"
	"sync"
	"time"
)

// Foreground phones poll the dashboard every 20 seconds, even while someone
// reads a detail screen. Reclaim the single seat after six missed polls.
const reviewIdleLimit = 2 * time.Minute

type activityTransport struct {
	base  http.RoundTripper
	renew func()
}

// Observe only responses to the phone's requests to the isolated desktop.
// The broker's health probes and relay keepalives never extend the lease.
func reviewTransport(ctx context.Context, cancel context.CancelFunc, base http.RoundTripper) http.RoundTripper {
	timer := time.AfterFunc(reviewIdleLimit, cancel)
	var mu sync.Mutex
	context.AfterFunc(ctx, func() {
		mu.Lock()
		defer mu.Unlock()
		timer.Stop()
	})
	return activityTransport{base: base, renew: func() {
		mu.Lock()
		defer mu.Unlock()
		// Once expiry or release has begun a late response cannot revive it.
		if ctx.Err() == nil && timer.Stop() {
			timer.Reset(reviewIdleLimit)
		}
	}}
}

func (t activityTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err == nil && resp.StatusCode >= 200 && resp.StatusCode < 300 && req.URL.Path != "/v1/health" {
		if req.Header.Get("Authorization") != "" || (req.Method == http.MethodPost && req.URL.Path == "/v1/pairing/redeem") {
			t.renew()
		}
	}
	return resp, err
}
