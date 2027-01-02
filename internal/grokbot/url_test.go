package grokbot_test

import (
	"testing"

	"github.com/croutoncreations/redline/internal/grokbot"
)

func TestValidateTransportURLs(t *testing.T) {
	if err := grokbot.ValidateWebhookURL("https://api2.cursor.sh/automations/webhook/example"); err != nil {
		t.Fatal(err)
	}
	if err := grokbot.ValidateWebhookURL("http://127.0.0.1:9/hook"); err != nil {
		t.Fatal(err)
	}
	if err := grokbot.ValidateWebhookURL("http://localhost/hook"); err != nil {
		t.Fatal(err)
	}
	if err := grokbot.ValidateWebhookURL("http://webhook.example/hook"); err == nil {
		t.Fatal("expected cleartext remote webhook to be rejected")
	}
	if err := grokbot.ValidateStatusURL("http://status.example/job"); err == nil {
		t.Fatal("expected cleartext remote status URL to be rejected")
	}
	if err := grokbot.ValidateCallbackOrigin("https://tunnel.example/"); err != nil {
		t.Fatal(err)
	}
	if err := grokbot.ValidateCallbackOrigin("https://tunnel.example?source=grok"); err == nil {
		t.Fatal("expected callback origin query to be rejected")
	}
	if err := grokbot.ValidateCallbackOrigin("https://tunnel.example?"); err == nil {
		t.Fatal("expected empty callback origin query to be rejected")
	}
	if err := grokbot.ValidateCallbackOrigin("https://tunnel.example#"); err == nil {
		t.Fatal("expected empty callback origin fragment to be rejected")
	}
	if err := grokbot.ValidateCallbackOrigin("https://tunnel.example/redline"); err == nil {
		t.Fatal("expected callback origin path to be rejected")
	}
}
