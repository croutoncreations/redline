package scheduler

import (
	"context"
	"log"
	"regexp"
	"strings"
	"time"
)

// failureReminderInterval is how often an unchanged failure is logged again.
const failureReminderInterval = 6 * time.Hour

// FailureLog puts a loop's dispatch errors in the service log. Loops run every
// few minutes, so only changes are written: a new or different failure, an
// occasional reminder while it lasts, and the recovery.
type FailureLog struct {
	// Name says which loop failed, for example "usage monitor".
	Name string
	// Hint is what to run to learn more about one account. Optional.
	Hint func(account string) string
	// Redact removes identities from error text before it is written. Optional.
	Redact func(string) string
}

type failureState struct {
	key        string
	since      time.Time
	lastLogged time.Time
	checks     int
}

// Errors that carry a time (a rate limit's end, a snapshot's age) are the same
// failure when only the time moves.
var timestampPattern = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})`)

// Transport errors can include the request URL (including query parameters)
// or authorization headers. Neither belongs in the service log.
var privateDetail = regexp.MustCompile(`(?i)https?://[^\s"<>]+|bearer\s+[^\s,;]+|(?:api[_-]?key|(?:access[_-]?|refresh[_-]?)?token|secret|password)\s*[:=]\s*[^\s,;]+`)

func (f *FailureLog) clean(text string) string {
	text = privateDetail.ReplaceAllString(text, "[redacted]")
	if f.Redact != nil {
		text = f.Redact(text)
	}
	return strings.NewReplacer("\r\n", "; ", "\n", "; ", "\r", "; ").Replace(text)
}

// LogFailures turns on failure logging. Call it before the loop starts.
func (l *Loop) LogFailures(failures FailureLog) {
	l.cycleMu.Lock()
	defer l.cycleMu.Unlock()
	l.failureLog = &failures
	l.failures = make(map[string]failureState)
}

// report is called with cycleMu held, which guards l.failures.
func (l *Loop) report(ctx context.Context, account string, err error, now time.Time) {
	// A shutdown cancels work in flight; that is not a failure to report, and
	// it says nothing about whether an earlier one has cleared.
	if l.failureLog == nil || ctx.Err() != nil {
		return
	}
	name := l.failureLog.Name
	displayAccount := l.failureLog.clean(account)
	state, failing := l.failures[account]
	if err == nil {
		if failing {
			log.Printf("redline %s: account %s recovered after %d failed checks since %s",
				name, displayAccount, state.checks, state.since.Format(time.RFC3339))
			delete(l.failures, account)
		}
		return
	}
	// errors.Join separates causes with newlines; one failure is one line.
	text := l.failureLog.clean(err.Error())
	hint := ""
	if l.failureLog.Hint != nil {
		hint = "; " + l.failureLog.clean(l.failureLog.Hint(account))
	}
	key := timestampPattern.ReplaceAllString(text, "<time>")
	if !failing {
		state.since = now
	}
	state.checks++
	switch {
	case !failing || state.key != key:
		log.Printf("redline %s: account %s failed: %s%s", name, displayAccount, text, hint)
		state.lastLogged = now
	case now.Sub(state.lastLogged) >= failureReminderInterval:
		log.Printf("redline %s: account %s still failing after %d checks since %s: %s%s",
			name, displayAccount, state.checks, state.since.Format(time.RFC3339), text, hint)
		state.lastLogged = now
	}
	state.key = key
	l.failures[account] = state
}
