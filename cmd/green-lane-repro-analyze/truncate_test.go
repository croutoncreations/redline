package main

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTruncateKeepsValidUTF8(t *testing.T) {
	// "é" is two bytes, so a cut at byte 3 lands inside the second "é".
	got := truncate("ééé", 3)
	if !utf8.ValidString(got) {
		t.Fatalf("truncate split a multi-byte character: %q", got)
	}
	if want := "é…"; got != want {
		t.Fatalf("truncate = %q, want %q", got, want)
	}
	long := strings.Repeat("é", 600)
	if out := oneLine(long); !utf8.ValidString(out) {
		t.Fatalf("oneLine produced invalid UTF-8: %q", out)
	}
}
