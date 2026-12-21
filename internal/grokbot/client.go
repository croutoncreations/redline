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

// dispatchAckGrace is how long a callback waits for a still-running webhook
// acknowledgement before the run finishes without a runUuid.
const dispatchAckGrace = 400 * time.Millisecond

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
	base := c.HTTP
	if base == nil {
		base = http.DefaultClient
	}
	// Copy so an injected client is not mutated. Redirects are refused: Go
	// replays a POST body on 307/308, which would send the task, context, and
	// callback bearer to a host the owner did not configure.
	clone := *base
	clone.CheckRedirect = refuseRedirect
	return &clone
}

func refuseRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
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
	statusURL := strings.TrimSpace(storeConfig.StatusURL)
	polling := storeConfig.Kind == "http" && statusURL != ""
	if polling {
		if err := ValidateStatusURL(statusURL); err != nil {
			return RunResult{}, err
		}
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

	runUUID, err := c.awaitDispatch(ctx, waitCtx, webhookURL, token, dispatch, results)
	if err != nil {
		if result, acceptedErr, ok := acceptedDispatchResult(err); ok {
			if result.RunUUID != "" && request.OnExternalStarted != nil {
				if recordErr := request.OnExternalStarted(domain.ExternalRun{
					RuntimeConnectionID: request.Connection.ID,
					RunID:               request.RunID,
					SessionID:           result.RunUUID,
				}); recordErr != nil {
					return RunResult{}, fmt.Errorf("record external grok-bot run: %w", recordErr)
				}
			}
			return result, acceptedErr
		}
		if waitCtx.Err() != nil && ctx.Err() == nil {
			// Growth Bot can finish the callback while the webhook ack is still stalled.
			if result, acceptedErr, ok := acceptedCallback("", results, token, callbackToken); ok {
				return result, acceptedErr
			}
			return RunResult{TimedOut: true, Status: StatusFailed,
				Summary: fmt.Sprintf("no grok-bot callback within %s", timeout)}, fmt.Errorf("grok-bot callback timed out after %s", timeout)
		}
		if ctx.Err() != nil {
			return RunResult{}, fmt.Errorf("grok-bot wait cancelled: %w", ctx.Err())
		}
		// A callback can be accepted before the webhook returns an error such as 502.
		if result, acceptedErr, ok := acceptedCallback("", results, token, callbackToken); ok {
			return result, acceptedErr
		}
		// A polling-only run has no callback to wait for. If the webhook may
		// already have started the job, the status URL is the remaining way
		// to recover a terminal result for this job id.
		if !polling || !dispatchMayHaveStarted(err) {
			return RunResult{}, err
		}
	} else if request.OnExternalStarted != nil {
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
	var pollDone <-chan pollOutcome
	pollInFlight := false
	if polling {
		pollTicker = time.NewTicker(pollEvery)
		defer pollTicker.Stop()
		pollC = pollTicker.C
	}
	startPoll := func() {
		if !polling || pollInFlight {
			return
		}
		// Bound each poll so a stalled status URL cannot outlive the deadline.
		// The wait loop keeps reading callbacks and cancellation while it runs.
		pollBudget := pollEvery
		if remaining := time.Until(deadline); remaining > 0 && remaining < pollBudget {
			pollBudget = remaining
		}
		if pollBudget > 30*time.Second {
			pollBudget = 30 * time.Second
		}
		pollCtx, pollCancel := context.WithTimeout(waitCtx, pollBudget)
		done := make(chan pollOutcome, 1)
		pollDone = done
		pollInFlight = true
		go func() {
			payload, ready, pollErr := c.pollStatus(pollCtx, statusURL, request.RunID)
			pollCancel()
			done <- pollOutcome{payload: payload, ready: ready, err: pollErr}
		}()
	}
	// Observe the status URL immediately. Waiting a full interval can miss a
	// result that is already available when the timeout is shorter than the interval.
	startPoll()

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
			startPoll()
		case outcome := <-pollDone:
			pollDone = nil
			pollInFlight = false
			if outcome.err != nil || !outcome.ready {
				// Transient poll errors are ignored until timeout.
				continue
			}
			// The registry is the only authority for the terminal result.
			// A callback that already completed the waiter must not be
			// replaced by a later poll response.
			if err := c.Waiters.Complete(request.RunID, callbackToken, outcome.payload); err != nil {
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

type pollOutcome struct {
	payload CallbackPayload
	ready   bool
	err     error
}

// dispatchMayHaveStarted reports a webhook failure that can happen after Growth
// Bot accepted the job. A 4xx response means the webhook rejected the request.
func dispatchMayHaveStarted(err error) bool {
	var rejected dispatchRejected
	if errors.As(err, &rejected) {
		return rejected.status < 400 || rejected.status >= 500
	}
	return true
}

type dispatchRejected struct {
	status int
	msg    string
}

func (e dispatchRejected) Error() string { return e.msg }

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
		return "", dispatchRejected{status: resp.StatusCode, msg: fmt.Sprintf("grok-bot webhook returned HTTP %d: %s", resp.StatusCode, safeBody)}
	}
	var ack DispatchResponse
	if err := json.Unmarshal(data, &ack); err != nil {
		return "", fmt.Errorf("decode grok-bot dispatch response: %w", err)
	}
	runUUID := strings.TrimSpace(ack.RunUUID)
	if !ack.Success || runUUID == "" {
		return "", fmt.Errorf("grok-bot webhook did not return success with runUuid")
	}
	// The acknowledgement is remote input. Redact credentials before the UUID is
	// stored or written to run history.
	return redactSecrets(runUUID, bearer, body.CallbackToken), nil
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
		if secret == "" {
			continue
		}
		value = strings.ReplaceAll(value, secret, "[REDACTED]")
	}
	return value
}

