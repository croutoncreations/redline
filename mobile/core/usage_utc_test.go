package core

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// A desktop sends times in its own zone. Android before 14 parses them with
// java.time.Instant.parse, which rejects anything but "Z", so the view the
// apps read must be in UTC.
func TestRenderedUsageTimesAreUTC(t *testing.T) {
	const raw = `{
		"generated_at": "2026-12-30T10:00:00.5-07:00",
		"providers": [{
			"id": "claude", "provider": "claude",
			"snapshot": {
				"provider": "claude", "observed_at": "2026-12-30T09:59:00-07:00",
				"short": {"remaining": 0.5, "resets_at": "2026-12-30T12:00:00-07:00"},
				"weekly": {"remaining": 0.5, "resets_at": "2027-01-02T12:00:00-07:00"},
				"allowances": [{"key": "fable", "scope": "model", "role": "weekly", "remaining": 0.5,
					"resets_at": "2027-01-02T12:00:00-07:00", "period_duration_seconds": 604800}]
			},
			"scheduling": {"rolling_reserve": 0.2},
			"latest_decision": {"decision": "WAIT", "projected_trigger_at": "2026-12-31T08:00:00-07:00"}
		}]
	}`
	var payload dashboardPayload
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatal(err)
	}
	view := renderUsage(payload, time.Date(2026, 12, 30, 17, 0, 0, 0, time.UTC))
	encoded, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"generated_at":"2026-12-30T17:00:00.5Z"`,
		`"projected_trigger_at":"2026-12-31T15:00:00Z"`,
		`"resets_at":"2026-12-30T19:00:00Z"`,
		`"resets_at":"2027-01-02T19:00:00Z"`,
	} {
		if !strings.Contains(string(encoded), want) {
			t.Errorf("view is missing %s", want)
		}
	}
	if strings.Contains(string(encoded), "-07:00") {
		t.Errorf("view keeps the desktop's offset: %s", encoded)
	}
}
