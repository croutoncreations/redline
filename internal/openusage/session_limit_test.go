package openusage_test

import (
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/openusage"
)

// Only an explicit "limit": 0 means the account has no 5-hour limit. A session
// line with no limit at all is a reading that cannot be budgeted, and must hold
// dispatch rather than leave the weekly window to decide alone.
func TestParseHoldsDispatchForASessionLineWithoutALimit(t *testing.T) {
	now := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	for _, session := range []string{
		`{"type":"progress","label":"Session","used":100,"resetsAt":"2026-10-31T15:00:00Z"}`,
		`{"type":"progress","label":"Session","used":100,"limit":null,"resetsAt":"2026-10-31T15:00:00Z"}`,
		`{"type":"progress","label":"Session","used":0,"resetsAt":""}`,
	} {
		payload := `{"providerId":"claude","fetchedAt":"2026-10-31T12:00:00Z","lines":[` + session + `,
          {"type":"progress","label":"Weekly","used":10,"limit":100,"resetsAt":"2026-11-01T12:00:00Z"}]}`
		snapshot, err := openusage.Parse([]byte(payload), "claude")
		if err != nil {
			t.Fatalf("session %s: %v", session, err)
		}
		if !snapshot.ShortWindowUnavailable || snapshot.ShortWindowNotStarted || snapshot.Short != nil {
			t.Errorf("session %s: unavailable=%v not_started=%v short=%#v, want only unavailable",
				session, snapshot.ShortWindowUnavailable, snapshot.ShortWindowNotStarted, snapshot.Short)
		}
		assertClose(t, snapshot.Weekly.Remaining, .90)
		threshold := .1
		result := decision.Evaluate(decision.Input{
			Snapshot: snapshot, Now: now, MaxSnapshotAge: time.Hour, PaceGapTrigger: &threshold, WindowWeeklyCost: .1,
		})
		if result.Decision != decision.Unknown {
			t.Errorf("session %s: decision = %s (%s), want %s", session, result.Decision, result.Reason, decision.Unknown)
		}
	}
}
