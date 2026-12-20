package decision

import "time"

// ResetGroupTolerance is how far apart two readings' reset times may be and
// still belong to one window. Sources that derive a reset as now + seconds
// left jitter by seconds between polls; a real new window resets a whole
// period (5 hours or more) later.
const ResetGroupTolerance = time.Hour

// ResetGroups assigns readings to windows by reset time. Rounding resets to a
// minute splits one window in two when its jitter straddles a rounding
// boundary, so a reading joins the first window whose reset it is within
// ResetGroupTolerance of instead.
type ResetGroups struct{ anchors []time.Time }

// Key returns a stable key for the window a reading with this reset belongs to.
func (g *ResetGroups) Key(reset time.Time) int64 {
	for _, anchor := range g.anchors {
		if d := reset.Sub(anchor); d < ResetGroupTolerance && d > -ResetGroupTolerance {
			return anchor.UTC().Unix()
		}
	}
	g.anchors = append(g.anchors, reset)
	return reset.UTC().Unix()
}
