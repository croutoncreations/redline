package store_test

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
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
			ExecutionProfileID: profile.ID, Type: domain.Recurring}, fuBase); err != nil {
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

func TestRecurringFindingUpdatesTheOpenFollowupInsteadOfAddingOne(t *testing.T) {
	t.Parallel()
	db := openTaskDB(t)
	policy := store.FollowupPolicy{TTL: 30 * 24 * time.Hour}
	fuRun(t, db, "tc-audit", "run-1")
	if _, err := db.ProposeFollowups(t.Context(), "run-1", []domain.FollowupProposal{emailProposal()}, policy, fuBase); err != nil {
		t.Fatal(err)
	}
	first, _ := db.ListFollowups(t.Context(), store.FollowupFilter{State: domain.FollowupProposed})
	if err := db.MarkFollowupsRead(t.Context(), store.FollowupSelection{IDs: []string{first[0].ID}}, fuBase); err != nil {
		t.Fatal(err)
	}

	fuRun(t, db, "tc-audit", "run-2")
	again := emailProposal()
	again.Finding.Summary = "Still slow: 3 of 5 attempts over 2 minutes."
	later := fuBase.Add(7 * 24 * time.Hour)
	created, err := db.ProposeFollowups(t.Context(), "run-2", []domain.FollowupProposal{again}, policy, later)
	if err != nil {
		t.Fatal(err)
	}
	if created != 0 {
		t.Fatalf("created = %d, want 0 (seen again)", created)
	}
	open, _ := db.ListFollowups(t.Context(), store.FollowupFilter{State: domain.FollowupProposed})
	if len(open) != 1 {
		t.Fatalf("open = %d, want 1", len(open))
	}
	item := open[0]
	if item.SeenCount != 2 || item.RunID != "run-2" || item.Finding.Summary != again.Finding.Summary {
		t.Fatalf("seen again should refresh the finding: %+v", item)
	}
	if item.Read {
		t.Fatal("a finding seen again should be unread again")
	}
	if want := later.Add(30 * 24 * time.Hour); item.ExpiresAt == nil || !item.ExpiresAt.Equal(want) {
		t.Fatalf("expiry clock should restart: %v, want %v", item.ExpiresAt, want)
	}

	// A dismissed finding that shows up again is a new item.
	if err := db.DismissFollowup(t.Context(), item.ID, "not now", later); err != nil {
		t.Fatal(err)
	}
	fuRun(t, db, "tc-audit", "run-3")
	if created, err := db.ProposeFollowups(t.Context(), "run-3", []domain.FollowupProposal{emailProposal()}, policy, later.Add(time.Hour)); err != nil || created != 1 {
		t.Fatalf("after dismissal: created=%d err=%v", created, err)
	}
}

func TestSummaryCountsUnreadUntilActedOnOrMarkedRead(t *testing.T) {
	t.Parallel()
	db := openTaskDB(t)
	fuRun(t, db, "tc-audit", "run-1")
	proposals := []domain.FollowupProposal{emailProposal()}
	for i, sev := range []domain.FollowupSeverity{domain.SeverityMedium, domain.SeverityLow} {
		proposals = append(proposals, domain.FollowupProposal{Key: "item-" + string(rune('a'+i)), Title: "Item",
			Finding: domain.FollowupFinding{Summary: "s"}, Severity: sev, Repository: "/repos/toneclone", Prompt: "p"})
	}
	if _, err := db.ProposeFollowups(t.Context(), "run-1", proposals, store.FollowupPolicy{}, fuBase); err != nil {
		t.Fatal(err)
	}
	summary := func() store.FollowupSummary {
		t.Helper()
		s, err := db.FollowupSummary(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if s := summary(); s.Open != 3 || s.Unread != 3 || s.UnreadHigh != 1 || s.BySeverity[domain.SeverityHigh] != 1 {
		t.Fatalf("initial summary = %+v", s)
	}
	open, _ := db.ListFollowups(t.Context(), store.FollowupFilter{State: domain.FollowupProposed})
	// Acting on one clears it from both counts' unread side.
	if err := db.DismissFollowup(t.Context(), open[2].ID, "", fuBase); err != nil {
		t.Fatal(err)
	}
	if s := summary(); s.Open != 2 || s.Unread != 2 {
		t.Fatalf("after dismiss = %+v", s)
	}
	// Mark all as read clears the badge but keeps the items open.
	if err := db.MarkFollowupsRead(t.Context(), store.FollowupSelection{All: true}, fuBase); err != nil {
		t.Fatal(err)
	}
	if s := summary(); s.Open != 2 || s.Unread != 0 || s.UnreadHigh != 0 {
		t.Fatalf("after mark all read = %+v", s)
	}
}

func proposeOne(t *testing.T, db *store.DB, policy store.FollowupPolicy) domain.Followup {
	t.Helper()
	fuRun(t, db, "tc-audit", "run-1")
	if _, err := db.ProposeFollowups(t.Context(), "run-1", []domain.FollowupProposal{emailProposal()}, policy, fuBase); err != nil {
		t.Fatal(err)
	}
	open, err := db.ListFollowups(t.Context(), store.FollowupFilter{State: domain.FollowupProposed})
	if err != nil || len(open) != 1 {
		t.Fatalf("open=%d err=%v", len(open), err)
	}
	return open[0]
}

func TestEditedPromptIsKeptBesideTheProposedOneUntilReset(t *testing.T) {
	t.Parallel()
	db := openTaskDB(t)
	item := proposeOne(t, db, store.FollowupPolicy{})
	edited := item.ProposedPrompt + "\n- Check SES sandbox limits first."
	if err := db.SaveFollowupPrompt(t.Context(), item.ID, edited, fuBase); err != nil {
		t.Fatal(err)
	}
	got, _ := db.GetFollowup(t.Context(), item.ID)
	if !got.Edited || got.Prompt != edited || got.ProposedPrompt != item.ProposedPrompt {
		t.Fatalf("after edit: edited=%v prompt=%q proposed=%q", got.Edited, got.Prompt, got.ProposedPrompt)
	}
	// Saving the proposed text again is the same as no edit.
	if err := db.SaveFollowupPrompt(t.Context(), item.ID, item.ProposedPrompt, fuBase); err != nil {
		t.Fatal(err)
	}
	if got, _ := db.GetFollowup(t.Context(), item.ID); got.Edited {
		t.Fatal("saving the proposed text should clear the edit")
	}
	_ = db.SaveFollowupPrompt(t.Context(), item.ID, edited, fuBase)
	if err := db.ResetFollowupPrompt(t.Context(), item.ID, fuBase); err != nil {
		t.Fatal(err)
	}
	if got, _ := db.GetFollowup(t.Context(), item.ID); got.Edited || got.Prompt != item.ProposedPrompt {
		t.Fatalf("after reset: %+v", got)
	}
	if err := db.SaveFollowupPrompt(t.Context(), item.ID, "   ", fuBase); err == nil {
		t.Fatal("a blank prompt must be rejected")
	}
}

func TestSnoozedFollowupReturnsUnreadWhenDueAndPausesExpiry(t *testing.T) {
	t.Parallel()
	db := openTaskDB(t)
	item := proposeOne(t, db, store.FollowupPolicy{TTL: 10 * 24 * time.Hour})
	snoozeAt := fuBase.Add(2 * 24 * time.Hour)
	until := snoozeAt.Add(12 * 24 * time.Hour)
	if err := db.SnoozeFollowup(t.Context(), item.ID, until, snoozeAt); err != nil {
		t.Fatal(err)
	}
	if s, _ := db.FollowupSummary(t.Context()); s.Open != 0 || s.Snoozed != 1 {
		t.Fatalf("snoozed summary = %+v", s)
	}
	// The original expiry (day 10) passes while snoozed (until day 14): nothing expires.
	if n, err := db.SweepFollowups(t.Context(), fuBase.Add(11*24*time.Hour)); err != nil || n.Expired != 0 || n.Woken != 0 {
		t.Fatalf("mid-snooze sweep = %+v err=%v", n, err)
	}
	n, err := db.SweepFollowups(t.Context(), until)
	if err != nil || n.Woken != 1 {
		t.Fatalf("wake sweep = %+v err=%v", n, err)
	}
	got, _ := db.GetFollowup(t.Context(), item.ID)
	if got.State != domain.FollowupProposed || got.Read || got.SnoozedUntil != nil {
		t.Fatalf("woken follow-up = %+v", got)
	}
	// Snoozing paused the clock: 8 of 10 days were left when it was snoozed.
	if want := until.Add(8 * 24 * time.Hour); got.ExpiresAt == nil || !got.ExpiresAt.Equal(want) {
		t.Fatalf("expires_at = %v, want %v", got.ExpiresAt, want)
	}
}

func TestUntouchedFollowupsExpireAndCanBeRestored(t *testing.T) {
	t.Parallel()
	db := openTaskDB(t)
	item := proposeOne(t, db, store.FollowupPolicy{TTL: 14 * 24 * time.Hour})
	if n, _ := db.SweepFollowups(t.Context(), fuBase.Add(13*24*time.Hour)); n.Expired != 0 {
		t.Fatalf("expired early: %+v", n)
	}
	// Marking read does not keep it alive.
	_ = db.MarkFollowupsRead(t.Context(), store.FollowupSelection{All: true}, fuBase)
	at := fuBase.Add(14 * 24 * time.Hour)
	if n, err := db.SweepFollowups(t.Context(), at); err != nil || n.Expired != 1 {
		t.Fatalf("sweep = %+v err=%v", n, err)
	}
	if got, _ := db.GetFollowup(t.Context(), item.ID); got.State != domain.FollowupExpired {
		t.Fatalf("state = %s", got.State)
	}
	if err := db.RestoreFollowup(t.Context(), item.ID, store.FollowupPolicy{TTL: 14 * 24 * time.Hour}, at); err != nil {
		t.Fatal(err)
	}
	got, _ := db.GetFollowup(t.Context(), item.ID)
	if got.State != domain.FollowupProposed || got.Read {
		t.Fatalf("restored = %+v", got)
	}
	if want := at.Add(14 * 24 * time.Hour); got.ExpiresAt == nil || !got.ExpiresAt.Equal(want) {
		t.Fatalf("restored expiry = %v, want %v", got.ExpiresAt, want)
	}
	// Never-expiring items (TTL 0) are untouched by the sweep.
	never := proposeOneMore(t, db, "never", store.FollowupPolicy{TTLBySeverity: map[domain.FollowupSeverity]time.Duration{domain.SeverityHigh: 0}, TTL: time.Hour})
	if never.ExpiresAt != nil {
		t.Fatalf("high severity set to never should not expire: %v", never.ExpiresAt)
	}
}

func proposeOneMore(t *testing.T, db *store.DB, key string, policy store.FollowupPolicy) domain.Followup {
	t.Helper()
	fuRun(t, db, "tc-audit", "run-"+key)
	p := emailProposal()
	p.Key = key
	if _, err := db.ProposeFollowups(t.Context(), "run-"+key, []domain.FollowupProposal{p}, policy, fuBase); err != nil {
		t.Fatal(err)
	}
	items, _ := db.ListFollowups(t.Context(), store.FollowupFilter{RunID: "run-" + key})
	return items[0]
}

func TestQueueingCreatesOneOffTaskWithPromptNoteAndProvenance(t *testing.T) {
	t.Parallel()
	db := openTaskDB(t)
	item := proposeOne(t, db, store.FollowupPolicy{})
	edited := item.ProposedPrompt + "\n- Check SES sandbox limits first."
	_ = db.SaveFollowupPrompt(t.Context(), item.ID, edited, fuBase)
	profile := domain.ExecutionProfile{ID: "tc-steve", ProviderAccountID: "claude-steve",
		HarnessType: "claude-code", WorkspaceProvider: "git-worktree", Repository: "/repos/toneclone"}
	if err := db.CreateProfile(t.Context(), profile, fuBase); err != nil {
		t.Fatal(err)
	}

	task, err := db.QueueFollowup(t.Context(), item.ID, store.QueueFollowupRequest{
		ProfileID: "tc-steve", Note: "Prioritise the resend link.", Footer: "Proposed by run run-1.",
	}, fuBase.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if task.Type != domain.OneOff || task.ExecutionProfileID != "tc-steve" || !strings.HasPrefix(task.Name, "Follow-up: ") {
		t.Fatalf("task = %+v", task)
	}
	for _, part := range []string{edited, "Prioritise the resend link.", "Proposed by run run-1."} {
		if !strings.Contains(task.Prompt, part) {
			t.Fatalf("prompt missing %q:\n%s", part, task.Prompt)
		}
	}
	stored, err := db.GetTask(t.Context(), task.ID)
	if err != nil || stored.State != domain.Queued {
		t.Fatalf("stored task = %+v err=%v", stored, err)
	}
	got, _ := db.GetFollowup(t.Context(), item.ID)
	if got.State != domain.FollowupQueued || got.QueuedTaskID != task.ID || got.QueuedProfileID != "tc-steve" || !got.Read {
		t.Fatalf("follow-up after queue = %+v", got)
	}
	// Queueing twice is a conflict, not a second job.
	if _, err := db.QueueFollowup(t.Context(), item.ID, store.QueueFollowupRequest{ProfileID: "tc-steve"}, fuBase); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("second queue err = %v", err)
	}
	// Undo removes the job (it hasn't run) and reopens the follow-up.
	if err := db.UndoQueueFollowup(t.Context(), item.ID, fuBase.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.GetTask(t.Context(), task.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("undone task should be gone, err=%v", err)
	}
	if got, _ := db.GetFollowup(t.Context(), item.ID); got.State != domain.FollowupProposed || got.QueuedTaskID != "" {
		t.Fatalf("after undo = %+v", got)
	}
}

func TestUndoIsRefusedOnceTheSchedulerHasPickedTheJob(t *testing.T) {
	t.Parallel()
	db := openTaskDB(t)
	item := proposeOne(t, db, store.FollowupPolicy{})
	task, err := db.QueueFollowup(t.Context(), item.ID, store.QueueFollowupRequest{ProfileID: "tc-katie"}, fuBase)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.RecordSchedulerDecision(t.Context(), domain.SchedulerDecision{
		ProviderAccountID: "claude-katie", DecisionJSON: []byte(`{}`), SelectedTaskID: task.ID}, fuBase); err != nil {
		t.Fatal(err)
	}
	if err := db.UndoQueueFollowup(t.Context(), item.ID, fuBase); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("undo after selection err = %v", err)
	}
	if got, _ := db.GetFollowup(t.Context(), item.ID); got.State != domain.FollowupQueued {
		t.Fatalf("state = %s", got.State)
	}
}

func TestFollowupSettingsRoundTripAndTaskTTL(t *testing.T) {
	t.Parallel()
	db := openTaskDB(t)
	raw, ok, err := db.FollowupSettings(t.Context())
	if err != nil || ok || raw != nil {
		t.Fatalf("unset settings = %s ok=%v err=%v", raw, ok, err)
	}
	if err := db.SaveFollowupSettings(t.Context(), []byte(`{"ttl_days":14}`), fuBase); err != nil {
		t.Fatal(err)
	}
	raw, ok, err = db.FollowupSettings(t.Context())
	if err != nil || !ok || string(raw) != `{"ttl_days":14}` {
		t.Fatalf("settings = %s ok=%v err=%v", raw, ok, err)
	}
	fuRun(t, db, "tc-audit", "run-1")
	days, err := db.TaskFollowupTTLDays(t.Context(), "tc-audit")
	if err != nil || days != nil {
		t.Fatalf("unset task ttl = %v err=%v", days, err)
	}
	seven := 7
	if err := db.SetTaskFollowupTTLDays(t.Context(), "tc-audit", &seven, fuBase); err != nil {
		t.Fatal(err)
	}
	if days, err := db.TaskFollowupTTLDays(t.Context(), "tc-audit"); err != nil || days == nil || *days != 7 {
		t.Fatalf("task ttl = %v err=%v", days, err)
	}
}

func TestALateWakeStillGetsTheTimeThatWasLeft(t *testing.T) {
	t.Parallel()
	db := openTaskDB(t)
	item := proposeOne(t, db, store.FollowupPolicy{TTL: 10 * 24 * time.Hour})
	until := fuBase.Add(24 * time.Hour)
	if err := db.SnoozeFollowup(t.Context(), item.ID, until, fuBase); err != nil {
		t.Fatal(err)
	}
	// Redline was off for 30 days; the first sweep after it comes back wakes it.
	late := fuBase.Add(30 * 24 * time.Hour)
	if n, err := db.SweepFollowups(t.Context(), late); err != nil || n.Woken != 1 || n.Expired != 0 {
		t.Fatalf("late sweep = %+v err=%v", n, err)
	}
	got, _ := db.GetFollowup(t.Context(), item.ID)
	if got.State != domain.FollowupProposed || got.ExpiresAt == nil || !got.ExpiresAt.Equal(late.Add(10*24*time.Hour)) {
		t.Fatalf("woken = %+v", got)
	}
}

func TestDeletingAQueuedFollowupsJobReopensIt(t *testing.T) {
	t.Parallel()
	db := openTaskDB(t)
	item := proposeOne(t, db, store.FollowupPolicy{})
	task, err := db.QueueFollowup(t.Context(), item.ID, store.QueueFollowupRequest{ProfileID: "tc-katie"}, fuBase)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteTask(t.Context(), task.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := db.GetFollowup(t.Context(), item.ID)
	if got.State != domain.FollowupProposed || got.QueuedTaskID != "" {
		t.Fatalf("after deleting its job: %+v", got)
	}
}

func TestFollowupRoutingAndInboxTransitionAreAtomic(t *testing.T) {
	db := openTaskDB(t)
	item := proposeOne(t, db, store.FollowupPolicy{})
	profile, err := db.GetProfile(t.Context(), "tc-katie")
	if err != nil {
		t.Fatal(err)
	}
	profile.ID, profile.ProviderAccountID, profile.HarnessType = "tc-codex", "codex-main", "codex-cli"
	profile.FinalizeCommand = "git push"
	if err := db.CreateProfile(t.Context(), profile, fuBase); err != nil {
		t.Fatal(err)
	}
	request := store.QueueFollowupRequest{ProfileID: "tc-katie", FallbackProfileIDs: []string{"tc-codex"}}
	if _, err := db.QueueFollowup(t.Context(), item.ID, request, fuBase); err == nil {
		t.Fatal("incompatible lifecycle must reject the queue transaction")
	}
	unchanged, err := db.GetFollowup(t.Context(), item.ID)
	if err != nil || unchanged.State != domain.FollowupProposed || unchanged.QueuedTaskID != "" {
		t.Fatalf("failed routing must leave inbox open: %+v, %v", unchanged, err)
	}
	profile.FinalizeCommand = ""
	if err := db.UpdateProfile(t.Context(), profile); err != nil {
		t.Fatal(err)
	}
	// Concurrent queue actions must produce one logical task, including its
	// approved routes, rather than one independently claimed task per account.
	errs := make(chan error, 2)
	start := make(chan struct{})
	for i := 0; i < 2; i++ {
		go func() {
			<-start
			_, err := db.QueueFollowup(t.Context(), item.ID, request, fuBase)
			errs <- err
		}()
	}
	close(start)
	first, second := <-errs, <-errs
	if (first == nil) == (second == nil) {
		t.Fatalf("expected exactly one queue success: %v, %v", first, second)
	}
	failure := first
	if failure == nil {
		failure = second
	}
	if !errors.Is(failure, store.ErrConflict) {
		t.Fatalf("duplicate queue must conflict: %v", failure)
	}
	queued, err := db.GetFollowup(t.Context(), item.ID)
	if err != nil {
		t.Fatal(err)
	}
	task, err := db.GetTask(t.Context(), queued.QueuedTaskID)
	if err != nil || task.ExecutionProfileID != "tc-katie" || len(task.FallbackExecutionProfileIDs) != 1 || task.FallbackExecutionProfileIDs[0] != "tc-codex" {
		t.Fatalf("task routes were not stored with queue transition: %+v, %v", task, err)
	}
	tasks, err := db.ListTasks(t.Context())
	if err != nil || len(tasks) != 2 {
		t.Fatalf("want source task plus one queued follow-up: %v, %v", tasks, err)
	}
}

func TestBulkFollowupMutationsRefuseItemSnoozedAfterSelection(t *testing.T) {
	for _, action := range []string{"queue", "dismiss"} {
		t.Run(action, func(t *testing.T) {
			db := openTaskDB(t)
			item := proposeOne(t, db, store.FollowupPolicy{TTL: 24 * time.Hour})
			if err := db.SnoozeFollowup(t.Context(), item.ID, fuBase.Add(12*time.Hour), fuBase); err != nil {
				t.Fatal(err)
			}
			var err error
			if action == "queue" {
				_, err = db.QueueFollowup(t.Context(), item.ID, store.QueueFollowupRequest{ProfileID: "tc-katie", ProposedOnly: true}, fuBase)
			} else {
				err = db.DismissProposedFollowup(t.Context(), item.ID, fuBase)
			}
			if !errors.Is(err, store.ErrConflict) {
				t.Fatalf("expected stale selection conflict, got %v", err)
			}
			got, err := db.GetFollowup(t.Context(), item.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.State != domain.FollowupSnoozed || got.QueuedTaskID != "" {
				t.Fatalf("snoozed item changed: %+v", got)
			}
		})
	}
}

func TestFailedFollowupQueuePreservesDraftAndInbox(t *testing.T) {
	for _, failure := range []string{"missing profile", "invalid tier", "incompatible route", "duplicate task", "bulk snoozed"} {
		t.Run(failure, func(t *testing.T) {
			t.Parallel()
			db := openTaskDB(t)
			item := proposeOne(t, db, store.FollowupPolicy{})
			if err := db.SaveFollowupPrompt(t.Context(), item.ID, "Keep the earlier saved draft.", fuBase); err != nil {
				t.Fatal(err)
			}
			request := store.QueueFollowupRequest{ProfileID: "tc-katie", Prompt: "An edit submitted with the failed queue action."}
			switch failure {
			case "missing profile":
				request.ProfileID = "missing"
			case "invalid tier":
				request.Tier = "invalid"
			case "incompatible route":
				profile, err := db.GetProfile(t.Context(), request.ProfileID)
				if err != nil {
					t.Fatal(err)
				}
				profile.ID, profile.Repository = "other-repo", "/repos/other"
				if err := db.CreateProfile(t.Context(), profile, fuBase); err != nil {
					t.Fatal(err)
				}
				request.FallbackProfileIDs = []string{profile.ID}
			case "duplicate task":
				task := domain.Task{ID: "followup-" + strings.TrimPrefix(item.ID, "fu_"), Name: "Existing job", ExecutionProfileID: request.ProfileID, Type: domain.OneOff}
				if err := db.CreateTask(t.Context(), task, fuBase); err != nil {
					t.Fatal(err)
				}
			case "bulk snoozed":
				request.ProposedOnly = true
				if err := db.SnoozeFollowup(t.Context(), item.ID, fuBase.Add(time.Hour), fuBase); err != nil {
					t.Fatal(err)
				}
			}
			before, err := db.GetFollowup(t.Context(), item.ID)
			if err != nil {
				t.Fatal(err)
			}
			tasksBefore, err := db.ListTasks(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.QueueFollowup(t.Context(), item.ID, request, fuBase.Add(time.Minute)); err == nil {
				t.Fatal("queue should fail")
			}
			after, err := db.GetFollowup(t.Context(), item.ID)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(before, after) {
				t.Fatalf("failed queue changed follow-up:\nbefore: %+v\nafter: %+v", before, after)
			}
			tasksAfter, err := db.ListTasks(t.Context())
			if err != nil || !reflect.DeepEqual(tasksBefore, tasksAfter) {
				t.Fatalf("failed queue changed tasks: before=%+v after=%+v err=%v", tasksBefore, tasksAfter, err)
			}
		})
	}
}

func TestFollowupQueueCommitsTheSelectedPrompt(t *testing.T) {
	for _, mode := range []string{"current draft", "queue edit", "return to proposal"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			db := openTaskDB(t)
			item := proposeOne(t, db, store.FollowupPolicy{})
			want := "The latest saved draft."
			if err := db.SaveFollowupPrompt(t.Context(), item.ID, want, fuBase); err != nil {
				t.Fatal(err)
			}
			request := store.QueueFollowupRequest{ProfileID: "tc-katie"}
			switch mode {
			case "queue edit":
				want = "The prompt submitted with Queue."
				request.Prompt = want
			case "return to proposal":
				want = item.ProposedPrompt
				request.Prompt = want
			}
			task, err := db.QueueFollowup(t.Context(), item.ID, request, fuBase.Add(time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			queued, err := db.GetFollowup(t.Context(), item.ID)
			if err != nil {
				t.Fatal(err)
			}
			if task.Prompt != want || queued.Prompt != want || queued.Edited != (want != item.ProposedPrompt) || queued.State != domain.FollowupQueued {
				t.Fatalf("task and queued draft must match %q: task=%+v follow-up=%+v", want, task, queued)
			}
		})
	}
}

func TestConcurrentDraftSaveAndFollowupQueueUseOnePrompt(t *testing.T) {
	db := openTaskDB(t)
	fuRun(t, db, "tc-audit", "run-concurrent")
	proposals := make([]domain.FollowupProposal, 40)
	for i := range proposals {
		proposals[i] = emailProposal()
		proposals[i].Key = fmt.Sprintf("concurrent-%d", i)
	}
	if _, err := db.ProposeFollowups(t.Context(), "run-concurrent", proposals, store.FollowupPolicy{}, fuBase); err != nil {
		t.Fatal(err)
	}
	items, err := db.ListFollowups(t.Context(), store.FollowupFilter{RunID: "run-concurrent"})
	if err != nil || len(items) != len(proposals) {
		t.Fatalf("items=%d err=%v", len(items), err)
	}
	// Either operation may win. A successful edit must be the prompt queued;
	// if queue wins, the editor must receive a conflict rather than save a
	// draft which differs from the job that will run.
	for _, item := range items {
		start := make(chan struct{})
		saved := make(chan error, 1)
		type queueResult struct {
			task domain.Task
			err  error
		}
		queued := make(chan queueResult, 1)
		const edited = "The edit racing the queue action."
		go func() {
			<-start
			saved <- db.SaveFollowupPrompt(t.Context(), item.ID, edited, fuBase.Add(time.Minute))
		}()
		go func() {
			<-start
			task, err := db.QueueFollowup(t.Context(), item.ID, store.QueueFollowupRequest{ProfileID: "tc-katie"}, fuBase.Add(time.Minute))
			queued <- queueResult{task, err}
		}()
		close(start)
		saveErr, result := <-saved, <-queued
		if result.err != nil {
			t.Fatal(result.err)
		}
		want := edited
		if errors.Is(saveErr, store.ErrConflict) {
			want = item.ProposedPrompt
		} else if saveErr != nil {
			t.Fatal(saveErr)
		}
		stored, err := db.GetFollowup(t.Context(), item.ID)
		if err != nil || stored.Prompt != want || result.task.Prompt != want {
			t.Fatalf("save=%v queued prompt=%q stored prompt=%q want=%q err=%v", saveErr, result.task.Prompt, stored.Prompt, want, err)
		}
	}
}
