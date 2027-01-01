package cursorusage

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/openusage"
)

// OpenUsage words card errors with the account's email. Cursor's errors are
// shown on the dashboard and phone and stored with each snapshot.
func TestOpenUsageCardErrorsNeverCarryTheAccountEmail(t *testing.T) {
	const email = "someone@example.com"
	for name, providers := range map[string]string{
		"card with data": `{"cursor":{"fetchedAt":"2026-10-09T05:45:00Z","resources":{
			"autoUsage":{"kind":"consumption","unit":"percent","used":10,"limit":100,"resetsAt":"2026-11-01T00:00:00Z"}}}}`,
		"no card": `{}`,
	} {
		t.Run(name, func(t *testing.T) {
			body := `{"schema":"openusage.limits.v1","providers":` + providers + `,
				"errors":[{"providerId":"cursor","message":"Session for ` + email + ` expired"}]}`
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(body))
			}))
			defer server.Close()
			client := OpenUsageClient{Client: openusage.Client{BaseURL: server.URL}}

			tracker := NewTracker(ModeOpenUsage, client, nil, 0, true, nil)
			_ = tracker.Refresh(context.Background())
			report, _ := tracker.Report()
			shown, err := json.Marshal(report)
			if err != nil {
				t.Fatal(err)
			}

			source := UsageSource{SourceName: "openusage", Collector: func(config.Provider) Fetcher { return client }}
			_, raw, fetchErr := source.Fetch(context.Background(), config.Provider{Provider: "cursor"})
			stored := string(raw)
			if fetchErr != nil {
				stored += fetchErr.Error()
			}

			for where, text := range map[string]string{"report": string(shown), "snapshot or error": stored} {
				if strings.Contains(text, email) || !strings.Contains(text, "Session for [account] expired") {
					t.Errorf("%s = %s", where, text)
				}
			}
		})
	}
}

// Email redaction must not swallow the marker that credential redaction keys
// on, and a JWT in front of an "@" must not leave part of an address behind.
func TestSanitizeMessageRedactsCredentialsAndEmailsTogether(t *testing.T) {
	jwt := "eyJhbGciOi.eyJzdWIiOi.c2lnbmF0dXJl"
	for input, want := range map[string]string{
		"Cookie=account=someone@example.com;session=secret": "Cookie [redacted]",
		jwt + "@corp.com":               "[account]",
		"someone@example.com":           "[account]",
		"token=" + jwt + " for x@y.com": "token [redacted] for [account]",
	} {
		if got := sanitizeMessage(input); got != want {
			t.Errorf("sanitizeMessage(%q) = %q, want %q", input, got, want)
		}
	}
}
