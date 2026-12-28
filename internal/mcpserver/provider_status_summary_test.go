package mcpserver_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A five-hour window that has not started, or cannot be read, is still a limit:
// only a snapshot that says neither has no short-window limit.
func TestProviderStatusSummaryDescribesAbsentShortWindow(t *testing.T) {
	for _, test := range []struct{ name, flag, want string }{
		{"not started", `,"short_window_not_started":true`, "100.0% short-window remaining (starts on first use)"},
		{"unavailable", `,"short_window_unavailable":true`, "an unreadable short window (dispatch held)"},
		{"none", "", "no short-window limit"},
	} {
		t.Run(test.name, func(t *testing.T) {
			session := connect(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"provider":"claude","weekly":{"remaining":0.5,"resets_at":"2030-01-01T00:00:00Z"}` + test.flag + `}`))
			}))
			result := callTool(t, session, "redline_provider_status", map[string]any{"provider_account_id": "claude-main"})
			summary := result.Content[0].(*mcp.TextContent).Text
			if !strings.Contains(summary, test.want) {
				t.Fatalf("summary = %q, want it to contain %q", summary, test.want)
			}
		})
	}
}

// A credits account holds a dollar balance, not subscription windows: its
// "weekly" figure is the promotional grant's own cycle, or is absent once the
// grant is spent.
func TestProviderStatusSummaryDescribesCreditsBalance(t *testing.T) {
	for _, test := range []struct{ name, snapshot, want string }{
		{"expiring grant",
			`{"provider":"openai-api-credits","weekly":{"remaining":0.624,"resets_at":"2030-01-01T00:00:00Z"},` +
				`"credits":{"promo_remaining":62.4,"promo_granted":100,"next_expiring":40,"expires_at":"2030-01-01T00:00:00Z","paid_available":7.25}}`,
			"api-credits has $62.40 of $100.00 promotional credit remaining ($40.00 expires 2030-01-01T00:00:00Z) and $7.25 paid credit."},
		{"no promotional credit",
			`{"provider":"anthropic-api-credits","weekly_unavailable":true,"credits":{"paid_available":7.25}}`,
			"api-credits has $0.00 of $0.00 promotional credit remaining and $7.25 paid credit."},
	} {
		t.Run(test.name, func(t *testing.T) {
			session := connect(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(test.snapshot))
			}))
			result := callTool(t, session, "redline_provider_status", map[string]any{"provider_account_id": "api-credits"})
			// The summary travels beside the data in the tool's JSON output.
			var output struct{ Summary string }
			if err := json.Unmarshal([]byte(result.Content[0].(*mcp.TextContent).Text), &output); err != nil {
				t.Fatal(err)
			}
			if output.Summary != test.want {
				t.Fatalf("summary = %q, want %q", output.Summary, test.want)
			}
		})
	}
}

// Cursor's account window is a billing month, not a week.
func TestProviderStatusSummaryNamesAMonthlyWindow(t *testing.T) {
	session := connect(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"provider":"cursor","weekly":{"remaining":0.4,"resets_at":"2030-01-01T00:00:00Z","period_seconds":2592000}}`))
	}))
	result := callTool(t, session, "redline_provider_status", map[string]any{"provider_account_id": "cursor"})
	summary := result.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(summary, "cursor has 40.0% monthly remaining") || strings.Contains(summary, "weekly remaining") {
		t.Fatalf("summary = %q, want the window called monthly", summary)
	}
}
