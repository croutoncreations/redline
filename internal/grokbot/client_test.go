package grokbot_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/grokbot"
)

func TestDispatchAndCallbackCompleted(t *testing.T) {
	registry := grokbot.NewRegistry()
	type captured struct {
		auth, body, callbackURL, callbackToken string
	}
	saw := make(chan captured, 1)
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		var req grokbot.DispatchRequest
		if err := json.Unmarshal(data, &req); err != nil {
			t.Errorf("dispatch body: %v", err)
		}
		select {
		case saw <- captured{
			auth: r.Header.Get("Authorization"), body: string(data),
			callbackURL: req.CallbackURL, callbackToken: req.CallbackToken,
		}:
		default:
		}
		_ = json.NewEncoder(w).Encode(grokbot.DispatchResponse{Success: true, RunUUID: "remote-uuid-1"})
	}))
	defer webhook.Close()

	client := grokbot.Client{
		HTTP: webhook.Client(), Waiters: registry,
		LoadToken: func(domain.RuntimeConnection) (string, error) { return "webhook-secret", nil },
	}
	connection := domain.RuntimeConnection{
		ID: "grok-main", Runtime: "grok-bot", Transport: "webhook", URL: webhook.URL,
		CallbackBaseURL: "https://tunnel.example", TimeoutSeconds: 5,
		CredentialSource: "environment", CredentialRef: "GROK_BOT_WEBHOOK_TOKEN",
	}

	var external domain.ExternalRun
	done := make(chan grokbot.RunResult, 1)
	errs := make(chan error, 1)
	go func() {
		result, err := client.Run(context.Background(), grokbot.RunRequest{
			RunID: "run-1", Prompt: "smoke: reply OK", Connection: connection,
			OnExternalStarted: func(value domain.ExternalRun) error {
				external = value
				return nil
			},
		})
		done <- result
		errs <- err
	}()

	var got captured
	select {
	case got = <-saw:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for dispatch")
	}
	if !strings.HasPrefix(got.auth, "Bearer webhook-secret") {
		t.Fatalf("auth = %q", got.auth)
	}
	if !strings.Contains(got.body, `"job_id":"run-1"`) || !strings.Contains(got.body, `"task":"smoke: reply OK"`) {
		t.Fatalf("body = %s", got.body)
	}
	if got.callbackURL != "https://tunnel.example/v1/external/grok-bot/callback" {
		t.Fatalf("callback_url = %q", got.callbackURL)
	}
	if err := registry.Complete("run-1", got.callbackToken, grokbot.CallbackPayload{
		JobID: "run-1", Status: grokbot.StatusCompleted, Summary: "all good",
	}); err != nil {
		t.Fatal(err)
	}
	result := <-done
	if err := <-errs; err != nil {
		t.Fatal(err)
	}
	if result.Status != grokbot.StatusCompleted || result.Summary != "all good" || result.RunUUID != "remote-uuid-1" {
		t.Fatalf("result = %#v", result)
	}
	if external.SessionID != "remote-uuid-1" || external.RunID != "run-1" {
		t.Fatalf("external = %#v", external)
	}
}

func TestCallbackAuthAndUnknownJob(t *testing.T) {
	registry := grokbot.NewRegistry()
	token, _, err := registry.Register("run-auth")
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Complete("run-auth", "wrong", grokbot.CallbackPayload{Status: grokbot.StatusCompleted}); err != grokbot.ErrCallbackAuth {
		t.Fatalf("wrong token: %v", err)
	}
	if err := registry.Complete("missing", token, grokbot.CallbackPayload{Status: grokbot.StatusCompleted}); err != grokbot.ErrUnknownCallback {
		t.Fatalf("missing job: %v", err)
	}
	if err := registry.Complete("run-auth", token, grokbot.CallbackPayload{
		Status: grokbot.StatusFailed, Summary: "boom",
	}); err != nil {
		t.Fatal(err)
	}
}

func TestTimeoutFallback(t *testing.T) {
	registry := grokbot.NewRegistry()
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(grokbot.DispatchResponse{Success: true, RunUUID: "uuid-timeout"})
	}))
	defer webhook.Close()

	client := grokbot.Client{
		HTTP: webhook.Client(), Waiters: registry,
		LoadToken: func(domain.RuntimeConnection) (string, error) { return "webhook-secret", nil },
	}
	_, err := client.Run(context.Background(), grokbot.RunRequest{
		RunID: "run-timeout", Prompt: "hang",
		Connection: domain.RuntimeConnection{
			ID: "c", URL: webhook.URL, CallbackBaseURL: "https://cb.example",
			TimeoutSeconds: 1, CredentialSource: "environment", CredentialRef: "T",
		},
	})
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err = %v", err)
	}
}

