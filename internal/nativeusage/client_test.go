package nativeusage_test

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/nativeusage"
)

func TestClaudeNativeSnapshotMatchesProviderWindows(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer claude-token" || r.URL.Path != "/api/oauth/usage" {
			t.Fatalf("request path=%s auth=%q", r.URL.Path, r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{"five_hour":{"utilization":0,"resets_at":"2026-07-22T20:00:00Z"},"seven_day":{"utilization":48,"resets_at":"2026-07-24T17:00:00Z"},"limits":[{"kind":"weekly_scoped","percent":88,"resets_at":"2026-07-24T17:00:01Z","scope":{"model":{"display_name":"Fable"}}}]}`))
	}))
	defer server.Close()
	client := nativeusage.Client{HTTPClient: server.Client(), Credentials: staticCredentials{token: "claude-token"}, ClaudeUsageURL: server.URL + "/api/oauth/usage", Now: func() time.Time { return time.Date(2026, 7, 22, 18, 0, 0, 0, time.UTC) }}
	got, _, err := client.Fetch(context.Background(), config.Provider{Provider: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Source != "native" || got.Short == nil || got.Short.Remaining != 1 || got.Weekly.Remaining != .52 {
		t.Fatalf("snapshot=%#v", got)
	}
	fable, ok := got.Allowance("model:fable:weekly")
	if !ok || fable.Remaining != .12 {
		t.Fatalf("fable=%#v ok=%v", fable, ok)
	}
}

// The native source sees the same thing OpenUsage does: an untouched five hour
// window has no reset, because Anthropic starts the clock on first use. That
// must be reported as not started, not fail the whole Claude snapshot and not
// be given an invented reset.
func TestClaudeNativeReportsAnUnusedFiveHourWindowAsNotStarted(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"five_hour":{"utilization":0,"resets_at":null},"seven_day":{"utilization":13,"resets_at":"2026-10-02T17:00:00Z"}}`))
	}))
	defer server.Close()
	client := nativeusage.Client{
		HTTPClient: server.Client(), Credentials: staticCredentials{token: "claude-token"},
		ClaudeUsageURL: server.URL, Now: func() time.Time { return time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC) },
	}
	got, _, err := client.Fetch(context.Background(), config.Provider{Provider: "claude"})
	if err != nil {
		t.Fatalf("an unused five hour window must not fail the snapshot: %v", err)
	}
	if !got.ShortWindowNotStarted || got.ShortWindowUnavailable {
		t.Fatalf("not started=%v unavailable=%v", got.ShortWindowNotStarted, got.ShortWindowUnavailable)
	}
	if got.Short != nil {
		t.Fatalf("no reset may be invented: %#v", got.Short)
	}
	if _, ok := got.Allowance("session"); ok {
		t.Fatal("a not-started window must not become a timed allowance")
	}
}

// A partly used window with no reset is genuinely unreadable: keep the rest of
// the snapshot and say the window is unavailable, rather than failing it all.
func TestClaudeNativeKeepsTheSnapshotWhenAUsedWindowHasNoReset(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"five_hour":{"utilization":30,"resets_at":null},"seven_day":{"utilization":13,"resets_at":"2026-10-02T17:00:00Z"}}`))
	}))
	defer server.Close()
	client := nativeusage.Client{
		HTTPClient: server.Client(), Credentials: staticCredentials{token: "claude-token"},
		ClaudeUsageURL: server.URL, Now: func() time.Time { return time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC) },
	}
	got, _, err := client.Fetch(context.Background(), config.Provider{Provider: "claude"})
	if err != nil {
		t.Fatalf("a resetless used window must not fail the snapshot: %v", err)
	}
	if !got.ShortWindowUnavailable || got.ShortWindowNotStarted || got.Short != nil {
		t.Fatalf("unavailable=%v notStarted=%v short=%#v", got.ShortWindowUnavailable, got.ShortWindowNotStarted, got.Short)
	}
}

// "Not started" needs the provider to have said zero. A missing utilization
// is unknown use, and a resetless window with unknown use is unavailable --
// never a full bar. An explicit null utilization is different: since
// 2026-10-30 that is how Claude reports an account with no session limit
// (verified Ultra), which Claude Code's /usage shows as no 5-hour row. That
// case is covered by TestClaudeNativeAcceptsOnlyAnExplicitlyInactiveShortWindow.
func TestClaudeNativeRequiresAnExplicitZeroToCallAWindowNotStarted(t *testing.T) {
	for name, fiveHour := range map[string]string{
		"missing utilization": `{"resets_at":null}`,
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"five_hour":` + fiveHour + `,"seven_day":{"utilization":13,"resets_at":"2026-10-02T17:00:00Z"}}`))
			}))
			defer server.Close()
			client := nativeusage.Client{
				HTTPClient: server.Client(), Credentials: staticCredentials{token: "claude-token"},
				ClaudeUsageURL: server.URL, Now: func() time.Time { return time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC) },
			}
			got, _, err := client.Fetch(context.Background(), config.Provider{Provider: "claude"})
			if err != nil {
				t.Fatal(err)
			}
			if got.ShortWindowNotStarted || !got.ShortWindowUnavailable {
				t.Fatalf("notStarted=%v unavailable=%v, want unavailable only", got.ShortWindowNotStarted, got.ShortWindowUnavailable)
			}
		})
	}
}

