package grokbot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
)

// RunRequest is everything needed to dispatch one Redline run to Grok Bot.
type RunRequest struct {
	RunID             string
	Prompt            string
	Connection        domain.RuntimeConnection
	Context           domain.AgentContext
	TaskContext       map[string]any
	OnExternalStarted func(domain.ExternalRun) error
}

// RunResult is the terminal outcome after callback or timeout.
type RunResult struct {
	RunUUID  string
	Status   string
	Summary  string
	TimedOut bool
}

// Client posts the Growth Bot webhook and waits for a Registry callback
// (and optionally polls callback_store.status_url).
type Client struct {
	HTTP    *http.Client
	Waiters *Registry
	Now     func() time.Time
	// LoadToken overrides credential loading in tests.
	LoadToken func(domain.RuntimeConnection) (string, error)
}

func (c Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{CheckRedirect: refuseInsecureRedirect}
}

func refuseInsecureRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	return validateTransportURL(req.URL.String(), "redirect URL")
}

func (c Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now().UTC()
}

func (c Client) loadToken(connection domain.RuntimeConnection) (string, error) {
	if c.LoadToken != nil {
		return c.LoadToken(connection)
	}
	return LoadBearerToken(connection)
}

// Run dispatches the webhook, registers a callback waiter, then blocks until
// Growth Bot posts back, an optional status URL reports done, the timeout
// elapses, or ctx is cancelled.
func (c Client) Run(ctx context.Context, request RunRequest) (RunResult, error) {
	if c.Waiters == nil {
		return RunResult{}, fmt.Errorf("grok-bot callback registry is required")
	}
	if strings.TrimSpace(request.RunID) == "" {
		return RunResult{}, fmt.Errorf("run id is required")
	}
	if strings.TrimSpace(request.Prompt) == "" {
		return RunResult{}, fmt.Errorf("task prompt is required")
	}
	webhookURL := strings.TrimSpace(request.Connection.URL)
	if webhookURL == "" {
		return RunResult{}, fmt.Errorf("grok-bot runtime connection requires a webhook URL")
	}
	if err := ValidateWebhookURL(webhookURL); err != nil {
		return RunResult{}, err
	}
	token, err := c.loadToken(request.Connection)
	if err != nil {
		return RunResult{}, err
	}

	callbackToken, results, err := c.Waiters.Register(request.RunID)
	if err != nil {
		return RunResult{}, err
	}
	defer c.Waiters.Cancel(request.RunID)

	storeConfig, opaqueStore, err := ParseCallbackStore(json.RawMessage(request.Connection.CallbackStore))
	if err != nil {
		return RunResult{}, fmt.Errorf("decode callback_store: %w", err)
	}

	dispatch := DispatchRequest{
		JobID:   request.RunID,
		Task:    request.Prompt,
		Context: request.TaskContext,
	}
	if dispatch.Context == nil {
		dispatch.Context = map[string]any{}
	}
	if request.Context.Project != "" {
		dispatch.Context["agent_context_project"] = request.Context.Project
	}
	if request.Context.Profile != "" {
		dispatch.Context["agent_context_profile"] = request.Context.Profile
	}
	if opaqueStore != nil {
		dispatch.CallbackStore = opaqueStore
	} else {
		dispatch.CallbackStore = map[string]any{}
	}

	base := strings.TrimRight(strings.TrimSpace(request.Connection.CallbackBaseURL), "/")
	if base != "" {
		if err := ValidateCallbackOrigin(base); err != nil {
			return RunResult{}, err
		}
		dispatch.CallbackURL = base + "/v1/external/grok-bot/callback"
		dispatch.CallbackToken = callbackToken
	}

	timeout := timeoutFor(request.Connection)
	deadline := c.now().Add(timeout)
	waitCtx, cancelWait := context.WithDeadline(ctx, deadline)
	defer cancelWait()

	runUUID, err := c.dispatch(waitCtx, webhookURL, token, dispatch)
	if err != nil {
		if waitCtx.Err() != nil && ctx.Err() == nil {
			// Growth Bot can finish the callback while the webhook ack is still stalled.
			if result, acceptedErr, ok := acceptedCallback("", results, token, callbackToken); ok {
				return result, acceptedErr
			}
			return RunResult{TimedOut: true, Status: StatusFailed,
				Summary: fmt.Sprintf("no grok-bot callback within %s", timeout)}, fmt.Errorf("grok-bot callback timed out after %s", timeout)
		}
		return RunResult{}, err
	}
	if request.OnExternalStarted != nil {
		if err := request.OnExternalStarted(domain.ExternalRun{
			RuntimeConnectionID: request.Connection.ID,
			RunID:               request.RunID,
			SessionID:           runUUID,
		}); err != nil {
			return RunResult{}, fmt.Errorf("record external grok-bot run: %w", err)
		}
	}

	pollEvery := time.Duration(storeConfig.PollIntervalSeconds) * time.Second
	if pollEvery <= 0 {
		pollEvery = 5 * time.Second
	}
	var pollTicker *time.Ticker
	var pollC <-chan time.Time
	statusURL := strings.TrimSpace(storeConfig.StatusURL)
	if storeConfig.Kind == "http" && statusURL != "" {
		if err := ValidateStatusURL(statusURL); err != nil {
			return RunResult{}, err
		}
		pollTicker = time.NewTicker(pollEvery)
		defer pollTicker.Stop()
		pollC = pollTicker.C
	}

	for {
		select {
		case <-ctx.Done():
			return RunResult{RunUUID: runUUID}, fmt.Errorf("grok-bot wait cancelled: %w", ctx.Err())
		case <-waitCtx.Done():
			if ctx.Err() != nil {
				return RunResult{RunUUID: runUUID}, fmt.Errorf("grok-bot wait cancelled: %w", ctx.Err())
			}
			// A callback accepted just before the deadline must win over timeout.
			if result, acceptedErr, ok := acceptedCallback(runUUID, results, token, callbackToken); ok {
				return result, acceptedErr
			}
			return RunResult{RunUUID: runUUID, TimedOut: true, Status: StatusFailed,
				Summary: fmt.Sprintf("no grok-bot callback within %s", timeout)}, fmt.Errorf("grok-bot callback timed out after %s", timeout)
		case payload, ok := <-results:
			if !ok {
				return RunResult{RunUUID: runUUID, TimedOut: true, Status: StatusFailed,
					Summary: "grok-bot waiter closed without a callback"}, fmt.Errorf("grok-bot callback waiter closed")
			}
			return resultFromPayload(runUUID, payload, token, callbackToken)
		case <-pollC:
			// Bound each poll so a stalled status URL cannot block the wait
			// loop past the overall deadline or behind an arriving callback.
			pollBudget := pollEvery
			if remaining := time.Until(deadline); remaining > 0 && remaining < pollBudget {
				pollBudget = remaining
			}
			if pollBudget > 30*time.Second {
				pollBudget = 30 * time.Second
			}
			pollCtx, pollCancel := context.WithTimeout(waitCtx, pollBudget)
			payload, ready, pollErr := c.pollStatus(pollCtx, statusURL, request.RunID)
			pollCancel()
			if pollErr != nil {
				// Transient poll errors are ignored until timeout.
				continue
			}
			if ready {
				// The registry is the only authority for the terminal result.
				// A callback that already completed the waiter must not be
				// replaced by a later poll response.
				if err := c.Waiters.Complete(request.RunID, callbackToken, payload); err != nil {
					select {
					case accepted, ok := <-results:
						if ok {
							return resultFromPayload(runUUID, accepted, token, callbackToken)
						}
					default:
					}
					continue
				}
				accepted, ok := <-results
				if !ok {
					return RunResult{RunUUID: runUUID, TimedOut: true, Status: StatusFailed,
						Summary: "grok-bot waiter closed without a callback"}, fmt.Errorf("grok-bot callback waiter closed")
				}
				return resultFromPayload(runUUID, accepted, token, callbackToken)
			}
		}
	}
}