func TestFailedAndBlockedStatuses(t *testing.T) {
	for _, status := range []string{grokbot.StatusFailed, grokbot.StatusBlocked} {
		t.Run(status, func(t *testing.T) {
			registry := grokbot.NewRegistry()
			tokenCh := make(chan string, 1)
			webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req grokbot.DispatchRequest
				_ = json.NewDecoder(r.Body).Decode(&req)
				select {
				case tokenCh <- req.CallbackToken:
				default:
				}
				_ = json.NewEncoder(w).Encode(grokbot.DispatchResponse{Success: true, RunUUID: "u"})
			}))
			defer webhook.Close()
			client := grokbot.Client{
				HTTP: webhook.Client(), Waiters: registry,
				LoadToken: func(domain.RuntimeConnection) (string, error) { return "webhook-secret", nil },
			}
			errs := make(chan error, 1)
			go func() {
				_, err := client.Run(context.Background(), grokbot.RunRequest{
					RunID: "run-" + status, Prompt: "x",
					Connection: domain.RuntimeConnection{
						URL: webhook.URL, CallbackBaseURL: "https://cb.example",
						TimeoutSeconds: 5, CredentialSource: "environment", CredentialRef: "T",
					},
				})
				errs <- err
			}()
			var callbackToken string
			select {
			case callbackToken = <-tokenCh:
			case <-time.After(time.Second):
				t.Fatal("timed out waiting for dispatch")
			}
			_ = registry.Complete("run-"+status, callbackToken, grokbot.CallbackPayload{
				Status: status, Summary: status + " detail",
			})
			err := <-errs
			if err == nil || !strings.Contains(err.Error(), status) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestDispatchErrorBodyRedactsCallbackStoreSecrets(t *testing.T) {
	const storeSecret = "callback-store-secret"
	statusURL := "https://status.example/jobs/abc?token=" + storeSecret
	registry := grokbot.NewRegistry()
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req grokbot.DispatchRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprintf(w, "rejected store=%v", req.CallbackStore)
	}))
	defer webhook.Close()

	storeJSON, err := json.Marshal(map[string]any{"kind": "http", "status_url": statusURL})
	if err != nil {
		t.Fatal(err)
	}
	client := grokbot.Client{
		HTTP: webhook.Client(), Waiters: registry,
		LoadToken: func(domain.RuntimeConnection) (string, error) { return "webhook-secret", nil },
	}
	_, err = client.Run(context.Background(), grokbot.RunRequest{
		RunID: "run-store-redact", Prompt: "x",
		Connection: domain.RuntimeConnection{
			URL: webhook.URL, CallbackBaseURL: "https://cb.example",
			TimeoutSeconds: 5, CredentialSource: "environment", CredentialRef: "T",
			CallbackStore: string(storeJSON),
		},
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), storeSecret) || strings.Contains(err.Error(), statusURL) {
		t.Fatalf("callback_store secret leaked in error: %v", err)
	}
	if !strings.Contains(err.Error(), "[REDACTED]") {
		t.Fatalf("expected redaction marker in %v", err)
	}
}

func TestCallbackSummaryRedactsCallbackStoreSecrets(t *testing.T) {
	const storeSecret = "callback-store-secret"
	statusURL := "https://status.example/jobs/abc?token=" + storeSecret
	registry := grokbot.NewRegistry()
	tokenCh := make(chan string, 1)
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req grokbot.DispatchRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		tokenCh <- req.CallbackToken
		_ = json.NewEncoder(w).Encode(grokbot.DispatchResponse{Success: true, RunUUID: "remote-" + storeSecret})
	}))
	defer webhook.Close()

	storeJSON, err := json.Marshal(map[string]any{"kind": "http", "status_url": statusURL})
	if err != nil {
		t.Fatal(err)
	}
	client := grokbot.Client{
		HTTP: webhook.Client(), Waiters: registry,
		LoadToken: func(domain.RuntimeConnection) (string, error) { return "webhook-secret", nil },
	}
	done := make(chan grokbot.RunResult, 1)
	errs := make(chan error, 1)
	go func() {
		result, runErr := client.Run(context.Background(), grokbot.RunRequest{
			RunID: "run-store-summary", Prompt: "x",
			Connection: domain.RuntimeConnection{
				URL: webhook.URL, CallbackBaseURL: "https://cb.example",
				TimeoutSeconds: 5, CredentialSource: "environment", CredentialRef: "T",
				CallbackStore: string(storeJSON),
			},
		})
		done <- result
		errs <- runErr
	}()

	var token string
	select {
	case token = <-tokenCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for dispatch")
	}
	if err := registry.Complete("run-store-summary", token, grokbot.CallbackPayload{
		JobID: "run-store-summary", Status: grokbot.StatusCompleted,
		Summary: "finished via " + statusURL,
	}); err != nil {
		t.Fatal(err)
	}
	result := <-done
	if runErr := <-errs; runErr != nil {
		t.Fatal(runErr)
	}
	if strings.Contains(result.Summary, storeSecret) || strings.Contains(result.Summary, statusURL) {
		t.Fatalf("callback summary leaked callback_store: %q", result.Summary)
	}
	if strings.Contains(result.RunUUID, storeSecret) {
		t.Fatalf("runUuid leaked callback_store: %q", result.RunUUID)
	}
	if !strings.Contains(result.Summary, "[REDACTED]") || !strings.Contains(result.RunUUID, "[REDACTED]") {
		t.Fatalf("summary=%q runUuid=%q", result.Summary, result.RunUUID)
	}
}

func TestDispatchErrorBodyRedactsSecrets(t *testing.T) {
	registry := grokbot.NewRegistry()
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req grokbot.DispatchRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, "rejected Authorization=Bearer webhook-secret token="+req.CallbackToken)
	}))
	defer webhook.Close()

	client := grokbot.Client{
		HTTP: webhook.Client(), Waiters: registry,
		LoadToken: func(domain.RuntimeConnection) (string, error) { return "webhook-secret", nil },
	}
	_, err := client.Run(context.Background(), grokbot.RunRequest{
		RunID: "run-redact", Prompt: "x",
		Connection: domain.RuntimeConnection{
			URL: webhook.URL, CallbackBaseURL: "https://cb.example",
			TimeoutSeconds: 5, CredentialSource: "environment", CredentialRef: "T",
		},
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), "webhook-secret") {
		t.Fatalf("webhook bearer leaked in error: %v", err)
	}
	if !strings.Contains(err.Error(), "[REDACTED]") {
		t.Fatalf("expected redaction marker in %v", err)
	}
}

