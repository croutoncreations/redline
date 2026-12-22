package store_test

import (
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store"
)

// ActiveRunCount and ActivePoolClaimCount feed the scheduler's capacity
// decisions and the dashboard. Only preparing/running runs may count: if a
// finished run kept counting, a provider would stay "full" forever; if the
// count leaked across providers or pools, unrelated work would be blocked.
func TestActiveRunAndPoolClaimCountsOnlyCountLiveRunsInScope(t *testing.T) {
	db := openTaskDB(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for _, provider := range []string{"codex-main", "claude-main"} {
		if err := db.CreateProfile(ctx, domain.ExecutionProfile{
			ID: "profile-" + provider, ProviderAccountID: provider,
			HarnessType: "command", WorkspaceProvider: "existing-directory",
		}, now); err != nil {
			t.Fatal(err)
		}
	}
	admit := func(id, provider string, pools ...string) {
		t.Helper()
		if err := db.CreateTask(ctx, domain.Task{
			ID: id, Name: id, ExecutionProfileID: "profile-" + provider, Type: domain.OneOff,
		}, now); err != nil {
			t.Fatal(err)
		}
		if _, err := db.AdmitTaskWithLimits(ctx, "run-"+id, id, provider, "", pools,
			store.AdmissionLimits{Provider: 10}, now); err != nil {
			t.Fatal(err)
		}
	}
	check := func(label, provider, pool string, wantRuns, wantClaims int) {
		t.Helper()
		runs, err := db.ActiveRunCount(ctx, provider)
		if err != nil || runs != wantRuns {
			t.Fatalf("%s: ActiveRunCount(%s)=%d err=%v, want %d", label, provider, runs, err, wantRuns)
		}
		claims, err := db.ActivePoolClaimCount(ctx, provider, pool)
		if err != nil || claims != wantClaims {
			t.Fatalf("%s: ActivePoolClaimCount(%s,%s)=%d err=%v, want %d", label, provider, pool, claims, err, wantClaims)
		}
	}

	check("empty", "codex-main", "pool-a", 0, 0)

	admit("a1", "codex-main", "pool-a")           // stays preparing
	admit("a2", "codex-main", "pool-a", "pool-b") // will be running
	admit("a3", "codex-main", "pool-a")           // will complete
	admit("c1", "claude-main", "pool-a")          // other provider, same pool key
	check("preparing", "codex-main", "pool-a", 3, 3)

	if err := db.MarkRunRunning(ctx, "run-a2", domain.Workspace{}); err != nil {
		t.Fatal(err)
	}
	check("running counts", "codex-main", "pool-a", 3, 3)

	if err := db.CompleteRun(ctx, "run-a3", domain.RunCompletion{State: domain.RunCompleted}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	check("completed excluded", "codex-main", "pool-a", 2, 2)
	check("pool scoping", "codex-main", "pool-b", 2, 1)
	check("unclaimed pool", "codex-main", "pool-z", 2, 0)
	check("other provider isolated", "claude-main", "pool-a", 1, 1)
}
