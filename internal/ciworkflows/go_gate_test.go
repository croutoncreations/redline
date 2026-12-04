package ciworkflows

import (
	"os"
	"os/exec"
	"runtime"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

// Branch protection and Green Lane gate merges on the check named "go". The
// race suite is split over several jobs, so that check must fail unless every
// one of them succeeded; otherwise a failing or pending part could be merged.
func TestGoCheckGatesEveryGoJob(t *testing.T) {
	raw, err := os.ReadFile("../../.github/workflows/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	var wf struct {
		Jobs map[string]struct {
			Needs           []string `yaml:"needs"`
			If              string   `yaml:"if"`
			ContinueOnError any      `yaml:"continue-on-error"`
			Steps           []struct {
				If  string            `yaml:"if"`
				Run string            `yaml:"run"`
				Env map[string]string `yaml:"env"`
				COE any               `yaml:"continue-on-error"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(raw, &wf); err != nil {
		t.Fatal(err)
	}
	gate := wf.Jobs["go"]
	for _, part := range []string{"go-core", "go-api"} {
		if !slices.Contains(gate.Needs, part) {
			t.Errorf("go does not wait for %s", part)
		}
		if job := wf.Jobs[part]; job.If != "" || job.ContinueOnError != nil {
			t.Errorf("%s must always run and fail the build, got if=%q continue-on-error=%v", part, job.If, job.ContinueOnError)
		}
	}
	// A skipped required check counts as passing.
	if gate.If != "${{ always() }}" {
		t.Errorf("go job if = %q, want ${{ always() }}", gate.If)
	}
	if gate.ContinueOnError != nil {
		t.Error("go must not continue on error")
	}
	if len(gate.Steps) != 1 {
		t.Fatalf("go has %d steps, want the single result check", len(gate.Steps))
	}
	step := gate.Steps[0]
	if step.If != "" || step.COE != nil {
		t.Error("the result check must be unconditional and must not continue on error")
	}
	wantEnv := map[string]string{
		"GO_CORE_RESULT": "${{ needs.go-core.result }}",
		"GO_API_RESULT":  "${{ needs.go-api.result }}",
	}
	for k, v := range wantEnv {
		if step.Env[k] != v {
			t.Errorf("env %s = %q, want %q", k, step.Env[k], v)
		}
	}
	if runtime.GOOS == "windows" {
		t.Skip("the result check is a bash script")
	}
	results := []string{"success", "failure", "cancelled", "skipped", ""}
	for _, core := range results {
		for _, api := range results {
			// Actions runs steps with bash -e.
			cmd := exec.Command("bash", "-e", "-c", step.Run)
			cmd.Env = append(os.Environ(), "GO_CORE_RESULT="+core, "GO_API_RESULT="+api)
			passed := cmd.Run() == nil
			if want := core == "success" && api == "success"; passed != want {
				t.Errorf("go-core=%q go-api=%q: passed = %v, want %v", core, api, passed, want)
			}
		}
	}
}