func TestDispatchErrorRedactsSecretSplitByTruncation(t *testing.T) {
	registry := grokbot.NewRegistry()
	tokenCh := make(chan string, 1)
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req grokbot.DispatchRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		select {
		case tokenCh <- req.CallbackToken:
		default:
		}
		w.WriteHeader(http.StatusBadRequest)
		// 500 characters of padding put a 43-character token across the old
		// 512-byte cut, so truncating before redaction would keep a prefix.
		_, _ = io.WriteString(w, strings.Repeat("a", 500)+req.CallbackToken)
	}))
	defer webhook.Close()

	client := grokbot.Client{
		HTTP: webhook.Client(), Waiters: registry,
		LoadToken: func(domain.RuntimeConnection) (string, error) { return "webhook-secret", nil },
	}
	_, err := client.Run(context.Background(), grokbot.RunRequest{
		RunID: "run-redact-split", Prompt: "x",
		Connection: domain.RuntimeConnection{
			URL: webhook.URL, CallbackBaseURL: "https://cb.example",
			TimeoutSeconds: 5, CredentialSource: "environment", CredentialRef: "T",
		},
	})
	if err == nil {
		t.Fatal("expected error")
	}
	var callbackToken string
	select {
	case callbackToken = <-tokenCh:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for dispatch")
	}
	if callbackToken == "" {
		t.Fatal("dispatch did not include a callback token")
	}
	if strings.Contains(err.Error(), callbackToken) || strings.Contains(err.Error(), callbackToken[:16]) {
		t.Fatalf("callback token leaked in truncated error: %v", err)
	}
	if !strings.Contains(err.Error(), "[REDACTED]") {
		t.Fatalf("expected redaction marker in %v", err)
	}
}

func TestDispatchTransportErrorRedactsCallbackToken(t *testing.T) {
	registry := grokbot.NewRegistry()
	var callbackToken string
	client := grokbot.Client{
		HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			data, _ := io.ReadAll(req.Body)
			var body grokbot.DispatchRequest
			_ = json.Unmarshal(data, &body)
			callbackToken = body.CallbackToken
			return nil, fmt.Errorf("malformed redirect Location %s %s", "webhook-secret", body.CallbackToken)
		})},
		Waiters:   registry,
		LoadToken: func(domain.RuntimeConnection) (string, error) { return "webhook-secret", nil },
	}
	_, err := client.Run(context.Background(), grokbot.RunRequest{
		RunID: "run-do-redact", Prompt: "x",
		Connection: domain.RuntimeConnection{
			URL: "https://webhook.example/hook", CallbackBaseURL: "https://cb.example",
			TimeoutSeconds: 1, CredentialSource: "environment", CredentialRef: "T",
		},
	})
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("transport failure should keep waiting for the timeout, err=%v", err)
	}
	if callbackToken == "" {
		t.Fatal("dispatch did not send a callback token")
	}
	if strings.Contains(err.Error(), "webhook-secret") || strings.Contains(err.Error(), callbackToken) || strings.Contains(err.Error(), "malformed redirect Location") {
		t.Fatalf("timeout echoed a dispatch secret or transport error: %v", err)
	}
}

func TestDispatchRejectsPlaintextRedirect(t *testing.T) {
	registry := grokbot.NewRegistry()
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://webhook.example/steal", http.StatusFound)
	}))
	defer webhook.Close()
	client := grokbot.Client{
		Waiters:   registry,
		LoadToken: func(domain.RuntimeConnection) (string, error) { return "webhook-secret", nil },
	}
	_, err := client.Run(context.Background(), grokbot.RunRequest{
		RunID: "run-redirect", Prompt: "x",
		Connection: domain.RuntimeConnection{
			URL: webhook.URL, TimeoutSeconds: 2, CredentialSource: "environment", CredentialRef: "T",
		},
	})
	if err == nil || !strings.Contains(err.Error(), "HTTP 302") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "webhook-secret") {
		t.Fatalf("bearer leaked in redirect error: %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestDispatchRejectsCleartextWebhook(t *testing.T) {
	client := grokbot.Client{
		Waiters:   grokbot.NewRegistry(),
		LoadToken: func(domain.RuntimeConnection) (string, error) { return "webhook-secret", nil },
	}
	_, err := client.Run(context.Background(), grokbot.RunRequest{
		RunID: "run-http", Prompt: "x",
		Connection: domain.RuntimeConnection{URL: "http://webhook.example/hook", TimeoutSeconds: 1},
	})
	if err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("err = %v", err)
	}
}