func acceptedCallback(runUUID string, results <-chan CallbackPayload, secrets ...string) (RunResult, error, bool) {
	select {
	case payload, ok := <-results:
		if !ok {
			return RunResult{}, nil, false
		}
		result, err := resultFromPayload(runUUID, payload, secrets...)
		return result, err, true
	default:
		return RunResult{}, nil, false
	}
}

func resultFromPayload(runUUID string, payload CallbackPayload, secrets ...string) (RunResult, error) {
	payload.Summary = redactSecrets(payload.Summary, secrets...)
	result := RunResult{RunUUID: runUUID, Status: payload.Status, Summary: payload.Summary}
	switch payload.Status {
	case StatusCompleted:
		return result, nil
	case StatusFailed:
		return result, fmt.Errorf("grok-bot run failed: %s", summaryOr(payload.Summary, "failed"))
	case StatusBlocked:
		return result, fmt.Errorf("grok-bot run blocked: %s", summaryOr(payload.Summary, "blocked"))
	default:
		return result, fmt.Errorf("grok-bot callback status %q is unsupported", payload.Status)
	}
}

func summaryOr(summary, fallback string) string {
	if strings.TrimSpace(summary) == "" {
		return fallback
	}
	return summary
}

func timeoutFor(connection domain.RuntimeConnection) time.Duration {
	if connection.TimeoutSeconds > 0 {
		return time.Duration(connection.TimeoutSeconds) * time.Second
	}
	return DefaultTimeout
}

