package api

import "testing"

func TestParseDurationRejectsValuesThatRoundToZero(t *testing.T) {
	for _, value := range []string{"0d", "0s", "1e-15d", "0.000000000000001d"} {
		if got, err := parseDuration(value); err == nil {
			t.Errorf("parseDuration(%q) = %v, want an error: a positive input must not collapse to a zero duration", value, got)
		}
	}
	if got, err := parseDuration("1.5d"); err != nil || got.Hours() != 36 {
		t.Errorf("parseDuration(1.5d) = %v, %v", got, err)
	}
}
