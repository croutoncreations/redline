package cli_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/cli"
)

func TestResetFiresaleSelectsProvider(t *testing.T) {
	const both = `{"announcement":{"key":"c"},"firesale":{"active":true,"announcement_key":"c"},"antigravity":{"announcement":{"key":"a"},"firesale":{"active":true,"announcement_key":"a"}}}`
	const antigravityOnly = `{"firesale":{},"antigravity":{"announcement":{"key":"a"},"firesale":{"active":true,"announcement_key":"a"}}}`
	const codexOnly = `{"announcement":{"key":"c"},"firesale":{"active":true,"announcement_key":"c"}}`
	for name, tc := range map[string]struct {
		state string
		args  []string
		code  int
		post  bool
		key   string
	}{
		"start defaults to codex":        {both, []string{"start"}, 0, true, "c"},
		"start antigravity":              {both, []string{"start", "--provider", "antigravity"}, 0, true, "a"},
		"start antigravity unmonitored":  {codexOnly, []string{"start", "--provider", "antigravity"}, 1, false, ""},
		"stop defaults to every sale":    {both, []string{"stop"}, 0, true, ""},
		"stop finds the antigravity one": {antigravityOnly, []string{"stop"}, 0, true, "a"},
		"stop one provider":              {both, []string{"stop", "--provider", "antigravity"}, 0, true, "a"},
		"stop leaves the other alone":    {codexOnly, []string{"stop", "--provider", "antigravity"}, 0, false, ""},
		"unknown provider":               {both, []string{"start", "--provider", "claude"}, 1, false, ""},
	} {
		t.Run(name, func(t *testing.T) {
			posted, key := false, ""
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "GET" {
					w.Write([]byte(tc.state))
					return
				}
				var body map[string]string
				json.NewDecoder(r.Body).Decode(&body)
				posted, key = true, body["announcement_key"]
				w.Write([]byte(`{}`))
			}))
			defer server.Close()
			var out, errOut bytes.Buffer
			code := cli.Run(append([]string{"--api", server.URL, "reset", "firesale"}, tc.args...), &out, &errOut, time.Now)
			if code != tc.code || posted != tc.post || key != tc.key {
				t.Fatalf("code=%d posted=%v key=%q stderr=%s", code, posted, key, &errOut)
			}
		})
	}
}
