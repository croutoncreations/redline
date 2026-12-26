package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/apicredits"
	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
)

// An API credits account holds dollars, not 5-hour and weekly windows, so the
// text output must report the balance and name no window it does not have.
func TestTextOutputReportsAPICreditsBalance(t *testing.T) {
	observed := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	effective := observed.AddDate(0, 0, -10)
	expires := observed.AddDate(0, 0, 20)

	for _, test := range []struct {
		name   string
		report apicredits.Report
		want   []string
		absent []string
	}{
		{
			name: "promotional and paid credit",
			report: apicredits.Report{
				Promo: apicredits.PromoBalance{Granted: 100, Remaining: 40, NextExpiring: 25,
					EffectiveAt: &effective, ExpiresAt: &expires},
				PaidAvailable: 7.5,
			},
			want: []string{"$40.00 of $100.00", "$25.00 expires 2027-01-15T12:00:00Z", "$7.50"},
		},
		{
			name:   "no promotional credit",
			report: apicredits.Report{PaidAvailable: 7.5},
			want:   []string{"$0.00 of $0.00", "$7.50"},
			absent: []string{"expires"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			snapshot, err := apicredits.Snapshot(
				apicredits.FetchedReport{Report: test.report, FetchedAt: &observed},
				config.EffectiveAPICredits{MinPromoBalance: 5},
			)
			if err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body any = snapshot
				if strings.HasSuffix(r.URL.Path, "/decision") {
					body = decisionResponse{Snapshot: snapshot, Result: decision.Result{Decision: decision.Wait, Mode: decision.ModeCredits}}
				}
				_ = json.NewEncoder(w).Encode(body)
			}))
			defer server.Close()

			for _, command := range []string{"status", "decision"} {
				var stdout, stderr bytes.Buffer
				code := Run([]string{"--api", server.URL, command, "--provider", "credits"},
					&stdout, &stderr, time.Now)
				if code != 0 {
					t.Fatalf("%s: exit %d: %s", command, code, stderr.String())
				}
				for _, want := range test.want {
					if !strings.Contains(stdout.String(), want) {
						t.Errorf("%s output lacks %q:\n%s", command, want, stdout.String())
					}
				}
				for _, absent := range append([]string{"5-hour", "Weekly", "weekly"}, test.absent...) {
					if strings.Contains(stdout.String(), absent) {
						t.Errorf("%s output names %q:\n%s", command, absent, stdout.String())
					}
				}
			}
		})
	}
}
