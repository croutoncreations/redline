package activity_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/croutoncreations/redline/internal/activity"
	"github.com/croutoncreations/redline/internal/domain"
)

// pi writes every message as a "message_end" record and says who wrote it in
// message.role, not in the record type. Only the assistant's words may
// summarize a run.
func TestBuildDoesNotSummarizePiRunWithWhatTheAgentWasGiven(t *testing.T) {
	const system = `{"type":"message_end","message":{"role":"system","content":"You are a coding assistant."}}`
	const prompt = `{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"Fix the flaky test."}]}}`
	const rejected = `{"type":"message_end","message":{"role":"assistant","content":[],"stopReason":"error","errorMessage":"401 invalid x-api-key"}}`
	const rejectedTurn = `{"type":"turn_end","message":{"role":"assistant","content":[],"stopReason":"error"},"toolResults":[]}`
	const said = `{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"Checking the config."},{"type":"toolCall","id":"t1","name":"read","arguments":{"path":".env"}}]}}`
	const toolResult = `{"type":"message_end","message":{"role":"toolResult","toolCallId":"t1","toolName":"read","content":[{"type":"text","text":"DATABASE_PASSWORD=hunter2"}]}}`

	for name, test := range map[string]struct {
		log  string
		want string
	}{
		"model request rejected":   {system + "\n" + prompt + "\n" + rejected + "\n" + rejectedTurn + "\n", "pi's model request failed"},
		"stopped after a tool":     {prompt + "\n" + said + "\n" + toolResult + "\n", "Checking the config."},
		"only a tool result":       {toolResult + "\n", "pi's model request failed"},
		"only the system message":  {system + "\n", "pi's model request failed"},
		"agent message after tool": {prompt + "\n" + toolResult + "\n" + said + "\n", "Checking the config."},
	} {
		t.Run(name, func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "run.stdout.jsonl")
			if err := os.WriteFile(output, []byte(test.log), 0o600); err != nil {
				t.Fatal(err)
			}
			got := activity.Build(activity.Input{State: domain.RunFailed, Error: "pi's model request failed", OutputFile: output})
			if got.Summary != test.want {
				t.Fatalf("summary = %q, want %q", got.Summary, test.want)
			}
		})
	}
}
