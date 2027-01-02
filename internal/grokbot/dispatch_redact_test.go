package grokbot

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestCallbackStoreSecretsCollectsStatusURLToken(t *testing.T) {
	const secret = "callback-store-secret"
	raw := `{"kind":"http","status_url":"https://status.example/jobs/abc?token=` + secret + `"}`
	got := strings.Join(callbackStoreSecrets(raw), "\n")
	if !strings.Contains(got, secret) {
		t.Fatalf("secrets = %q", got)
	}
	for _, secret := range callbackStoreSecrets(`{"kind":"http"}`) {
		if secret == "http" {
			t.Fatal("ordinary callback_store value was treated as a secret")
		}
	}
}

func TestRedactSecretsReplacesLongerSecretFirst(t *testing.T) {
	const bearer = "a"
	const callbackToken = "callback-token-with-a"
	got := redactSecrets("echo "+callbackToken, bearer, callbackToken)
	if got != "echo [REDACTED]" {
		t.Fatalf("redacted = %q", got)
	}
}

func TestDispatchErrorBodyRedactsEncodedCallbackStoreSecret(t *testing.T) {
	statusURL := "https://status.example/job?token=abc%26def&x=1"
	storeJSON := `{"kind":"http","status_url":"` + statusURL + `"}`
	secrets := callbackStoreSecrets(storeJSON)
	client := Client{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		body, readErr := io.ReadAll(req.Body)
		if readErr != nil {
			return nil, readErr
		}
		return &http.Response{
			StatusCode: http.StatusBadRequest,
			Body:       io.NopCloser(bytes.NewReader(body)),
			Header:     make(http.Header),
		}, nil
	})}}
	_, err := client.dispatch(context.Background(), "https://webhook.example/hook", "webhook-secret", DispatchRequest{
		JobID: "run-encoded-store", CallbackStore: map[string]any{"kind": "http", "status_url": statusURL},
	}, secrets...)
	if err == nil {
		t.Fatal("expected dispatch rejection")
	}
	if strings.Contains(err.Error(), "abc%26def") || strings.Contains(err.Error(), `abc&def`) || strings.Contains(err.Error(), `abc\u0026def`) {
		t.Fatalf("encoded callback_store secret leaked in error: %v", err)
	}
	fragment := redactSecrets(`token=abc%26def\u0026x=1`, secrets...)
	if strings.Contains(fragment, "abc%26def") || strings.Contains(fragment, `abc&def`) {
		t.Fatalf("encoded callback_store fragment leaked: %q", fragment)
	}
}

func TestDispatchErrorBodyRedactsHTMLEscapedCallbackStoreSecret(t *testing.T) {
	const secret = "abc&def-secret"
	statusURL := "https://status.example/job?token=abc%26def-secret"
	storeJSON := `{"kind":"http","status_url":"` + statusURL + `"}`
	secrets := callbackStoreSecrets(storeJSON)
	for _, escaped := range []string{"abc&amp;def-secret", "abc&amp;amp;def-secret", "abc&#38;def-secret", "abc&#x26;def-secret"} {
		client := Client{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			_, _ = io.Copy(io.Discard, req.Body)
			return &http.Response{
				StatusCode: http.StatusBadRequest,
				Body:       io.NopCloser(strings.NewReader("rejected token=" + escaped)),
				Header:     make(http.Header),
			}, nil
		})}}
		_, err := client.dispatch(context.Background(), "https://webhook.example/hook", "webhook-secret", DispatchRequest{
			JobID: "run-html-store", CallbackStore: map[string]any{"kind": "http", "status_url": statusURL},
		}, secrets...)
		if err == nil {
			t.Fatal("expected dispatch rejection")
		}
		if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "abc%26def-secret") || strings.Contains(err.Error(), `abc\u0026def-secret`) || strings.Contains(err.Error(), escaped) {
			t.Fatalf("HTML-escaped callback_store secret leaked in error: %v", err)
		}
	}
}

