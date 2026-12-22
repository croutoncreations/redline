package api

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
)

// A push secret that cannot be loaded does not stop the service, so the
// startup log is the only place that says why no device is being woken.
func TestPushStartupFailureLogsCause(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(previous)

	service := configuredNotifier(config.Config{Push: config.Push{RelayURL: "https://relay.example", AuthTokenFile: path}}, nil, time.Now)
	service.Push.Dispatch(t.Context(), 1, "run.failed", false)
	service.Push.Close()
	log.SetOutput(previous)

	for _, want := range []string{
		"push disabled until restart: push.auth_token_file is empty",
		"push not configured: the push settings failed to load at startup",
	} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("logs %q do not mention %q", logs.String(), want)
		}
	}
	if count := strings.Count(logs.String(), "push.auth_token_file is empty"); count != 1 {
		t.Errorf("load failure logged %d times, want once", count)
	}
}
