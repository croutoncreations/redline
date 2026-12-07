package mcpserver

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type followupsListInput struct {
	State string `json:"state,omitempty" jsonschema:"open (default), proposed, snoozed, queued, dismissed or expired"`
	RunID string `json:"run_id,omitempty" jsonschema:"only follow-ups proposed by this run"`
	Limit int    `json:"limit,omitempty" jsonschema:"maximum number of items to return; defaults to 20 and is capped at 100"`
}

type followupQueueInput struct {
	ID        string `json:"id" jsonschema:"follow-up ID, such as fu_..."`
	ProfileID string `json:"profile_id,omitempty" jsonschema:"execution profile to run on; omitted uses the owner's default account choice"`
	Note      string `json:"note,omitempty" jsonschema:"optional note appended to the follow-up's agent prompt"`
}

func registerFollowupTools(result *mcp.Server, s *server) {
	mcp.AddTool(result, readTool("redline_followups_list", "List follow-ups",
		"List follow-ups that finished runs proposed, most important first: each has a finding for the owner and an agent prompt."), s.followupsList)
	mcp.AddTool(result, mutationTool("redline_followup_queue", "Queue follow-up",
		"Queue one follow-up as a one-off task on the owner's default account or a chosen profile. Nothing else runs.", false, false, false), s.followupQueue)
}

func (s *server) followupsList(ctx context.Context, _ *mcp.CallToolRequest, input followupsListInput) (*mcp.CallToolResult, Output, error) {
	state := input.State
	if state == "" {
		state = "open"
	}
	query := url.Values{"state": {state}}
	if input.RunID != "" {
		query.Set("run", input.RunID)
	}
	var list struct {
		Items   []domain.Followup `json:"items"`
		Summary struct {
			Open       int `json:"open"`
			Unread     int `json:"unread"`
			UnreadHigh int `json:"unread_high"`
		} `json:"summary"`
	}
	if err := s.client.Do(ctx, http.MethodGet, "/v1/followups?"+query.Encode(), nil, &list); err != nil {
		return nil, Output{}, err
	}
	limit := boundedLimit(input.Limit)
	truncated := len(list.Items) > limit
	if truncated {
		list.Items = list.Items[:limit]
	}
	for i := range list.Items {
		list.Items[i].Prompt, _ = truncateString(list.Items[i].Prompt, maxPromptBytes)
		list.Items[i].ProposedPrompt, _ = truncateString(list.Items[i].ProposedPrompt, maxPromptBytes)
	}
	return nil, Output{
		Summary: fmt.Sprintf("%d open follow-ups, %d unread (%d important).", list.Summary.Open, list.Summary.Unread, list.Summary.UnreadHigh),
		Count:   len(list.Items), Truncated: truncated,
		Data: map[string]any{"items": list.Items, "summary": list.Summary},
	}, nil
}

func (s *server) followupQueue(ctx context.Context, _ *mcp.CallToolRequest, input followupQueueInput) (*mcp.CallToolResult, Output, error) {
	if input.ID == "" {
		return nil, Output{}, fmt.Errorf("id is required")
	}
	var result struct {
		Followup domain.Followup `json:"followup"`
		Task     domain.Task     `json:"task"`
	}
	body := map[string]any{"profile_id": input.ProfileID, "note": input.Note}
	if err := s.client.Do(ctx, http.MethodPost, "/v1/followups/"+url.PathEscape(input.ID)+"/queue", body, &result); err != nil {
		return nil, Output{}, err
	}
	return nil, Output{Summary: fmt.Sprintf("Queued follow-up %s as task %s on %s.", input.ID, result.Task.ID, result.Task.ExecutionProfileID),
		Data: map[string]any{"followup_id": input.ID, "task_id": result.Task.ID, "profile_id": result.Task.ExecutionProfileID}}, nil
}
