package api_test

import (
	"strings"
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

			result := postJSON[schedulerResponseForFable](t, server.URL+"/v1/scheduler/evaluate", map[string]any{"provider_account_id": "claude-main"})
			if result.SelectedTask != nil || result.Result.TaskSelectionReason != "no queued tasks are eligible" {
				t.Fatalf("selection with an exhausted Fable pool: %+v", result)
			}
			rejected := result.Result.CandidateRejections
			if len(rejected) != 1 || rejected[0].TaskID != "fable-task" ||
				!strings.Contains(rejected[0].Reason, "model:fable:weekly allowance is exhausted") {
				t.Fatalf("expected a Fable pool rejection, got %+v", rejected)
			}
		})
	}
}

// Provider capacity can allow a run even when no queued task is eligible.
// A blocked Fable task must not prevent an eligible Opus task from running.
func TestFableFamilyRejectionStillAllowsOtherModels(t *testing.T) {
	t.Parallel()
	server, db := newAPIServer(t, claudeAllowancePayload(0, 1, 23*time.Hour))
	createClaudeCandidate(t, db, "fable-profile", "claude-fable-5-2", "", "fable-task", 100)
	evaluate := func() schedulerResponseForFable {
		return postJSON[schedulerResponseForFable](t, server.URL+"/v1/scheduler/evaluate", map[string]any{"provider_account_id": "claude-main"})
	}
	held := evaluate()
	if held.Result.Decision != decision.Admit || held.SelectedTask != nil || len(held.Result.CandidateRejections) != 1 {
		t.Fatalf("expected provider capacity but no eligible job, got %+v", held)
	}
	createClaudeCandidate(t, db, "opus-profile", "opus", "", "opus-task", 50)
	next := evaluate()
	if next.SelectedTask == nil || next.SelectedTask.ID != "opus-task" || len(next.Result.CandidateRejections) != 1 || next.Result.CandidateRejections[0].TaskID != "fable-task" {
		t.Fatalf("expected Opus after rejecting Fable, got %+v", next)
	}
}

type schedulerResponseForFable struct {
	Result       decision.Result `json:"result"`
	SelectedTask *domain.Task    `json:"selected_task,omitempty"`
}
