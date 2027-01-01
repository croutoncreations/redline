package ciworkflows

import (
	"strings"
	"testing"
)

func TestIOSCIActionVersions(t *testing.T) {
	node := load(t, "ci.yml").Jobs["ios"]
	var job struct {
		Steps []struct {
			Uses string `yaml:"uses"`
		} `yaml:"steps"`
	}
	if err := node.Decode(&job); err != nil {
		t.Fatal(err)
	}
	// Keep the iOS checkout and test evidence upload off the retired Node 20 runtime.
	want := map[string]string{"actions/checkout": "v5", "actions/upload-artifact": "v7"}
	seen := make(map[string]bool)
	for _, step := range job.Steps {
		action, version, _ := strings.Cut(step.Uses, "@")
		if target, ok := want[action]; ok {
			seen[action] = true
			if version != target {
				t.Errorf("iOS CI uses %s, want %s@%s", step.Uses, action, target)
			}
		}
	}
	for action := range want {
		if !seen[action] {
			t.Errorf("iOS CI is missing %s", action)
		}
	}
}
