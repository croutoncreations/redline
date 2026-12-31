package harness_test

import (
	"strings"
	"testing"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/harness"
)

// `pi --print --mode json` exits 0 when its model request fails: only text mode
// turns a final "error" or "aborted" assistant message into a failing exit
// status. The record shapes are those Pi 1.12.0 writes.
func TestPiAdapterReportsFailedFinalMessageDespiteExitZero(t *testing.T) {
	const prompt = `{"type":"session","version":3,"id":"pi-session","cwd":"/tmp/work"}
{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"fix the flaky test"}]}}
`
	const rejected = `{"type":"message_end","message":{"role":"assistant","content":[],"stopReason":"error","errorMessage":"401: Incorrect API key provided: sk-secret"}}` + "\n"
	const answered = `{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"Fixed."}],"stopReason":"stop"}}` + "\n"
	const toolCall = `{"type":"message_end","message":{"role":"assistant","content":[],"stopReason":"toolUse"}}
{"type":"message_end","message":{"role":"toolResult","content":[{"type":"text","text":"{\"stopReason\":\"error\"}"}]}}
`

	for name, test := range map[string]struct {
		stdout string
		failed bool
	}{
		"request rejected":         {prompt + rejected, true},
		"request aborted":          {prompt + `{"type":"message_end","message":{"role":"assistant","content":[],"stopReason":"aborted"}}` + "\n", true},
		"error after earlier work": {prompt + toolCall + rejected, true},
		"answered":                 {prompt + toolCall + answered, false},
		"retry succeeded":          {prompt + rejected + answered, false},
	} {
		t.Run(name, func(t *testing.T) {
			request := claudeRequest(t, "run-pi")
			request.Profile = domain.ExecutionProfile{HarnessType: "pi"}
			runner := &scriptedRunner{stdout: test.stdout}
			result, err := (harness.Adapter{Runner: runner}).Run(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			if got := result.Failure != ""; got != test.failed {
				t.Fatalf("failure = %q, want failed = %v", result.Failure, test.failed)
			}
			// The provider's message can quote a key; it stays in the run log.
			if strings.Contains(result.Failure, "sk-secret") {
				t.Fatalf("failure repeats the provider message: %q", result.Failure)
			}
		})
	}
}
