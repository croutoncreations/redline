package usage_test

import (
	"context"
	"errors"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/usage"
)

func TestStaleAndFutureSnapshotErrorsSayWhen(t *testing.T) {
	now := time.Date(2026, 7, 22, 18, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		observed time.Time
		want     string
	}{
		{now.Add(-time.Hour), "openusage usage source: observed 2026-07-22T17:00:00Z, older than max_snapshot_age 15m0s: usage snapshot is stale"},
		{now.Add(time.Hour), "openusage usage source: usage snapshot is from the future (observed 2026-07-22T19:00:00Z); check this computer's clock"},
	} {
		open := &fakeSource{name: "openusage", results: []sourceResult{{snapshot: snapshot("openusage", test.observed)}}}
		manager := usage.NewManager(open, nil, func() time.Time { return now })
		_, _, err := manager.Fetch(context.Background(), "codex-main", config.Provider{Provider: "codex", UsageSource: "openusage"})
		if err == nil || err.Error() != test.want {
			t.Errorf("err = %v, want %q", err, test.want)
		}
	}
}

func TestAutoSourceErrorNamesBothFailures(t *testing.T) {
	open := &fakeSource{name: "openusage", results: []sourceResult{{err: syscall.ECONNREFUSED}, {err: syscall.ECONNREFUSED}}}
	cause := errors.New("credentials unreadable")
	native := &fakeSource{name: "native", results: []sourceResult{{err: cause}}}
	manager := usage.NewManager(open, native, time.Now)
	provider := config.Provider{Provider: "codex", UsageSource: "auto"}

	_, _, _ = manager.Fetch(context.Background(), "codex-main", provider)
	_, _, err := manager.Fetch(context.Background(), "codex-main", provider)
	if !errors.Is(err, cause) || errors.Is(err, syscall.ECONNREFUSED) {
		t.Fatalf("err = %v, want it classified by the native cause only", err)
	}
	for _, want := range []string{"native usage source: credentials unreadable", "openusage usage source failed first: connection refused"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %q, want %q", err, want)
		}
	}
	if got := manager.Status("codex-main").LastError; got != cause.Error() {
		t.Errorf("LastError = %q, want the native cause alone", got)
	}
}
