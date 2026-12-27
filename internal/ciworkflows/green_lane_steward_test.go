package ciworkflows

import (
	"strings"
	"testing"
)

func TestGreenLaneStewardTrustBoundary(t *testing.T) {
	wf := load(t, "green-lane-steward.yml")
	var triggers map[string]any
	if err := wf.On.Decode(&triggers); err != nil {
		t.Fatal(err)
	}
	if len(triggers) != 3 {
		t.Fatalf("steward workflow must only support schedule, dispatch and CI completion: %v", triggers)
	}
	for _, name := range []string{"schedule", "workflow_dispatch", "workflow_run"} {
		if _, ok := triggers[name]; !ok {
			t.Fatalf("missing trigger %s", name)
		}
	}
	if wf.Concurrency == nil || wf.Concurrency.Group != "green-lane-steward" || wf.Concurrency.CancelInProgress != "false" {
		t.Fatalf("steward must be serialized without cancellation: %+v", wf.Concurrency)
	}
	if len(wf.Jobs) != 1 {
		t.Fatal("one steward job only")
	}
	var job struct {
		If          string            `yaml:"if"`
		Permissions map[string]string `yaml:"permissions"`
		Steps       []struct {
			Uses string            `yaml:"uses"`
			With map[string]string `yaml:"with"`
		} `yaml:"steps"`
	}
	node := wf.Jobs["steward"]
	if err := node.Decode(&job); err != nil {
		t.Fatal(err)
	}
	for _, guard := range []string{
		"github.repository == 'croutoncreations/redline'",
		"github.ref == 'refs/heads/main'",
		"vars.GREEN_LANE_STEWARD_ENABLED == 'true'",
		"github.event.workflow_run.head_branch == 'main'",
		"github.event.workflow_run.conclusion == 'success'",
	} {
		if !strings.Contains(job.If, guard) {
			t.Fatalf("missing guard %s", guard)
		}
	}
	if len(job.Permissions) != 4 || job.Permissions["contents"] != "write" || job.Permissions["pull-requests"] != "write" || job.Permissions["checks"] != "read" || job.Permissions["actions"] != "read" {
		t.Fatalf("unexpected permissions: %v", job.Permissions)
	}
	checkout, runner := false, false
	for _, step := range job.Steps {
		if step.Uses == "actions/checkout@v5" {
			checkout = true
			if step.With["ref"] != "${{ github.sha }}" || step.With["persist-credentials"] != "false" {
				t.Fatal("must checkout trusted immutable event SHA without stored credentials")
			}
		}
		if step.Uses == "actions/github-script@v7" {
			runner = true
			if !strings.Contains(step.With["script"], "require('./.github/green-lane/steward.cjs')") {
				t.Fatal("unexpected steward entry point")
			}
		}
	}
	if !checkout || !runner {
		t.Fatal("missing trusted checkout or steward runner")
	}
}