func TestDispatchErrorBodyRedactsBase64CallbackStoreSecret(t *testing.T) {
	const secret = "callback-store-secret"
	statusURL := "https://status.example/job?token=" + secret
	storeJSON := `{"kind":"http","status_url":"` + statusURL + `"}`
	secrets := callbackStoreSecrets(storeJSON)
	encoded := "Y2FsbGJhY2stc3RvcmUtc2VjcmV0"
	client := Client{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		_, _ = io.Copy(io.Discard, req.Body)
		return &http.Response{
			StatusCode: http.StatusBadRequest,
			Body:       io.NopCloser(strings.NewReader("rejected token=" + encoded)),
			Header:     make(http.Header),
		}, nil
	})}}
	_, err := client.dispatch(context.Background(), "https://webhook.example/hook", "webhook-secret", DispatchRequest{
		JobID: "run-base64-store", CallbackStore: map[string]any{"kind": "http", "status_url": statusURL},
	}, secrets...)
	if err == nil {
		t.Fatal("expected dispatch rejection")
	}
	if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), encoded) {
		t.Fatalf("base64 callback_store secret leaked in error: %v", err)
	}
}

func TestRemoteRunResultRedactsStatusURLPathSecret(t *testing.T) {
	const secret = "capability-secret-123"
	statusURL := "https://status.example/jobs/" + secret
	secrets := callbackStoreSecrets(`{"kind":"http","status_url":"` + statusURL + `"}`)
	if !strings.Contains(strings.Join(secrets, "\n"), secret) {
		t.Fatalf("path secret was not collected: %q", secrets)
	}
	result, err := resultFromPayload("run-path-summary", CallbackPayload{
		JobID: "run-path-summary", Status: StatusCompleted, Summary: "done " + secret,
	}, secrets...)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(result.Summary, secret) {
		t.Fatalf("path secret leaked in summary: %q", result.Summary)
	}
	client := Client{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		_, _ = io.Copy(io.Discard, req.Body)
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"success":true,"runUuid":"` + secret + `"}`)),
			Header:     make(http.Header),
		}, nil
	})}}
	runUUID, err := client.dispatch(context.Background(), "https://webhook.example/hook", "webhook-secret", DispatchRequest{
		JobID: "run-path-uuid", CallbackStore: map[string]any{"kind": "http", "status_url": statusURL},
	}, secrets...)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(runUUID, secret) {
		t.Fatalf("path secret leaked in runUuid: %q", runUUID)
	}
}

func TestCallbackSummaryRedactsBase64CallbackStoreSecret(t *testing.T) {
	const secret = "callback-store-secret"
	secrets := callbackStoreSecrets(`{"kind":"http","status_url":"https://status.example/job?token=` + secret + `"}`)
	result, err := resultFromPayload("run-base64-summary", CallbackPayload{
		JobID: "run-base64-summary", Status: StatusCompleted, Summary: "done Y2FsbGJhY2stc3RvcmUtc2VjcmV0",
	}, secrets...)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(result.Summary, secret) || strings.Contains(result.Summary, "Y2FsbGJhY2stc3RvcmUtc2VjcmV0") {
		t.Fatalf("base64 callback_store secret leaked in summary: %q", result.Summary)
	}
}

func TestDispatchRedactsTransportErrorSecrets(t *testing.T) {
	const bearer = "webhook-secret"
	const callbackToken = "callback-secret-value"
	client := Client{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		_, _ = io.Copy(io.Discard, req.Body)
		return nil, fmt.Errorf("dial failed for %s and %s", bearer, callbackToken)
	})}}
	_, err := client.dispatch(context.Background(), "https://webhook.example/hook", bearer, DispatchRequest{
		JobID: "run-redact-dispatch", CallbackToken: callbackToken,
	})
	if err == nil {
		t.Fatal("expected transport error")
	}
	if strings.Contains(err.Error(), bearer) || strings.Contains(err.Error(), callbackToken) {
		t.Fatalf("dispatch error leaked a secret: %v", err)
	}
	if !strings.Contains(err.Error(), "[REDACTED]") {
		t.Fatalf("dispatch error = %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
