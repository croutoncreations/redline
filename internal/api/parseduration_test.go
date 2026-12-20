package api

import "testing"

func TestParseDurationRejectsDaysThatRoundToZero(t *testing.T) {
	for _, value := range []string{"1e-20d"} {
		if got, err := parseDuration(value); err == nil {
			t.Errorf("parseDuration(%q) = %v, want invalid duration", value, got)
		}
	}
	if got, err := parseDuration("1.5d"); err != nil || got.Hours() != 36 {
		t.Errorf("parseDuration(1.5d) = %v, %v", got, err)
	}
}
