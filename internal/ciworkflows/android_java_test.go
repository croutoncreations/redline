package ciworkflows

import (
	"strings"
	"testing"
)

func TestAndroidJavaSetup(t *testing.T) {
	var job struct {
		Steps []struct {
			Uses string            `yaml:"uses"`
			With map[string]string `yaml:"with"`
		} `yaml:"steps"`
	}
	target := load(t, "ci.yml").Jobs["android"]
	if err := target.Decode(&job); err != nil {
		t.Fatal(err)
	}
	for _, step := range job.Steps {
		if step.Uses == "actions/setup-java@v5" && step.With["distribution"] == "temurin" && step.With["java-version"] == "17" {
			return
		}
	}
	t.Fatal("expected setup-java v5 with Temurin 17 for Android")
}

func TestAndroidReleasePushConfig(t *testing.T) {
	var job struct {
		Steps []struct {
			Run string
			Env map[string]string
		}
	}
	node := load(t, "android-release.yml").Jobs["release"]
	if err := node.Decode(&job); err != nil {
		t.Fatal(err)
	}
	for _, step := range job.Steps {
		if !strings.Contains(step.Run, "bundleRelease") {
			continue
		}
		if step.Env["REDLINE_GOOGLE_SERVICES_B64"] != "${{ secrets.REDLINE_GOOGLE_SERVICES_B64 }}" || !strings.Contains(step.Run, "REDLINE_GOOGLE_SERVICES_B64:?") || !strings.Contains(step.Run, "export REDLINE_GOOGLE_SERVICES_JSON=") || !strings.Contains(step.Run, "trap ") {
			t.Fatal("missing guarded Firebase configuration")
		}
		return
	}
	t.Fatal("missing bundle step")
}
