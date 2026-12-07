package store_test

import (
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store"
)

var fuBase = time.Date(2026, 12, 8, 8, 30, 0, 0, time.UTC)

// fuRun creates a profile, task and finished run that proposals can belong to.
func fuRun(t *testing.T, db *store.DB, taskID, runID string) {
	t.Helper()
	ctx := t.Context()
	profile := domain.ExecutionProfile{ID: "tc-katie", ProviderAccountID: "claude-katie",
		HarnessType: "claude-code", WorkspaceProvider: "git-worktree", Repository: "/repos/toneclone"}
	if _, err := db.GetProfile(ctx, profile.ID); err != nil {
		if err := db.CreateProfile(ctx, profile, fuBase); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.GetTask(ctx, taskID); err != nil {
		if err := db.CreateTask(ctx, domain.Task{ID: taskID, Name: "ToneClone onboarding audit",
			ExecutionProfileID: profile.ID, Type: domain.Recurring, MinInterval: 24 * time.Hour}, fuBase); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.AdmitTask(ctx, runID, taskID, profile.ProviderAccountID, "", fuBase); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteRun(ctx, runID, domain.RunCompletion{State: domain.RunCompleted}, fuBase.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
}

func emailProposal() domain.FollowupProposal {
	return domain.FollowupProposal{
		Key:   "slow-confirmation-email",
		Title: "Confirmation email takes 3+ minutes to arrive",
		Finding: domain.FollowupFinding{
			Summary:  "The confirmation email took over 2 minutes on 4 of 5 attempts.",
			Evidence: []string{"2m12s, 2m48s, 3m41s, 1m05s, 2m30s"},
			Impact:   "Signup completion.",
		},
		Severity: domain.SeverityHigh, Kind: "investigate", Size: "medium",
		Repository: "/repos/toneclone",
		Prompt:     "Find out why signup confirmation emails take 2-4 minutes.",
	}
}

func TestProposedFollowupsAreListedOpenWithBothParts(t *testing.T) {
	t.Parallel()
	db := openTaskDB(t)
	fuRun(t, db, "tc-audit", "run-1")
	low := domain.FollowupProposal{Key: "cli-docs", Title: "CLI quickstart command renamed",
		Finding: domain.FollowupFinding{Summary: "Docs still say toneclone login."}, Severity: domain.SeverityLow,
		Repository: "/repos/toneclone", Prompt: "Update the quickstart."}

	created, err := db.ProposeFollowups(t.Context(), "run-1", []domain.FollowupProposal{emailProposal(), low}, store.FollowupPolicy{TTL: 30 * 24 * time.Hour}, fuBase.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if created != 2 {
		t.Fatalf("created = %d, want 2", created)
	}

	open, err := db.ListFollowups(t.Context(), store.FollowupFilter{State: domain.FollowupProposed})
	if err != nil {
		t.Fatal(err)
	}
	if len(open) != 2 {
		t.Fatalf("open = %d, want 2", len(open))
	}
	first := open[0]
	if first.Title != "Confirmation email takes 3+ minutes to arrive" || first.Severity != domain.SeverityHigh {
		t.Fatalf("highest severity should list first, got %+v", first)
	}
	if first.RunID != "run-1" || first.TaskID != "tc-audit" || first.TaskName != "ToneClone onboarding audit" {
		t.Fatalf("source = %q/%q/%q", first.RunID, first.TaskID, first.TaskName)
	}
	if first.Finding.Summary == "" || len(first.Finding.Evidence) != 1 || first.Finding.Impact != "Signup completion." {
		t.Fatalf("finding = %+v", first.Finding)
	}
	if first.Prompt != "Find out why signup confirmation emails take 2-4 minutes." || first.Edited {
		t.Fatalf("prompt = %q edited=%v", first.Prompt, first.Edited)
	}
	if first.Read || first.State != domain.FollowupProposed {
		t.Fatalf("new follow-up should be unread and proposed: %+v", first)
	}
	if want := fuBase.Add(2*time.Minute + 30*24*time.Hour); first.ExpiresAt == nil || !first.ExpiresAt.Equal(want) {
		t.Fatalf("expires_at = %v, want %v", first.ExpiresAt, want)
	}
}
