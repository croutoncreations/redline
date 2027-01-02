package grokbot

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"sort"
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

	callbackToken, results, err := c.Waiters.RegisterFor(request.RunID, request.Connection.ID)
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

	// callback_store is forwarded to the webhook and may hold a status URL or
	// another completion secret. Remote text is redacted with these values
	// before it is stored in run history.
	storeSecrets := callbackStoreSecrets(request.Connection.CallbackStore)
	remoteSecrets := append([]string{token, callbackToken}, storeSecrets...)

	timeout := timeoutFor(request.Connection)
	deadline := c.now().Add(timeout)
	waitCtx, cancelWait := context.WithDeadline(ctx, deadline)

	type dispatchOutcome struct {
		uuid string
		err  error
	}
	dispatchDone := make(chan dispatchOutcome, 1)
	go func() {
		uuid, dispatchErr := c.dispatch(waitCtx, webhookURL, token, dispatch, storeSecrets...)
		dispatchDone <- dispatchOutcome{uuid, dispatchErr}
	}()
	dispatchPending := true
	runUUID := ""
	// The webhook request uses waitCtx. Cancel it and wait for the dispatch
	// goroutine before returning, including when a poll or callback finishes
	// while the acknowledgement is still outstanding.
	defer func() {
		cancelWait()
		if dispatchPending {
			<-dispatchDone
		}
	}()

	recordStart := func(sessionID string) error {
		if sessionID == "" || request.OnExternalStarted == nil {
			return nil
		}
		if err := request.OnExternalStarted(domain.ExternalRun{
			RuntimeConnectionID: request.Connection.ID,
			RunID:               request.RunID,
			SessionID:           sessionID,
		}); err != nil {
			return fmt.Errorf("record external grok-bot run: %w", err)
		}
		return nil
	}
	// A callback can arrive before the webhook acknowledgement. Give a normal
	// acknowledgement a moment to supply runUuid, then finish without waiting
	// out a stalled acknowledgement.
	finishCallback := func(payload CallbackPayload) (RunResult, error) {
		if dispatchPending {
			timer := time.NewTimer(dispatchAckGrace)
			select {
			case out := <-dispatchDone:
				timer.Stop()
				dispatchPending = false
				if out.err == nil && out.uuid != "" {
					runUUID = out.uuid
				}
			case <-timer.C:
			case <-waitCtx.Done():
				timer.Stop()
			case <-ctx.Done():
				timer.Stop()
			}
		}
		if err := recordStart(runUUID); err != nil {
			return RunResult{}, err
		}
		return resultFromPayload(runUUID, payload, remoteSecrets...)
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
	acceptPoll := func(outcome pollOutcome) (RunResult, error, bool) {
		if outcome.err != nil || !outcome.ready {
			return RunResult{}, nil, false
		}
		// The registry is the only authority for the terminal result.
		// A callback that already completed the waiter must not be
		// replaced by a later poll response.
		if err := c.Waiters.Complete(request.RunID, callbackToken, outcome.payload); err != nil {
			if payload, ok := resultsOrClosed(results); ok {
				result, acceptedErr := finishCallback(payload)
				return result, acceptedErr, true
			}
			return RunResult{}, nil, false
		}
		accepted, ok := <-results
		if !ok {
			return RunResult{RunUUID: runUUID, TimedOut: true, Status: StatusFailed,
				Summary: "grok-bot waiter closed without a callback"}, fmt.Errorf("grok-bot callback waiter closed"), true
		}
		result, acceptedErr := finishCallback(accepted)
		return result, acceptedErr, true
	}
	// Observe the status URL while the webhook acknowledgement is still
	// outstanding. A stalled acknowledgement must not hide a result the
	// status URL already has.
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
			if payload, ok := resultsOrClosed(results); ok {
				return finishCallback(payload)
			}
			// A poll that finished just before the deadline must also win.
			if pollDone != nil {
				select {
				case outcome := <-pollDone:
					if result, acceptedErr, ok := acceptPoll(outcome); ok {
						return result, acceptedErr
					}
				default:
				}
			}
			if payload, ok := resultsOrClosed(results); ok {
				return finishCallback(payload)
			}
			return RunResult{RunUUID: runUUID, TimedOut: true, Status: StatusFailed,
				Summary: fmt.Sprintf("no grok-bot callback within %s", timeout)}, fmt.Errorf("grok-bot callback timed out after %s", timeout)
		case payload, ok := <-results:
			if !ok {
				return RunResult{RunUUID: runUUID, TimedOut: true, Status: StatusFailed,
					Summary: "grok-bot waiter closed without a callback"}, fmt.Errorf("grok-bot callback waiter closed")
			}
			return finishCallback(payload)
		case out := <-dispatchDone:
			dispatchPending = false
			if out.err == nil {
				runUUID = out.uuid
				if err := recordStart(runUUID); err != nil {
					return RunResult{}, err
				}
				continue
			}
			// A callback accepted before the webhook error is kept.
			if payload, ok := resultsOrClosed(results); ok {
				return finishCallback(payload)
			}
			// A 4xx response means the webhook rejected the request. Any other
			// failure can happen after Growth Bot started the job, so keep the
			// waiter open until a callback, a poll, or the deadline.
			if !dispatchMayHaveStarted(out.err) {
				return RunResult{}, out.err
			}
		case <-pollC:
			startPoll()
		case outcome := <-pollDone:
			pollDone = nil
			pollInFlight = false
			if result, acceptedErr, ok := acceptPoll(outcome); ok {
				return result, acceptedErr
			}
		}
	}
}

