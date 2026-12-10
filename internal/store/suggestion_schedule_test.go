package store_test

import (
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store"
	"testing"
	"time"
)

func discoveryFixture(t *testing.T, schedule, resolution string) (*store.DB, domain.Task, domain.ExecutionProfile, time.Time) {
	t.Helper()
	db, task, p, _, now := routingFixture(t)
	task.Type = domain.Recurring
	task.MinInterval = time.Hour
	task.SuggestionSchedule = schedule
	task.SuggestionResolution = resolution
	if err := db.UpdateTask(t.Context(), task, now); err != nil {
		t.Fatal(err)
	}
	return db, task, p, now
}

func TestSuggestionScheduleRoundTripAndEmptyCooldown(t *testing.T) {
	db, task, p, now := discoveryFixture(t, "interval", "")
	got, err := db.GetTask(t.Context(), task.ID)
	if err != nil || got.SuggestionSchedule != "interval" || got.MinInterval != time.Hour {
		t.Fatalf("roundtrip: %+v %v", got, err)
	}
	if _, err := db.AdmitTask(t.Context(), "first", task.ID, p.ProviderAccountID, "rev", now); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteRun(t.Context(), "first", domain.RunCompletion{State: domain.RunCompleted}, now); err != nil {
		t.Fatal(err)
	}
	// No proposals still imposes a cooldown, even for a manual firesale attempt.
	if _, err := db.AdmitTaskWithLimits(t.Context(), "too-soon", task.ID, p.ProviderAccountID, "rev", nil, store.AdmissionLimits{Provider: 1, ProviderFiresale: true}, now.Add(time.Minute)); err == nil {
		t.Fatal("empty discovery spun immediately")
	}
	if _, err := db.AdmitTask(t.Context(), "later", task.ID, p.ProviderAccountID, "rev", now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
}

func TestSuggestionResolutionGateAndQueuedWork(t *testing.T) {
	for _, policy := range []string{"", "completed", "queued"} {
		t.Run("policy-"+policy, func(t *testing.T) {
			db, task, p, now := discoveryFixture(t, "after_resolved", policy)
			if _, err := db.AdmitTask(t.Context(), "discover", task.ID, p.ProviderAccountID, "rev", now); err != nil {
				t.Fatal(err)
			}
			if _, err := db.ProposeFollowups(t.Context(), "discover", []domain.FollowupProposal{emailProposal()}, store.FollowupPolicy{}, now); err != nil {
				t.Fatal(err)
			}
			if err := db.CompleteRun(t.Context(), "discover", domain.RunCompletion{State: domain.RunCompleted}, now); err != nil {
				t.Fatal(err)
			}
			now = now.Add(2 * time.Hour)
			checkBlocked := func() {
				t.Helper()
				if _, err := db.AdmitTask(t.Context(), "blocked", task.ID, p.ProviderAccountID, "rev", now); err == nil {
					t.Fatal("manual admission bypassed unresolved suggestions")
				}
				candidates, err := db.DispatchCandidates(t.Context(), p.ProviderAccountID)
				if err != nil {
					t.Fatal(err)
				}
				for _, candidate := range candidates {
					if candidate.ID == task.ID {
						t.Fatal("blocked discovery remained candidate")
					}
				}
			}
			checkBlocked()
			proposals, err := db.ListFollowups(t.Context(), store.FollowupFilter{TaskID: task.ID})
			if err != nil || len(proposals) != 1 {
				t.Fatalf("proposals: %v %v", proposals, err)
			}
			f := proposals[0]
			if err := db.SnoozeFollowup(t.Context(), f.ID, now.Add(time.Hour), now); err != nil {
				t.Fatal(err)
			}
			checkBlocked()
			// Queueing a snoozed proposal is allowed and resolves only the queued policy.
			queued, err := db.QueueFollowup(t.Context(), f.ID, store.QueueFollowupRequest{ProfileID: p.ID}, now)
			if err != nil {
				t.Fatal(err)
			}
			if policy != "queued" {
				checkBlocked()
			}
			if _, err := db.AdmitTask(t.Context(), "do-work", queued.ID, p.ProviderAccountID, "rev", now); err != nil {
				t.Fatal(err)
			}
			if err := db.CompleteRun(t.Context(), "do-work", domain.RunCompletion{State: domain.RunFailed}, now); err != nil {
				t.Fatal(err)
			}
			if policy != "queued" {
				checkBlocked()
			}
			if err := db.SetTaskControl(t.Context(), queued.ID, "retry", now); err != nil {
				t.Fatal(err)
			}
			if _, err := db.AdmitTask(t.Context(), "finish-work", queued.ID, p.ProviderAccountID, "rev", now); err != nil {
				t.Fatal(err)
			}
			if err := db.CompleteRun(t.Context(), "finish-work", domain.RunCompletion{State: domain.RunCompleted}, now); err != nil {
				t.Fatal(err)
			}
			if _, err := db.AdmitTask(t.Context(), "next-cycle", task.ID, p.ProviderAccountID, "rev", now); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSuggestionGateAllowsOwnContinuation(t *testing.T) {
	db, task, p, now := discoveryFixture(t, "after_resolved", "completed")
	if _, err := db.AdmitTask(t.Context(), "discover", task.ID, p.ProviderAccountID, "rev", now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ProposeFollowups(t.Context(), "discover", []domain.FollowupProposal{emailProposal()}, store.FollowupPolicy{}, now); err != nil {
		t.Fatal(err)
	}
	c := &domain.Continuation{RunID: "discover", OriginRunID: "discover", Profile: p, StoppedAt: now}
	if err := db.CompleteRun(t.Context(), "discover", domain.RunCompletion{State: domain.RunFailed, RetryAt: &now, Continuation: c}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AdmitTaskWithLimits(t.Context(), "continue", task.ID, p.ProviderAccountID, "rev", nil, store.AdmissionLimits{Provider: 1, SnapshotObservedAt: now.Add(time.Minute)}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
}

func TestSuggestionScopeAndScheduleValidation(t *testing.T) {
	db, task, p, now := discoveryFixture(t, "interval", "")
	for _, mutate := range []func(*domain.Task){
		func(t *domain.Task) { t.MinInterval = 0 }, func(t *domain.Task) { t.Type = domain.OneOff },
		func(t *domain.Task) { t.SuggestionSchedule = "unknown" }, func(t *domain.Task) { t.SuggestionResolution = "queued" },
		func(t *domain.Task) { t.FiresaleMinInterval = time.Minute },
	} {
		bad := task
		mutate(&bad)
		if err := db.UpdateTask(t.Context(), bad, now); err == nil {
			t.Fatal("accepted invalid discovery schedule")
		}
	}
	badProfile := p
	badProfile.FinalizeCommand = "publish"
	if err := db.UpdateProfile(t.Context(), badProfile); err == nil {
		t.Fatal("allowed lifecycle command on discovery")
	}
	if _, err := db.AdmitTask(t.Context(), "first", task.ID, p.ProviderAccountID, "rev", now); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteRun(t.Context(), "first", domain.RunCompletion{State: domain.RunCompleted}, now); err != nil {
		t.Fatal(err)
	}
	badProfile = p
	badProfile.Repository = t.TempDir()
	if err := db.UpdateProfile(t.Context(), badProfile); err == nil {
		t.Fatal("changed existing discovery repository")
	}
	badProfile.ID = "new"
	if err := db.CreateProfile(t.Context(), badProfile, now); err != nil {
		t.Fatal(err)
	}
	task.ExecutionProfileID = badProfile.ID
	task.FallbackExecutionProfileIDs = nil
	if err := db.UpdateTask(t.Context(), task, now); err == nil {
		t.Fatal("moved discovery to different repository")
	}
}

func TestDiscoveryIdentityCannotBeClearedAfterHistory(t *testing.T) {
	for _, marked := range []bool{true, false} {
		t.Run(map[bool]string{true: "clear", false: "enable"}[marked], func(t *testing.T) {
			db, task, p, now := discoveryFixture(t, "interval", "")
			task.FallbackExecutionProfileIDs = nil
			if !marked {
				task.SuggestionSchedule = ""
			}
			if err := db.UpdateTask(t.Context(), task, now); err != nil {
				t.Fatal(err)
			}
			if _, err := db.AdmitTask(t.Context(), "first", task.ID, p.ProviderAccountID, "rev", now); err != nil {
				t.Fatal(err)
			}
			if err := db.CompleteRun(t.Context(), "first", domain.RunCompletion{State: domain.RunCompleted}, now); err != nil {
				t.Fatal(err)
			}
			if marked {
				task.SuggestionSchedule = ""
			} else {
				task.SuggestionSchedule = "interval"
			}
			if err := db.UpdateTask(t.Context(), task, now); err == nil {
				t.Fatal("changed historical discovery identity")
			}
			if !marked {
				return
			}
			task.SuggestionSchedule = "once"
			task.Type = domain.OneOff
			if err := db.UpdateTask(t.Context(), task, now); err != nil {
				t.Fatalf("safe schedule change: %v", err)
			}
			// Purely lexical aliases preserve repository scope.
			p.Repository += "/."
			if err := db.UpdateProfile(t.Context(), p); err != nil {
				t.Fatalf("clean equivalent profile path: %v", err)
			}
			alternate := p
			alternate.ID = "alias"
			alternate.Repository += "/"
			if err := db.CreateProfile(t.Context(), alternate, now); err != nil {
				t.Fatal(err)
			}
			task.ExecutionProfileID = alternate.ID
			if err := db.UpdateTask(t.Context(), task, now); err != nil {
				t.Fatalf("clean equivalent task path: %v", err)
			}
		})
	}
}
