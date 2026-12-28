package mobiledemo

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"
)

func TestReviewSeatIdleTimeout(t *testing.T) {
	for _, tc := range []struct {
		name   string
		path   string
		auth   bool
		status int
		renew  bool
	}{
		{"dashboard poll", "/v1/dashboard", true, 200, true},
		{"pairing", "/v1/pairing/redeem", false, 201, true},
		{"missing auth", "/v1/dashboard", false, 200, false},
		{"rejected", "/v1/dashboard", true, 401, false},
		{"health probe", "/v1/health", true, 200, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
				defer cancel()
				transport := reviewTransport(ctx, cancel, checkedTransport(func(r *http.Request) (*http.Response, error) {
					return &http.Response{StatusCode: tc.status, Body: http.NoBody}, nil
				}))
				time.Sleep(90 * time.Second)
				method := "GET"
				if tc.path == "/v1/pairing/redeem" {
					method = "POST"
				}
				req := httptest.NewRequest(method, tc.path, nil)
				if tc.auth {
					req.Header.Set("Authorization", "Bearer synthetic")
				}
				resp, err := transport.RoundTrip(req)
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				time.Sleep(31 * time.Second)
				if (ctx.Err() == nil) != tc.renew {
					t.Fatalf("seat renewed = %v, want %v", ctx.Err() == nil, tc.renew)
				}
				time.Sleep(90 * time.Second)
				if ctx.Err() == nil {
					t.Fatal("abandoned seat still occupied")
				}
			})
		})
	}
}

func TestForegroundPollingKeepsReviewSeatUntilHardDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
		defer cancel()
		transport := reviewTransport(ctx, cancel, checkedTransport(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
		}))
		req := httptest.NewRequest("GET", "/v1/dashboard?fields=providers", nil)
		req.Header.Set("Authorization", "Bearer synthetic")
		for range 30 {
			if ctx.Err() != nil {
				t.Fatal("foreground seat expired early")
			}
			resp, err := transport.RoundTrip(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			time.Sleep(20 * time.Second)
		}
		synctest.Wait()
		if ctx.Err() != context.DeadlineExceeded {
			t.Fatal("polls extended the absolute lease deadline")
		}
	})
}
