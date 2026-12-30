package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/decision"
)

// Cursor's account window is a billing month, so the text output must not call
// it weekly: its reset can be weeks further out than any weekly one.
func TestTextOutputNamesTheAccountWindowByItsPeriod(t *testing.T) {
	observed := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		name         string
		period       time.Duration
		word, absent string
	}{
		{"week by default", 0, "Weekly", "monthly"},
		{"monthly subscription", 30 * 24 * time.Hour, "Monthly", "weekly"},
	} {
		t.Run(test.name, func(t *testing.T) {
			snapshot := decision.UsageSnapshot{Provider: "cursor", ObservedAt: observed,
				Weekly: decision.UsageWindow{Remaining: .4, ResetsAt: observed.AddDate(0, 0, 20),
					PeriodSeconds: int64(test.period / time.Second)}}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body any = snapshot
				if strings.HasSuffix(r.URL.Path, "/decision") {
					body = decisionResponse{Snapshot: snapshot, Result: decision.Result{Decision: decision.Wait, Mode: decision.ModePace}}
				}
				_ = json.NewEncoder(w).Encode(body)
			}))
			defer server.Close()

			for command, wants := range map[string][]string{
				"status":   {"40.0% " + strings.ToLower(test.word) + " remaining"},
				"decision": {test.word + " remaining", test.word + " reset"},
			} {
				var stdout, stderr bytes.Buffer
				code := Run([]string{"--api", server.URL, command, "--provider", "cursor"},
					&stdout, &stderr, time.Now)
				if code != 0 {
					t.Fatalf("%s: exit %d: %s", command, code, stderr.String())
				}
				for _, want := range wants {
					if !strings.Contains(stdout.String(), want) {
						t.Errorf("%s output lacks %q:\n%s", command, want, stdout.String())
					}
				}
				if strings.Contains(strings.ToLower(stdout.String()), test.absent) {
					t.Errorf("%s output says %q:\n%s", command, test.absent, stdout.String())
				}
			}
		})
	}
}
