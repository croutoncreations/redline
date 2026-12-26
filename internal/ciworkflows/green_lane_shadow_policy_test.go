package ciworkflows

import "testing"

// Shadow and reconcile reports are what the PR bot and cloud pilot read. They
// must evaluate with the live worker's policy (authenticated automated review,
// and merge-queue rules such as Main Drift and green-lane-queue when queue
// mode is on), or their would_merge can hide a blocker the live worker sees.
func TestGreenLaneShadowMatchesLivePolicy(t *testing.T) {
	for _, c := range []struct{ file, job string }{
		{"green-lane-shadow.yml", "evaluate"},
		{"green-lane-reconcile.yml", "evaluate"},
	} {
		t.Run(c.file, func(t *testing.T) {
			wf := load(t, c.file)
			var job struct {
				Steps []struct {
					Run  string            `yaml:"run"`
					With map[string]string `yaml:"with"`
					Env  map[string]string `yaml:"env"`
				} `yaml:"steps"`
			}
			node := wf.Jobs[c.job]
			if err := node.Decode(&job); err != nil {
				t.Fatal(err)
			}
			found := false
			for _, step := range job.Steps {
				if _, ok := step.Env["EXPECTED_BASE_SHA"]; !ok && step.Env["RECONCILE_PR_NUMBERS"] == "" {
					continue
				}
				found = true
				if step.Env["REQUIRE_AUTOMATED_REVIEW"] != "true" {
					t.Errorf("REQUIRE_AUTOMATED_REVIEW = %q, want true", step.Env["REQUIRE_AUTOMATED_REVIEW"])
				}
				if step.Env["MERGE_QUEUE"] != "${{ vars.GREEN_LANE_MERGE_QUEUE }}" {
					t.Errorf("MERGE_QUEUE = %q, want the GREEN_LANE_MERGE_QUEUE variable", step.Env["MERGE_QUEUE"])
				}
			}
			if !found {
				t.Fatal("evaluator step not found")
			}
		})
	}
}
