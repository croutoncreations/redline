package cli

import (
	"strings"
	"testing"
)

func TestTruncateRunesDropsSpaceBeforeEllipsis(t *testing.T) {
	// Cutting at limit-3 lands right after a word, so the kept text ends in a space.
	value := strings.Repeat("a", 196) + " bbbbbb"
	got := truncateRunes(value, 200)
	if want := strings.Repeat("a", 196) + "..."; got != want {
		t.Fatalf("truncateRunes = %q, want %q", got, want)
	}
}

func TestTruncateRunesKeepsLeadingSpace(t *testing.T) {
	value := "  " + strings.Repeat("a", 210)
	got := truncateRunes(value, 200)
	if want := "  " + strings.Repeat("a", 195) + "..."; got != want {
		t.Fatalf("truncateRunes = %q, want %q", got, want)
	}
}
