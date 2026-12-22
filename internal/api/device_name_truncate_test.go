package api

import (
	"strings"
	"testing"
)

// Cutting a long name at the rune limit must not leave the space that
// separated the cut word at the end of the stored name.
func TestCleanDeviceNameTruncationLeavesNoTrailingSpace(t *testing.T) {
	name := strings.Repeat("a", maxDeviceNameRunes-1) + " phone"
	got := cleanDeviceName(name)
	if want := strings.Repeat("a", maxDeviceNameRunes-1); got != want {
		t.Fatalf("cleanDeviceName(long) = %q, want %q", got, want)
	}
}
