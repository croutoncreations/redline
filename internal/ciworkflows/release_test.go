package ciworkflows

import (
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestReleasePublishWaitsForGates pins the release gate: the job that
// publishes (and is the only one allowed to write) must require CI, formula lint,
// and a successful tap write check.
func TestReleasePublishWaitsForGates(t *testing.T) {
	wf := load(t, "release.yml")
	type job struct {
		Needs       []string
		Permissions map[string]string
	}
	jobs := map[string]job{}
	for id, node := range wf.Jobs {
		var raw struct {
			Needs       yaml.Node         `yaml:"needs"`
			Permissions map[string]string `yaml:"permissions"`
		}
		if err := node.Decode(&raw); err != nil {
			t.Fatalf("release.yml job %s: %v", id, err)
		}
		// needs: is either a single job ID or a list of them.
		jobs[id] = job{Needs: triggerNames(raw.Needs), Permissions: raw.Permissions}
	}
	for _, id := range []string{"ci-gate", "homebrew-check", "homebrew-preflight", "goreleaser"} {
		if _, ok := jobs[id]; !ok {
			t.Fatalf("release.yml has no %q job; jobs = %v", id, jobIDs(wf))
		}
	}
	for _, gate := range []string{"ci-gate", "homebrew-check", "homebrew-preflight"} {
		if !slices.Contains(jobs["goreleaser"].Needs, gate) {
			t.Errorf("goreleaser needs = %v, missing %q", jobs["goreleaser"].Needs, gate)
		}
	}
	for id, j := range jobs {
		if j.Permissions["contents"] == "write" && id != "goreleaser" {
			t.Errorf("job %s has contents: write; only goreleaser should", id)
		}
	}
}

// Execute the event selector extracted from the real workflow. PR-event CI
// must never satisfy the release gate, while explicit main CI dispatch must.
func TestReleaseCIGateAcceptsOnlyMainPushOrDispatch(t *testing.T) {
	wf := load(t, "release.yml")
	var job struct {
		Steps []struct {
			Run string `yaml:"run"`
		} `yaml:"steps"`
	}
	node := wf.Jobs["ci-gate"]
	if err := node.Decode(&job); err != nil {
		t.Fatal(err)
	}
	var script string
	for _, step := range job.Steps {
		if strings.Contains(step.Run, "gh run list") {
			script = step.Run
		}
	}
	if !strings.Contains(script, `--commit "${GITHUB_SHA}" --branch main`) {
		t.Fatal("release gate lost exact commit/main filter")
	}
	match := regexp.MustCompile(`latest="\$\(jq -c '([^']+)'`).FindStringSubmatch(script)
	if len(match) != 2 {
		t.Fatal("release selector not found")
	}
	for _, tc := range []struct{ input, want string }{
		{`[{"databaseId":1,"event":"push"},{"databaseId":2,"event":"pull_request"}]`, `{"databaseId":1,"event":"push"}`},
		{`[{"databaseId":1,"event":"push"},{"databaseId":2,"event":"workflow_dispatch"}]`, `{"databaseId":2,"event":"workflow_dispatch"}`},
		{`[{"databaseId":3,"event":"pull_request_target"}]`, ""},
	} {
		cmd := exec.Command("jq", "-c", match[1])
		cmd.Stdin = strings.NewReader(tc.input)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("jq: %v: %s", err, out)
		}
		if strings.TrimSpace(string(out)) != tc.want {
			t.Fatalf("got %s want %s", out, tc.want)
		}
	}
}

// Exercise the actual shell step without contacting GitHub or loading credentials.
func TestReleaseTapPreflight(t *testing.T) {
	wf := load(t, "release.yml")
	var job struct {
		Needs        string
		AllowFailure bool `yaml:"continue-on-error"`
		Steps        []struct {
			Env          map[string]string
			Run          string
			AllowFailure bool `yaml:"continue-on-error"`
		}
	}
	node := wf.Jobs["homebrew-preflight"]
	if err := node.Decode(&job); err != nil {
		t.Fatal(err)
	}
	if job.Needs != "ci-gate" || job.AllowFailure || len(job.Steps) != 1 || job.Steps[0].AllowFailure {
		t.Fatal("tap preflight must run after CI and block publishing on failure")
	}
	step := job.Steps[0]
	if step.Env["GH_TOKEN"] != "${{ secrets.HOMEBREW_TAP_TOKEN }}" {
		t.Fatal("preflight must use the release tap secret")
	}
	const mock = `
gh() {
  case "$*" in
    'api repos/croutoncreations/homebrew-tap/contents/Formula/redline.rb?ref=main')
      [[ $scenario != expired ]] || return 1
      echo '{"sha":"abc","content":"Zm9v\n"}'
      ;;
    'api --method POST repos/croutoncreations/homebrew-tap/git/blobs --input - --jq .sha')
      jq -e '.encoding == "base64" and .content == "Zm9v"' >/dev/null || return 1
      [[ $scenario != denied ]] || return 1
      if [[ $scenario == mismatch ]]; then echo other; else echo abc; fi
      ;;
    *) return 1 ;;
  esac
}
`
	for _, scenario := range []string{"missing", "expired", "denied", "mismatch", "valid"} {
		t.Run(scenario, func(t *testing.T) {
			token := "test-only-marker"
			if scenario == "missing" {
				token = ""
			}
			cmd := exec.Command("bash", "-c", mock+step.Run)
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GH_TOKEN=" + token, "scenario=" + scenario}
			out, err := cmd.CombinedOutput()
			if (err == nil) != (scenario == "valid") || strings.Contains(string(out), "test-only-marker") {
				t.Fatalf("unexpected preflight result: %v, %s", err, out)
			}
		})
	}
}
