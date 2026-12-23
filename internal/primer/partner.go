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
	events.line(events.pending)
	if !events.matched || !events.success {
		return "", errors.New("Antigravity did not confirm a successful ping with the selected Claude model")
	}
	return "ok", nil
}

// partnerEvents reads the agy stream as it arrives. The init event comes first
// and the result last, so a tail-bounded buffer would drop init on long runs.
type partnerEvents struct {
	model            string
	matched, success bool
	pending          []byte
}

func (e *partnerEvents) Write(p []byte) (int, error) {
	e.pending = append(e.pending, p...)
	for {
		i := bytes.IndexByte(e.pending, '\n')
		if i < 0 {
			break
		}
		e.line(e.pending[:i])
		e.pending = e.pending[i+1:]
	}
	if len(e.pending) > 1<<20 {
		e.pending = nil
	}
	return len(p), nil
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