func (c Client) dispatch(ctx context.Context, webhookURL, bearer string, body DispatchRequest) (string, error) {
	encoded, err := json.Marshal(body)
	if err != nil {
		return "", fmt.Errorf("encode grok-bot dispatch: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL, bytes.NewReader(encoded))
	if err != nil {
		return "", fmt.Errorf("build grok-bot dispatch request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+bearer)
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("dispatch grok-bot webhook: %w", redactErr(err, bearer, body.CallbackToken))
	}
	defer resp.Body.Close()
	limited := io.LimitReader(resp.Body, 64*1024)
	data, err := io.ReadAll(limited)
	if err != nil {
		return "", fmt.Errorf("read grok-bot dispatch response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		safeBody := truncate(redactSecrets(string(data), bearer, body.CallbackToken), 512)
		return "", fmt.Errorf("grok-bot webhook returned HTTP %d: %s", resp.StatusCode, safeBody)
	}
	var ack DispatchResponse
	if err := json.Unmarshal(data, &ack); err != nil {
		return "", fmt.Errorf("decode grok-bot dispatch response: %w", err)
	}
	if !ack.Success || strings.TrimSpace(ack.RunUUID) == "" {
		return "", fmt.Errorf("grok-bot webhook did not return success with runUuid")
	}
	return ack.RunUUID, nil
}

func (c Client) pollStatus(ctx context.Context, statusURL, jobID string) (CallbackPayload, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, statusURL, nil)
	if err != nil {
		return CallbackPayload{}, false, err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return CallbackPayload{}, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return CallbackPayload{}, false, nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return CallbackPayload{}, false, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return CallbackPayload{}, false, fmt.Errorf("status poll HTTP %d", resp.StatusCode)
	}
	var payload CallbackPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return CallbackPayload{}, false, err
	}
	if payload.JobID != jobID {
		if payload.JobID != "" {
			return CallbackPayload{}, false, fmt.Errorf("status poll job_id mismatch")
		}
		return CallbackPayload{}, false, nil
	}
	if !ValidStatus(payload.Status) {
		return CallbackPayload{}, false, nil
	}
	return payload, true, nil
}

func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit] + "…"
}

func redactErr(err error, secrets ...string) error {
	if err == nil {
		return err
	}
	return fmt.Errorf("%s", redactSecrets(err.Error(), secrets...))
}

func redactSecrets(value string, secrets ...string) string {
	for _, secret := range secrets {
		// Short test doubles such as "s" are not credentials, and replacing
		// them would corrupt ordinary summary text.
		if len(secret) < 8 {
			continue
		}
		value = strings.ReplaceAll(value, secret, "[REDACTED]")
	}
	return value
}
