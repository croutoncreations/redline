package mcpserver_test

import (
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
