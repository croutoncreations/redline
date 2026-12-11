package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/usage"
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

// A routed dispatch must report the successful evaluation that explained the
// wait, while still trying every approved account for an actual admission.
func TestRoutingDispatchPreservesEvaluationAcrossFallbacks(t *testing.T) {
	for _, tc := range []struct {
		name, primary, fallback, account string
		admitted, wantError              bool
	}{
		{name: "primary wait then paused fallback", primary: "wait", fallback: "paused", account: "main"},
		{name: "primary wait then failing fallback", primary: "wait", fallback: "error", account: "main"},
		{name: "primary error then waiting fallback", primary: "error", fallback: "wait", account: "other"},
		{name: "all routes fail", primary: "error", fallback: "error", wantError: true},
		{name: "fallback admits after primary wait", primary: "wait", fallback: "admit", account: "other", admitted: true},
		{name: "fallback admits after primary error", primary: "error", fallback: "admit", account: "other", admitted: true},
		{name: "primary admission wins", primary: "admit", fallback: "paused", account: "main", admitted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db, snapshot := redemptionServer(t, "codex")
			s.config.ActivePolicy = "standard"
			s.config.Policies = map[string]config.Policy{"standard": {
				TriggerMargin: .02, RollingReserve: .25,
				PaceThresholds: []config.PaceThreshold{{TimeRemaining: "72h", MinWeeklyRemaining: .5}},
			}}
			s.config.Providers["main"] = config.Provider{Provider: "codex", UsageSource: "native", WindowWeeklyCost: .1}
			s.config.Providers["other"] = config.Provider{Provider: "claude", UsageSource: "native", WindowWeeklyCost: .1}
			snapshot.BankedResetDetails = nil
			snapshot.Weekly.Remaining = .1
			other := snapshot
			other.Account, other.Provider = "other", "claude"
			if tc.primary == "admit" {
				snapshot.Weekly.Remaining = .8
			}
			if tc.fallback == "admit" {
				other.Weekly.Remaining = .8
			}
			source := staticUsageSource{snapshots: map[string]decision.UsageSnapshot{"main": snapshot, "other": other}}
			s.usageSources = usage.NewManager(source, source, s.now)
			s.executor = routingNoopExecutor{}
			notifier := &redemptionNotifier{}
			s.notifier = notifier
			profiles := []domain.ExecutionProfile{
				{ID: "main-profile", ProviderAccountID: "main", HarnessType: "codex-cli", WorkspaceProvider: "git-worktree"},
				{ID: "other-profile", ProviderAccountID: "other", HarnessType: "claude-code", WorkspaceProvider: "git-worktree"},
			}
			for _, profile := range profiles {
				if err := db.CreateProfile(t.Context(), profile, s.now()); err != nil {
					t.Fatal(err)
				}
			}
			task := domain.Task{ID: "routed", Name: "Routed", Type: domain.OneOff, ExecutionProfileID: "main-profile", FallbackExecutionProfileIDs: []string{"other-profile"}}
			if err := db.CreateTask(t.Context(), task, s.now()); err != nil {
				t.Fatal(err)
			}
			if tc.primary == "error" {
				delete(s.config.Providers, "main")
			}
			if tc.fallback == "error" {
				delete(s.config.Providers, "other")
			}
			if tc.fallback == "paused" {
				if err := db.SetProviderPaused(t.Context(), "other", true); err != nil {
					t.Fatal(err)
				}
			}

			r := httptest.NewRequest(http.MethodPost, "/v1/tasks/routed/dispatch", nil)
			r.SetPathValue("task", task.ID)
			w := httptest.NewRecorder()
			s.dispatchTask(w, r)
			s.workers.Wait()
			if tc.wantError {
				if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), `main`) {
					t.Fatalf("all errors: status=%d body=%s", w.Code, w.Body.String())
				}
				return
			}
			wantStatus := http.StatusOK
			if tc.admitted {
				wantStatus = http.StatusAccepted
			}
			if w.Code != wantStatus {
				t.Fatalf("status=%d want=%d body=%s", w.Code, wantStatus, w.Body.String())
			}
			var response schedulerResponse
			if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if response.Snapshot.Account != tc.account {
				t.Fatalf("response account=%q want=%q: %+v", response.Snapshot.Account, tc.account, response.Result)
			}
			if tc.admitted {
				if response.Run == nil || response.Run.ProviderAccountID != tc.account {
					t.Fatalf("wrong admitted run: %+v", response.Run)
				}
			} else if response.Result.Decision != decision.Wait || response.Run != nil {
				t.Fatalf("expected WAIT without run: %+v", response)
			}
			if tc.primary != "error" && tc.fallback != "error" {
				for _, event := range notifier.events {
					if event.Type == domain.EventSchedulerError {
						t.Fatalf("ordinary wait emitted scheduler error: %+v", event)
					}
				}
			}
		})
	}
}

type routingNoopExecutor struct{}

func (routingNoopExecutor) Execute(context.Context, domain.Run, domain.Task, domain.ExecutionProfile) error {
	return nil
}
