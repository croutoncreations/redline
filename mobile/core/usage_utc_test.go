package core

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// Older Android versions need a UTC "Z" suffix when parsing these instants.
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
		}, {
			"id": "codex", "provider": "codex",
			"pending_reset": {"kind": "PROMISED", "expected_by": "2026-12-31T05:30:00+05:30"}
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
	// Decode what the apps receive and check each time on its own, so one
	// window's timestamp cannot stand in for another's.
	type window struct {
		ResetsAt string `json:"resets_at"`
	}
	var got struct {
		GeneratedAt string `json:"generated_at"`
		Providers   []struct {
			PendingReset *struct {
				ExpectedBy string `json:"expected_by"`
			} `json:"pending_reset"`
			Session    *window  `json:"session"`
			Weekly     *window  `json:"weekly"`
			Pools      []window `json:"pools"`
			Scheduling *struct {
				ProjectedTriggerAt string `json:"projected_trigger_at"`
			} `json:"scheduling"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Providers) != 2 {
		t.Fatalf("providers = %d, want 2: %s", len(got.Providers), encoded)
	}
	reset := got.Providers[1].PendingReset
	if reset == nil {
		t.Fatalf("view is missing the pending reset: %s", encoded)
	}
	provider := got.Providers[0]
	if provider.Session == nil || provider.Weekly == nil || len(provider.Pools) != 1 || provider.Scheduling == nil {
		t.Fatalf("view is missing a window or the scheduling block: %s", encoded)
	}
	for _, check := range []struct{ name, got, want string }{
		{"pending_reset.expected_by", reset.ExpectedBy, "2026-12-31T00:00:00Z"},
		{"generated_at", got.GeneratedAt, "2026-12-30T17:00:00.5Z"},
		{"projected_trigger_at", provider.Scheduling.ProjectedTriggerAt, "2026-12-31T15:00:00Z"},
		{"session resets_at", provider.Session.ResetsAt, "2026-12-30T19:00:00Z"},
		{"weekly resets_at", provider.Weekly.ResetsAt, "2027-01-02T19:00:00Z"},
		{"pool resets_at", provider.Pools[0].ResetsAt, "2027-01-02T19:00:00Z"},
	} {
		if check.got != check.want {
			t.Errorf("%s = %q, want %q", check.name, check.got, check.want)
		}
	}
	if strings.Contains(string(encoded), "-07:00") {
		t.Errorf("view keeps the desktop's offset: %s", encoded)
	}
}
