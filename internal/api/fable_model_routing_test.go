package api_test

import (
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/domain"
)

// A newer or dated Fable model ID draws on the Fable weekly pool like
// claude-fable-5 does, so an exhausted pool must hold it even while the shared
// allowance has room.
func TestExhaustedFablePoolHoldsEveryFableModelID(t *testing.T) {
	t.Parallel()
	for _, model := range []string{
		"claude-fable-5", "claude-fable-5-2", "claude-fable-5-20260701",
		"claude-fable-5-2[1m]", "anthropic-cli/claude-fable-5-2",
	} {
		t.Run(model, func(t *testing.T) {
			t.Parallel()
			server, db := newAPIServer(t, claudeAllowancePayload(0, .90, 48*time.Hour))
			createClaudeCandidate(t, db, "fable-profile", model, "", "fable-task", 50)

			result := postJSON[struct {
				Result       decision.Result `json:"result"`
				SelectedTask *domain.Task    `json:"selected_task,omitempty"`
			}](t, server.URL+"/v1/scheduler/evaluate", map[string]any{"provider_account_id": "claude-main"})
			if result.SelectedTask != nil {
				t.Fatalf("selected %q with the Fable pool exhausted: %#v", result.SelectedTask.ID, result.Result)
			}
		})
	}
}
