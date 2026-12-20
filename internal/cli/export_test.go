package cli

import (
	"net/http"
	"testing"

	"github.com/croutoncreations/redline/internal/agyusage"
)

// UseAgyForTest replaces the agy CLI that add-antigravity finds and runs.
func UseAgyForTest(t testing.TB, path string, run agyusage.Runner) {
	t.Helper()
	previousRun, previousLook := agyRunner, agyLookPath
	agyRunner = run
	agyLookPath = func(string) (string, error) { return path, nil }
	t.Cleanup(func() { agyRunner, agyLookPath = previousRun, previousLook })
}

// UseConsoleForTest points the Claude Console organization lookup at a test
// server for the rest of the test.
func UseConsoleForTest(t testing.TB, baseURL string, client *http.Client) {
	t.Helper()
	previous := consoleClient
	consoleClient.BaseURL, consoleClient.HTTPClient = baseURL, client
	t.Cleanup(func() { consoleClient = previous })
}

func init() {
	// Sign-in polling waits for a person in production; tests poll at once.
	relaySignInPollInterval = 0
}
