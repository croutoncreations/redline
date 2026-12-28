package core

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// followupCall is one request a follow-up method should make.
type followupCall struct {
	name   string
	call   func(*Client) (string, error)
	method string
	path   string
	body   string
}

func followupCalls() []followupCall {
	return []followupCall{
		{"list open", func(c *Client) (string, error) { return c.ListFollowups("") }, "GET", "/v1/followups", ""},
		{"list states", func(c *Client) (string, error) { return c.ListFollowups("snoozed,queued") }, "GET", "/v1/followups?state=snoozed%2Cqueued", ""},
		{"summary", func(c *Client) (string, error) { return c.FollowupSummary() }, "GET", "/v1/followups/summary", ""},
		{"read all", func(c *Client) (string, error) { return c.MarkFollowupsRead(true, "") }, "POST", "/v1/followups/read", `{"all":true}`},
		{"read run", func(c *Client) (string, error) { return c.MarkFollowupsRead(false, "run-1") }, "POST", "/v1/followups/read", `{"run":"run-1"}`},
		{"read one", func(c *Client) (string, error) { return c.MarkFollowupRead("fu1") }, "POST", "/v1/followups/read", `{"ids":["fu1"]}`},
		{"targets", func(c *Client) (string, error) { return c.FollowupTargets("fu/1") }, "GET", "/v1/followups/fu%2F1/targets", ""},
		{"queue default", func(c *Client) (string, error) { return c.QueueFollowup("fu1", "", "", "", false, false) }, "POST", "/v1/followups/fu1/queue", `{}`},
		{"queue chosen", func(c *Client) (string, error) { return c.QueueFollowup("fu1", "p2", "edited", "note", true, true) },
			"POST", "/v1/followups/fu1/queue", `{"note":"note","now":true,"profile_id":"p2","prompt":"edited","reviewed":true}`},
		{"dismiss", func(c *Client) (string, error) { return c.DismissFollowup("fu1", "dup") }, "POST", "/v1/followups/fu1/dismiss", `{"reason":"dup"}`},
		{"dismiss without reason", func(c *Client) (string, error) { return c.DismissFollowup("fu1", "") }, "POST", "/v1/followups/fu1/dismiss", `{}`},
		{"snooze", func(c *Client) (string, error) { return c.SnoozeFollowup("fu1", "3d") }, "POST", "/v1/followups/fu1/snooze", `{"for":"3d"}`},
		{"save prompt", func(c *Client) (string, error) { return c.SaveFollowupPrompt("fu1", "new prompt") }, "PATCH", "/v1/followups/fu1", `{"prompt":"new prompt"}`},
		{"reset prompt", func(c *Client) (string, error) { return c.ResetFollowupPrompt("fu1") }, "POST", "/v1/followups/fu1/reset-prompt", ""},
		{"undo", func(c *Client) (string, error) { return c.UndoFollowup("fu1") }, "POST", "/v1/followups/fu1/undo", ""},
		{"restore", func(c *Client) (string, error) { return c.RestoreFollowup("fu1") }, "POST", "/v1/followups/fu1/restore", ""},
		{"settings", func(c *Client) (string, error) { return c.FollowupSettings() }, "GET", "/v1/settings/followups", ""},
	}
}

func TestFollowupCallsDirectAndRelay(t *testing.T) {
	const answer = `{"id":"fu1","state":"proposed"}`
	for _, relayed := range []bool{false, true} {
		for _, want := range followupCalls() {
			t.Run(map[bool]string{false: "direct ", true: "relay "}[relayed]+want.name, func(t *testing.T) {
				var method, path, body string
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Header.Get("Authorization") != "Bearer phone" {
						t.Error("missing credential")
					}
					raw, _ := io.ReadAll(r.Body)
					method, path, body = r.Method, r.URL.RequestURI(), string(raw)
					_, _ = w.Write([]byte(answer))
				}))
				defer server.Close()
				client := NewClient(server.URL, "phone")
				if relayed {
					server.Close() // a real transport failure must fall back
					client.SetRelayFallback(RelayFallbackWithStatus(func(m, p, b string) (int, string, error) {
						method, path, body = m, p, b
						return 200, answer, nil
					}))
				}
				got, err := want.call(client)
				if err != nil {
					t.Fatal(err)
				}
				if got != answer {
					t.Fatalf("answer not passed through: %s", got)
				}
				if method != want.method || path != want.path {
					t.Fatalf("got %s %s, want %s %s", method, path, want.method, want.path)
				}
				if !sameJSON(body, want.body) {
					t.Fatalf("body %q, want %q", body, want.body)
				}
			})
		}
	}
}

func sameJSON(a, b string) bool {
	if a == "" || b == "" {
		return a == b
	}
	var left, right any
	if json.Unmarshal([]byte(a), &left) != nil || json.Unmarshal([]byte(b), &right) != nil {
		return false
	}
	l, _ := json.Marshal(left)
	r, _ := json.Marshal(right)
	return string(l) == string(r)
}

func TestFollowupErrorsCarryTheDesktopsReason(t *testing.T) {
	client := NewClient("", "phone")
	status := http.StatusConflict
	client.SetRelayFallback(RelayFallbackWithStatus(func(_, _, _ string) (int, string, error) {
		return status, `{"error":"follow-up is queued"}`, nil
	}))
	_, err := client.UndoFollowup("fu1")
	if err == nil || FollowupErrorMessage(err) != "follow-up is queued" {
		t.Fatalf("want the desktop's reason, got %v", err)
	}
	status = http.StatusUnauthorized
	if _, err := client.QueueFollowup("fu1", "", "", "", false, false); !IsUnauthorized(err) {
		t.Fatalf("want auth error, got %v", err)
	}
	status = http.StatusNotFound
	if _, err := client.FollowupSummary(); !IsNotFound(err) {
		t.Fatalf("older desktop must read as not found, got %v", err)
	}
}

func TestFollowupCallsRejectMissingIDs(t *testing.T) {
	client := NewClient("", "phone")
	client.SetRelayFallback(RelayFallbackWithStatus(func(_, _, _ string) (int, string, error) {
		t.Error("an empty id must not reach the desktop")
		return 200, `{}`, nil
	}))
	for _, call := range []func() (string, error){
		func() (string, error) { return client.FollowupTargets(" ") },
		func() (string, error) { return client.QueueFollowup("", "", "", "", false, false) },
		func() (string, error) { return client.DismissFollowup("", "") },
		func() (string, error) { return client.SnoozeFollowup("", "1d") },
		func() (string, error) { return client.SnoozeFollowup("fu1", "") },
		func() (string, error) { return client.SaveFollowupPrompt("", "p") },
		func() (string, error) { return client.ResetFollowupPrompt("") },
		func() (string, error) { return client.UndoFollowup("") },
		func() (string, error) { return client.RestoreFollowup("") },
		func() (string, error) { return client.MarkFollowupsRead(false, "") },
	} {
		if _, err := call(); err == nil {
			t.Fatal("missing id accepted")
		}
	}
}
