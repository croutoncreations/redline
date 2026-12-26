package core

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// Follow-up calls hand the desktop's JSON back unchanged. The app decodes the
// same shapes the dashboard does, so reshaping here would only be a second
// place for the two to drift.

// ListFollowups returns {items, summary}. An empty state means the desktop's
// default, the open inbox (proposed and snoozed).
func (c *Client) ListFollowups(state string) (string, error) {
	path := "/v1/followups"
	if strings.TrimSpace(state) != "" {
		path += "?" + url.Values{"state": {state}}.Encode()
	}
	return c.followupCall(http.MethodGet, path, nil)
}

// FollowupSummary returns {open, unread, unread_high, snoozed, by_severity}.
// The badge is unread.
func (c *Client) FollowupSummary() (string, error) {
	return c.followupCall(http.MethodGet, "/v1/followups/summary", nil)
}

// MarkFollowupsRead clears the badge for every open follow-up, or for one
// run's, and returns the new summary.
func (c *Client) MarkFollowupsRead(all bool, runID string) (string, error) {
	switch {
	case all:
		return c.followupCall(http.MethodPost, "/v1/followups/read", map[string]any{"all": true})
	case strings.TrimSpace(runID) != "":
		return c.followupCall(http.MethodPost, "/v1/followups/read", map[string]any{"run": runID})
	}
	return "", errors.New("all or a run id is required")
}

// MarkFollowupRead clears one follow-up from the unread badge without
// acting on it.
func (c *Client) MarkFollowupRead(id string) (string, error) {
	if strings.TrimSpace(id) == "" {
		return "", errors.New("a follow-up id is required")
	}
	return c.followupCall(http.MethodPost, "/v1/followups/read", map[string]any{"ids": []string{id}})
}

// FollowupTargets returns the account picker for one follow-up.
func (c *Client) FollowupTargets(id string) (string, error) {
	return c.followupItemCall(http.MethodGet, id, "/targets", nil)
}

// QueueFollowup creates the follow-up's job. Empty profileID queues on the
// desktop's default; empty prompt uses the follow-up's current prompt.
// reviewed says the owner saw the prompt; the desktop refuses unreviewed
// queueing when "require review" is on.
func (c *Client) QueueFollowup(id, profileID, prompt, note string, now, reviewed bool) (string, error) {
	body := map[string]any{}
	if reviewed {
		body["reviewed"] = true
	}
	if profileID != "" {
		body["profile_id"] = profileID
	}
	if prompt != "" {
		body["prompt"] = prompt
	}
	if note != "" {
		body["note"] = note
	}
	if now {
		body["now"] = true
	}
	return c.followupItemCall(http.MethodPost, id, "/queue", body)
}

// DismissFollowup removes the follow-up from the inbox, with an optional reason.
func (c *Client) DismissFollowup(id, reason string) (string, error) {
	body := map[string]any{}
	if strings.TrimSpace(reason) != "" {
		body["reason"] = reason
	}
	return c.followupItemCall(http.MethodPost, id, "/dismiss", body)
}

// SnoozeFollowup hides the follow-up for a duration such as "1d" or "7d".
func (c *Client) SnoozeFollowup(id, duration string) (string, error) {
	if strings.TrimSpace(duration) == "" {
		return "", errors.New("snooze duration is required")
	}
	return c.followupItemCall(http.MethodPost, id, "/snooze", map[string]any{"for": duration})
}

// SaveFollowupPrompt stores an edited prompt as the follow-up's draft.
func (c *Client) SaveFollowupPrompt(id, prompt string) (string, error) {
	return c.followupItemCall(http.MethodPatch, id, "", map[string]any{"prompt": prompt})
}

// ResetFollowupPrompt drops the edited prompt in favour of the proposed one.
func (c *Client) ResetFollowupPrompt(id string) (string, error) {
	return c.followupItemCall(http.MethodPost, id, "/reset-prompt", nil)
}

// UndoFollowup un-queues a follow-up whose job has not started yet.
func (c *Client) UndoFollowup(id string) (string, error) {
	return c.followupItemCall(http.MethodPost, id, "/undo", nil)
}

// RestoreFollowup brings a dismissed or expired follow-up back to the inbox.
func (c *Client) RestoreFollowup(id string) (string, error) {
	return c.followupItemCall(http.MethodPost, id, "/restore", nil)
}

// FollowupSettings returns the desktop's follow-up settings, including
// require_review, which turns one-tap Queue into Review.
func (c *Client) FollowupSettings() (string, error) {
	return c.followupCall(http.MethodGet, "/v1/settings/followups", nil)
}

// FollowupErrorMessage is the desktop's own explanation of a refused
// follow-up call ("follow-up is queued"), for showing in a snackbar or a
// notification rather than "redline api: 409 ...".
func FollowupErrorMessage(err error) string {
	var api *apiError
	if errors.As(err, &api) {
		return api.Message
	}
	if err == nil {
		return ""
	}
	return err.Error()
}

func (c *Client) followupItemCall(method, id, suffix string, body any) (string, error) {
	if strings.TrimSpace(id) == "" {
		return "", errors.New("follow-up id is required")
	}
	return c.followupCall(method, "/v1/followups/"+url.PathEscape(id)+suffix, body)
}

func (c *Client) followupCall(method, path string, body any) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), defaultTimeout)
	defer cancel()
	var payload json.RawMessage
	if err := c.do(ctx, method, path, body, &payload); err != nil {
		return "", err
	}
	return string(payload), nil
}
