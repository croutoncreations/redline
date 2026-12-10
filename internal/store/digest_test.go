package store_test

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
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
	if first.Total != 23 || first.Completed != 12 || first.Failed != 10 || first.Waiting != 1 || first.InProgress != 1 || !first.More || len(first.Runs) != 20 || first.ThroughSequence != 20 || first.CheckedThrough != 0 || first.CheckedAt != nil {
		t.Fatalf("first=%+v", first)
	}
	if first.Runs[0].TaskName != "Job 1" || first.Runs[0].Summary != "Result 1" || len(first.Runs[0].Artifacts) != 1 {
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
	if err != nil || second.Total != 4 || second.ThroughSequence != 24 || second.CheckedThrough != 20 || second.CheckedAt == nil || second.More {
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
	if err != nil || empty.Total != 0 || empty.CheckedThrough != 24 || empty.ThroughSequence != 24 || len(empty.Runs) != 0 || func() bool {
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
