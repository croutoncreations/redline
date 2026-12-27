package ciworkflows

import "testing"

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
