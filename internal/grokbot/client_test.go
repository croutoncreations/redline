package grokbot_test

import (
	"context"
	"encoding/json"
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
		LoadToken: func(domain.RuntimeConnection) (string, error) { return "secret", nil },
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
				LoadToken: func(domain.RuntimeConnection) (string, error) { return "s", nil },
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

func TestDispatchErrorBodyRedactsSecrets(t *testing.T) {
	registry := grokbot.NewRegistry()
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req grokbot.DispatchRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.WriteHeader(http.StatusBadGateway)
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
		LoadToken: func(domain.RuntimeConnection) (string, error) { return "s", nil },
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
		LoadToken: func(domain.RuntimeConnection) (string, error) { return "s", nil },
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
