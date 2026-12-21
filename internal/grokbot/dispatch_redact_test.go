package grokbot

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestRedactSecretsReplacesLongerSecretFirst(t *testing.T) {
	const bearer = "a"
	const callbackToken = "callback-token-with-a"
	got := redactSecrets("echo "+callbackToken, bearer, callbackToken)
	if got != "echo [REDACTED]" {
		t.Fatalf("redacted = %q", got)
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
