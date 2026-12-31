package activity_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/croutoncreations/redline/internal/activity"
	"github.com/croutoncreations/redline/internal/domain"
)

// "user" records in a harness log are what the agent was given (tool output,
// the echoed prompt), not what it said. A run that stops before its final
// result must not be summarized with them.
func TestBuildDoesNotSummarizeRunWithUserRecords(t *testing.T) {
	const toolResult = `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"DATABASE_PASSWORD=hunter2"}]}}`
	const blockResult = `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"text","text":"DATABASE_PASSWORD=hunter2"}]}]}}`
	const prompt = `{"type":"user","message":{"role":"user","content":[{"type":"text","text":"Fix the parser."}]}}`
	const said = `{"type":"assistant","message":{"content":[{"type":"text","text":"Checking the config."}]}}`

	for name, test := range map[string]struct {
		log  string
		want string
	}{
		"claude tool result after agent message": {said + "\n" + toolResult + "\n", "Checking the config."},
		"claude tool result with content blocks": {said + "\n" + blockResult + "\n", "Checking the config."},
		"claude max turns result has no text": {said + "\n" + toolResult + "\n" +
			`{"type":"result","subtype":"error_max_turns","is_error":true}` + "\n", "Checking the config."},
		"only a tool result":      {toolResult + "\n", "agent timed out"},
		"only the echoed prompt":  {prompt + "\n", "agent timed out"},
		"agent message after all": {prompt + "\n" + toolResult + "\n" + said + "\n", "Checking the config."},
	} {
		t.Run(name, func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "run.stdout.jsonl")
			if err := os.WriteFile(output, []byte(test.log), 0o600); err != nil {
				t.Fatal(err)
			}
			got := activity.Build(activity.Input{State: domain.RunFailed, Error: "agent timed out", OutputFile: output})
			if got.Summary != test.want {
				t.Fatalf("summary = %q, want %q", got.Summary, test.want)
			}
		})
	}
}