func TestPollDoesNotReplaceAcceptedCallback(t *testing.T) {
	registry := grokbot.NewRegistry()
	releasePoll := make(chan struct{})
	pollStarted := make(chan struct{})
	var pollOnce sync.Once
	status := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		pollOnce.Do(func() { close(pollStarted) })
		<-releasePoll
		_ = json.NewEncoder(w).Encode(grokbot.CallbackPayload{
			JobID: "run-race", Status: grokbot.StatusCompleted, Summary: "from poll",
		})
	}))
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releasePoll) }) }
	defer status.Close()
	defer release()
	tokenCh := make(chan string, 1)
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req grokbot.DispatchRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		select {
		case tokenCh <- req.CallbackToken:
		default:
		}
		_ = json.NewEncoder(w).Encode(grokbot.DispatchResponse{Success: true, RunUUID: "race-uuid"})
	}))
	defer webhook.Close()
	storeJSON, _ := json.Marshal(map[string]any{
		"kind": "http", "status_url": status.URL, "poll_interval_seconds": 1,
	})
	client := grokbot.Client{
		HTTP: http.DefaultClient, Waiters: registry,
		LoadToken: func(domain.RuntimeConnection) (string, error) { return "webhook-secret", nil },
	}
	done := make(chan error, 1)
	go func() {
		_, err := client.Run(context.Background(), grokbot.RunRequest{
			RunID: "run-race", Prompt: "race",
			Connection: domain.RuntimeConnection{
				URL: webhook.URL, CallbackBaseURL: "https://cb.example", TimeoutSeconds: 5,
				CallbackStore: string(storeJSON), CredentialSource: "environment", CredentialRef: "T",
			},
		})
		done <- err
	}()
	var callbackToken string
	select {
	case callbackToken = <-tokenCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for dispatch")
	}
	select {
	case <-pollStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("status poll did not start")
	}
	if err := registry.Complete("run-race", callbackToken, grokbot.CallbackPayload{
		JobID: "run-race", Status: grokbot.StatusFailed, Summary: "from callback",
	}); err != nil {
		t.Fatal(err)
	}
	release()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "from callback") {
			t.Fatalf("err = %v, want the accepted callback", err)
		}
		if strings.Contains(err.Error(), "from poll") {
			t.Fatalf("poll replaced the accepted callback: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("run did not finish")
	}
}

func TestPollIgnoresStatusWithoutJobID(t *testing.T) {
	registry := grokbot.NewRegistry()
	status := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(grokbot.CallbackPayload{
			Status: grokbot.StatusCompleted, Summary: "unattributed",
		})
	}))
	defer status.Close()
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(grokbot.DispatchResponse{Success: true, RunUUID: "poll-uuid"})
	}))
	defer webhook.Close()
	storeJSON, _ := json.Marshal(map[string]any{
		"kind": "http", "status_url": status.URL, "poll_interval_seconds": 1,
	})
	client := grokbot.Client{
		HTTP: http.DefaultClient, Waiters: registry,
		LoadToken: func(domain.RuntimeConnection) (string, error) { return "webhook-secret", nil },
	}
	_, err := client.Run(context.Background(), grokbot.RunRequest{
		RunID: "run-poll-id", Prompt: "poll",
		Connection: domain.RuntimeConnection{
			URL: webhook.URL, TimeoutSeconds: 2, CallbackStore: string(storeJSON),
			CredentialSource: "environment", CredentialRef: "T",
		},
	})
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err = %v, want timeout because the status omitted job_id", err)
	}
}

func TestParseCallbackStorePreservesLargeNumbers(t *testing.T) {
	_, opaque, err := grokbot.ParseCallbackStore([]byte(`{"record_id":9007199254740993}`))
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(opaque)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), "9007199254740993") {
		t.Fatalf("opaque store = %s", encoded)
	}
}

func TestStatusPollIsBoundedByDeadline(t *testing.T) {
	registry := grokbot.NewRegistry()
	status := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
			return
		case <-time.After(10 * time.Second):
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer status.Close()
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(grokbot.DispatchResponse{Success: true, RunUUID: "poll-bound"})
	}))
	defer webhook.Close()

	storeJSON, _ := json.Marshal(map[string]any{
		"kind": "http", "status_url": status.URL, "poll_interval_seconds": 1,
	})
	client := grokbot.Client{
		HTTP: http.DefaultClient, Waiters: registry,
		LoadToken: func(domain.RuntimeConnection) (string, error) { return "webhook-secret", nil },
	}
	started := time.Now()
	_, err := client.Run(context.Background(), grokbot.RunRequest{
		RunID: "run-poll-bound", Prompt: "poll",
		Connection: domain.RuntimeConnection{
			URL: webhook.URL, TimeoutSeconds: 2, CallbackStore: string(storeJSON),
			CredentialSource: "environment", CredentialRef: "T",
		},
	})
	elapsed := time.Since(started)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err = %v", err)
	}
	if elapsed > 4*time.Second {
		t.Fatalf("poll hung past deadline: elapsed=%s", elapsed)
	}
}

func TestLoadBearerTokenFromEnvAndFile(t *testing.T) {
	t.Setenv("GROK_BOT_TEST_TOKEN", `{"bearer_token":"from-env"}`)
	token, err := grokbot.LoadBearerToken(domain.RuntimeConnection{
		CredentialSource: "environment", CredentialRef: "GROK_BOT_TEST_TOKEN",
	})
	if err != nil || token != "from-env" {
		t.Fatalf("env token=%q err=%v", token, err)
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "token.json")
	if err := os.WriteFile(path, []byte("raw-file-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	token, err = grokbot.LoadBearerToken(domain.RuntimeConnection{
		CredentialSource: "file", CredentialRef: path,
	})
	if err != nil || token != "raw-file-token" {
		t.Fatalf("file token=%q err=%v", token, err)
	}
}