func resultsOrClosed(results <-chan CallbackPayload) (CallbackPayload, bool) {
	select {
	case payload, ok := <-results:
		return payload, ok
	default:
		return CallbackPayload{}, false
	}
}

type pollOutcome struct {
	payload CallbackPayload
	ready   bool
	err     error
}

// dispatchMayHaveStarted reports a webhook failure that can happen after Growth
// Bot accepted the job. A completed 3xx or 4xx response is a rejection: the
// client does not follow redirects, and a 4xx means the webhook refused the job.
func dispatchMayHaveStarted(err error) bool {
	var rejected dispatchRejected
	if errors.As(err, &rejected) {
		return rejected.status >= 500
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

func (c Client) dispatch(ctx context.Context, webhookURL, bearer string, body DispatchRequest, storeSecrets ...string) (string, error) {
	secrets := append([]string{bearer, body.CallbackToken}, storeSecrets...)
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
		return "", fmt.Errorf("dispatch grok-bot webhook: %w", redactErr(err, secrets...))
	}
	defer resp.Body.Close()
	limited := io.LimitReader(resp.Body, 64*1024)
	data, err := io.ReadAll(limited)
	if err != nil {
		return "", fmt.Errorf("read grok-bot dispatch response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// The body is remote input and can echo a callback_store secret in an
		// encoding this process does not enumerate. Persist the status only.
		return "", dispatchRejected{status: resp.StatusCode, msg: fmt.Sprintf("grok-bot webhook returned HTTP %d", resp.StatusCode)}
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
	return redactSecrets(runUUID, secrets...), nil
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

func redactErr(err error, secrets ...string) error {
	if err == nil {
		return err
	}
	return fmt.Errorf("%s", redactSecrets(err.Error(), secrets...))
}

// CallbackStoreHasSecrets reports whether callback_store holds a value that a
// remote identifier or summary could echo, including a transformed copy that
// redaction cannot recognize.
func CallbackStoreHasSecrets(raw string) bool {
	return len(callbackStoreSecrets(raw)) > 0
}

// callbackStoreSecrets returns strings from an opaque callback_store that must
// not be copied into run history if a webhook or callback echoes them.
func callbackStoreSecrets(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" || raw == "{}" {
		return nil
	}
	var decoded any
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		if len(raw) >= 8 {
			return []string{raw}
		}
		return nil
	}
	var secrets []string
	seen := map[string]struct{}{}
	add := func(value string) {
		value = strings.TrimSpace(value)
		if len(value) < 4 {
			return
		}
		if _, ok := seen[value]; ok {
			return
		}
		seen[value] = struct{}{}
		secrets = append(secrets, value)
	}
	var walk func(key string, value any)
	walk = func(key string, value any) {
		switch typed := value.(type) {
		case string:
			if secretStoreKey(key) || len(typed) >= 8 || looksLikeURL(typed) {
				add(typed)
			}
			addURLSecrets(typed, add)
		case map[string]any:
			for childKey, child := range typed {
				walk(childKey, child)
			}
		case []any:
			for _, child := range typed {
				walk(key, child)
			}
		}
	}
	walk("", decoded)
	if len(raw) >= 8 {
		add(raw)
	}
	// Dispatch re-encodes the parsed store. A gateway that echoes that body
	// sees encoding/json escapes such as \u0026, which the stored text may not contain.
	if encoded, err := json.Marshal(decoded); err == nil {
		add(string(encoded))
	}
	return secrets
}

func secretStoreKey(key string) bool {
	key = strings.ToLower(key)
	for _, part := range []string{"token", "secret", "password", "credential", "authorization", "bearer"} {
		if strings.Contains(key, part) {
			return true
		}
	}
	return key == "key" || strings.HasSuffix(key, "_key") || strings.HasSuffix(key, "-key")
}

func looksLikeURL(value string) bool {
	return strings.Contains(value, "://")
}

func addURLSecrets(value string, add func(string)) {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return
	}
	add(value)
	if parsed.User != nil {
		add(parsed.User.Username())
		if password, ok := parsed.User.Password(); ok {
			add(password)
		}
	}
	// A capability token can sit in the path. The full URL is already a secret,
	// but a webhook can echo only that path segment as runUuid or a summary.
	addURLPathSecrets(parsed.Path, add)
	if parsed.RawPath != "" && parsed.RawPath != parsed.Path {
		addURLPathSecrets(parsed.RawPath, add)
	}
	add(parsed.Fragment)
	// Query() decodes percent escapes, so token=abc%26def is stored as abc&def.
	// Keep the raw query value too: an echoed body can repeat abc%26def.
	for _, part := range strings.Split(parsed.RawQuery, "&") {
		if part == "" {
			continue
		}
		rawValue := part
		if _, value, ok := strings.Cut(part, "="); ok {
			rawValue = value
		}
		add(rawValue)
	}
	for _, values := range parsed.Query() {
		for _, item := range values {
			add(item)
		}
	}
}

func addURLPathSecrets(path string, add func(string)) {
	path = strings.TrimSpace(path)
	if path == "" || path == "/" {
		return
	}
	add(path)
	add(strings.TrimPrefix(path, "/"))
	for _, segment := range strings.Split(path, "/") {
		if segment == "" || len(segment) < 8 {
			continue
		}
		add(segment)
		if decoded, err := url.PathUnescape(segment); err == nil && decoded != segment && len(decoded) >= 8 {
			add(decoded)
		}
	}
}

func redactSecrets(value string, secrets ...string) string {
	var ordered []string
	seen := map[string]struct{}{}
	for _, secret := range secrets {
		for _, form := range secretForms(secret) {
			if form == "" {
				continue
			}
			if _, ok := seen[form]; ok {
				continue
			}
			seen[form] = struct{}{}
			ordered = append(ordered, form)
		}
	}
	// Replace longer secrets first so a short bearer cannot split a callback
	// token that contains it and leave the rest of that token behind.
	sort.SliceStable(ordered, func(i, j int) bool { return len(ordered[i]) > len(ordered[j]) })
	for _, secret := range ordered {
		value = strings.ReplaceAll(value, secret, "[REDACTED]")
	}
	return value
}

// secretForms returns the stored secret plus the JSON-escaped, percent-encoded,
// HTML-escaped, and base64 copies a webhook or gateway may echo.
func secretForms(secret string) []string {
	if secret == "" {
		return nil
	}
	forms := []string{secret}
	add := func(value string) {
		if value == "" || value == secret || len(value) < 4 {
			return
		}
		for _, existing := range forms {
			if existing == value {
				return
			}
		}
		forms = append(forms, value)
	}
	escaped := jsonStringBody(secret)
	add(escaped)
	add(jsonStringBody(escaped))
	queryEscaped := url.QueryEscape(secret)
	add(queryEscaped)
	add(url.PathEscape(secret))
	if strings.Contains(queryEscaped, "%") {
		add(strings.ToLower(queryEscaped))
	}
	if unescaped, err := url.QueryUnescape(secret); err == nil && unescaped != secret {
		add(unescaped)
		add(jsonStringBody(unescaped))
	}
	if unescaped := html.UnescapeString(secret); unescaped != secret {
		add(unescaped)
		add(jsonStringBody(unescaped))
	}
	raw := []byte(secret)
	add(base64.StdEncoding.EncodeToString(raw))
	add(base64.RawStdEncoding.EncodeToString(raw))
	add(base64.URLEncoding.EncodeToString(raw))
	add(base64.RawURLEncoding.EncodeToString(raw))
	// A gateway can HTML-escape an echo, including a value that was already escaped.
	base := append([]string(nil), forms...)
	for _, form := range base {
		for _, htmlForm := range htmlSecretForms(form) {
			add(htmlForm)
		}
	}
	return forms
}

func htmlSecretForms(value string) []string {
	if !strings.ContainsAny(value, `&<>"'`) {
		return nil
	}
	named := htmlNamedEntities(value)
	escaped := html.EscapeString(value)
	return []string{
		escaped,
		named,
		htmlNumericEntities(value, false),
		htmlNumericEntities(value, true),
		html.EscapeString(escaped),
		htmlNamedEntities(named),
	}
}

func htmlNamedEntities(value string) string {
	return strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&apos;",
	).Replace(value)
}

func htmlNumericEntities(value string, hex bool) string {
	var b strings.Builder
	for _, r := range value {
		switch r {
		case '&', '<', '>', '"', '\'':
			if hex {
				fmt.Fprintf(&b, "&#x%x;", r)
			} else {
				fmt.Fprintf(&b, "&#%d;", r)
			}
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func jsonStringBody(value string) string {
	encoded, err := json.Marshal(value)
	if err != nil || len(encoded) < 2 {
		return value
	}
	return string(encoded[1 : len(encoded)-1])
}
