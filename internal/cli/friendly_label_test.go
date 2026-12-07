package cli

import "testing"

func TestFriendlyLabelKeepsNonASCIIInitialsIntact(t *testing.T) {
	for name, want := range map[string]string{
		"alpha":    "Alpha",
		"client-a": "Client A",
		"élan":     "Élan",
		"日本-work":  "日本 Work",
	} {
		if got := friendlyLabel(name); got != want {
			t.Errorf("friendlyLabel(%q) = %q, want %q", name, got, want)
		}
	}
}
