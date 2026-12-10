package api

import (
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/domain"
)

func TestRoutingUsesApprovedAccountWithoutPrimaryCapacity(t *testing.T) {
	s, db, snapshot := redemptionServer(t, "claude")
	s.config.Providers["other"] = config.Provider{Provider: "codex", UsageSource: "native"}
	a := domain.ExecutionProfile{ID: "a", ProviderAccountID: "main", HarnessType: "claude-code", WorkspaceProvider: "git-worktree"}
	b := a
	b.ID = "b"
	b.ProviderAccountID = "other"
	b.HarnessType = "codex-cli"
	for _, p := range []domain.ExecutionProfile{a, b} {
		if err := db.CreateProfile(t.Context(), p, s.now()); err != nil {
			t.Fatal(err)
		}
	}
	task := domain.Task{ID: "task", Name: "Task", Type: domain.OneOff, ExecutionProfileID: a.ID, FallbackExecutionProfileIDs: []string{b.ID}}
	if err := db.CreateTask(t.Context(), task, s.now()); err != nil {
		t.Fatal(err)
	}
	base := decision.Result{Decision: decision.Admit, UnlockedTier: domain.DispatchBehind}
	snapshot.Account = "other"
	snapshot.Provider = "codex"
	snapshot.Weekly.Remaining = .8
	chosen, err := s.evaluateCandidate(t.Context(), "other", task, "", snapshot, base, map[string]profileRevision{})
	if err != nil || !chosen.Eligible || chosen.Profile.ID != b.ID {
		t.Fatalf("candidate=%+v err=%v", chosen, err)
	}
	// No alternative account receives permission to use the stale primary's
	// reading: UNKNOWN remains a hold for that account independently.
	base.Decision = decision.Unknown
	base.Reason = "stale"
	held, err := s.evaluateCandidate(t.Context(), "other", task, "", snapshot, base, map[string]profileRevision{})
	if err != nil || held.Eligible {
		t.Fatalf("unknown admitted: %+v %v", held, err)
	}
}

func TestRoutingHonorsProviderHoldForUnrelatedTask(t *testing.T) {
	s, db, snapshot := redemptionServer(t, "claude")
	profile := domain.ExecutionProfile{ID: "p", ProviderAccountID: "main", HarnessType: "claude-code", WorkspaceProvider: "git-worktree"}
	if err := db.CreateProfile(t.Context(), profile, s.now()); err != nil {
		t.Fatal(err)
	}
	task := domain.Task{ID: "fresh-task", Name: "Fresh", Type: domain.OneOff, ExecutionProfileID: profile.ID}
	if err := db.CreateTask(t.Context(), task, s.now()); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordCapacityHold(t.Context(), "main", s.now().Add(time.Hour), s.now()); err != nil {
		t.Fatal(err)
	}
	base := decision.Result{Decision: decision.Admit, UnlockedTier: domain.DispatchBehind}
	snapshot.Weekly.Remaining = .8
	held, err := s.evaluateCandidate(t.Context(), "main", task, "", snapshot, base, map[string]profileRevision{})
	if err != nil || held.Eligible || held.EligibleAt == nil {
		t.Fatalf("held=%+v err=%v", held, err)
	}
}
