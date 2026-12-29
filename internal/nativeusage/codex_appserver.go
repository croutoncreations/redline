package nativeusage

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/process"
	"github.com/croutoncreations/redline/internal/version"
)

// CodexAppServer queries the selected Codex CLI login via its documented
// stdio interface. Redline never needs to read or forward an OAuth token.
type CodexAppServer struct {
	Binary string
	Now    func() time.Time
}

func (CodexAppServer) Name() string { return "native" }

func (c CodexAppServer) Fetch(ctx context.Context, p config.Provider) (decision.UsageSnapshot, []byte, error) {
	s, err := c.open(ctx, p)
	if err != nil {
		return decision.UsageSnapshot{}, nil, err
	}
	defer s.close()
	raw, err := s.call("account/rateLimits/read", nil)
	if err != nil {
		return decision.UsageSnapshot{}, nil, err
	}
	return decodeCodexLimits(raw, Client{Now: c.Now}.now())
}

func (c CodexAppServer) BankedResets(ctx context.Context, p config.Provider) (*decision.BankedResets, error) {
	s, _, err := c.Fetch(ctx, p)
	if err != nil || s.BankedResets == nil {
		return nil, err
	}
	return &decision.BankedResets{Available: *s.BankedResets, Details: s.BankedResetDetails, NextExpiresAt: s.BankedResetsExpireAt, ObservedAt: s.ObservedAt}, nil
}

type codexSession struct {
	ctx       context.Context
	close     func()
	input     *json.Encoder
	output    *bufio.Scanner
	id        int
	workspace string
}

type codexSignedOut struct{}

func (codexSignedOut) Reason() string { return "signed_out" }
func (codexSignedOut) Error() string {
	return "Codex requires a ChatGPT login. Run codex login on the desktop."
}

var errCodexProtocol = errors.New("Codex app-server did not return a valid response. Check the CLI version and login.")

// Keep one CLI instance for the entire operation, including a preflight read
// before any explicit redemption. One request in flight, no retries.
func (c CodexAppServer) open(parent context.Context, p config.Provider) (*codexSession, error) {
	card := strings.ToLower(strings.TrimSpace(p.OpenUsageCard))
	if !strings.EqualFold(strings.TrimSpace(p.Provider), "codex") || card != "" && card != "codex" {
		return nil, errors.New("Codex app-server requires a Codex login without a separate OpenUsage card")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, errors.New("cannot locate the Codex home directory")
	}
	expected := filepath.Join(home, ".codex")
	if p.CodexHome != "" {
		expected = p.CodexHome
		if fi, e := os.Stat(expected); e != nil || !fi.IsDir() || !filepath.IsAbs(expected) {
			return nil, errors.New("Codex profile directory unavailable")
		}
	} else if dir := os.Getenv("CODEX_HOME"); dir != "" && filepath.Clean(dir) != filepath.Join(home, ".codex") {
		return nil, errors.New("Codex app-server requires the default CODEX_HOME")
	}
	binary := c.Binary
	if binary == "" {
		binary = "codex"
	}
	input, writer, err := os.Pipe()
	if err != nil {
		return nil, errors.New("cannot open the Codex command pipe")
	}
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	// Direct stdin avoids an exec copy goroutine blocked on a read when
	// the server exits early. The output copy is bounded by the scanner.
	reader, output := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer input.Close()
		defer output.Close()
		_, _ = (process.ExecRunner{}).Run(ctx, process.Command{
			Name: binary, Args: []string{"app-server", "--listen", "stdio://"}, Dir: home,
			Env:   append(process.WithoutVariables(runtime.GOOS, process.ServiceEnvironment(), "OPENAI_API_KEY", "CODEX_API_KEY", "CODEX_HOME", "CODEX_ACCESS_TOKEN"), "CODEX_HOME="+expected),
			Stdin: input, Stdout: output, KillGroup: true, WaitDelay: time.Second,
		})
	}()
	context.AfterFunc(ctx, func() { writer.Close(); reader.Close() })
	s := &codexSession{ctx: ctx, input: json.NewEncoder(writer), output: bufio.NewScanner(reader), close: func() {
		// Give the CLI a chance to flush its own state on stdin EOF.
		writer.Close()
		select {
		case <-done:
		case <-time.After(250 * time.Millisecond):
		}
		cancel()
		<-done
	}}
	s.output.Buffer(nil, 1<<20)
	if err := s.initialize(expected, p.CodexHome != ""); err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