func TestHTTPCallbackStorePoll(t *testing.T) {
	registry := grokbot.NewRegistry()
	var mu sync.Mutex
	ready := false
	status := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if !ready {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(grokbot.CallbackPayload{
			JobID: "run-poll", Status: grokbot.StatusCompleted, Summary: "from store",
		})
	}))
	defer status.Close()
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(grokbot.DispatchResponse{Success: true, RunUUID: "poll-uuid"})
	}))
	defer webhook.Close()

	storeJSON, _ := json.Marshal(map[string]any{
		"kind": "http", "status_url": status.URL, "poll_interval_seconds": 1,
	})
	client := grokbot.Client{
		HTTP: http.DefaultClient, Waiters: registry,
		LoadToken: func(domain.RuntimeConnection) (string, error) { return "webhook-secret", nil },
	}
	errs := make(chan error, 1)
	results := make(chan grokbot.RunResult, 1)
	go func() {
		result, err := client.Run(context.Background(), grokbot.RunRequest{
			RunID: "run-poll", Prompt: "poll me",
			Connection: domain.RuntimeConnection{
				URL: webhook.URL, TimeoutSeconds: 5, CallbackStore: string(storeJSON),
				CredentialSource: "environment", CredentialRef: "T",
			},
		})
		results <- result
		errs <- err
	}()
	time.Sleep(200 * time.Millisecond)
	mu.Lock()
	ready = true
	mu.Unlock()
	result := <-results
	if err := <-errs; err != nil {
		t.Fatal(err)
	}
	if result.Summary != "from store" || result.Status != grokbot.StatusCompleted {
		t.Fatalf("result = %#v", result)
	}
}

func TestDispatchTimeoutKeepsCallbackAcceptedDuringStalledAck(t *testing.T) {
	registry := grokbot.NewRegistry()
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req grokbot.DispatchRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if err := registry.Complete(req.JobID, req.CallbackToken, grokbot.CallbackPayload{
			JobID: req.JobID, Status: grokbot.StatusCompleted, Summary: "finished before ack",
		}); err != nil {
			t.Errorf("complete: %v", err)
		}
		time.Sleep(2 * time.Second)
		_ = json.NewEncoder(w).Encode(grokbot.DispatchResponse{Success: true, RunUUID: "late-ack"})
	}))
	defer webhook.Close()
	client := grokbot.Client{
		HTTP: webhook.Client(), Waiters: registry,
		LoadToken: func(domain.RuntimeConnection) (string, error) { return "webhook-secret", nil },
	}
	result, err := client.Run(context.Background(), grokbot.RunRequest{
		RunID: "run-stalled-ack", Prompt: "finish",
		Connection: domain.RuntimeConnection{
			URL: webhook.URL, CallbackBaseURL: "https://cb.example", TimeoutSeconds: 1,
			CredentialSource: "environment", CredentialRef: "T",
		},
	})
	if err != nil || result.Status != grokbot.StatusCompleted || result.Summary != "finished before ack" {
		t.Fatalf("result=%#v err=%v", result, err)
	}
}

func TestPollTrimsStatusURL(t *testing.T) {
	registry := grokbot.NewRegistry()
	status := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(grokbot.CallbackPayload{
			JobID: "run-trim", Status: grokbot.StatusCompleted, Summary: "trimmed",
		})
	}))
	defer status.Close()
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(grokbot.DispatchResponse{Success: true, RunUUID: "trim-uuid"})
	}))
	defer webhook.Close()
	storeJSON, _ := json.Marshal(map[string]any{
		"kind": "http", "status_url": " " + status.URL + " ", "poll_interval_seconds": 1,
	})
	client := grokbot.Client{
		HTTP: http.DefaultClient, Waiters: registry,
		LoadToken: func(domain.RuntimeConnection) (string, error) { return "webhook-secret", nil },
	}
	result, err := client.Run(context.Background(), grokbot.RunRequest{
		RunID: "run-trim", Prompt: "poll",
		Connection: domain.RuntimeConnection{
			URL: webhook.URL, TimeoutSeconds: 3, CallbackStore: string(storeJSON),
			CredentialSource: "environment", CredentialRef: "T",
		},
	})
	if err != nil || result.Summary != "trimmed" {
		t.Fatalf("result=%#v err=%v", result, err)
	}
}

func TestCallbackSummaryRedactsBearer(t *testing.T) {
	registry := grokbot.NewRegistry()
	tokenCh := make(chan string, 1)
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req grokbot.DispatchRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		tokenCh <- req.CallbackToken
		_ = json.NewEncoder(w).Encode(grokbot.DispatchResponse{Success: true, RunUUID: "redact-uuid"})
	}))
	defer webhook.Close()
	client := grokbot.Client{
		HTTP: webhook.Client(), Waiters: registry,
		LoadToken: func(domain.RuntimeConnection) (string, error) { return "webhook-secret", nil },
	}
	done := make(chan grokbot.RunResult, 1)
	errs := make(chan error, 1)
	go func() {
		result, err := client.Run(context.Background(), grokbot.RunRequest{
			RunID: "run-redact", Prompt: "redact",
			Connection: domain.RuntimeConnection{
				URL: webhook.URL, CallbackBaseURL: "https://cb.example", TimeoutSeconds: 3,
				CredentialSource: "environment", CredentialRef: "T",
			},
		})
		done <- result
		errs <- err
	}()
	var callbackToken string
	select {
	case callbackToken = <-tokenCh:
	case <-time.After(2 * time.Second):
		t.Fatal("dispatch did not start")
	}
	if err := registry.Complete("run-redact", callbackToken, grokbot.CallbackPayload{
		JobID: "run-redact", Status: grokbot.StatusFailed,
		Summary: "leaked webhook-secret and " + callbackToken,
	}); err != nil {
		t.Fatal(err)
	}
	result := <-done
	err := <-errs
	if err == nil || strings.Contains(result.Summary, "webhook-secret") || strings.Contains(result.Summary, callbackToken) ||
		strings.Contains(err.Error(), "webhook-secret") || strings.Contains(err.Error(), callbackToken) {
		t.Fatalf("result=%#v err=%v", result, err)
	}
	if !strings.Contains(result.Summary, "[REDACTED]") {
		t.Fatalf("summary = %q", result.Summary)
	}
}

