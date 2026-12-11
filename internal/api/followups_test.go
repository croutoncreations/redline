package api_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store"
)

// followupServer has two Claude accounts working on one repository and one
// finished audit run that proposed two follow-ups.
func followupServer(t *testing.T, configure ...func(*config.Config)) (*httptest.Server, *store.DB) {
	t.Helper()
	server, db := newAPIServerConfigured(t, codexPayload, func(cfg *config.Config) {
		// Same hermetic usage endpoint as the built-in test accounts, so
		// "queue now" never reaches a real usage source.
		usage := cfg.Providers["claude-main"].OpenUsageURL
		cfg.Providers["claude-katie"] = config.Provider{Provider: "claude", Label: "Katie", OpenUsageURL: usage, UsageSource: "openusage"}
		cfg.Providers["claude-joe"] = config.Provider{Provider: "claude", Label: "Joe", OpenUsageURL: usage, UsageSource: "openusage"}
		for _, fn := range configure {
			fn(cfg)
		}
	})
	ctx := t.Context()
	for _, p := range []domain.ExecutionProfile{
		{ID: "tc-katie", ProviderAccountID: "claude-katie", HarnessType: "claude-code", WorkspaceProvider: "git-worktree", Repository: "/repos/toneclone"},
		{ID: "tc-joe", ProviderAccountID: "claude-joe", HarnessType: "claude-code", WorkspaceProvider: "git-worktree", Repository: "/repos/toneclone"},
	} {
		if err := db.CreateProfile(ctx, p, apiNow); err != nil {
			t.Fatal(err)
		}
	}
	for account, remaining := range map[string]float64{"claude-katie": 0.2, "claude-joe": 0.7} {
		if err := db.SaveSnapshot(ctx, decision.UsageSnapshot{Account: account, Provider: "claude", ObservedAt: apiNow,
			Weekly: decision.UsageWindow{Remaining: remaining, ResetsAt: apiNow.AddDate(0, 0, 3)}, Source: "test"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.CreateTask(ctx, domain.Task{ID: "tc-audit", Name: "ToneClone onboarding audit", Prompt: "audit",
		ExecutionProfileID: "tc-katie", Type: domain.Recurring}, apiNow); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AdmitTask(ctx, "run-1", "tc-audit", "claude-katie", "", apiNow); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteRun(ctx, "run-1", domain.RunCompletion{State: domain.RunCompleted}, apiNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	proposals := []domain.FollowupProposal{
		{Key: "slow-email", Title: "Confirmation email is slow", Finding: domain.FollowupFinding{Summary: "Took 3 minutes."},
			Severity: domain.SeverityHigh, Repository: "/repos/toneclone", Prompt: "Find out why the email is slow.", ReportURL: "https://example.com/r"},
		{Key: "docs", Title: "Quickstart is stale", Finding: domain.FollowupFinding{Summary: "Old command."},
			Severity: domain.SeverityLow, Repository: "/repos/toneclone", Prompt: "Update the quickstart."},
	}
	if _, err := db.ProposeFollowups(ctx, "run-1", proposals, store.FollowupPolicy{TTL: 30 * 24 * time.Hour}, apiNow.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	return server, db
}

type followupListForTest struct {
	Items   []domain.Followup     `json:"items"`
	Summary store.FollowupSummary `json:"summary"`
}

func send(t *testing.T, method, url string, body any) (int, []byte) {
	t.Helper()
	var reader *bytes.Reader
	if body == nil {
		reader = bytes.NewReader(nil)
	} else {
		data, _ := json.Marshal(body)
		reader = bytes.NewReader(data)
	}
	request, _ := http.NewRequest(method, url, reader)
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(response.Body)
	return response.StatusCode, buf.Bytes()
}

func TestFollowupInboxListsOpenItemsWithBadgeCounts(t *testing.T) {
	server, _ := followupServer(t)
	var list followupListForTest
	getJSON(t, server.URL+"/v1/followups", &list)
	if len(list.Items) != 2 || list.Items[0].Title != "Confirmation email is slow" {
		t.Fatalf("items = %+v", list.Items)
	}
	if list.Summary.Open != 2 || list.Summary.Unread != 2 || list.Summary.UnreadHigh != 1 {
		t.Fatalf("summary = %+v", list.Summary)
	}
	var summary store.FollowupSummary
	getJSON(t, server.URL+"/v1/followups/summary", &summary)
	if summary.Unread != 2 {
		t.Fatalf("summary endpoint = %+v", summary)
	}
	status, _ := send(t, http.MethodGet, server.URL+"/v1/followups?state=bogus", nil)
	if status != http.StatusBadRequest {
		t.Fatalf("bad state filter status = %d", status)
	}
}

func TestMarkAllReadClearsTheBadgeButKeepsItemsOpen(t *testing.T) {
	server, _ := followupServer(t)
	status, body := send(t, http.MethodPost, server.URL+"/v1/followups/read", map[string]any{"all": true})
	if status != http.StatusOK {
		t.Fatalf("status=%d body=%s", status, body)
	}
	var list followupListForTest
	getJSON(t, server.URL+"/v1/followups", &list)
	if list.Summary.Unread != 0 || list.Summary.Open != 2 {
		t.Fatalf("summary = %+v", list.Summary)
	}
	if status, _ := send(t, http.MethodPost, server.URL+"/v1/followups/read", map[string]any{}); status != http.StatusBadRequest {
		t.Fatalf("empty selection status = %d", status)
	}
}

func TestQueueTargetsListTheRepositorysAccountsMostSurplusFirst(t *testing.T) {
	server, _ := followupServer(t)
	id := firstFollowupID(t, server.URL)
	var targets struct {
		Default string `json:"default_profile_id"`
		Targets []struct {
			ProfileID       string  `json:"profile_id"`
			AccountLabel    string  `json:"account_label"`
			WeeklyRemaining float64 `json:"weekly_remaining"`
			Source          bool    `json:"source"`
		} `json:"targets"`
	}
	getJSON(t, server.URL+"/v1/followups/"+id+"/targets", &targets)
	if len(targets.Targets) != 2 || targets.Targets[0].ProfileID != "tc-joe" || targets.Targets[0].AccountLabel != "Joe" ||
		!targets.Targets[1].Source || targets.Default != "tc-joe" {
		t.Fatalf("targets = %+v", targets)
	}
}

func TestQueueingAFollowupCreatesAOneOffJobOnTheDefaultAccountWithProvenance(t *testing.T) {
	server, db := followupServer(t)
	id := firstFollowupID(t, server.URL)
	status, body := send(t, http.MethodPost, server.URL+"/v1/followups/"+id+"/queue", map[string]any{"note": "Check SES first."})
	if status != http.StatusOK {
		t.Fatalf("status=%d body=%s", status, body)
	}
	var queued struct {
		Followup domain.Followup `json:"followup"`
		Task     domain.Task     `json:"task"`
	}
	if err := json.Unmarshal(body, &queued); err != nil {
		t.Fatal(err)
	}
	if queued.Task.ExecutionProfileID != "tc-joe" || queued.Followup.State != domain.FollowupQueued {
		t.Fatalf("queued = %+v", queued)
	}
	task, err := db.GetTask(t.Context(), queued.Task.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Find out why the email is slow.", "## Note from the owner\nCheck SES first.",
		"ToneClone onboarding audit", "run-1", "https://example.com/r"} {
		if !strings.Contains(task.Prompt, want) {
			t.Fatalf("prompt missing %q:\n%s", want, task.Prompt)
		}
	}
	// Queueing twice is a conflict, not a second job.
	if status, _ := send(t, http.MethodPost, server.URL+"/v1/followups/"+id+"/queue", map[string]any{}); status != http.StatusConflict {
		t.Fatalf("second queue status = %d", status)
	}
	// Undo removes the unstarted job and reopens the item.
	if status, body := send(t, http.MethodPost, server.URL+"/v1/followups/"+id+"/undo", nil); status != http.StatusOK {
		t.Fatalf("undo status=%d body=%s", status, body)
	}
	if _, err := db.GetTask(t.Context(), queued.Task.ID); err == nil {
		t.Fatal("undo should remove the job")
	}
}

func TestQueueOnAChosenAccountWithAnEditedPrompt(t *testing.T) {
	server, db := followupServer(t)
	id := firstFollowupID(t, server.URL)
	status, body := send(t, http.MethodPost, server.URL+"/v1/followups/"+id+"/queue",
		map[string]any{"profile_id": "tc-katie", "prompt": "Only look at the SES logs.", "now": true})
	if status != http.StatusOK {
		t.Fatalf("status=%d body=%s", status, body)
	}
	var queued struct {
		Task     domain.Task     `json:"task"`
		Dispatch json.RawMessage `json:"dispatch"`
	}
	_ = json.Unmarshal(body, &queued)
	task, _ := db.GetTask(t.Context(), queued.Task.ID)
	if task.ExecutionProfileID != "tc-katie" || !strings.HasPrefix(task.Prompt, "Only look at the SES logs.") {
		t.Fatalf("task = %+v", task)
	}
	// "Queue now" makes the same budget-checked dispatch attempt as Run now.
	if len(queued.Dispatch) == 0 && !strings.Contains(string(body), `"dispatch_error"`) {
		t.Fatalf("queue now should report its dispatch attempt or why it couldn't: %s", body)
	}
	if status, _ := send(t, http.MethodPost, server.URL+"/v1/followups/"+firstFollowupID(t, server.URL)+"/queue",
		map[string]any{"profile_id": "someone-else"}); status != http.StatusBadRequest {
		t.Fatalf("unknown profile status = %d", status)
	}
}

func TestEditingResettingDismissingSnoozingAndRestoring(t *testing.T) {
	server, _ := followupServer(t)
	id := firstFollowupID(t, server.URL)
	var item domain.Followup
	patchJSON(t, server.URL+"/v1/followups/"+id, map[string]any{"prompt": "Edited."}, &item)
	if !item.Edited || item.Prompt != "Edited." || item.ProposedPrompt != "Find out why the email is slow." {
		t.Fatalf("edited = %+v", item)
	}
	item = postJSON[domain.Followup](t, server.URL+"/v1/followups/"+id+"/reset-prompt", map[string]any{})
	if item.Edited {
		t.Fatalf("reset = %+v", item)
	}
	item = postJSON[domain.Followup](t, server.URL+"/v1/followups/"+id+"/snooze", map[string]any{"for": "3d"})
	if item.State != domain.FollowupSnoozed || item.SnoozedUntil == nil || !item.SnoozedUntil.Equal(apiNow.Add(72*time.Hour)) {
		t.Fatalf("snoozed = %+v", item)
	}
	item = postJSON[domain.Followup](t, server.URL+"/v1/followups/"+id+"/dismiss", map[string]any{"reason": "not now"})
	if item.State != domain.FollowupDismissed || item.DismissedReason != "not now" {
		t.Fatalf("dismissed = %+v", item)
	}
	item = postJSON[domain.Followup](t, server.URL+"/v1/followups/"+id+"/restore", map[string]any{})
	if item.State != domain.FollowupProposed || item.Read {
		t.Fatalf("restored = %+v", item)
	}
	if status, _ := send(t, http.MethodPost, server.URL+"/v1/followups/"+id+"/snooze", map[string]any{}); status != http.StatusBadRequest {
		t.Fatalf("snooze without time status = %d", status)
	}
	if status, _ := send(t, http.MethodGet, server.URL+"/v1/followups/fu_missing", nil); status != http.StatusNotFound {
		t.Fatalf("missing status = %d", status)
	}
}

func TestQueueAllAndDismissAllActOnOneRunsOpenItems(t *testing.T) {
	server, db := followupServer(t)
	var result struct {
		Queued []string `json:"queued"`
		Failed []struct {
			ID    string `json:"id"`
			Error string `json:"error"`
		} `json:"failed"`
	}
	result = postJSON[struct {
		Queued []string `json:"queued"`
		Failed []struct {
			ID    string `json:"id"`
			Error string `json:"error"`
		} `json:"failed"`
	}](t, server.URL+"/v1/runs/run-1/followups/queue-all", map[string]any{})
	if len(result.Queued) != 2 || len(result.Failed) != 0 {
		t.Fatalf("queue-all = %+v", result)
	}
	open, _ := db.ListFollowups(t.Context(), store.FollowupFilter{RunID: "run-1", State: domain.FollowupQueued})
	if len(open) != 2 {
		t.Fatalf("queued = %d", len(open))
	}
	dismissed := postJSON[struct {
		Dismissed int `json:"dismissed"`
	}](t, server.URL+"/v1/runs/run-1/followups/dismiss-all", map[string]any{})
	if dismissed.Dismissed != 0 {
		t.Fatalf("nothing open should be dismissed, got %d", dismissed.Dismissed)
	}
}

func TestFollowupSettingsRoundTripAndValidate(t *testing.T) {
	server, _ := followupServer(t)
	var settings map[string]any
	getJSON(t, server.URL+"/v1/settings/followups", &settings)
	if settings["default_target"] != "any" || settings["ttl_days"] != float64(30) {
		t.Fatalf("defaults = %+v", settings)
	}
	patchJSON(t, server.URL+"/v1/settings/followups", map[string]any{"default_target": "claude-joe", "ttl_days": 14}, &settings)
	if settings["default_target"] != "claude-joe" || settings["ttl_days"] != float64(14) || settings["push"] != "high" {
		t.Fatalf("patched = %+v", settings)
	}
	if status, _ := send(t, http.MethodPatch, server.URL+"/v1/settings/followups", map[string]any{"push": "sometimes"}); status != http.StatusBadRequest {
		t.Fatalf("invalid push status = %d", status)
	}
	if status, _ := send(t, http.MethodPatch, server.URL+"/v1/settings/followups", map[string]any{"default_target": "claude-nobody"}); status != http.StatusBadRequest {
		t.Fatalf("unknown account status = %d", status)
	}
}

func firstFollowupID(t *testing.T, base string) string {
	t.Helper()
	var list followupListForTest
	getJSON(t, base+"/v1/followups?state=proposed", &list)
	if len(list.Items) == 0 {
		t.Fatal("no open follow-ups")
	}
	return list.Items[0].ID
}

func TestExpiredAndWokenFollowupsAreUpToDateWheneverTheInboxIsRead(t *testing.T) {
	server, db := followupServer(t)
	ctx := t.Context()
	// An older run proposed something that has since passed its 7-day expiry.
	if _, err := db.AdmitTask(ctx, "run-0", "tc-audit", "claude-katie", "", apiNow.AddDate(0, 0, -10)); err != nil {
		t.Fatal(err)
	}
	old := domain.FollowupProposal{Key: "old", Title: "Old finding", Finding: domain.FollowupFinding{Summary: "s"},
		Severity: domain.SeverityLow, Repository: "/repos/toneclone", Prompt: "p"}
	if _, err := db.ProposeFollowups(ctx, "run-0", []domain.FollowupProposal{old}, store.FollowupPolicy{TTL: 7 * 24 * time.Hour}, apiNow.AddDate(0, 0, -10)); err != nil {
		t.Fatal(err)
	}
	// And a snooze that ended an hour ago.
	id := firstFollowupID(t, server.URL)
	if err := db.SnoozeFollowup(ctx, id, apiNow.Add(-time.Hour), apiNow.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	var list followupListForTest
	getJSON(t, server.URL+"/v1/followups", &list)
	for _, item := range list.Items {
		if item.Title == "Old finding" {
			t.Fatalf("expired item still open: %+v", item)
		}
		if item.ID == id && item.State != domain.FollowupProposed {
			t.Fatalf("snooze should have ended: %+v", item)
		}
	}
	if list.Summary.Open != 2 || list.Summary.Snoozed != 0 {
		t.Fatalf("summary = %+v", list.Summary)
	}
}

func TestRequireReviewRefusesUnreviewedQueueing(t *testing.T) {
	server, _ := followupServer(t)
	var settings map[string]any
	patchJSON(t, server.URL+"/v1/settings/followups", map[string]any{"require_review": true}, &settings)
	id := firstFollowupID(t, server.URL)
	status, body := send(t, http.MethodPost, server.URL+"/v1/followups/"+id+"/queue", map[string]any{})
	if status != http.StatusConflict || !strings.Contains(string(body), "review") {
		t.Fatalf("unreviewed queue status=%d body=%s", status, body)
	}
	if status, body := send(t, http.MethodPost, server.URL+"/v1/runs/run-1/followups/queue-all", map[string]any{}); status != http.StatusConflict {
		t.Fatalf("queue-all with review required status=%d body=%s", status, body)
	}
	if status, body := send(t, http.MethodPost, server.URL+"/v1/followups/"+id+"/queue", map[string]any{"reviewed": true}); status != http.StatusOK {
		t.Fatalf("reviewed queue status=%d body=%s", status, body)
	}
}

func TestQueueTargetsSayWhetherAnAccountWouldRunNow(t *testing.T) {
	server, _ := followupServer(t)
	id := firstFollowupID(t, server.URL)
	var targets struct {
		Targets []struct {
			ProfileID string `json:"profile_id"`
			RunsNow   bool   `json:"runs_now"`
			Waiting   string `json:"waiting"`
		} `json:"targets"`
	}
	getJSON(t, server.URL+"/v1/followups/"+id+"/targets", &targets)
	for _, target := range targets.Targets {
		if !target.RunsNow && target.Waiting == "" {
			t.Fatalf("a target that won't run now must say why: %+v", target)
		}
	}
}

func TestFollowupAnySnapshotsCompatibleSubscriptionRoutes(t *testing.T) {
	server, db := followupServer(t, func(cfg *config.Config) {
		cfg.Providers["paid"] = config.Provider{Provider: config.ProviderAnthropicAPICredits}
	})
	base, err := db.GetProfile(t.Context(), "tc-katie")
	if err != nil {
		t.Fatal(err)
	}
	add := func(id, account, harness string, change func(*domain.ExecutionProfile)) {
		p := base
		p.ID, p.ProviderAccountID, p.HarnessType = id, account, harness
		if change != nil {
			change(&p)
		}
		if err := db.CreateProfile(t.Context(), p, apiNow); err != nil {
			t.Fatal(err)
		}
	}
	add("tc-codex", "codex-main", "codex-cli", nil)
	add("tc-paid", "paid", "claude-code", nil)
	add("tc-missing", "missing", "claude-code", nil)
	add("tc-publishing", "claude-joe", "claude-code", func(p *domain.ExecutionProfile) { p.FinalizeCommand = "git push" })
	add("tc-permissions", "codex-main", "codex-cli", func(p *domain.ExecutionProfile) {
		p.HarnessArgs = []string{"--dangerously-bypass-approvals-and-sandbox"}
	})
	if err := db.SetProviderPaused(t.Context(), "claude-katie", true); err != nil {
		t.Fatal(err)
	}
	id := firstFollowupID(t, server.URL)
	status, body := send(t, http.MethodPost, server.URL+"/v1/followups/"+id+"/queue", map[string]any{})
	if status != http.StatusOK {
		t.Fatalf("status=%d body=%s", status, body)
	}
	var result struct {
		Task domain.Task `json:"task"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatal(err)
	}
	stored, err := db.GetTask(t.Context(), result.Task.ID)
	if err != nil {
		t.Fatal(err)
	}
	routes := append([]string{stored.ExecutionProfileID}, stored.FallbackExecutionProfileIDs...)
	slices.Sort(routes)
	if !slices.Equal(routes, []string{"tc-codex", "tc-joe", "tc-katie"}) {
		t.Fatalf("approved routes = %v", routes)
	}
	// A profile created later is not silently added to this job's permission set.
	add("tc-later", "claude-joe", "claude-code", nil)
	again, err := db.GetTask(t.Context(), stored.ID)
	if err != nil || !slices.Equal(again.FallbackExecutionProfileIDs, stored.FallbackExecutionProfileIDs) {
		t.Fatalf("routes changed after queue: %+v, %v", again, err)
	}
}

func TestFollowupAnyCanQueueWhileAllAccountsArePaused(t *testing.T) {
	server, db := followupServer(t)
	for _, account := range []string{"claude-katie", "claude-joe"} {
		if err := db.SetProviderPaused(t.Context(), account, true); err != nil {
			t.Fatal(err)
		}
	}
	id := firstFollowupID(t, server.URL)
	status, body := send(t, http.MethodPost, server.URL+"/v1/followups/"+id+"/queue", map[string]any{})
	if status != http.StatusOK {
		t.Fatalf("status=%d body=%s", status, body)
	}
	var result struct {
		Task domain.Task `json:"task"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatal(err)
	}
	if result.Task.State != domain.Queued || len(result.Task.FallbackExecutionProfileIDs) != 1 {
		t.Fatalf("job should wait across both accounts: %+v", result.Task)
	}
	runs, err := db.ListRuns(t.Context(), 20)
	if err != nil || len(runs) != 1 {
		t.Fatalf("queue must not launch work: runs=%v err=%v", runs, err)
	}
}

func TestFollowupExplicitSourceAndAccountChoicesStayPinned(t *testing.T) {
	for _, tc := range []struct{ name, setting, explicit, want string }{
		{"explicit", "any", "tc-katie", "tc-katie"},
		{"source", "source", "", "tc-katie"},
		{"account", "claude-joe", "", "tc-joe"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, _ := followupServer(t)
			status, body := send(t, http.MethodPatch, server.URL+"/v1/settings/followups", map[string]any{"default_target": tc.setting})
			if status != http.StatusOK {
				t.Fatalf("settings status=%d body=%s", status, body)
			}
			id := firstFollowupID(t, server.URL)
			status, body = send(t, http.MethodPost, server.URL+"/v1/followups/"+id+"/queue", map[string]any{"profile_id": tc.explicit})
			if status != http.StatusOK {
				t.Fatalf("queue status=%d body=%s", status, body)
			}
			var result struct {
				Task domain.Task `json:"task"`
			}
			if err := json.Unmarshal(body, &result); err != nil {
				t.Fatal(err)
			}
			if result.Task.ExecutionProfileID != tc.want || len(result.Task.FallbackExecutionProfileIDs) != 0 {
				t.Fatalf("explicit choice must stay pinned: %+v", result.Task)
			}
		})
	}
}

func TestFollowupPinnedDefaultDoesNotSilentlySwitchPausedAccounts(t *testing.T) {
	for _, setting := range []string{"source", "claude-katie"} {
		t.Run(setting, func(t *testing.T) {
			server, db := followupServer(t)
			if err := db.SetProviderPaused(t.Context(), "claude-katie", true); err != nil {
				t.Fatal(err)
			}
			status, body := send(t, http.MethodPatch, server.URL+"/v1/settings/followups", map[string]any{"default_target": setting})
			if status != http.StatusOK {
				t.Fatalf("settings status=%d body=%s", status, body)
			}
			id := firstFollowupID(t, server.URL)
			status, body = send(t, http.MethodPost, server.URL+"/v1/followups/"+id+"/queue", map[string]any{})
			if status != http.StatusBadRequest {
				t.Fatalf("must not switch to Joe: status=%d body=%s", status, body)
			}
			item, err := db.GetFollowup(t.Context(), id)
			if err != nil || item.State != domain.FollowupProposed {
				t.Fatalf("item must remain proposed: %+v, %v", item, err)
			}
		})
	}
}

func TestRunBulkFollowupsRespectVisibleSelectionAndSnooze(t *testing.T) {
	for _, action := range []string{"queue-all", "dismiss-all"} {
		for _, selection := range []string{"all-proposed", "visible-ids", "empty-ids"} {
			t.Run(action+"/"+selection, func(t *testing.T) {
				server, db := followupServer(t)
				items, err := db.ListFollowups(t.Context(), store.FollowupFilter{RunID: "run-1"})
				if err != nil {
					t.Fatal(err)
				}
				visible, snoozed := items[0], items[1]
				if err := db.SnoozeFollowup(t.Context(), snoozed.ID, apiNow.Add(24*time.Hour), apiNow); err != nil {
					t.Fatal(err)
				}
				_, err = db.ProposeFollowups(t.Context(), "run-1", []domain.FollowupProposal{{Key: "newly-arrived", Title: "New finding", Finding: domain.FollowupFinding{Summary: "Not yet rendered"}, Severity: domain.SeverityLow, Repository: "/repos/toneclone", Prompt: "Inspect new finding"}}, store.FollowupPolicy{TTL: 24 * time.Hour}, apiNow)
				if err != nil {
					t.Fatal(err)
				}
				body := map[string]any{}
				want := 2
				if selection == "visible-ids" {
					body["ids"] = []string{visible.ID, snoozed.ID, "unrelated-id"}
					want = 1
				}
				if selection == "empty-ids" {
					body["ids"] = []string{}
					want = 0
				}
				result := postJSON[struct {
					Queued       []string `json:"queued"`
					Dismissed    int      `json:"dismissed"`
					DismissedIDs []string `json:"dismissed_ids"`
					Failed       []any    `json:"failed"`
				}](t, server.URL+"/v1/runs/run-1/followups/"+action, body)
				ids := result.Queued
				if action == "dismiss-all" {
					ids = result.DismissedIDs
					if result.Dismissed != len(ids) {
						t.Fatalf("count differs from IDs: %+v", result)
					}
				}
				if len(ids) != want || len(result.Failed) != 0 {
					t.Fatalf("bulk result=%+v want %d affected", result, want)
				}
				if selection == "visible-ids" && ids[0] != visible.ID {
					t.Fatalf("acted on unseen item: %v", ids)
				}
				after, err := db.GetFollowup(t.Context(), snoozed.ID)
				if err != nil {
					t.Fatal(err)
				}
				if after.State != domain.FollowupSnoozed || after.SnoozedUntil == nil || !after.SnoozedUntil.Equal(apiNow.Add(24*time.Hour)) {
					t.Fatalf("bulk action changed snoozed item: %+v", after)
				}
			})
		}
	}
}

func TestRunBulkFollowupsBoundsExplicitSelection(t *testing.T) {
	server, _ := followupServer(t)
	for _, action := range []string{"queue-all", "dismiss-all"} {
		status, _ := send(t, http.MethodPost, server.URL+"/v1/runs/run-1/followups/"+action, map[string]any{"ids": make([]string, 501)})
		if status != http.StatusBadRequest {
			t.Fatalf("%s oversized selection status=%d", action, status)
		}
	}
}
