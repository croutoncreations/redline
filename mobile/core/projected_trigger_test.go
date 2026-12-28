package core

import (
	"encoding/json"
	"strings"
	"testing"
)

// The desktop leaves projected_trigger_at out when unchanged usage would never
// qualify. The phone takes any non-empty value as a time to show, so a zero
// time sent on as "0001-01-01T00:00:00Z" reads as a promised start.
func TestAbsentProjectedTriggerStaysAbsent(t *testing.T) {
	view := renderPayload(t, `{"providers":[{"id":"codex","provider":"codex",
	  "latest_decision":{"decision":"WAIT","reason":"no actionable weekly overflow"},
	  "scheduling":{"rolling_reserve":0.25,"pace_thresholds":[]}}]}`)
	encoded, err := json.Marshal(view.Providers[0].Scheduling)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "projected_trigger_at") {
		t.Fatalf("a projection the desktop never made was sent to the app: %s", encoded)
	}
}
