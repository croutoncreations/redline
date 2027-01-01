package usage_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/usage"
)

// An account on native fallback asks OpenUsage again every ReprobeInterval.
// While OpenUsage is still unusable, that check must not cost the account its
// native data, move it back, or repeat on every fetch.
func TestAutoSourceFailedReprobeStaysOnNativeAndWaitsAnotherInterval(t *testing.T) {
	start := time.Date(2026, 7, 22, 18, 0, 0, 0, time.UTC)
	for name, probe := range map[string]func(now time.Time) sourceResult{
		"unreachable": func(time.Time) sourceResult { return sourceResult{err: errors.New("offline")} },
		"old timestamp": func(now time.Time) sourceResult {
			return sourceResult{snapshot: snapshot("openusage", now.Add(-time.Hour))}
		},
		"future timestamp": func(now time.Time) sourceResult {
			return sourceResult{snapshot: snapshot("openusage", now.Add(time.Minute))}
		},
		"reports itself out of date": func(now time.Time) sourceResult {
			s := snapshot("openusage", now)
			s.SourceStale = true
			return sourceResult{snapshot: s}
		},
	} {
		t.Run(name, func(t *testing.T) {
			now := start
			open := &fakeSource{name: "openusage"}
			native := &fakeSource{name: "native"}
			manager := usage.NewManager(open, native, func() time.Time { return now })
			manager.ReprobeInterval = time.Hour
			provider := config.Provider{Provider: "codex", UsageSource: "auto"}
			fetch := func(openCalls int) {
				t.Helper()
				native.results = append(native.results, sourceResult{snapshot: snapshot("native", now)})
				got, _, err := manager.Fetch(context.Background(), "codex-main", provider)
				if err != nil || got.Source != "native" || got.SourceStale {
					t.Fatalf("at %s: snapshot=%#v err=%v", now.Sub(start), got, err)
				}
				if open.calls != openCalls {
					t.Fatalf("at %s: open_calls=%d, want %d", now.Sub(start), open.calls, openCalls)
				}
			}

			// Two failures move the account to native.
			open.results = []sourceResult{{err: errors.New("offline")}, {err: errors.New("offline")}}
			if _, _, err := manager.Fetch(context.Background(), "codex-main", provider); err == nil {
				t.Fatal("first failure should fail closed")
			}
			fetch(2)
			movedAt := manager.Status("codex-main").ChangedAt

			now = start.Add(time.Hour)
			open.results = append(open.results, probe(now))
			fetch(3)
			status := manager.Status("codex-main")
			if status.Active != "native" || !status.ChangedAt.Equal(movedAt) {
				t.Fatalf("status after failed reprobe=%#v", status)
			}

			now = start.Add(2*time.Hour - time.Second)
			fetch(3)

			now = start.Add(2 * time.Hour)
			open.results = append(open.results, sourceResult{snapshot: snapshot("openusage", now)})
			got, _, err := manager.Fetch(context.Background(), "codex-main", provider)
			if err != nil || got.Source != "openusage" || open.calls != 4 {
				t.Fatalf("recovery: snapshot=%#v err=%v open_calls=%d", got, err, open.calls)
			}
		})
	}
}

// The out-of-date report is only a last resort while OpenUsage is still the
// active source. A reprobe that finds one must not hand it to an account
// already on native: a failing native read stays a failure.
func TestAutoSourceFailedReprobeDoesNotServeOutOfDateReportWhenNativeFails(t *testing.T) {
	now := time.Date(2026, 7, 22, 18, 0, 0, 0, time.UTC)
	outOfDate := func() sourceResult {
		s := snapshot("openusage", now)
		s.SourceStale = true
		return sourceResult{snapshot: s}
	}
	offline := errors.New("native offline")
	open := &fakeSource{name: "openusage", results: []sourceResult{outOfDate()}}
	native := &fakeSource{name: "native", results: []sourceResult{{snapshot: snapshot("native", now)}, {err: offline}}}
	manager := usage.NewManager(open, native, func() time.Time { return now })
	manager.ReprobeInterval = time.Hour
	provider := config.Provider{Provider: "codex", UsageSource: "auto"}

	if got, _, err := manager.Fetch(context.Background(), "codex-main", provider); err != nil || got.Source != "native" {
		t.Fatalf("fallback: snapshot=%#v err=%v", got, err)
	}

	now = now.Add(time.Hour)
	open.results = append(open.results, outOfDate())
	got, _, err := manager.Fetch(context.Background(), "codex-main", provider)
	if !errors.Is(err, offline) || !got.ObservedAt.IsZero() || open.calls != 2 {
		t.Fatalf("snapshot=%#v err=%v open_calls=%d", got, err, open.calls)
	}
}
