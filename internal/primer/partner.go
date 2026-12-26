package primer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	redprocess "github.com/croutoncreations/redline/internal/process"
)

const PartnerModel = "claude-sonnet-5-5-medium"

type PartnerPinger struct {
	Command string
	Runner  redprocess.Runner
}

func validatePartner(settings domain.PrimerSettings) error {
	if settings.Prompt != DefaultPrompt || !strings.HasPrefix(settings.Model, "claude-") || !modelPattern.MatchString(settings.Model) {
		return invalid("Antigravity requires the fixed ping prompt and a claude- model from agy models")
	}
	return nil
}

// Ping uses the account's agy binary and a fixed prompt. Never persist raw
// stream events, conversation identifiers or CLI diagnostics in history.
func (p PartnerPinger) Ping(ctx context.Context, settings domain.PrimerSettings) (string, error) {
	if err := validatePartner(settings); err != nil {
		return "", err
	}
	directory, err := os.MkdirTemp("", "redline-primer-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(directory)
	ctx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	events := &partnerEvents{model: settings.Model}
	runner := p.Runner
	if runner == nil {
		runner = redprocess.ExecRunner{}
	}
	code, err := runner.Run(ctx, redprocess.Command{
		Name: firstNonEmpty(p.Command, "agy"), Dir: directory,
		Args:   []string{"--no-server", "--sandbox", "--mode", "plan", "--disable-slash-commands", "--model", settings.Model, "--output-format", "stream-json", "--print", DefaultPrompt},
		Env:    redprocess.WithoutGoogleCredentials(redprocess.ServiceEnvironment()),
		Stdout: events, KillGroup: true, WaitDelay: 5 * time.Second,
	})
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil || code != 0 {
		return "", errors.New("Antigravity ping failed. Check agy login and agy models.")
	}
	events.flush()
	if !events.matched || !events.success {
		return "", errors.New("Antigravity did not confirm a successful ping with the selected Claude model")
	}
	return "ok", nil
}

// partnerEvents reads the agy stream as it arrives. The init event comes first
// and the result last, so a tail-bounded buffer would drop init on long runs.
type partnerEvents struct {
	model                        string
	matched, success, discarding bool
	pending                      []byte
}

const partnerLineLimit = 1 << 20

func (e *partnerEvents) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		if i < 0 {
			e.add(p)
			break
		}
		e.add(p[:i])
		if !e.discarding {
			e.line(e.pending)
		}
		e.pending, e.discarding = e.pending[:0], false
		p = p[i+1:]
	}
	return n, nil
}

// add buffers part of the current line. A line over partnerLineLimit is
// dropped whole, through its newline, so no fragment of it is parsed.
func (e *partnerEvents) add(p []byte) {
	if e.discarding {
		return
	}
	if len(e.pending)+len(p) > partnerLineLimit {
		e.pending, e.discarding, e.success = nil, true, false
		return
	}
	e.pending = append(e.pending, p...)
}

// flush parses a final line that had no trailing newline.
func (e *partnerEvents) flush() {
	if !e.discarding {
		e.line(e.pending)
	}
}

func (e *partnerEvents) line(line []byte) {
	var event struct {
		Event  string
		Init   struct{ Model string }
		Result struct {
			Status, Error string
			Denied        []json.RawMessage `json:"denied_actions"`
		}
	}
	if json.Unmarshal(line, &event) != nil {
		return
	}
	switch event.Event {
	case "init":
		e.matched = event.Init.Model == e.model
	case "result":
		e.success = event.Result.Status == "SUCCESS" && event.Result.Error == "" && len(event.Result.Denied) == 0
	}
}