type acceptedDispatch struct {
	result RunResult
	err    error
}

func (e acceptedDispatch) Error() string {
	if e.err != nil {
		return e.err.Error()
	}
	return "grok-bot callback accepted during dispatch"
}

func acceptedDispatchResult(err error) (RunResult, error, bool) {
	var accepted acceptedDispatch
	if errors.As(err, &accepted) {
		return accepted.result, accepted.err, true
	}
	return RunResult{}, nil, false
}

// awaitDispatch waits for the webhook acknowledgement or a terminal callback.
// A callback that arrives while the acknowledgement is stalled finishes the run
// without waiting for the dispatch deadline.
func (c Client) awaitDispatch(ctx, waitCtx context.Context, webhookURL, token string, body DispatchRequest, results <-chan CallbackPayload) (string, error) {
	dispatchCtx, cancel := context.WithCancel(waitCtx)
	defer cancel()
	type outcome struct {
		uuid string
		err  error
	}
	done := make(chan outcome, 1)
	go func() {
		uuid, err := c.dispatch(dispatchCtx, webhookURL, token, body)
		done <- outcome{uuid, err}
	}()
	select {
	case <-ctx.Done():
		cancel()
		<-done
		return "", ctx.Err()
	case <-waitCtx.Done():
		cancel()
		out := <-done
		return out.uuid, out.err
	case payload, ok := <-results:
		runUUID := ""
		// Give a normal acknowledgement a moment to supply runUuid. A stalled
		// acknowledgement must not hold the callback until the job deadline.
		timer := time.NewTimer(dispatchAckGrace)
		select {
		case out := <-done:
			timer.Stop()
			if out.err == nil {
				runUUID = out.uuid
			}
		case <-timer.C:
			cancel()
			<-done
		case <-waitCtx.Done():
			timer.Stop()
			cancel()
			<-done
		case <-ctx.Done():
			timer.Stop()
			cancel()
			<-done
		}
		if !ok {
			return "", fmt.Errorf("grok-bot callback waiter closed")
		}
		result, err := resultFromPayload(runUUID, payload, token, body.CallbackToken)
		return "", acceptedDispatch{result: result, err: err}
	case out := <-done:
		return out.uuid, out.err
	}
}