func TestClaudeNativeInfersMissingFableResetFromAccountWeeklyWindow(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"five_hour":{"utilization":0,"resets_at":"2026-07-24T22:00:00Z"},"seven_day":{"utilization":0,"resets_at":"2026-07-31T17:00:00Z"},"limits":[{"kind":"weekly_scoped","percent":0,"scope":{"model":{"display_name":"Fable"}}}]}`))
	}))
	defer server.Close()
	client := nativeusage.Client{
		HTTPClient: server.Client(), Credentials: staticCredentials{token: "claude-token"},
		ClaudeUsageURL: server.URL, Now: func() time.Time { return time.Date(2026, 7, 24, 18, 0, 0, 0, time.UTC) },
	}
	got, _, err := client.Fetch(context.Background(), config.Provider{Provider: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	fable, ok := got.Allowance("model:fable:weekly")
	if !ok || fable.Remaining != 1 || !fable.ResetsAt.Equal(got.Weekly.ResetsAt) || !fable.ResetInferred {
		t.Fatalf("fable=%#v weekly=%#v ok=%v", fable, got.Weekly, ok)
	}
	if got.Confidence != "medium" {
		t.Fatalf("confidence = %q", got.Confidence)
	}
}

func TestClaudeNativeRejectsFableLimitMissingPercent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"five_hour":{"utilization":0,"resets_at":"2026-07-24T22:00:00Z"},"seven_day":{"utilization":0,"resets_at":"2026-07-31T17:00:00Z"},"limits":[{"kind":"weekly_scoped","resets_at":"2026-07-31T17:00:00Z","scope":{"model":{"display_name":"Fable"}}}]}`))
	}))
	defer server.Close()
	client := nativeusage.Client{
		HTTPClient: server.Client(), Credentials: staticCredentials{token: "claude-token"},
		ClaudeUsageURL: server.URL, Now: func() time.Time { return time.Date(2026, 7, 24, 18, 0, 0, 0, time.UTC) },
	}
	got, _, err := client.Fetch(context.Background(), config.Provider{Provider: "claude"})
	if err == nil {
		fable, _ := got.Allowance("model:fable:weekly")
		t.Fatalf("a Fable limit with no percent was accepted as remaining=%v", fable.Remaining)
	}
}

