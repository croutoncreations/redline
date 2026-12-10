package cli_test

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/api"
	"github.com/croutoncreations/redline/internal/cli"
	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store"
)

func followupCLIServer(t *testing.T) (string, *store.DB) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	now := time.Now().UTC().Add(-time.Hour)
	ctx := t.Context()
	if err := db.CreateProfile(ctx, domain.ExecutionProfile{ID: "tc-katie", ProviderAccountID: "claude-katie",
		HarnessType: "claude-code", WorkspaceProvider: "git-worktree", Repository: "/repos/toneclone"}, now); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateTask(ctx, domain.Task{ID: "tc-audit", Name: "ToneClone onboarding audit", Prompt: "audit",
		ExecutionProfileID: "tc-katie", Type: domain.Recurring}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AdmitTask(ctx, "run-1", "tc-audit", "claude-katie", "", now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ProposeFollowups(ctx, "run-1", []domain.FollowupProposal{
		{Key: "slow-email", Title: "Confirmation email is slow", Finding: domain.FollowupFinding{Summary: "Took 3 minutes."},
			Severity: domain.SeverityHigh, Repository: "/repos/toneclone", Prompt: "Find out why."},
		{Key: "docs", Title: "Quickstart is stale", Finding: domain.FollowupFinding{Summary: "Old command."},
			Severity: domain.SeverityLow, Repository: "/repos/toneclone", Prompt: "Update it."},
	}, store.FollowupPolicy{}, now); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Database: "unused", ActivePolicy: "standard", MaxSnapshotAge: "15m",
		Providers: map[string]config.Provider{"claude-katie": {Provider: "claude", Label: "Katie"}},
		Policies:  map[string]config.Policy{"standard": {TriggerMargin: 0.02, RollingReserve: 0.25}}}
	server := httptest.NewServer(api.NewServer(cfg, db, time.Now))
	t.Cleanup(server.Close)
	return server.URL, db
}

func runFollowupCLI(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := cli.Run(args, &stdout, &stderr, time.Now)
	return code, stdout.String(), stderr.String()
}

func TestFollowupsListShowsOpenItemsMostImportantFirst(t *testing.T) {
	url, _ := followupCLIServer(t)
	code, out, errOut := runFollowupCLI(t, "--api", url, "followups")
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, errOut)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 3 || !strings.Contains(lines[0], "2 open, 2 unread") ||
		!strings.Contains(lines[1], "high") || !strings.Contains(lines[1], "Confirmation email is slow") ||
		!strings.Contains(lines[2], "low") {
		t.Fatalf("output:\n%s", out)
	}
	code, out, _ = runFollowupCLI(t, "--api", url, "followups", "list", "--json")
	var list struct {
		Items []domain.Followup `json:"items"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &list) != nil || len(list.Items) != 2 {
		t.Fatalf("json exit=%d out=%s", code, out)
	}
}

func TestFollowupsShowQueueDismissAndReadFromTheCLI(t *testing.T) {
	url, db := followupCLIServer(t)
	items, _ := db.ListFollowups(t.Context(), store.FollowupFilter{})
	high, low := items[0].ID, items[1].ID

	code, out, errOut := runFollowupCLI(t, "--api", url, "followups", "show", high)
	if code != 0 || !strings.Contains(out, "Took 3 minutes.") || !strings.Contains(out, "Find out why.") {
		t.Fatalf("show exit=%d out=%s err=%s", code, out, errOut)
	}
	code, out, errOut = runFollowupCLI(t, "--api", url, "followups", "queue", high, "--note", "SES first")
	if code != 0 || !strings.Contains(out, "Queued") || !strings.Contains(out, "followup-") {
		t.Fatalf("queue exit=%d out=%s err=%s", code, out, errOut)
	}
	code, _, errOut = runFollowupCLI(t, "--api", url, "followups", "dismiss", low, "--reason", "fine as is")
	if code != 0 {
		t.Fatalf("dismiss exit=%d err=%s", code, errOut)
	}
	item, _ := db.GetFollowup(t.Context(), low)
	if item.State != domain.FollowupDismissed || item.DismissedReason != "fine as is" {
		t.Fatalf("dismissed = %+v", item)
	}
	code, out, _ = runFollowupCLI(t, "--api", url, "followups", "read", "--all")
	if code != 0 || !strings.Contains(out, "0 unread") {
		t.Fatalf("read exit=%d out=%s", code, out)
	}
	code, _, errOut = runFollowupCLI(t, "--api", url, "followups", "queue")
	if code == 0 || !strings.Contains(errOut, "usage") {
		t.Fatalf("queue without id should show usage, exit=%d err=%s", code, errOut)
	}
}

func TestQueueingFromTheCLIWhenReviewIsRequired(t *testing.T) {
	url, db := followupCLIServer(t)
	if err := db.SaveFollowupSettings(t.Context(), []byte(`{"default_target":"any","ttl_days":30,"push":"high","require_review":true}`), time.Now()); err != nil {
		t.Fatal(err)
	}
	items, _ := db.ListFollowups(t.Context(), store.FollowupFilter{})
	code, _, errOut := runFollowupCLI(t, "--api", url, "followups", "queue", items[0].ID)
	if code == 0 || !strings.Contains(errOut, "review") {
		t.Fatalf("unreviewed exit=%d err=%s", code, errOut)
	}
	code, out, errOut := runFollowupCLI(t, "--api", url, "followups", "queue", items[0].ID, "--reviewed")
	if code != 0 || !strings.Contains(out, "Queued") {
		t.Fatalf("reviewed exit=%d out=%s err=%s", code, out, errOut)
	}
}
