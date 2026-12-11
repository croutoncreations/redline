package store_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store"
)

func markSuggestionTask(t *testing.T, db *store.DB, taskID, schedule string) {
	t.Helper()
	task, err := db.GetTask(t.Context(), taskID)
	if err != nil {
		t.Fatal(err)
	}
	task.SuggestionSchedule = schedule
	task.MinInterval = time.Hour
	if schedule == "once" {
		task.Type = domain.OneOff
		task.MinInterval = 0
	}
	if err := db.UpdateTask(t.Context(), task, fuBase); err != nil {
		t.Fatal(err)
	}
}

// Seed real discovery runs before testing ingestion independently of cadence.
// Start recurring, then callers may choose another discovery cadence; discovery
// identity itself must exist before any run history is created.
func seedSuggestionRuns(t *testing.T, db *store.DB, taskID string, runIDs ...string) {
	t.Helper()
	profile := domain.ExecutionProfile{ID: "tc-katie", ProviderAccountID: "claude-katie", HarnessType: "claude-code", WorkspaceProvider: "git-worktree", Repository: "/repos/toneclone"}
	if _, err := db.GetProfile(t.Context(), profile.ID); err != nil {
		if err := db.CreateProfile(t.Context(), profile, fuBase); err != nil {
			t.Fatal(err)
		}
	}
	task := domain.Task{ID: taskID, Name: "Discover suggestions", ExecutionProfileID: profile.ID, Type: domain.Recurring, SuggestionSchedule: "interval", MinInterval: time.Hour}
	if err := db.CreateTask(t.Context(), task, fuBase); err != nil {
		t.Fatal(err)
	}
	for i, runID := range runIDs {
		now := fuBase.Add(time.Duration(i) * 2 * time.Hour)
		if _, err := db.AdmitTask(t.Context(), runID, taskID, profile.ProviderAccountID, "", now); err != nil {
			t.Fatal(err)
		}
		if err := db.CompleteRun(t.Context(), runID, domain.RunCompletion{State: domain.RunCompleted}, now.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSuggestionRepeatsRespectInboxDecisionsAndDrafts(t *testing.T) {
	for _, schedule := range []string{"once", "interval", "after_resolved"} {
		for _, state := range []domain.FollowupState{domain.FollowupProposed, domain.FollowupSnoozed, domain.FollowupDismissed, domain.FollowupExpired, domain.FollowupQueued} {
			t.Run(schedule+"/"+string(state), func(t *testing.T) {
				t.Parallel()
				db := openTaskDB(t)
				// Both persisted runs exist before the later result is ingested. This
				// tests ingestion independently of the admission gate's scheduling policy.
				seedSuggestionRuns(t, db, "discover", "first-run", "later-run")
				markSuggestionTask(t, db, "discover", schedule)
				policy := store.FollowupPolicy{TTL: 24 * time.Hour}
				p := emailProposal()
				p.ReportURL = "https://example.com/original-evidence"
				if n, err := db.ProposeFollowups(t.Context(), "first-run", []domain.FollowupProposal{p}, policy, fuBase); err != nil || n != 1 {
					t.Fatalf("initial proposal: %d %v", n, err)
				}
				items, err := db.ListFollowups(t.Context(), store.FollowupFilter{TaskID: "discover"})
				if err != nil || len(items) != 1 {
					t.Fatalf("initial items: %+v %v", items, err)
				}
				id := items[0].ID
				if err := db.SaveFollowupPrompt(t.Context(), id, "Owner's carefully refined draft", fuBase.Add(time.Minute)); err != nil {
					t.Fatal(err)
				}
				if err := db.MarkFollowupsRead(t.Context(), store.FollowupSelection{IDs: []string{id}}, fuBase.Add(2*time.Minute)); err != nil {
					t.Fatal(err)
				}
				switch state {
				case domain.FollowupSnoozed:
					if err := db.SnoozeFollowup(t.Context(), id, fuBase.Add(7*24*time.Hour), fuBase.Add(time.Hour)); err != nil {
						t.Fatal(err)
					}
				case domain.FollowupDismissed:
					if err := db.DismissFollowup(t.Context(), id, "Not worth pursuing", fuBase.Add(time.Hour)); err != nil {
						t.Fatal(err)
					}
				case domain.FollowupExpired:
					if sweep, err := db.SweepFollowups(t.Context(), fuBase.Add(24*time.Hour)); err != nil || sweep.Expired != 1 {
						t.Fatalf("expiry: %+v %v", sweep, err)
					}
				case domain.FollowupQueued:
					if _, err := db.QueueFollowup(t.Context(), id, store.QueueFollowupRequest{ProfileID: "tc-katie"}, fuBase.Add(time.Hour)); err != nil {
						t.Fatal(err)
					}
				}
				before, err := db.GetFollowup(t.Context(), id)
				if err != nil {
					t.Fatal(err)
				}
				again := p
				again.Title = "A rewritten title from the new scan"
				again.Prompt = "An agent's rewritten prompt"
				again.Finding = domain.FollowupFinding{Summary: "New finding text", Evidence: []string{"new evidence"}, Impact: "new impact"}
				again.Severity = domain.SeverityCritical
				again.ReportURL = "https://example.com/new-evidence"
				// A later policy also must not prolong an existing item's expiry.
				laterPolicy := store.FollowupPolicy{TTL: 90 * 24 * time.Hour}
				if n, err := db.ProposeFollowups(t.Context(), "later-run", []domain.FollowupProposal{again}, laterPolicy, fuBase.Add(2*24*time.Hour)); err != nil || n != 0 {
					t.Fatalf("repeat created another item: %d %v", n, err)
				}
				items, err = db.ListFollowups(t.Context(), store.FollowupFilter{TaskID: "discover"})
				if err != nil || len(items) != 1 {
					t.Fatalf("repeat items: %+v %v", items, err)
				}
				want := before
				if state == domain.FollowupProposed || state == domain.FollowupSnoozed {
					want.SeenCount++
				}
				if !reflect.DeepEqual(items[0], want) {
					t.Fatalf("repeat changed owner's proposal:\ngot  %+v\nwant %+v", items[0], want)
				}

				// Explicit owner restore/undo remains the route back into the inbox;
				// later scans still preserve that restored item instead of replacing it.
				if state == domain.FollowupDismissed || state == domain.FollowupExpired || state == domain.FollowupQueued {
					if state == domain.FollowupQueued {
						if err := db.UndoQueueFollowup(t.Context(), id, fuBase.Add(3*24*time.Hour)); err != nil {
							t.Fatal(err)
						}
					} else if err := db.RestoreFollowup(t.Context(), id, policy, fuBase.Add(3*24*time.Hour)); err != nil {
						t.Fatal(err)
					}
					restored, err := db.GetFollowup(t.Context(), id)
					if err != nil {
						t.Fatal(err)
					}
					if n, err := db.ProposeFollowups(t.Context(), "later-run", []domain.FollowupProposal{again}, laterPolicy, fuBase.Add(4*24*time.Hour)); err != nil || n != 0 {
						t.Fatalf("restored repeat: %d %v", n, err)
					}
					got, err := db.GetFollowup(t.Context(), id)
					if err != nil {
						t.Fatal(err)
					}
					restored.SeenCount++
					if !reflect.DeepEqual(got, restored) {
						t.Fatalf("repeat replaced restored proposal: %+v want %+v", got, restored)
					}
				}
			})
		}
	}
}

func TestSuggestionDedupIsScopedToSourceTaskAndKey(t *testing.T) {
	db := openTaskDB(t)
	for _, taskID := range []string{"first-discovery", "second-discovery"} {
		seedSuggestionRuns(t, db, taskID, taskID+"-run")
		markSuggestionTask(t, db, taskID, "interval")
	}
	p := emailProposal()
	if _, err := db.ProposeFollowups(t.Context(), "first-discovery-run", []domain.FollowupProposal{p}, store.FollowupPolicy{}, fuBase); err != nil {
		t.Fatal(err)
	}
	items, err := db.ListFollowups(t.Context(), store.FollowupFilter{TaskID: "first-discovery"})
	if err != nil || len(items) != 1 {
		t.Fatalf("initial items: %+v %v", items, err)
	}
	if err := db.DismissFollowup(t.Context(), items[0].ID, "", fuBase); err != nil {
		t.Fatal(err)
	}
	if n, err := db.ProposeFollowups(t.Context(), "second-discovery-run", []domain.FollowupProposal{p}, store.FollowupPolicy{}, fuBase); err != nil || n != 1 {
		t.Fatalf("another task's key was suppressed: %d %v", n, err)
	}
	p.Key = "another-idea"
	if n, err := db.ProposeFollowups(t.Context(), "first-discovery-run", []domain.FollowupProposal{p}, store.FollowupPolicy{}, fuBase); err != nil || n != 1 {
		t.Fatalf("another key was suppressed: %d %v", n, err)
	}
}