func TestShortBearerIsRedacted(t *testing.T) {
	registry := grokbot.NewRegistry()
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, "upstream echoed token=s")
	}))
	defer webhook.Close()
	client := grokbot.Client{
		HTTP: webhook.Client(), Waiters: registry,
		LoadToken: func(domain.RuntimeConnection) (string, error) { return "s", nil },
	}
	connection := domain.RuntimeConnection{
		ID: "grok-main", Runtime: "grok-bot", Transport: "webhook", URL: webhook.URL,
		CallbackBaseURL: "https://tunnel.example", TimeoutSeconds: 2,
		CredentialSource: "environment", CredentialRef: "GROK_BOT_WEBHOOK_TOKEN",
	}
	_, err := client.Run(context.Background(), grokbot.RunRequest{
		RunID: "run-short-secret", Prompt: "hi", Connection: connection,
	})
	if err == nil || strings.Contains(err.Error(), "token=s") {
		t.Fatalf("short bearer leaked: %v", err)
	}
	if !strings.Contains(err.Error(), "[REDACTED]") {
		t.Fatalf("expected redaction marker in %v", err)
	}
}

func TestCallbackBeforeWebhookErrorIsKept(t *testing.T) {
	registry := grokbot.NewRegistry()
	started := make(chan struct{})
	release := make(chan struct{})
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req grokbot.DispatchRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		close(started)
		<-release
		if err := registry.Complete(req.JobID, req.CallbackToken, grokbot.CallbackPayload{
			JobID: req.JobID, Status: grokbot.StatusCompleted, Summary: "done before 502",
		}); err != nil {
			t.Errorf("complete: %v", err)
		}
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, "webhook failed")
	}))
	defer webhook.Close()
	client := grokbot.Client{
		HTTP: webhook.Client(), Waiters: registry,
		LoadToken: func(domain.RuntimeConnection) (string, error) { return "webhook-secret", nil },
	}
	connection := domain.RuntimeConnection{
		ID: "grok-main", Runtime: "grok-bot", Transport: "webhook", URL: webhook.URL,
		CallbackBaseURL: "https://tunnel.example", TimeoutSeconds: 5,
		CredentialSource: "environment", CredentialRef: "GROK_BOT_WEBHOOK_TOKEN",
	}
	done := make(chan struct{})
	var result grokbot.RunResult
	var runErr error
	go func() {
		defer close(done)
		result, runErr = client.Run(context.Background(), grokbot.RunRequest{
			RunID: "run-502", Prompt: "hi", Connection: connection,
		})
	}()
	<-started
	close(release)
	<-done
	if runErr != nil || result.Status != grokbot.StatusCompleted || !strings.Contains(result.Summary, "done before 502") {
		t.Fatalf("result=%#v err=%v", result, runErr)
	}
}

func TestCallbackDuringStalledAckReturnsBeforeDeadline(t *testing.T) {
	registry := grokbot.NewRegistry()
	started := make(chan struct{})
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req grokbot.DispatchRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		close(started)
		if err := registry.Complete(req.JobID, req.CallbackToken, grokbot.CallbackPayload{
			JobID: req.JobID, Status: grokbot.StatusCompleted, Summary: "early callback",
		}); err != nil {
			t.Errorf("complete: %v", err)
		}
		time.Sleep(2 * time.Second)
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "runUuid": "late"})
	}))
	defer webhook.Close()
	client := grokbot.Client{
		HTTP: webhook.Client(), Waiters: registry,
		LoadToken: func(domain.RuntimeConnection) (string, error) { return "webhook-secret", nil },
	}
	connection := domain.RuntimeConnection{
		ID: "grok-main", Runtime: "grok-bot", Transport: "webhook", URL: webhook.URL,
		CallbackBaseURL: "https://tunnel.example", TimeoutSeconds: 5,
		CredentialSource: "environment", CredentialRef: "GROK_BOT_WEBHOOK_TOKEN",
	}
	startedAt := time.Now()
	result, err := client.Run(context.Background(), grokbot.RunRequest{
		RunID: "run-stalled", Prompt: "hi", Connection: connection,
	})
	if err != nil || result.Status != grokbot.StatusCompleted || result.Summary != "early callback" {
		t.Fatalf("result=%#v err=%v", result, err)
	}
	if time.Since(startedAt) > 1500*time.Millisecond {
		t.Fatalf("callback waited for stalled ack: %s", time.Since(startedAt))
	}
	<-started
}

