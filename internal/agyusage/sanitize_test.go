package agyusage

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSanitizeTruncatesOnRuneBoundary(t *testing.T) {
	// Each "é" is two bytes, so byte 157 falls inside a character.
	got := sanitize(strings.Repeat("é", 100))
	if !utf8.ValidString(got) {
		t.Fatalf("sanitize produced invalid UTF-8: %q", got)
	}
	if len(got) > 160 {
		t.Fatalf("sanitize result is %d bytes, want <= 160", len(got))
	}
	if !strings.HasSuffix(got, "...") {
		t.Fatalf("sanitize result %q should end with an ellipsis", got)
	}
}
