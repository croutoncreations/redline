package agyusage

import (
	"context"
	"os"
	"strings"
	"testing"
)

// TestMain lets this test binary stand in for a CLI that prints more than
// Redline is willing to read.
func TestMain(m *testing.M) {
	if os.Getenv("REDLINE_TEST_AGY_FLOOD") == "1" {
		_, _ = os.Stdout.WriteString(strings.Repeat("x", 4*maxOutput))
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestExecRunnerRejectsOutputOverTheLimit(t *testing.T) {
	t.Setenv("REDLINE_TEST_AGY_FLOOD", "1")
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	code, output, err := execRunner(context.Background(), binary, "usage", "--json")
	if err == nil || !strings.Contains(err.Error(), "printed more than") {
		t.Fatalf("code = %d, read %d bytes, err = %v; want the %d-byte limit enforced", code, len(output), err, maxOutput)
	}
	if code != -1 || output != nil {
		t.Fatalf("code = %d, read %d bytes; over-limit output must be discarded", code, len(output))
	}
}
