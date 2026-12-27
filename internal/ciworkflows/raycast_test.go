package ciworkflows

import (
	"strings"
	"testing"
)

func TestRaycastChecksExtensionAndLocalService(t *testing.T) {
	var job struct {
		Steps []struct {
			Directory string `yaml:"working-directory"`
			Run       string `yaml:"run"`
		} `yaml:"steps"`
	}
	target := load(t, "raycast.yml").Jobs["extension"]
	if err := target.Decode(&job); err != nil {
		t.Fatal(err)
	}
	var checked, smoke bool
	for _, step := range job.Steps {
		if step.Directory == "raycast-extension" && step.Run == "npm run check" {
			checked = true
		}
		if strings.Contains(step.Run, "./cmd/redline") && strings.Contains(step.Run, "REDLINE_BIN=") &&
			strings.Contains(step.Run, "npm --prefix raycast-extension run test:service") {
			smoke = true
		}
	}
	if !checked || !smoke {
		t.Fatal("Raycast CI must check the extension and exercise a source-built Redline service")
	}
}
