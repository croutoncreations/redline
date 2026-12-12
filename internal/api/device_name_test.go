package api

import "testing"

// Tabs and newlines are control characters, but they separate words: a name
// containing one must keep the word boundary rather than run the words together.
func TestCleanDeviceNameKeepsWordBoundariesAtControlWhitespace(t *testing.T) {
	cases := map[string]string{
		"Jon's\tPhone":    "Jon's Phone",
		"Pixel\n8 Pro":    "Pixel 8 Pro",
		"  a \r\n b  ":    "a b",
		"bell\x07 ringer": "bell ringer",
		"zero​width":      "zerowidth",
	}
	for input, want := range cases {
		if got := cleanDeviceName(input); got != want {
			t.Errorf("cleanDeviceName(%q) = %q, want %q", input, got, want)
		}
	}
}
