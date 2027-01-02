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
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/process"
)

type runnerFunc func(process.Command) (int, error)

func (f runnerFunc) Run(_ context.Context, c process.Command) (int, error) { return f(c) }

// fakeMuse isolates the login, muse.ai and muse-cli that Submit consults. The
// zero value of each override is a linked, signed-in account with allowance.
type fakeMuse struct {
	signedOut   bool
	webVM       string // vm_id of the signed-in web session
	percentUsed int
	usageStatus int

	cliVM       string
	exitOn      string // muse-cli subcommand that exits 1
	errorOn     string // muse-cli subcommand the runner cannot complete
	subcommands []string
}

func newFakeMuse(t *testing.T) *fakeMuse {
	t.Helper()
	f := &fakeMuse{webVM: "assistant", cliVM: "assistant", percentUsed: 50, usageStatus: 200}

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	name := "muse-cli"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, name), nil, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	oldTransport := client.Transport
	actionCache.id = "action"
	t.Cleanup(func() { client.Transport = oldTransport; actionCache.id = "" })
	client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		status, body := 200, ""
		switch {
		case r.URL.Path == "/api/session":
			body = fmt.Sprintf(`{"vm_id":%q}`, f.webVM)
		case r.URL.Path == "/" && r.Header.Get("Next-Action") == "action":
			status = f.usageStatus
			body = fmt.Sprintf(`1:{"success":true,"subscription":{"usage":{"percentUsed":%d,"resetsAt":%d}}}`,
				f.percentUsed, time.Now().Add(24*time.Hour).Unix())
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			status = 404
		}
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	return f
}

func (f *fakeMuse) submit(t *testing.T, expected string, started func(string) error) (string, error) {
	t.Helper()
	if !f.signedOut {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(home, ".config", "muse-cli")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "cookies.txt"), []byte("hatch_sess=test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	runner := runnerFunc(func(c process.Command) (int, error) {
		for _, entry := range c.Env {
			if strings.HasPrefix(entry, "MUSE_VM_ID=") || strings.HasPrefix(entry, "MUSE_NODE_ID=") {
				t.Errorf("muse-cli %s inherited a VM override: %s", c.Args[0], entry)
			}
		}
		command := c.Args[0]
		f.subcommands = append(f.subcommands, command)
		switch command {
		case "status":
			fmt.Fprintf(c.Stdout, `{"vm_id":%q}`, f.cliVM)
		case "session-start":
			fmt.Fprint(c.Stdout, `{"session_id":"chat"}`)
		case "send":
			fmt.Fprintf(c.Stdout, `{"sent":true,"reply":{"role":"assistant","message_id":"m","text":"done\nRLN-%s"}}`, digest("run")[:12])
		}
		if command == f.errorOn {
			return 0, errors.New("private runner detail")
		}
		if command == f.exitOn {
			return 1, nil
		}
		return 0, nil
	})
	return Submit(t.Context(), runner, expected, "run", "prompt", started)
}

// A job must reach Muse only when the linked assistant is verified on both the
// web session and muse-cli and has weekly allowance left.
func TestSubmitSendsNothingUnlessAccountAndAllowanceAreVerified(t *testing.T) {
	linked := digest("assistant")
	for _, test := range []struct {
		name     string
		expected string
		setup    func(*fakeMuse)
		wantErr  string
		wantCLI  []string
	}{
		{"not linked", "", func(*fakeMuse) {}, "link a Muse account", nil},
		{"signed out", linked, func(f *fakeMuse) { f.signedOut = true }, "Muse session unavailable", nil},
		{"web session is another assistant", linked, func(f *fakeMuse) { f.webVM = "other" }, "Muse assistant changed", nil},
		{"usage unreadable", linked, func(f *fakeMuse) { f.usageStatus = 500 }, "HTTP 500", nil},
		{"weekly allowance exhausted", linked, func(f *fakeMuse) { f.percentUsed = 100 }, "allowance exhausted", nil},
		{"CLI is another assistant", linked, func(f *fakeMuse) { f.cliVM = "other" }, "not connected to the linked", []string{"status"}},
		{"CLI reports no assistant", linked, func(f *fakeMuse) { f.cliVM = "" }, "not connected to the linked", []string{"status"}},
		{"CLI status exits nonzero", linked, func(f *fakeMuse) { f.exitOn = "status" }, "muse-cli status failed", []string{"status"}},
		{"session start exits nonzero", linked, func(f *fakeMuse) { f.exitOn = "session-start" }, "muse-cli session-start failed", []string{"status", "session-start"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("MUSE_VM_ID", "override")
			t.Setenv("MUSE_NODE_ID", "override")
			f := newFakeMuse(t)
			test.setup(f)
			reply, err := f.submit(t, test.expected, nil)
			if err == nil || !strings.Contains(err.Error(), test.wantErr) || reply != "" {
				t.Fatalf("reply=%q err=%v, want error containing %q", reply, err, test.wantErr)
			}
			// Nothing was sent, so the run must not be reported as possibly accepted.
			if errors.Is(err, ErrUnconfirmed) {
				t.Fatalf("unsent job reported as unconfirmed: %v", err)
			}
			if !slices.Equal(f.subcommands, test.wantCLI) {
				t.Fatalf("muse-cli ran %v, want %v", f.subcommands, test.wantCLI)
			}
		})
	}
}

func TestSubmitSendsOnceAfterVerifyingAccount(t *testing.T) {
	t.Setenv("MUSE_VM_ID", "override")
	t.Setenv("MUSE_NODE_ID", "override")
	f := newFakeMuse(t)
	var thread string
	reply, err := f.submit(t, digest("assistant"), func(id string) error { thread = id; return nil })
	if err != nil || reply != "done" || thread != "chat" {
		t.Fatalf("reply=%q thread=%q err=%v", reply, thread, err)
	}
	if want := []string{"status", "session-start", "send"}; !slices.Equal(f.subcommands, want) {
		t.Fatalf("muse-cli ran %v, want %v", f.subcommands, want)
	}
}

// If the side chat ID cannot be saved, sending would start work that Redline
// cannot find again, and a retry would send it twice.
func TestSubmitDoesNotSendWhenSideChatCannotBeRecorded(t *testing.T) {
	f := newFakeMuse(t)
	saveErr := errors.New("database is locked")
	_, err := f.submit(t, digest("assistant"), func(string) error { return saveErr })
	if !errors.Is(err, saveErr) {
		t.Fatalf("err=%v, want %v", err, saveErr)
	}
	if want := []string{"status", "session-start"}; !slices.Equal(f.subcommands, want) {
		t.Fatalf("muse-cli ran %v, want %v", f.subcommands, want)
	}
}

// Once send has been attempted it may have been accepted, even if muse-cli
// printed a complete reply before failing. It must be unconfirmed, not retried.
func TestSubmitReportsFailedSendAsUnconfirmed(t *testing.T) {
	for name, setup := range map[string]func(*fakeMuse){
		"nonzero exit": func(f *fakeMuse) { f.exitOn = "send" },
		"runner error": func(f *fakeMuse) { f.errorOn = "send" },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeMuse(t)
			setup(f)
			reply, err := f.submit(t, digest("assistant"), nil)
			if !errors.Is(err, ErrUnconfirmed) || reply != "" {
				t.Fatalf("reply=%q err=%v, want ErrUnconfirmed", reply, err)
			}
			if want := []string{"status", "session-start", "send"}; !slices.Equal(f.subcommands, want) {
				t.Fatalf("muse-cli ran %v, want %v", f.subcommands, want)
			}
		})
	}
}
