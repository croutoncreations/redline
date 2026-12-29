package apicredits

import (
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
)

// $8.30 granted less $3.30 used is exactly the $5.00 floor, but not in binary
// floating point (5.000000000000001). Jobs start only above the floor.
func TestBalanceAtTheFloorIsNotPushedAboveItByFloatNoise(t *testing.T) {
	for name, grants := range map[string][][2]float64{
		"one grant":      {{8.3, 3.3}},
		"several grants": {{0.9, 0}, {3.2, 0}, {0.9, 0}},
	} {
		t.Run(name, func(t *testing.T) {
			var bodies []string
			for _, grant := range grants {
				// Halfway through the cycle and behind pace, so only the floor holds it.
				bodies = append(bodies, promoGrant(grant[0], grant[1], unix(fixtureNow.Add(-24*time.Hour)), unix(fixtureNow.Add(24*time.Hour)), ""))
			}
			report, err := Parse(summary(bodies...), fixtureNow)
			if err != nil {
				t.Fatal(err)
			}
			snapshot, err := Snapshot(FetchedReport{Report: report, FetchedAt: &fixtureNow},
				config.EffectiveAPICredits{MinPromoBalance: 5, Pacing: config.APICreditsPacingEven, FiresaleWindow: 72 * time.Hour})
			if err != nil {
				t.Fatal(err)
			}
			if got := snapshot.Credits.PromoRemaining; got != 5 {
				t.Errorf("promo remaining = %v, want 5", got)
			}
			result := decision.EvaluateCredits(decision.Input{Snapshot: snapshot, Now: fixtureNow, MaxSnapshotAge: time.Minute})
			if result.Decision != decision.Wait {
				t.Errorf("decision = %s (%s), want %s at the floor", result.Decision, result.Reason, decision.Wait)
			}
		})
	}
}
