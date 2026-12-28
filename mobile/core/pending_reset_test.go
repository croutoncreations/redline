package core_test

import (
	"slices"
	"testing"
	"time"

	"github.com/croutoncreations/redline/mobile/core"
)

// An announced Codex reset reaches the app with a countdown; one whose
// deadline has passed is dropped rather than promised again.
func TestPendingResetIsCarriedUntilItsDeadline(t *testing.T) {
	server := usagePayload(t, `{
		"generated_at": "2026-07-20T19:00:00Z",
		"providers": [
			{"id": "codex-main", "provider": "codex",
			 "pending_reset": {"kind": "PROMISED", "expected_by": "2026-07-20T21:00:00Z", "source": "thsottiaux", "feeds": ["codex-reset", "resetbeacon"], "url": "https://x.com/thsottiaux/status/1", "firesale": true}},
			{"id": "codex-old", "provider": "codex",
			 "pending_reset": {"kind": "PROMISED", "expected_by": "2026-07-20T18:00:00Z"}},
			{"id": "claude-main", "provider": "claude"}
		]
	}`)
	client := core.NewClientWithClock(server.URL, "test-token", func() time.Time { return fixedNow })
	raw, err := client.FetchUsage()
	if err != nil {
		t.Fatal(err)
	}
	view := decodeUsage(t, raw)
	got := view.Providers[0].PendingReset
	if got == nil || got.Kind != "PROMISED" || got.Source != "thsottiaux" || !slices.Equal(got.Feeds, []string{"codex-reset", "resetbeacon"}) || !got.Firesale || got.ExpectedInSeconds != int64(2*time.Hour/time.Second) {
		t.Fatalf("pending = %+v", got)
	}
	if view.Providers[1].PendingReset != nil || view.Providers[2].PendingReset != nil {
		t.Fatalf("passed or absent reset was carried: %+v %+v", view.Providers[1].PendingReset, view.Providers[2].PendingReset)
	}
}
