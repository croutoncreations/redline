package ciworkflows

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestGreenLaneSignal(t *testing.T) {
	signal := load(t, "green-lane-pr.yml")
	shadow := load(t, "green-lane-shadow.yml")
	if !slices.Equal(triggerNames(signal.On), []string{"pull_request"}) || slices.Contains(triggerNames(shadow.On), "pull_request_target") {
		t.Fatal("PR events must use the permissionless signal")
	}
	var job struct {
		Steps []struct{ With map[string]string }
	}
	n := shadow.Jobs["evaluate"]
	if err := n.Decode(&job); err != nil {
		t.Fatal(err)
	}
	script := job.Steps[0].With["script"]
	if script == "" {
		t.Fatal("expected trusted lookup before checkout")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	test := `
const assert=require('node:assert/strict');
async function check(state, sha, want) {
  const run={name:'Green Lane PR 23',path:'.github/workflows/green-lane-pr.yml',event:'pull_request',display_title:'Green Lane PR 23',head_sha:sha};
  const context={payload:{workflow_run:run},repo:{}};
  const results=[];
  const core={setOutput:(k,v)=>results.push([k,v])};
  const github={rest:{pulls:{get:async ({pull_number})=>{
    assert.equal(pull_number,23);
    return {data:{number:23,state,head:{sha:'current'},base:{sha:'base'}}};
  }},checks:{create:async check=>results.push([check.conclusion,check.head_sha])}}};
  await (async()=>{` + script + `})();
  assert.deepEqual(results,want);
}
(async()=>{
  await check('open','current',[['number',23],['head','current'],['base','base']]);
  await check('closed','current',[['neutral','current']]);
  await check('open','stale',[]);
  await check('closed','stale',[]);
})().catch(e=>{console.error(e);process.exitCode=1});
`
	if out, err := exec.Command(node, "-e", test).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestTapExpiration(t *testing.T) {
	wf := load(t, "homebrew-drift.yml")
	var job struct {
		Steps []struct {
			Run string
			Env map[string]string
		}
	}
	n := wf.Jobs["token-expiration"]
	if err := n.Decode(&job); err != nil {
		t.Fatal(err)
	}
	if len(job.Steps) != 2 || job.Steps[0].Env["GH_TOKEN"] != "${{ secrets.HOMEBREW_TAP_TOKEN }}" || job.Steps[1].Env["GH_TOKEN"] != "${{ github.token }}" {
		t.Fatal("separate token inspection from issue creation")
	}
	const mock = `
gh() {
  [[ "$scenario" != revoked ]] || return 1
  [[ "$scenario" != absent ]] || return 0
  printf 'GitHub-Authentication-Token-Expiration: 2027-12-21 08:00:00 UTC\r\n'
}
date() {
  if [[ "$2" == "-d" ]]; then
    [[ "$3" == '2027-12-21 08:00:00 UTC' ]] || return 1
    echo "$((scenario*86400))"
  else
    echo 0
  fi
}
`
	for _, scenario := range []string{"revoked", "absent", "29", "30", "31"} {
		t.Run(scenario, func(t *testing.T) {
			cmd := exec.Command("bash", "-c", mock+job.Steps[0].Run)
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "scenario=" + scenario, "GH_TOKEN=test-only-marker"}
			out, err := cmd.CombinedOutput()
			if (err == nil) != (scenario == "31") || strings.Contains(string(out), "test-only-marker") {
				t.Fatalf("%v: %s", err, out)
			}
		})
	}
}

func TestMissedCloseSignal(t *testing.T) {
	wf := load(t, "green-lane-reconcile.yml")
	var job struct {
		Steps []struct{ With map[string]string }
	}
	n := wf.Jobs["invalidate-closed"]
	if err := n.Decode(&job); err != nil {
		t.Fatal(err)
	}
	if len(job.Steps) != 1 {
		t.Fatal("expected one trusted close step")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	test := `
const assert = require('node:assert/strict');
const context = {repo:{}};
const now = new Date().toISOString();
const data = [1,2,3,4,5].map(number=>({number, head:{sha:String(number)}, updated_at:now, closed_at:now}));
const created = [];
const github = {paginate:{iterator:()=>[{data}]},rest:{
  pulls:{get:async ({pull_number:n})=>({data:{state:n===2?'open':'closed',head:{sha:String(n)}}})},
  checks:{
    listForRef: async ({ref})=>({data:{check_runs:[{app:{slug:'github-actions'},output:{
      title:ref==='3'?'Green Lane Shadow: closed':'Green Lane Shadow: would_merge',
      text:ref==='5'?'Full evaluation saved':JSON.stringify({pr_number:ref==='4'?1:Number(ref)}),
      summary:'PR #'+ref+' · head sha'
    }}]}}),
    create: async check=>created.push([check.head_sha,check.conclusion])
  }
}};
(async()=>{` + job.Steps[0].With["script"] + `})().then(()=>{
  assert.deepEqual(created,[['1','neutral'],['5','neutral']]);
}).catch(e=>{console.error(e);process.exitCode=1});
`
	if out, err := exec.Command(node, "-e", test).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}
