package efficiency

import (
	"testing"
	"time"
)

// AddDate normalises a day that does not exist in the target month (Aug 31
// minus four months is "Apr 31", i.e. May 1), which silently shortened the
// monthly range. The bound must clamp to the target month's last day.
func TestSinceMonthlyClampsToEndOfMonth(t *testing.T) {
	now := time.Date(2026, time.August, 31, 12, 0, 0, 0, time.UTC)
	got := Range4.Since(now, true)
	want := time.Date(2026, time.April, 30, 12, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("Since = %s, want %s", got, want)
	}
}
