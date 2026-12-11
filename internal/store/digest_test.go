package store_test

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store"
)

func TestDigestSnapshotAcknowledgementAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "digest.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	ctx := t.Context()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	p := domain.ExecutionProfile{ID: "p", ProviderAccountID: "codex-main", HarnessType: "codex-cli", WorkspaceProvider: "existing-directory"}
	if err := db.CreateProfile(ctx, p, now); err != nil {
		t.Fatal(err)
	}
	add := func(n int, finish bool) {
		t.Helper()
		id := fmt.Sprint(n)
		if err := db.CreateTask(ctx, domain.Task{ID: id, Name: "Job " + id, ExecutionProfileID: p.ID, Type: domain.OneOff}, now); err != nil {
			t.Fatal(err)
		}
		if _, err := db.AdmitTask(ctx, "run-"+id, id, p.ProviderAccountID, "", now); err != nil {
			t.Fatal(err)
		}
		if finish {
			state := domain.RunCompleted
			if n%2 == 0 {
				state = domain.RunFailed
			}
			// Reverse wall time to prove sequence, not timestamps, defines the page.
			if err := db.CompleteRun(ctx, "run-"+id, domain.RunCompletion{State: state, Outcome: func() string {
				if n == 2 {
					return "waiting_for_capacity"
				}
				return ""
			}(), Summary: "Result " + id, Artifacts: []domain.RunArtifact{{URL: "https://example.com/result", Label: "Evidence"}}}, now.Add(-time.Duration(n)*time.Second)); err != nil {
				t.Fatal(err)
			}
		}
	}
	for i := 1; i <= 23; i++ {
		add(i, true)
	}
	add(24, false)
	first, err := db.RunDigest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if first.Total != 23 || first.Completed != 12 || first.Failed != 10 || first.Waiting != 1 || first.InProgress != 1 || first.More || len(first.Runs) != 23 || first.ThroughSequence != 23 || first.CheckedThrough != 0 || first.CheckedAt != nil {
		t.Fatalf("first=%+v", first)
	}
	if first.Briefing.TotalJobs != 23 || len(first.Briefing.Summary) != 3 || !strings.Contains(first.Briefing.Summary[0], "Job 23 — job reports:") {
		t.Fatalf("briefing=%+v", first.Briefing)
	}
	if first.Runs[0].TaskName != "Job 22" || first.Runs[0].Summary != "Result 22" || len(first.Runs[0].Artifacts) != 1 {
		t.Fatalf("first run=%+v", first.Runs[0])
	}
	// Reads and run badges do not acknowledge digest work.
	if err := db.MarkAllRunActivityRead(ctx, now); err != nil {
		t.Fatal(err)
	}
	again, err := db.RunDigest(ctx)
	if err != nil || again.Total != 23 {
		t.Fatalf("read changed checkpoint: %+v %v", again, err)
	}
	// A completion after the page was read must remain pending after check.
	if err := db.CompleteRun(ctx, "run-24", domain.RunCompletion{State: domain.RunCompleted}, now); err != nil {
		t.Fatal(err)
	}
	if err := db.AcknowledgeDigest(ctx, first.ThroughSequence, now); err != nil {
		t.Fatal(err)
	}
	unread, err := db.UnreadRunActivityCount(ctx)
	if err != nil || unread != 1 {
		t.Fatalf("digest changed read badges: %d %v", unread, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := db.RunDigest(ctx)
	if err != nil || second.Total != 1 || second.ThroughSequence != 24 || second.CheckedThrough != 23 || second.CheckedAt == nil || second.More {
		t.Fatalf("after reopen=%+v %v", second, err)
	}
	if err := db.AcknowledgeDigest(ctx, 24, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	// A stale browser cannot move the checkpoint or its checked time backwards.
	if err := db.AcknowledgeDigest(ctx, 20, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	empty, err := db.RunDigest(ctx)
	if err != nil || empty.Total != 0 || empty.CheckedThrough != 24 || empty.ThroughSequence != 24 || len(empty.Runs) != 11 || func() bool {
		checked, _ := time.Parse(time.RFC3339Nano, *empty.CheckedAt)
		return !checked.Equal(now.Add(time.Minute))
	}() {
		t.Fatalf("empty=%+v %v", empty, err)
	}
	for _, bad := range []int64{-1, 25} {
		if err := db.AcknowledgeDigest(ctx, bad, now); !errors.Is(err, store.ErrDigestSequence) {
			t.Fatalf("invalid %d: %v", bad, err)
		}
	}
}

func TestDigestMigrationAppliesWithHigherVersionPresent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "digest.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = raw.Exec(`DROP TABLE digest_checkpoint; DELETE FROM schema_migrations WHERE version=48; INSERT OR IGNORE INTO schema_migrations(version) VALUES(50)`); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	db, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.RunDigest(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestDigestUpgradeStartsAfterExistingHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "digest-upgrade.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	profile := domain.ExecutionProfile{ID: "profile", ProviderAccountID: "codex-main", HarnessType: "codex-cli", WorkspaceProvider: "existing-directory"}
	if err := db.CreateProfile(ctx, profile, now); err != nil {
		t.Fatal(err)
	}
	complete := func(id string) {
		t.Helper()
		if err := db.CreateTask(ctx, domain.Task{ID: id, Name: id, ExecutionProfileID: profile.ID, Type: domain.OneOff}, now); err != nil {
			t.Fatal(err)
		}
		if _, err := db.AdmitTask(ctx, "run-"+id, id, profile.ProviderAccountID, "", now); err != nil {
			t.Fatal(err)
		}
		if err := db.CompleteRun(ctx, "run-"+id, domain.RunCompletion{State: domain.RunCompleted}, now); err != nil {
			t.Fatal(err)
		}
	}
	complete("before-upgrade")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	// Model an installation that has run history but predates migration 48.
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`DROP TABLE digest_checkpoint; DELETE FROM schema_migrations WHERE version=48`); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	db, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	digest, err := db.RunDigest(ctx)
	if err != nil || digest.Total != 0 || digest.CheckedThrough != 1 {
		t.Fatalf("upgrade digest=%+v err=%v", digest, err)
	}
	runs, err := db.ListRuns(ctx, 10)
	if err != nil || len(runs) != 1 || runs[0].ActivityReadAt != nil {
		t.Fatalf("upgrade changed Activity: %+v %v", runs, err)
	}
	complete("after-upgrade")
	digest, err = db.RunDigest(ctx)
	if err != nil || digest.Total != 1 || digest.Runs[0].ID != "run-after-upgrade" {
		t.Fatalf("new work missing: %+v %v", digest, err)
	}
}

func TestDigestBriefingGroupsRecoveredAttemptsAndKeepsUnresolvedAttention(t *testing.T) {
	db := openTaskDB(t)
	ctx := t.Context()
	now := fuBase
	profile := domain.ExecutionProfile{ID: "digest", ProviderAccountID: "codex-main", HarnessType: "codex-cli", WorkspaceProvider: "existing-directory"}
	if err := db.CreateProfile(ctx, profile, now); err != nil {
		t.Fatal(err)
	}
	complete := func(taskID, runID string, completion domain.RunCompletion) {
		t.Helper()
		if _, err := db.GetTask(ctx, taskID); errors.Is(err, store.ErrNotFound) {
			if err := db.CreateTask(ctx, domain.Task{ID: taskID, Name: taskID, ExecutionProfileID: profile.ID, Type: domain.OneOff}, now); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := db.AdmitTask(ctx, runID, taskID, profile.ProviderAccountID, "", now); err != nil {
			t.Fatal(err)
		}
		if err := db.CompleteRun(ctx, runID, completion, now); err != nil {
			t.Fatal(err)
		}
	}
	complete("recovered", "failed-attempt", domain.RunCompletion{State: domain.RunFailed})
	if err := db.SetTaskControl(ctx, "recovered", "retry", now); err != nil {
		t.Fatal(err)
	}
	complete("recovered", "successful-attempt", domain.RunCompletion{State: domain.RunCompleted, Summary: "Agent says tests passed", Warnings: []string{"Tests not independently verified"}})
	retryAt := now.Add(time.Hour)
	complete("quota", "quota-attempt", domain.RunCompletion{State: domain.RunFailed, Outcome: "waiting_for_capacity", RetryAt: &retryAt})
	complete("active", "active-old-failure", domain.RunCompletion{State: domain.RunFailed})
	if err := db.SetTaskControl(ctx, "active", "retry", now); err != nil {
		t.Fatal(err)
	}
	complete("stopped", "stopped-attempt", domain.RunCompletion{State: domain.RunFailed})
	if err := db.SetTaskControl(ctx, "stopped", "disable", now); err != nil {
		t.Fatal(err)
	}
	complete("unresolved", "unresolved-attempt", domain.RunCompletion{State: domain.RunFailed, Summary: "Could not access repository"})
	if _, err := db.AdmitTask(ctx, "active-now", "active", profile.ProviderAccountID, "", now); err != nil {
		t.Fatal(err)
	}

	digest, err := db.RunDigest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b := digest.Briefing
	if digest.Total != 6 || b.TotalJobs != 5 || b.Counts.Completed != 1 || b.Counts.NeedsYou != 1 || b.Counts.Waiting != 1 || b.Counts.Running != 1 || b.Counts.Stopped != 1 {
		t.Fatalf("briefing: %+v", b)
	}
	if len(b.NeedsYou) != 1 || b.NeedsYou[0].TaskID != "unresolved" {
		t.Fatalf("attention: %+v", b.NeedsYou)
	}
	for _, j := range b.Outcomes {
		if j.TaskID == "recovered" && (j.RunID != "successful-attempt" || j.Attempts != 2 || j.Status != "completed" || len(j.Warnings) != 1) {
			t.Fatalf("recovery: %+v", j)
		}
	}
	if err := db.AcknowledgeDigest(ctx, digest.ThroughSequence, now); err != nil {
		t.Fatal(err)
	}
	next, err := db.RunDigest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if next.Total != 0 || next.Briefing.TotalJobs != 0 || next.Briefing.Counts.NeedsYou != 1 || len(next.Briefing.NeedsYou) != 1 || next.Briefing.NeedsYou[0].Attempts != 0 {
		t.Fatalf("ack hid unresolved attention: %+v", next)
	}
	if err := db.SetTaskControl(ctx, "unresolved", "retry", now); err != nil {
		t.Fatal(err)
	}
	next, err = db.RunDigest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if next.Briefing.Counts.NeedsYou != 0 {
		t.Fatalf("queued retry still needs owner: %+v", next.Briefing)
	}
}

func TestDigestBriefingBoundsDetailsButAcknowledgesWholeInterval(t *testing.T) {
	db := openTaskDB(t)
	ctx := t.Context()
	for i := 0; i < 105; i++ {
		fuRun(t, db, fmt.Sprintf("job-%03d", i), fmt.Sprintf("run-%03d", i))
	}
	digest, err := db.RunDigest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if digest.Total != 105 || digest.ThroughSequence != 105 || digest.More || digest.Briefing.TotalJobs != 105 || digest.Briefing.Counts.Completed != 105 || digest.Briefing.OmittedJobs != 5 || digest.Briefing.OmittedCounts.Completed != 5 || len(digest.Runs) != 100 || len(digest.Briefing.Outcomes) != 100 {
		t.Fatalf("bounded aggregate: %+v", digest)
	}
	if digest.Briefing.Outcomes[0].RunID != "run-104" {
		t.Fatalf("not recent: %+v", digest.Briefing.Outcomes[0])
	}
	fuRun(t, db, "concurrent-job", "concurrent-run")
	if err := db.AcknowledgeDigest(ctx, digest.ThroughSequence, fuBase); err != nil {
		t.Fatal(err)
	}
	next, err := db.RunDigest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if next.Total != 1 || next.Briefing.TotalJobs != 1 || next.Runs[0].ID != "concurrent-run" {
		t.Fatalf("lost concurrent completion: %+v", next)
	}
}

func TestDigestBriefingUnicodeExcerptAndOptionalSuggestions(t *testing.T) {
	db := openTaskDB(t)
	ctx := t.Context()
	fuRun(t, db, "discovery", "first-discovery")
	if _, err := db.AdmitTask(ctx, "second-discovery", "discovery", "claude-katie", "", fuBase); err != nil {
		t.Fatal(err)
	}
	summary := strings.Repeat("界", 220)
	if err := db.CompleteRun(ctx, "second-discovery", domain.RunCompletion{State: domain.RunCompleted, Summary: summary}, fuBase); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ProposeFollowups(ctx, "second-discovery", []domain.FollowupProposal{emailProposal()}, store.FollowupPolicy{}, fuBase); err != nil {
		t.Fatal(err)
	}
	digest, err := db.RunDigest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b := digest.Briefing
	if b.Counts.NeedsYou != 0 || b.Background.OpenFollowups != 1 || len(b.Outcomes) != 1 || b.Outcomes[0].OpenFollowups != 1 || b.Outcomes[0].Summary != strings.Repeat("界", 200)+"…" {
		t.Fatalf("optional/Unicode: %+v", b)
	}
	if digest.Runs[0].Summary != summary {
		t.Fatal("full evidence was truncated")
	}
	if err := db.AcknowledgeDigest(ctx, digest.ThroughSequence, fuBase); err != nil {
		t.Fatal(err)
	}
	next, err := db.RunDigest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if next.Briefing.Background.OpenFollowups != 1 || next.Briefing.Counts.NeedsYou != 0 {
		t.Fatalf("optional proposal changed on acknowledgement: %+v", next.Briefing)
	}
}

func TestDigestBriefingBoundsPersistentAttention(t *testing.T) {
	db := openTaskDB(t)
	ctx := t.Context()
	profile := domain.ExecutionProfile{ID: "p", ProviderAccountID: "codex-main", HarnessType: "codex-cli", WorkspaceProvider: "existing-directory"}
	if err := db.CreateProfile(ctx, profile, fuBase); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 103; i++ {
		id := fmt.Sprintf("failed-%03d", i)
		if err := db.CreateTask(ctx, domain.Task{ID: id, Name: id, ExecutionProfileID: profile.ID, Type: domain.OneOff}, fuBase); err != nil {
			t.Fatal(err)
		}
		if _, err := db.AdmitTask(ctx, id, id, profile.ProviderAccountID, "", fuBase); err != nil {
			t.Fatal(err)
		}
		if err := db.CompleteRun(ctx, id, domain.RunCompletion{State: domain.RunFailed, Error: "Repository unavailable"}, fuBase); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.AcknowledgeDigest(ctx, 103, fuBase); err != nil {
		t.Fatal(err)
	}
	digest, err := db.RunDigest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b := digest.Briefing
	if digest.Total != 0 || b.TotalJobs != 0 || b.Counts.NeedsYou != 103 || len(b.NeedsYou) != 100 || b.OmittedJobs != 3 || b.OmittedCounts.NeedsYou != 3 || b.NeedsYou[0].Reason != "Repository unavailable" {
		t.Fatalf("persistent bounded attention: %+v", b)
	}
	if err := db.CreateTask(ctx, domain.Task{ID: "success", Name: "Completed research", ExecutionProfileID: profile.ID, Type: domain.OneOff}, fuBase); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AdmitTask(ctx, "success", "success", profile.ProviderAccountID, "", fuBase); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteRun(ctx, "success", domain.RunCompletion{State: domain.RunCompleted, Summary: "Found three relevant sources"}, fuBase); err != nil {
		t.Fatal(err)
	}
	digest, err = db.RunDigest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b = digest.Briefing
	if len(b.Outcomes) != 0 || len(b.Summary) != 1 || len(b.SummarySources) != 1 || b.SummarySources[0].RunID != "success" || b.SummarySources[0].TaskID != "success" || b.SummarySources[0].TaskName != "Completed research" || !strings.Contains(b.Summary[0], "Completed research — job reports:") || b.OmittedCounts.Completed != 1 || b.Headline != "1 job result ready. 103 jobs need your attention." {
		t.Fatalf("completed outcome crowded out of briefing: %+v", b)
	}
}
