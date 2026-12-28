package muse

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/process"
)

// A GUI-launched service often lacks ~/.local/bin on PATH.
func binary() string {
	if path, err := exec.LookPath("muse-cli"); err == nil {
		return path
	}
	if home, err := os.UserHomeDir(); err == nil {
		if path, err := exec.LookPath(filepath.Join(home, ".local", "bin", "muse-cli")); err == nil {
			return path
		}
	}
	return ""
}

func Installed() bool { return binary() != "" }

func call(ctx context.Context, runner process.Runner, dst any, args ...string) error {
	path := binary()
	if path == "" {
		return errors.New(Guidance)
	}
	var output bytes.Buffer
	cmd := process.Command{Name: path, Args: args, Stdout: &output, Env: process.WithoutVariables(runtime.GOOS, process.ServiceEnvironment(), "MUSE_VM_ID", "MUSE_NODE_ID")}
	code, err := runner.Run(ctx, cmd)
	// The CLI may include private account data in errors and status output.
	if err != nil || code != 0 || json.Unmarshal(output.Bytes(), dst) != nil {
		return fmt.Errorf("muse-cli %s failed. %s", args[0], Guidance)
	}
	return nil
}

func Verify(ctx context.Context, runner process.Runner, expected string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var status struct {
		VM string `json:"vm_id"`
	}
	if err := call(ctx, runner, &status, "status"); err != nil {
		return err
	}
	if status.VM == "" || digest(status.VM) != expected {
		return errors.New("muse-cli is not connected to the linked Muse assistant")
	}
	return nil
}

var threadID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,255}$`)
var errNoThread = errors.New("Muse did not return a side chat ID")
var ErrUnconfirmed = errors.New("Muse completion unconfirmed. Check the Redline side chat before resuming or retrying.")

// Submit never falls back to the main chat or retries a possibly accepted send.
func Submit(ctx context.Context, runner process.Runner, expected, runID, prompt string, started func(string) error) (string, error) {
	if expected == "" {
		return "", errors.New("link a Muse account before submitting jobs")
	}
	snap, _, err := Check(ctx, expected, time.Now)
	if err != nil {
		return "", err
	}
	if snap.Weekly.Remaining <= 0 {
		return "", errors.New("Muse weekly allowance exhausted")
	}
	if err := Verify(ctx, runner, expected); err != nil {
		return "", err
	}
	return send(ctx, runner, runID, prompt, started)
}

func send(ctx context.Context, runner process.Runner, runID, prompt string, started func(string) error) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Minute)
	defer cancel()
	marker := "RLN-" + digest(runID)[:12]
	var chat struct {
		SessionID string `json:"session_id"`
		ID        string `json:"id"`
	}
	if err := call(ctx, runner, &chat, "session-start", "--title", "Redline "+marker); err != nil {
		return "", err
	}
	thread := chat.SessionID
	if thread == "" {
		thread = chat.ID
	}
	if !threadID.MatchString(thread) || strings.EqualFold(thread, "main") {
		return "", errNoThread
	}
	if started != nil {
		if err := started(thread); err != nil {
			return "", err
		}
	}
	var result struct {
		Sent  bool
		Reply struct {
			Role, Text string
			MessageID  string `json:"message_id"`
		}
	}
	text := prompt + "\n\nEnd your final reply with this Redline completion marker on its own line: " + marker
	err := call(ctx, runner, &result, "send", "--thread", thread, "--wait", "300", "--", text)
	reply := strings.TrimSpace(result.Reply.Text)
	assistant := result.Reply.Role == "assistant" || result.Reply.Role == "message.assistant"
	if err != nil || !result.Sent || !assistant || result.Reply.MessageID == "" || !strings.HasSuffix(reply, marker) {
		return "", ErrUnconfirmed
	}
	return strings.TrimSpace(strings.TrimSuffix(reply, marker)), nil
}
