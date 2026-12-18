package core

import (
	"strings"
	"testing"
	"time"
)

// Two Antigravity accounts are told apart by their model group when the
// owner gave them no label, and each shows its own weekly and 5-hour windows.
func TestAntigravityPoolsAreNamedAndWindowed(t *testing.T) {
	weekly := cursorNow.Add(3 * 24 * time.Hour).Format(time.RFC3339)
	short := cursorNow.Add(2 * time.Hour).Format(time.RFC3339)
	snapshot := func(weeklyLeft, shortLeft string) string {
		return `{"provider":"antigravity","observed_at":"2026-10-09T11:59:00Z","source":"native",
		  "weekly":{"remaining":` + weeklyLeft + `,"resets_at":"` + weekly + `","period_seconds":604800},
		  "short":{"remaining":` + shortLeft + `,"resets_at":"` + short + `","period_seconds":18000}}`
	}
	view := renderPayload(t, `{"providers":[
	  {"id":"agy-gemini","provider":"antigravity","antigravity_pool":"gemini","snapshot":`+snapshot("0.96", "0.84")+`},
	  {"id":"agy-partner","provider":"antigravity","antigravity_pool":"partner","label":"Ultra Claude","snapshot":`+snapshot("0.5", "0.25")+`}]}`)
	if len(view.Providers) != 2 {
		t.Fatalf("providers = %#v", view.Providers)
	}
	gemini, partner := view.Providers[0], view.Providers[1]
	if gemini.Label != "Gemini" || partner.Label != "Ultra Claude" {
		t.Fatalf("labels = %q, %q", gemini.Label, partner.Label)
	}
	if gemini.WeeklyLabel != "Weekly allowance" || gemini.Weekly == nil || gemini.Weekly.RemainingPercent != 96 {
		t.Fatalf("gemini weekly = %q %#v", gemini.WeeklyLabel, gemini.Weekly)
	}
	if partner.Session == nil || partner.Session.RemainingPercent != 25 {
		t.Fatalf("partner session = %#v", partner.Session)
	}
}

func TestAntigravityStaleReasonsNameTheCLI(t *testing.T) {
	if got := staleReason("antigravity", "signed_out"); !strings.Contains(got, "agy login") {
		t.Fatalf("signed out = %q", got)
	}
	if got := staleReason("antigravity", "account_mismatch"); !strings.Contains(got, "Google account") {
		t.Fatalf("mismatch = %q", got)
	}
	if got := displayProvider("antigravity"); got != "Antigravity" {
		t.Fatalf("display = %q", got)
	}
}
