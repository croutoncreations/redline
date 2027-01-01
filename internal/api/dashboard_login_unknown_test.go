package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/domain"
)

// docs/scheduling.md: a login-unknown account's decision reads login_unknown.
// The native apps show latest_decision as sent, so a RUN recorded before the
// account was bound to its card must not survive in the read model.
func TestDashboardDecisionReadsLoginUnknown(t *testing.T) {
	for name, recorded := range map[string]string{
		"stale RUN":   `{"result":{"decision":"RUN","mode":"surplus","reason":"spare capacity","overflow":0.2,"unlocked_tier":"expiring"}}`,
		"no decision": "",
	} {
		t.Run(name, func(t *testing.T) {
			s, db, pre := redemptionServer(t, "claude")
			if recorded != "" {
				if _, err := db.RecordSchedulerDecision(t.Context(), domain.SchedulerDecision{
					ProviderAccountID: "main", DecisionJSON: []byte(recorded),
				}, pre.ObservedAt.Add(-time.Minute)); err != nil {
					t.Fatal(err)
				}
			}
			s.config.ActivePolicy = "standard"
			s.config.Policies = map[string]config.Policy{"standard": {
				TriggerMargin: 0.02, RollingReserve: 0.25,
				PaceThresholds: []config.PaceThreshold{{TimeRemaining: "72h", MinWeeklyRemaining: 0.50}},
			}}
			card := s.config.Providers["main"]
			card.UsageSource, card.OpenUsageCard = "openusage", "claude@f48a43e1"
			s.config.Providers["main"] = card

			for _, path := range []string{"/v1/dashboard", "/v1/dashboard?fields=providers"} {
				request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:7436"+path, nil)
				request.Header.Set("Authorization", "Bearer secret")
				response := httptest.NewRecorder()
				s.ServeHTTP(response, request)
				if response.Code != http.StatusOK {
					t.Fatalf("%s: %d %s", path, response.Code, response.Body)
				}
				var body struct {
					Providers []struct {
						RunLoginUnknown  string         `json:"run_login_unknown"`
						LatestDecision   map[string]any `json:"latest_decision"`
						LatestDecisionAt *time.Time     `json:"latest_decision_at"`
					} `json:"providers"`
				}
				if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if len(body.Providers) != 1 {
					t.Fatalf("%s: providers = %+v", path, body.Providers)
				}
				got := body.Providers[0]
				reason, _ := got.LatestDecision["reason"].(string)
				if got.LatestDecision["decision"] != "WAIT" || got.LatestDecision["mode"] != "login_unknown" ||
					reason != got.RunLoginUnknown || !strings.Contains(reason, "add-profile") {
					t.Fatalf("%s: latest_decision = %v", path, got.LatestDecision)
				}
				// Nothing of the replaced decision may remain.
				if got.LatestDecision["overflow"] != 0.0 || got.LatestDecision["unlocked_tier"] != nil ||
					got.LatestDecision["projected_trigger_at"] != nil || got.LatestDecisionAt != nil {
					t.Fatalf("%s: stale decision detail: %v at %v", path, got.LatestDecision, got.LatestDecisionAt)
				}
			}
		})
	}
}