func (s *codexSession) initialize(expectedHome string, requireHome bool) error {
	raw, err := s.call("initialize", map[string]any{"clientInfo": map[string]string{"name": "redline", "version": version.Version}})
	if err != nil {
		return err
	}
	var init struct{ CodexHome string }
	if json.Unmarshal(raw, &init) != nil {
		return errCodexProtocol
	}
	if requireHome && init.CodexHome == "" {
		return errors.New("Codex did not confirm the selected profile")
	}
	if init.CodexHome != "" && filepath.Clean(init.CodexHome) != expectedHome {
		actual, e1 := os.Stat(init.CodexHome)
		expected, e2 := os.Stat(expectedHome)
		if e1 != nil || e2 != nil || !os.SameFile(actual, expected) {
			return errors.New("Codex app-server is using a different login directory")
		}
	}
	if s.input.Encode(map[string]string{"method": "initialized"}) != nil {
		return errCodexProtocol
	}
	raw, err = s.call("account/read", map[string]bool{"refreshToken": false})
	if err != nil {
		return err
	}
	var login struct {
		Account          struct{ Type string }
		WorkspaceRouting struct{ ChatGPTAccountID string }
	}
	if json.Unmarshal(raw, &login) != nil {
		return errCodexProtocol
	}
	if login.Account.Type != "chatgpt" {
		return codexSignedOut{}
	}
	s.workspace = login.WorkspaceRouting.ChatGPTAccountID
	return nil
}

func (s *codexSession) call(method string, params any) (json.RawMessage, error) {
	if err := s.ctx.Err(); err != nil {
		return nil, err
	}
	s.id++
	req := struct {
		ID     int    `json:"id"`
		Method string `json:"method"`
		Params any    `json:"params,omitempty"`
	}{s.id, method, params}
	if s.input.Encode(req) != nil {
		return nil, errCodexProtocol
	}
	for s.output.Scan() {
		var frame struct {
			ID     *int
			Method string
			Params json.RawMessage
			Result json.RawMessage
			Error  json.RawMessage
		}
		if json.Unmarshal(s.output.Bytes(), &frame) != nil {
			return nil, errCodexProtocol
		}
		if frame.ID == nil && frame.Method != "" {
			if frame.Method == "account/updated" && method != "initialize" && method != "account/read" {
				// Codex announces initial routing discovery for the same owner
				// asynchronously after login. Other changes invalidate the read.
				var update struct{ Reason, AuthMode string }
				if json.Unmarshal(frame.Params, &update) != nil || update.Reason != "workspaceRoutingReady" || update.AuthMode != "chatgpt" {
					return nil, errors.New("Codex login changed during the request")
				}
			}
			continue
		}
		// Never include the CLI's response, diagnostics or RPC error in a log.
		if frame.ID == nil || *frame.ID != s.id || frame.Method != "" {
			return nil, errCodexProtocol
		}
		if frame.Error != nil && frame.Result == nil && codexRateLimited(frame.Error) {
			return nil, codexBackoff{}
		}
		if frame.Error != nil || len(frame.Result) == 0 || frame.Result[0] != '{' {
			return nil, errCodexProtocol
		}
		// Some CLI versions include the selected workspace in account/read.
		// Reject a conflicting backend identity before reporting or redeeming.
		if method == "account/rateLimits/read" && s.workspace != "" {
			var limits struct{ AccountID string }
			if json.Unmarshal(frame.Result, &limits) != nil || limits.AccountID != s.workspace {
				return nil, errors.New("Codex did not confirm the active workspace")
			}
		}
		return frame.Result, nil
	}
	if err := s.ctx.Err(); err != nil {
		return nil, err
	}
	return nil, errCodexProtocol
}

// The usage manager applies its minimum retry delay when the server does
// not supply one. Never copy arbitrary upstream error text into status.
type codexBackoff struct{}

func (codexBackoff) Error() string             { return "Codex app-server is overloaded or rate limited" }
func (codexBackoff) RateLimited() bool         { return true }
func (codexBackoff) RetryAfter() time.Duration { return 0 }

// Recognize the documented overload code and structured CodexErrorInfo
// variants only. Free-form messages can contain unrelated status numbers.
func codexRateLimited(raw json.RawMessage) bool {
	var rpc struct {
		Code int
		Data json.RawMessage
	}
	if json.Unmarshal(raw, &rpc) != nil {
		return false
	}
	if rpc.Code == -32001 || rpc.Code == 429 {
		return true
	}
	var data struct {
		HTTPStatusCode int
		CodexErrorInfo json.RawMessage
	}
	if json.Unmarshal(rpc.Data, &data) != nil {
		return false
	}
	if data.HTTPStatusCode == 429 {
		return true
	}
	var kind string
	if json.Unmarshal(data.CodexErrorInfo, &kind) == nil {
		return kind == "rateLimitExceeded" || kind == "serverOverloaded"
	}
	var info map[string]struct{ HTTPStatusCode int }
	if json.Unmarshal(data.CodexErrorInfo, &info) != nil || len(info) != 1 {
		return false
	}
	for _, variant := range []string{"httpConnectionFailed", "responseStreamConnectionFailed", "responseStreamDisconnected", "responseTooManyFailedAttempts"} {
		if info[variant].HTTPStatusCode == 429 {
			return true
		}
	}
	return false
}