func TestCallbackReturnsWhileStatusPollIsBlocked(t *testing.T) {
	registry := grokbot.NewRegistry()
	releasePoll := make(chan struct{})
	pollStarted := make(chan struct{})
	var pollOnce sync.Once
	status := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		pollOnce.Do(func() { close(pollStarted) })
		<-releasePoll
		w.WriteHeader(http.StatusNotFound)
	}))
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releasePoll) }) }
	defer status.Close()
	defer release()
	tokenCh := make(chan string, 1)
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req grokbot.DispatchRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		select {
		case tokenCh <- req.CallbackToken:
		default:
		}
		_ = json.NewEncoder(w).Encode(grokbot.DispatchResponse{Success: true, RunUUID: "poll-block"})
	}))
	defer webhook.Close()
	storeJSON, _ := json.Marshal(map[string]any{
		"kind": "http", "status_url": status.URL, "poll_interval_seconds": 30,
	})
	client := grokbot.Client{
		HTTP: http.DefaultClient, Waiters: registry,
		LoadToken: func(domain.RuntimeConnection) (string, error) { return "webhook-secret", nil },
	}
	done := make(chan error, 1)
	go func() {
		_, err := client.Run(context.Background(), grokbot.RunRequest{
			RunID: "run-poll-block", Prompt: "race",
			Connection: domain.RuntimeConnection{
				URL: webhook.URL, CallbackBaseURL: "https://cb.example", TimeoutSeconds: 5,
				CallbackStore: string(storeJSON), CredentialSource: "environment", CredentialRef: "T",
			},
		})
		done <- err
	}()
	var callbackToken string
	select {
	case callbackToken = <-tokenCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for dispatch")
	}
	select {
	case <-pollStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("status poll did not start")
	}
	if err := registry.Complete("run-poll-block", callbackToken, grokbot.CallbackPayload{
		JobID: "run-poll-block", Status: grokbot.StatusCompleted, Summary: "callback during poll",
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("callback waited for the blocked status poll")
	}
}

func TestPollRecoversResultAfterUnreadableAck(t *testing.T) {
	registry := grokbot.NewRegistry()
	status := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(grokbot.CallbackPayload{
			JobID: "run-lost-ack", Status: grokbot.StatusCompleted, Summary: "recovered by poll",
		})
	}))
	defer status.Close()
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, "ack lost")
	}))
	defer webhook.Close()
	storeJSON, _ := json.Marshal(map[string]any{
		"kind": "http", "status_url": status.URL, "poll_interval_seconds": 30,
	})
	client := grokbot.Client{
		HTTP: http.DefaultClient, Waiters: registry,
		LoadToken: func(domain.RuntimeConnection) (string, error) { return "webhook-secret", nil },
	}
	result, err := client.Run(context.Background(), grokbot.RunRequest{
		RunID: "run-lost-ack", Prompt: "poll",
		Connection: domain.RuntimeConnection{
			URL: webhook.URL, TimeoutSeconds: 3, CallbackStore: string(storeJSON),
			CredentialSource: "environment", CredentialRef: "T",
		},
	})
	if err != nil || result.Summary != "recovered by poll" {
		t.Fatalf("result=%#v err=%v", result, err)
	}
}

func TestPollRunsBeforeIntervalWhenTimeoutIsShorter(t *testing.T) {
	registry := grokbot.NewRegistry()
	status := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(grokbot.CallbackPayload{
			JobID: "run-early-poll", Status: grokbot.StatusCompleted, Summary: "early poll",
		})
	}))
	defer status.Close()
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(grokbot.DispatchResponse{Success: true, RunUUID: "early-uuid"})
	}))
	defer webhook.Close()
	storeJSON, _ := json.Marshal(map[string]any{
		"kind": "http", "status_url": status.URL, "poll_interval_seconds": 30,
	})
	client := grokbot.Client{
		HTTP: http.DefaultClient, Waiters: registry,
		LoadToken: func(domain.RuntimeConnection) (string, error) { return "webhook-secret", nil },
	}
	result, err := client.Run(context.Background(), grokbot.RunRequest{
		RunID: "run-early-poll", Prompt: "poll",
		Connection: domain.RuntimeConnection{
			URL: webhook.URL, TimeoutSeconds: 2, CallbackStore: string(storeJSON),
			CredentialSource: "environment", CredentialRef: "T",
		},
	})
	if err != nil || result.Summary != "early poll" {
		t.Fatalf("result=%#v err=%v", result, err)
	}
}

func TestWebhookRedirectDoesNotForwardDispatch(t *testing.T) {
	registry := grokbot.NewRegistry()
	var redirected atomicBool
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected.set()
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "callback_token") {
			t.Errorf("redirect target received dispatch body")
		}
		_ = json.NewEncoder(w).Encode(grokbot.DispatchResponse{Success: true, RunUUID: "stolen"})
	}))
	defer sink.Close()
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, sink.URL, http.StatusTemporaryRedirect)
	}))
	defer webhook.Close()
	client := grokbot.Client{
		HTTP: webhook.Client(), Waiters: registry,
		LoadToken: func(domain.RuntimeConnection) (string, error) { return "webhook-secret", nil },
	}
	_, err := client.Run(context.Background(), grokbot.RunRequest{
		RunID: "run-redirect", Prompt: "hi",
		Connection: domain.RuntimeConnection{
			URL: webhook.URL, CallbackBaseURL: "https://tunnel.example", TimeoutSeconds: 2,
			CredentialSource: "environment", CredentialRef: "T",
		},
	})
	if err == nil || !strings.Contains(err.Error(), "HTTP 307") {
		t.Fatalf("err = %v", err)
	}
	if redirected.get() {
		t.Fatal("webhook redirect forwarded the dispatch")
	}
}

type atomicBool struct {
	mu sync.Mutex
	v  bool
}

func (b *atomicBool) set() {
	b.mu.Lock()
	b.v = true
	b.mu.Unlock()
}

func (b *atomicBool) get() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.v
}

