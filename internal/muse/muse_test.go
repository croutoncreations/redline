package muse

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/process"
)

func TestMuseWeekly(t *testing.T) {
	now := time.Unix(1800000000, 0).UTC()
	for _, test := range []struct {
		usage string
		want  float64
	}{
		{`"percentUsed":52,"resetsAt":1800100000`, 0.48},
		{`"percentUsed":100,"resetsAt":1800100000000`, 0},
		{`"percentUsed":0,"resetsAt":1800100000`, 1},
		{`"percentUsed":101,"resetsAt":1800100000`, -1},
		{`"percentUsed":-1,"resetsAt":1800100000`, -1},
		{`"percentUsed":44,"resetsAt":1799999999`, -1},
		{`"percentUsed":44,"resetsAt":1810000000`, -1},
		{`"percentUsed":44`, -1}, {`"resetsAt":1800100000`, -1},
	} {
		data := []byte("0:{}\n" + `1:{"success":true,"subscription":{"topupBalance":6000000,"usage":{` + test.usage + `}}}`)
		snap, err := parse(data, now)
		if test.want < 0 {
			if err == nil {
				t.Errorf("accepted %s", test.usage)
			}
			continue
		}
		if err != nil || snap.Validate() != nil || snap.Weekly.Remaining != test.want || snap.Weekly.ResetsAt.Unix() != 1800100000 || snap.Short != nil || len(snap.Allowances) != 1 || snap.Allowances[0].Remaining != test.want {
			t.Fatalf("%s: %#v %v", test.usage, snap, err)
		}
	}
}

func TestMuseCookies(t *testing.T) {
	jar := "#HttpOnly_.muse.ai\tTRUE\t/\tTRUE\t0\thatch_sess\tgood\nother.site\tFALSE\t/\tTRUE\t0\tother\tbad"
	if v, err := cookieHeader(jar); err != nil || v != "hatch_sess=good" {
		t.Fatal("unexpected cookie selection")
	}
	for _, raw := range []string{"", "hatch_sess=", "other=secret", "hatch_sess=secret\r\nOther: injected"} {
		if _, err := cookieHeader(raw); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal("unsafe cookie handling")
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMuseUsageAndIdentity(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dir := filepath.Join(home, ".config", "muse-cli")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cookies.txt"), []byte("hatch_sess=test"), 0600); err != nil {
		t.Fatal(err)
	}
	old := client.Transport
	actionCache.id = "stale"
	defer func() { client.Transport = old; actionCache.id = "" }()
	const id = "1234567890abcdef1234567890abcdef1234567890"
	var posts, discoveries int
	client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "muse.ai" || r.URL.Scheme != "https" {
			t.Fatal("wrong host")
		}
		wantCookie := "hatch_sess=test"
		if strings.HasPrefix(r.URL.Path, "/_next/") {
			wantCookie = ""
		}
		if r.Header.Get("Cookie") != wantCookie {
			t.Fatal("cookie scope")
		}
		res := &http.Response{StatusCode: 200, Header: http.Header{}}
		var body string
		switch r.URL.Path {
		case "/api/session":
			body = `{"vm_id":"personal"}`
		case "/_next/static/chunks/muse.js":
			body = `createServerReference("` + id + `",a,b,"fetchSubscriptionAction")`
		case "/":
			switch r.Header.Get("Next-Action") {
			case "":
				discoveries++
				body = "static/chunks/muse.js"
			case "stale":
				res.StatusCode = 409
			case id:
				posts++
				body = `1:{"success":true,"subscription":{"usage":{"percentUsed":50,"resetsAt":1800100000}}}`
			default:
				t.Fatal("wrong action")
			}
		default:
			t.Fatal("unexpected request")
		}
		res.Body = io.NopCloser(strings.NewReader(body))
		return res, nil
	})
	source := Source{Now: func() time.Time { return time.Unix(1800000000, 0) }}
	p := config.Provider{Provider: "muse", MuseIdentity: digest("different")}
	if _, _, err := source.Fetch(t.Context(), p); err == nil || posts != 0 {
		t.Fatal("account switch not refused")
	}
	p.MuseIdentity = digest("personal")
	for range 2 {
		snap, raw, err := source.Fetch(t.Context(), p)
		if err != nil || raw != nil || snap.Weekly.Remaining != 0.5 {
			t.Fatal("usage", err)
		}
	}
	if discoveries != 1 || posts != 2 {
		t.Fatal("cache must retain only the action ID")
	}
}

type cliRunner func(process.Command)

func (f cliRunner) Run(_ context.Context, c process.Command) (int, error) { f(c); return 0, nil }

func TestMuseSideChat(t *testing.T) {
	dir := t.TempDir()
	name := "muse-cli"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.WriteFile(filepath.Join(dir, name), nil, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	status := cliRunner(func(c process.Command) { fmt.Fprint(c.Stdout, `{"vm_id":"other","identity":"private"}`) })
	if err := Verify(t.Context(), status, digest("assistant")); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal("CLI account mismatch")
	}
	for _, test := range []struct {
		name, session, output string
		sends                 int
		want                  error
	}{
		{"success", `{"session_id":"chat"}`, `{"sent":true,"reply":{"role":"assistant","message_id":"m","text":"hi\nRLN-%s"}}`, 1, nil},
		{"no thread", `{}`, "", 0, errNoThread},
		{"main", `{"session_id":"main"}`, "", 0, errNoThread},
		{"timeout", `{"id":"chat"}`, `{"sent":true}`, 1, ErrUnconfirmed},
		{"wrong marker", `{"id":"chat"}`, `{"sent":true,"reply":{"role":"assistant","message_id":"m","text":"hi"}}`, 1, ErrUnconfirmed},
		{"bad output", `{"id":"chat"}`, "secret", 1, ErrUnconfirmed},
	} {
		t.Run(test.name, func(t *testing.T) {
			count := 0
			started := ""
			runner := cliRunner(func(c process.Command) {
				switch c.Args[0] {
				case "session-start":
					fmt.Fprint(c.Stdout, test.session)
				case "send":
					count++
					if started != "chat" || c.Args[1] != "--thread" || c.Args[2] != "chat" || c.Args[5] != "--" || !strings.HasPrefix(c.Args[6], "--help\n") {
						t.Fatal("unsafe send")
					}
					fmt.Fprint(c.Stdout, strings.ReplaceAll(test.output, "%s", digest("run")[:12]))
				default:
					t.Fatal("unexpected command")
				}
			})
			got, err := send(t.Context(), runner, "run", "--help", func(id string) error { started = id; return nil })
			if count != test.sends || !errors.Is(err, test.want) || (err == nil && got != "hi") {
				t.Fatalf("sends %d, got %q err=%v", count, got, err)
			}
		})
	}
}
