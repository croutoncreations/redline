package api

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/nativeusage"
)

func TestClaudeDisplayFallbackIsNeverDispatchEvidence(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	now := time.Now().UTC().Truncate(time.Second)
	p := config.Provider{Provider: "claude", ClaudeStatusLineFile: filepath.Join(t.TempDir(), "sample")}
	source := nativeusage.ClaudeStatusLine{Now: func() time.Time { return now }, MaxAge: time.Minute}
	_, err := source.Record(strings.NewReader(fmt.Sprintf(`{"rate_limits":{"five_hour":{"used_percentage":45,"resets_at":%d},"seven_day":{"used_percentage":20,"resets_at":%d}}}`, now.Add(time.Hour).Unix(), now.Add(24*time.Hour).Unix())), p.ClaudeStatusLineFile)
	if err != nil {
		t.Fatal(err)
	}
	item := dashboardProvider{ID: "work", Error: "not collected"}
	item.showStatusLine(t.Context(), p, source)
	if item.Snapshot == nil || item.Snapshot.Weekly.Remaining != .8 || !item.Snapshot.SourceStale || !item.SnapshotStale || item.Snapshot.Account != "work" {
		t.Fatalf("unsafe fallback %+v", item)
	}
	existing := &decision.UsageSnapshot{Provider: "claude", BankedResetDetails: []decision.BankedReset{{ID: "keep"}}}
	item.Snapshot = existing
	item.showStatusLine(t.Context(), p, source)
	if item.Snapshot != existing {
		t.Fatal("overwrote existing grant data")
	}
	now = now.Add(2 * time.Minute)
	item = dashboardProvider{ID: "work"}
	item.showStatusLine(t.Context(), p, source)
	if item.Snapshot != nil {
		t.Fatal("stale status line used")
	}
}