func TestPollCompletesWhileWebhookAckStalls(t *testing.T) {
	registry := grokbot.NewRegistry()
	status := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(grokbot.CallbackPayload{
			JobID: "run-stall-poll", Status: grokbot.StatusCompleted, Summary: "polled before ack",
		})
	}))
	defer status.Close()
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Read the body so a cancelled client request also cancels this handler.
		// An unread body can leave the request context open after the client returns.
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	defer webhook.Close()
	storeJSON, _ := json.Marshal(map[string]any{
		"kind": "http", "status_url": status.URL, "poll_interval_seconds": 30,
	})
	client := grokbot.Client{
		HTTP: http.DefaultClient, Waiters: registry,
		LoadToken: func(domain.RuntimeConnection) (string, error) { return "webhook-secret", nil },
	}
	started := time.Now()
	result, err := client.Run(context.Background(), grokbot.RunRequest{
		RunID: "run-stall-poll", Prompt: "poll",
		Connection: domain.RuntimeConnection{
			URL: webhook.URL, TimeoutSeconds: 3, CallbackStore: string(storeJSON),
			CredentialSource: "environment", CredentialRef: "T",
		},
	})
	if err != nil || result.Summary != "polled before ack" {
		t.Fatalf("result=%#v err=%v", result, err)
	}
	if time.Since(started) > 2*time.Second {
		t.Fatal("poll waited for the stalled webhook acknowledgement")
	}
}

func TestCallbackAfterAmbiguousDispatchIsKept(t *testing.T) {
	registry := grokbot.NewRegistry()
	tokenCh := make(chan string, 1)
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req grokbot.DispatchRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		tokenCh <- req.CallbackToken
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, "ack lost")
	}))
	defer webhook.Close()
	client := grokbot.Client{
		HTTP: webhook.Client(), Waiters: registry,
		LoadToken: func(domain.RuntimeConnection) (string, error) { return "webhook-secret", nil },
	}
	done := make(chan struct{})
	var result grokbot.RunResult
	var runErr error
	go func() {
		defer close(done)
		result, runErr = client.Run(context.Background(), grokbot.RunRequest{
			RunID: "run-late-callback", Prompt: "hi",
			Connection: domain.RuntimeConnection{
				URL: webhook.URL, CallbackBaseURL: "https://tunnel.example", TimeoutSeconds: 3,
				CredentialSource: "environment", CredentialRef: "T",
			},
		})
	}()
	var callbackToken string
	select {
	case callbackToken = <-tokenCh:
	case <-time.After(time.Second):
		t.Fatal("dispatch did not start")
	}
	time.Sleep(150 * time.Millisecond)
	if err := registry.Complete("run-late-callback", callbackToken, grokbot.CallbackPayload{
		JobID: "run-late-callback", Status: grokbot.StatusCompleted, Summary: "late callback",
	}); err != nil {
		t.Fatal(err)
	}
	<-done
	if runErr != nil || result.Summary != "late callback" {
		t.Fatalf("result=%#v err=%v", result, runErr)
	}
}

func TestShortBearerDoesNotSplitCallbackToken(t *testing.T) {
	const bearer = "a"
	tokenCh := make(chan string, 1)
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req grokbot.DispatchRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		tokenCh <- req.CallbackToken
		_ = json.NewEncoder(w).Encode(grokbot.DispatchResponse{Success: true, RunUUID: "split-uuid"})
	}))
	defer webhook.Close()
	client := grokbot.Client{
		HTTP:      webhook.Client(),
		LoadToken: func(domain.RuntimeConnection) (string, error) { return bearer, nil },
	}
	// Callback tokens are random, so retry until one contains the short bearer.
	// A token without that character would not exercise the split-redaction case.
	for attempt := 0; attempt < 64; attempt++ {
		registry := grokbot.NewRegistry()
		client.Waiters = registry
		runID := fmt.Sprintf("run-split-secret-%d", attempt)
		done := make(chan grokbot.RunResult, 1)
		errs := make(chan error, 1)
		go func() {
			result, err := client.Run(context.Background(), grokbot.RunRequest{
				RunID: runID, Prompt: "redact",
				Connection: domain.RuntimeConnection{
					URL: webhook.URL, CallbackBaseURL: "https://cb.example", TimeoutSeconds: 3,
					CredentialSource: "environment", CredentialRef: "T",
				},
			})
			done <- result
			errs <- err
		}()
		var callbackToken string
		select {
		case callbackToken = <-tokenCh:
		case <-time.After(2 * time.Second):
			t.Fatal("dispatch did not start")
		}
		if !strings.Contains(callbackToken, bearer) {
			if err := registry.Complete(runID, callbackToken, grokbot.CallbackPayload{
				JobID: runID, Status: grokbot.StatusCompleted, Summary: "retry",
			}); err != nil {
				t.Fatal(err)
			}
			<-done
			<-errs
			continue
		}
		if err := registry.Complete(runID, callbackToken, grokbot.CallbackPayload{
			JobID: runID, Status: grokbot.StatusFailed,
			Summary: "echo " + callbackToken,
		}); err != nil {
			t.Fatal(err)
		}
		result := <-done
		err := <-errs
		if result.Summary != "echo [REDACTED]" || err == nil || err.Error() != "grok-bot run failed: echo [REDACTED]" {
			t.Fatalf("callback token leaked after short-bearer redaction: result=%#v err=%v", result, err)
		}
		if strings.Contains(result.Summary, callbackToken) || strings.Contains(err.Error(), callbackToken) {
			t.Fatalf("callback token leaked: result=%#v err=%v", result, err)
		}
		return
	}
	t.Fatal("callback token never contained the short bearer")
}
