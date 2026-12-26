package cli_test

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/cli"
)

// --json changes how discovery is printed, not whether it succeeded: a script
// must not read "OpenUsage is not reachable" as a successful empty result.
func TestAccountDiscoverExitStatusIsTheSameWithJSON(t *testing.T) {
	for _, tc := range []struct {
		name, response string
		want           int
	}{
		{"discovery failed", `{"error":"OpenUsage is not reachable: connection refused","cards":[]}`, 1},
		{"no cards", `{"cards":[]}`, 0},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, tc.response)
		}))
		for _, extra := range [][]string{nil, {"--json"}} {
			args := append([]string{"--api", server.URL, "account", "discover", "claude"}, extra...)
			var stdout, stderr bytes.Buffer
			code := cli.RunWithInput(args, strings.NewReader(""), &stdout, &stderr, time.Now)
			if code != tc.want {
				t.Errorf("%s %v: exit = %d, want %d (stdout %q, stderr %q)", tc.name, extra, code, tc.want, &stdout, &stderr)
			}
			// The JSON document is still printed, so callers can read the error.
			if extra != nil && !strings.Contains(stdout.String(), `"cards"`) {
				t.Errorf("%s: JSON output missing: %q", tc.name, &stdout)
			}
		}
		server.Close()
	}
}
