package ciworkflows

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestActionlintVerifiesReleaseBeforeExtraction(t *testing.T) {
	raw, err := os.ReadFile("../../.github/workflows/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	var wf struct {
		Jobs map[string]struct{ Steps []struct{ Run string } }
	}
	if err := yaml.Unmarshal(raw, &wf); err != nil {
		t.Fatal(err)
	}
	var script string
	for _, step := range wf.Jobs["actionlint"].Steps {
		script += step.Run + "\n"
	}
	if strings.Contains(script, "raw.githubusercontent.com") {
		t.Fatal("do not execute a remote installer from a moving branch")
	}
	for _, pattern := range []string{
		`curl --fail .*--retry [1-9]`,
		`releases/download/v[0-9.]+/actionlint_[0-9.]+_linux_amd64\.tar\.gz`,
		`[a-f0-9]{64}  actionlint\.tar\.gz" \| sha256sum --check`,
		`tar -xzf actionlint\.tar\.gz actionlint`,
		`"\$RUNNER_TEMP/actionlint"`,
	} {
		loc := regexp.MustCompile(pattern).FindStringIndex(script)
		if loc == nil {
			t.Fatalf("missing or out of order actionlint step %q", pattern)
		}
		script = script[loc[1]:]
	}
}
