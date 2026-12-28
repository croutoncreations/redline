package cli_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/cli"
)

// Flag parsing stops at the first stray argument, so every flag after it is
// silently dropped. A command must refuse to act rather than run without them.
func TestCommandsRejectStrayArguments(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		http.Error(w, `{"error":"unexpected request"}`, http.StatusTeapot)
	}))
	defer server.Close()

	// A missing config keeps serve and token rotate away from real state.
	config := filepath.Join(t.TempDir(), "redline.yaml")

	for _, command := range []string{
		"health stray --window 1h",
		"status --provider p stray --json",
		"decision --provider p stray --json",
		"calibration --provider p stray",
		"token sync --provider p stray",
		"token rotate stray",
		"candidates --provider p stray",
		"scheduler history --provider p stray",
		"scheduler attempts --provider p stray",
		"scheduler evaluate --provider p stray --revision abc",
		"scheduler execute --provider p stray --revision abc",
		"metrics launch stray --days 7",
		"run events id stray --limit 1",
		"run logs id stray --stream stderr",
		"run watch --jsonl stray --count 1",
		"pair --qr stray --relay-only",
		"serve stray --listen 127.0.0.1:0",
		// An unusable listen address stops demo serve if the check is missing.
		"demo serve --listen invalid stray",
		"account profiles stray --json",
		"account add-profile id stray --dry-run",
		"account add-openai-credits id stray --dry-run",
		"account add-claude-credits id stray --dry-run",
		"task list stray",
		"profile list stray",
		"run list stray --json",
		"run show id stray",
		"scheduler status stray",
		"account list stray --json",
		"account discover claude stray --json",
	} {
		t.Run(command, func(t *testing.T) {
			requests.Store(0)
			var stdout, stderr bytes.Buffer
			args := append([]string{"--config", config, "--api", server.URL}, strings.Fields(command)...)
			if exit := cli.Run(args, &stdout, &stderr, time.Now); exit == 0 {
				t.Errorf("exit = 0, want failure")
			}
			if !strings.Contains(stderr.String(), `unexpected argument "stray"`) {
				t.Errorf("stderr = %q, want it to name the stray argument", stderr.String())
			}
			if got := requests.Load(); got != 0 {
				t.Errorf("sent %d requests, want none", got)
			}
		})
	}
}

// These commands always read the same thing, so a flag such as --limit used to
// be dropped and the unfiltered result printed with exit status 0.
func TestReadCommandsRejectUnknownFlags(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		http.Error(w, `{"error":"unexpected request"}`, http.StatusTeapot)
	}))
	defer server.Close()

	for _, command := range []string{
		"task list --state queued",
		"profile list --provider p",
		"run list --limit 200",
		"run show id --bogus",
		"scheduler status --provider p",
	} {
		t.Run(command, func(t *testing.T) {
			requests.Store(0)
			var stdout, stderr bytes.Buffer
			args := append([]string{"--api", server.URL}, strings.Fields(command)...)
			if exit := cli.Run(args, &stdout, &stderr, time.Now); exit == 0 {
				t.Errorf("exit = 0, want failure")
			}
			if !strings.Contains(stderr.String(), "flag provided but not defined") {
				t.Errorf("stderr = %q, want it to name the unknown flag", stderr.String())
			}
			if got := requests.Load(); got != 0 {
				t.Errorf("sent %d requests, want none", got)
			}
		})
	}
}

// Output is always JSON, but scripts may pass --json out of habit; that has
// always worked and must keep working.
func TestReadCommandsStillAcceptJSONFlag(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		http.Error(w, `{"error":"reached"}`, http.StatusTeapot)
	}))
	defer server.Close()

	for _, command := range []string{
		"task list --json", "profile list --json", "run list --json",
		"run show id --json", "scheduler status --json",
	} {
		t.Run(command, func(t *testing.T) {
			requests.Store(0)
			var stdout, stderr bytes.Buffer
			args := append([]string{"--api", server.URL}, strings.Fields(command)...)
			cli.Run(args, &stdout, &stderr, time.Now)
			if got := requests.Load(); got != 1 {
				t.Errorf("sent %d requests, want 1; stderr = %q", got, stderr.String())
			}
		})
	}
}
