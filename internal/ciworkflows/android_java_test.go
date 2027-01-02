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
		if step.Env["REDLINE_GOOGLE_SERVICES_B64"] != "${{ secrets.REDLINE_GOOGLE_SERVICES_B64 }}" || !strings.Contains(step.Run, "REDLINE_GOOGLE_SERVICES_B64:?") || !strings.Contains(step.Run, "export REDLINE_GOOGLE_SERVICES_JSON") || !strings.Contains(step.Run, "trap ") {
			t.Fatal("missing guarded Firebase configuration")
		}
		// A fixed value here could put the full view in a production build.
		if step.Env["REDLINE_ANDROID_FULL_VIEW"] != "${{ steps.version.outputs.full_view }}" || !strings.Contains(step.Run, `"FULL_VIEW = ${REDLINE_ANDROID_FULL_VIEW};"`) {
			t.Fatal("the full view must follow the release tag")
		}
		return
	}
	t.Fatal("missing bundle step")
}

func TestAndroidPushSmokeUsesManualCIOnly(t *testing.T) {
	var job struct {
		Steps []struct {
			If, Run string
			Env     map[string]string
		}
	}
	node := load(t, "ci.yml").Jobs["android"]
	if err := node.Decode(&job); err != nil {
		t.Fatal(err)
	}
	for _, step := range job.Steps {
		if _, ok := step.Env["REDLINE_GOOGLE_SERVICES_B64"]; !ok {
			continue
		}
		if step.If != "github.event_name == 'workflow_dispatch' && github.repository == 'croutoncreations/redline'" || !strings.Contains(step.Run, "PUSH_ENABLED = true") || !strings.Contains(step.Run, ":app:processReleaseGoogleServices") {
			t.Fatal("push smoke test must only run manually and verify release resources")
		}
		return
	}
	t.Fatal("missing manual push smoke test")
}
