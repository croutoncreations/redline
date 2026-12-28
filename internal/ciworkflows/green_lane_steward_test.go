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
			ID   string            `yaml:"id"`
			If   string            `yaml:"if"`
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
	if len(job.Permissions) != 4 || job.Permissions["contents"] != "read" || job.Permissions["pull-requests"] != "read" || job.Permissions["checks"] != "read" || job.Permissions["actions"] != "read" {
		t.Fatalf("unexpected permissions: %v", job.Permissions)
	}
	checkout, runner, appToken := false, false, false
	for _, step := range job.Steps {
		if strings.Contains(step.Uses, "create-github-app-token") {
			appToken = true
			if step.Uses != "actions/create-github-app-token@f418cff399f7aef4c2f0ad47e25ca7a6abbdd6fc" ||
				step.ID != "update-token" ||
				step.With["permission-contents"] != "write" ||
				step.With["permission-pull-requests"] != "write" ||
				step.With["permission-merge-queues"] != "" {
				t.Fatalf("unexpected App token step (steward must not request merge-queues permission): %+v", step)
			}
		}
		if step.Uses == "actions/checkout@v5" {
			checkout = true
			if step.With["ref"] != "${{ github.sha }}" || step.With["persist-credentials"] != "false" {
				t.Fatal("must checkout trusted immutable event SHA without stored credentials")
			}
		}
		if step.Uses == "actions/github-script@v7" {
			runner = true
			if !strings.Contains(step.With["script"], "require('./.github/green-lane/steward.cjs')({github, updateClient, context, core})") {
				t.Fatal("unexpected steward entry point")
			}
		}
	}
	if !checkout || !runner || !appToken {
		t.Fatal("missing trusted checkout, app token, or steward runner")
	}
}
