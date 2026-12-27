package scheduler_test

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/scheduler"
)

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buffer bytes.Buffer
	flags := log.Flags()
	log.SetOutput(&buffer)
	log.SetFlags(0)
	t.Cleanup(func() { log.SetOutput(os.Stderr); log.SetFlags(flags) })
	return &buffer
}

func TestLoopLogsFailureChangesRemindersAndRecovery(t *testing.T) {
	output := captureLog(t)
	var failure error
	loop := scheduler.NewLoop(true, time.Minute, []string{"claude-main"},
		func(context.Context, string) error { return failure })
	loop.LogFailures(scheduler.FailureLog{
		Name:   "usage monitor",
		Hint:   func(account string) string { return "retry " + account },
		Redact: func(text string) string { return strings.ReplaceAll(text, "a@example.com", "[email]") },
	})
	start := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	cycle := func(after time.Duration, err error) string {
		output.Reset()
		failure = err
		loop.RunCycle(context.Background(), start.Add(after))
		return output.String()
	}
	expect := func(got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("log = %q, want %q", got, want)
		}
	}

	expect(cycle(0, nil), "")
	limited := errors.Join(errors.New("limited until 2026-01-02T04:00:00Z for a@example.com"), errors.New("second"))
	expect(cycle(time.Minute, limited),
		"redline usage monitor: account claude-main failed: limited until 2026-01-02T04:00:00Z for [email]; second; retry claude-main\n")
	// Only the timestamp moved: the same failure.
	expect(cycle(2*time.Minute, errors.Join(errors.New("limited until 2026-01-02T05:00:00Z for a@example.com"), errors.New("second"))), "")
	expect(cycle(3*time.Minute, errors.New("signed out")),
		"redline usage monitor: account claude-main failed: signed out; retry claude-main\n")
	expect(cycle(7*time.Hour, errors.New("signed out")),
		"redline usage monitor: account claude-main still failing after 4 checks since 2026-01-02T03:01:00Z: signed out; retry claude-main\n")
	expect(cycle(8*time.Hour, nil),
		"redline usage monitor: account claude-main recovered after 4 failed checks since 2026-01-02T03:01:00Z\n")
	expect(cycle(9*time.Hour, nil), "")
}

func TestLoopDoesNotLogShutdownCancellation(t *testing.T) {
	output := captureLog(t)
	ctx, cancel := context.WithCancel(context.Background())
	loop := scheduler.NewLoop(true, time.Minute, []string{"claude-main"}, func(context.Context, string) error {
		cancel()
		return context.Canceled
	})
	loop.LogFailures(scheduler.FailureLog{Name: "scheduler"})
	loop.RunCycle(ctx, time.Now())
	if output.Len() != 0 {
		t.Fatalf("log = %q, want nothing", output.String())
	}
}

func TestLoopOmitsSensitiveDetailsAtReminderBoundary(t *testing.T) {
	output := captureLog(t)
	loop := scheduler.NewLoop(true, time.Minute, []string{"codex-main"}, func(context.Context, string) error {
		return errors.New("fetch https://localhost/data?key=private-url failed\r\nBearer private-header token=private-value")
	})
	loop.LogFailures(scheduler.FailureLog{Name: "scheduler"})
	start := time.Now()
	for _, elapsed := range []time.Duration{0, 6*time.Hour - time.Second, 6 * time.Hour} {
		loop.RunCycle(t.Context(), start.Add(elapsed))
	}
	text := output.String()
	if strings.Contains(text, "private-") || strings.Contains(text, "\r") || strings.Count(text, "\n") != 2 || !strings.Contains(text, "still failing after 3 checks") {
		t.Fatalf("unexpected reminder log: %q", text)
	}
}

func TestRunProviderReportsImmediateFailureOnce(t *testing.T) {
	output := captureLog(t)
	now := time.Now()
	loop := scheduler.NewLoop(true, time.Minute, []string{"new"}, func(context.Context, string) error { return errors.New("missing usage") })
	loop.LogFailures(scheduler.FailureLog{Name: "usage monitor"})
	loop.RunProvider(t.Context(), "new", now)
	if !strings.Contains(output.String(), "account new failed: missing usage") {
		t.Fatal("initial account check was silent")
	}
	output.Reset()
	loop.RunCycle(t.Context(), now.Add(time.Minute))
	if output.Len() != 0 {
		t.Fatal("repeated the immediate failure at the next cycle")
	}
}
