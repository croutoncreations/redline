package ciworkflows

import (
	"strings"
	"testing"
)

func TestWindowsSmokeReadsCursorState(t *testing.T) {
	var job struct {
		Steps []struct {
			Run      string `yaml:"run"`
			Optional bool   `yaml:"continue-on-error"`
		} `yaml:"steps"`
	}
	target := load(t, "ci.yml").Jobs["windows-smoke"]
	if err := target.Decode(&job); err != nil {
		t.Fatal(err)
	}
	for _, step := range job.Steps {
		if !step.Optional && strings.Contains(step.Run, "go test") && strings.Contains(step.Run, "TestCursorStateDB") && strings.Contains(step.Run, "./internal/nativeusage") {
			return
		}
	}
	t.Fatal("Windows smoke must exercise the Cursor state database on Windows")
}