func TestCodexNativeClassifiesWeeklyOnlyPrimaryWindowByDuration(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("ChatGPT-Account-Id") != "acct" {
			t.Fatalf("account header=%q", r.Header.Get("ChatGPT-Account-Id"))
		}
		_, _ = w.Write([]byte(`{"rate_limit":{"primary_window":{"used_percent":2,"limit_window_seconds":604800,"reset_at":1785259059},"secondary_window":null}}`))
	}))
	defer server.Close()
	client := nativeusage.Client{HTTPClient: server.Client(), Credentials: staticCredentials{token: "codex-token", account: "acct"}, CodexUsageURL: server.URL, Now: time.Now}
	got, _, err := client.Fetch(context.Background(), config.Provider{Provider: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Short != nil || got.Weekly.Remaining != .98 || got.Weekly.ResetsAt.Unix() != 1785259059 {
		t.Fatalf("snapshot=%#v", got)
	}
}

func TestCodexNativeClassifiesFiveHourAndWeeklyWindows(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"rate_limit":{"primary_window":{"used_percent":30,"limit_window_seconds":18000,"reset_at":1785250000},"secondary_window":{"used_percent":40,"limit_window_seconds":604800,"reset_at":1785259059}}}`))
	}))
	defer server.Close()
	client := nativeusage.Client{HTTPClient: server.Client(), Credentials: staticCredentials{token: "token"}, CodexUsageURL: server.URL, Now: time.Now}
	got, _, err := client.Fetch(context.Background(), config.Provider{Provider: "codex"})
	if err != nil || got.Short == nil || got.Short.Remaining != .7 || got.Weekly.Remaining != .6 {
		t.Fatalf("snapshot=%#v err=%v", got, err)
	}
}

type staticCredentials struct{ token, account string }

func (s staticCredentials) Access(context.Context, string) (nativeusage.Credential, error) {
	return nativeusage.Credential{AccessToken: s.token, AccountID: s.account}, nil
}

func (s staticCredentials) AccessWithoutRefresh(ctx context.Context, provider string) (nativeusage.Credential, error) {
	return s.Access(ctx, provider)
}

func TestClaudeNativeAcceptsOnlyAnExplicitlyInactiveShortWindow(t *testing.T) {
	for _, tt := range []struct {
		name, window string
		wantError    bool
	}{
		{"inactive", `{"utilization":0,"resets_at":null}`, false},
		{"active missing reset", `{"utilization":20,"resets_at":null}`, false},
		// Verified Ultra accounts have no session limit: no window, not held.
		{"no session limit", `{"utilization":null,"resets_at":null}`, false},
		{"no session limit with stale reset", `{"utilization":null,"resets_at":"2026-10-23T12:00:00Z"}`, false},
		{"null window", `null`, false},
		{"non-numeric utilization", `{"utilization":"unlimited","resets_at":null}`, true},
		{"missing reset field", `{"utilization":0}`, true},
		{"empty reset", `{"utilization":0,"resets_at":""}`, true},
		{"missing utilization", `{"resets_at":null}`, false},
		{"empty window", `{}`, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprintf(w, `{"five_hour":%s,"seven_day":{"utilization":32,"resets_at":"2026-10-23T17:00:00Z"}}`, tt.window)
			}))
			defer server.Close()
			client := nativeusage.Client{HTTPClient: server.Client(), Credentials: staticCredentials{token: "test-token"}, ClaudeUsageURL: server.URL, Now: time.Now}
			got, _, err := client.Fetch(context.Background(), config.Provider{Provider: "claude"})
			if (err != nil) != tt.wantError {
				t.Fatalf("snapshot=%#v err=%v", got, err)
			}
			holds := tt.name == "active missing reset" || tt.name == "missing utilization"
			if !tt.wantError && got.ShortWindowUnavailable != holds {
				t.Fatalf("ShortWindowUnavailable = %v, want %v: %#v", got.ShortWindowUnavailable, holds, got)
			}
			if !tt.wantError && (got.Short != nil || len(got.Allowances) != 1 || math.Abs(got.Weekly.Remaining-.68) > 1e-9) {
				t.Fatalf("inactive session must not invent a reset or discard the weekly allowance: %#v", got)
			}
		})
	}
}

// A window with no reset time must not be read as resetting at the Unix epoch:
// a fresh-looking snapshot with a 1970 reset would feed the scheduler a window
// that is already "over".
func TestCodexNativeRejectsWindowWithoutResetTime(t *testing.T) {
	for name, body := range map[string]string{
		"weekly":      `{"rate_limit":{"primary_window":{"used_percent":2,"limit_window_seconds":604800}}}`,
		"weekly zero": `{"rate_limit":{"primary_window":{"used_percent":2,"limit_window_seconds":604800,"reset_at":0,"reset_after_seconds":0}}}`,
		"five hour":   `{"rate_limit":{"primary_window":{"used_percent":30,"limit_window_seconds":18000},"secondary_window":{"used_percent":40,"limit_window_seconds":604800,"reset_at":1785259059}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(body))
			}))
			defer server.Close()
			client := nativeusage.Client{HTTPClient: server.Client(), Credentials: staticCredentials{token: "token"}, CodexUsageURL: server.URL, Now: time.Now}
			got, _, err := client.Fetch(context.Background(), config.Provider{Provider: "codex"})
			if err == nil {
				t.Fatalf("snapshot=%#v, want an error for a window with no reset time", got)
			}
		})
	}
}

// A window that omits used_percent must not decode as 0% used, which would
// report a full allowance and let the scheduler dispatch on missing data.
func TestCodexNativeRejectsWindowWithoutUsedPercent(t *testing.T) {
	for name, body := range map[string]string{
		"weekly":    `{"rate_limit":{"primary_window":{"limit_window_seconds":604800,"reset_at":1785259059}}}`,
		"five hour": `{"rate_limit":{"primary_window":{"limit_window_seconds":18000,"reset_at":1785250000},"secondary_window":{"used_percent":40,"limit_window_seconds":604800,"reset_at":1785259059}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(body))
			}))
			defer server.Close()
			client := nativeusage.Client{HTTPClient: server.Client(), Credentials: staticCredentials{token: "token"}, CodexUsageURL: server.URL, Now: time.Now}
			got, _, err := client.Fetch(context.Background(), config.Provider{Provider: "codex"})
			if err == nil {
				t.Fatalf("snapshot=%#v, want an error for a window with no used_percent", got)
			}
		})
	}
}
