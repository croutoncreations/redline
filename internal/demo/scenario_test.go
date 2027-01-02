package demo_test

import (
	"context"
	"encoding/json"
	"github.com/croutoncreations/redline/internal/config"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/demo"
	"github.com/croutoncreations/redline/internal/domain"
)

func TestScenariosAreStableAndDocumented(t *testing.T) {
	want := []string{"overview", "running", "attention", "empty", "decision-wait", "decision-run", "decision-run-near-expiry", "decision-unknown", "multi-account", "api-credits", "claude-credits", "resets"}
	got := demo.Scenarios()
	if len(got) != len(want) {
		t.Fatalf("scenarios = %#v", got)
	}
	for i, name := range want {
		if got[i].Name != name || got[i].Description == "" {
			t.Fatalf("scenario[%d] = %#v", i, got[i])
		}
	}
}

func TestDecisionScenariosUseProductionEvaluationForEachProvider(t *testing.T) {
	now := time.Date(2026, 8, 28, 18, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		scenario string
		provider string
		want     decision.Decision
		mode     decision.Mode
		short    bool
	}{
		{"decision-wait", "claude-main", decision.Wait, decision.ModeSlots, true},
		{"decision-run", "claude-main", decision.Admit, decision.ModeSlots, true},
		{"decision-run-near-expiry", "claude-main", decision.Admit, decision.ModeSlots, true},
		{"decision-unknown", "claude-main", decision.Unknown, "", true},
		{"decision-wait", "codex-main", decision.Wait, decision.ModePace, false},
		{"decision-run", "codex-main", decision.Admit, decision.ModePace, false},
		{"decision-run-near-expiry", "codex-main", decision.Admit, decision.ModePace, false},
		{"decision-unknown", "codex-main", decision.Unknown, "", false},
	} {
		t.Run(tc.scenario+"/"+tc.provider, func(t *testing.T) {
			env, err := demo.CreateForProvider(t.Context(), tc.scenario, tc.provider, t.TempDir(), now)
			if err != nil {
				t.Fatal(err)
			}
			defer env.Close()

			snapshot := env.Snapshots[tc.provider]
			if (snapshot.Short != nil) != tc.short {
				t.Fatalf("short window present = %v, want %v", snapshot.Short != nil, tc.short)
			}
			decisions, err := env.Database.ListSchedulerDecisions(t.Context(), tc.provider, 1)
			if err != nil || len(decisions) != 1 {
				t.Fatalf("decisions=%#v err=%v", decisions, err)
			}
			var payload struct {
				Result decision.Result `json:"result"`
			}
			if err := json.Unmarshal(decisions[0].DecisionJSON, &payload); err != nil {
				t.Fatal(err)
			}
			if payload.Result.Decision != tc.want || payload.Result.Mode != tc.mode {
				t.Fatalf("result=%#v want decision=%s mode=%s", payload.Result, tc.want, tc.mode)
			}
			tasks, err := env.Database.ListTasks(t.Context())
			if err != nil || len(tasks) != 1 || tasks[0].ID != "demo-decision-task" || tasks[0].Name != "Find and fix one real bug" {
				t.Fatalf("tasks=%#v err=%v", tasks, err)
			}
		})
	}
}

func TestDecisionScenarioRejectsUnknownProvider(t *testing.T) {
	_, err := demo.CreateForProvider(t.Context(), "decision-run", "other", t.TempDir(), time.Now())
	if err == nil || !strings.Contains(err.Error(), "unknown demo provider") {
		t.Fatalf("error = %v", err)
	}
}

func TestOverviewCreatesIsolatedSyntheticState(t *testing.T) {
	now := time.Date(2026, 8, 26, 18, 0, 0, 0, time.UTC)
	env, err := demo.Create(context.Background(), "overview", t.TempDir(), now)
	if err != nil {
		t.Fatal(err)
	}
	defer env.Close()

	if env.Config.DemoScenario != "overview" || len(env.Config.Providers) != 2 {
		t.Fatalf("config = %#v", env.Config)
	}
	tasks, err := env.Database.ListTasks(context.Background())
	if err != nil || len(tasks) < 3 {
		t.Fatalf("tasks=%#v err=%v", tasks, err)
	}
	runs, err := env.Database.ListRuns(context.Background(), 20)
	if err != nil || len(runs) < 2 {
		t.Fatalf("runs=%#v err=%v", runs, err)
	}
	completedOutputs := 0
	for _, run := range runs {
		encoded := run.Summary + run.OutputFile + run.Workspace.Directory
		if strings.Contains(encoded, "/Users/jfox") || strings.Contains(encoded, "croutoncreations") {
			t.Fatalf("demo leaked owner-specific data: %q", encoded)
		}
		if run.State == "completed" {
			completedOutputs++
			if run.OutputFile == "" {
				t.Fatalf("completed demo run %s has no output artifact", run.ID)
			}
			relative, err := filepath.Rel(env.Config.RunArtifactsDir, run.OutputFile)
			if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
				t.Fatalf("output artifact escaped demo root: %q", run.OutputFile)
			}
			content, err := os.ReadFile(run.OutputFile)
			if err != nil || !strings.Contains(string(content), `"type":"result"`) {
				t.Fatalf("output artifact %q is not readable formatted demo output: %q err=%v", run.OutputFile, content, err)
			}
		}
	}
	if completedOutputs < 2 {
		t.Fatalf("completed demo outputs = %d, want at least 2", completedOutputs)
	}
	for _, provider := range []string{"claude-main", "codex-main"} {
		decisions, err := env.Database.ListSchedulerDecisions(context.Background(), provider, 10)
		if err != nil || len(decisions) != 1 {
			t.Fatalf("%s decisions=%#v err=%v", provider, decisions, err)
		}
		if strings.Contains(strings.ToLower(string(decisions[0].DecisionJSON)), "behind pace") || strings.Contains(strings.ToLower(string(decisions[0].DecisionJSON)), "behind the target") {
			t.Fatalf("demo decision uses inverted pace wording: %s", decisions[0].DecisionJSON)
		}
	}
}

func TestScenarioRunStates(t *testing.T) {
	for _, tc := range []struct {
		name, state string
		count       int
	}{
		{"running", "running", 1},
		{"attention", "failed", 1},
		{"empty", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, err := demo.Create(context.Background(), tc.name, t.TempDir(), time.Now().UTC())
			if err != nil {
				t.Fatal(err)
			}
			defer env.Close()
			runs, err := env.Database.ListRuns(context.Background(), 20)
			if err != nil {
				t.Fatal(err)
			}
			found := 0
			for _, run := range runs {
				if string(run.State) == tc.state {
					found++
				}
			}
			if found != tc.count {
				t.Fatalf("%s runs = %d, want %d; all=%#v", tc.state, found, tc.count, runs)
			}
		})
	}
}

func TestExecutorCompletesDecisionTaskWithBelievableResult(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 28, 18, 0, 0, 0, time.UTC)
	root := t.TempDir()
	env, err := demo.CreateForProvider(ctx, "decision-run", "codex-main", root, now)
	if err != nil {
		t.Fatal(err)
	}
	defer env.Close()
	task, err := env.Database.GetTask(ctx, "demo-decision-task")
	if err != nil {
		t.Fatal(err)
	}
	run, err := env.Database.AdmitTask(ctx, "take-01", task.ID, "codex-main", "demo-revision", now)
	if err != nil {
		t.Fatal(err)
	}
	executor := demo.Executor{Store: env.Database, Root: root, Now: func() time.Time { return now }, Delay: time.Millisecond}
	if err := executor.Execute(ctx, run, task, domain.ExecutionProfile{ProviderAccountID: "codex-main", Model: "gpt-5.6"}); err != nil {
		t.Fatal(err)
	}
	got, err := env.Database.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != domain.RunCompleted || !strings.Contains(got.Summary, "draft pull request") ||
		len(got.Artifacts) != 1 || got.Artifacts[0].Type != "pull_request" {
		t.Fatalf("run = %#v", got)
	}
	if !strings.HasPrefix(got.OutputFile, root) {
		t.Fatalf("output %q escaped demo root %q", got.OutputFile, root)
	}
	body, err := os.ReadFile(got.OutputFile)
	if err != nil || !strings.Contains(string(body), "regression test") {
		t.Fatalf("transcript=%q err=%v", body, err)
	}
}

// A run on the Claude credits demo profile is labelled a Claude run.
func TestExecutorLabelsClaudeCreditsRunsAsClaude(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)
	root := t.TempDir()
	env, err := demo.Create(ctx, "claude-credits", root, now)
	if err != nil {
		t.Fatal(err)
	}
	defer env.Close()
	task, err := env.Database.GetTask(ctx, "docs-sweep")
	if err != nil {
		t.Fatal(err)
	}
	run, err := env.Database.AdmitTask(ctx, "take-claude-credits", task.ID, "claude-credits", "demo-revision", now)
	if err != nil {
		t.Fatal(err)
	}
	executor := demo.Executor{Store: env.Database, Root: root, Now: func() time.Time { return now }, Delay: time.Millisecond}
	profile := domain.ExecutionProfile{ProviderAccountID: "claude-credits", HarnessType: "claude-code", Model: "claude-sonnet-4-6"}
	if err := executor.Execute(ctx, run, task, profile); err != nil {
		t.Fatal(err)
	}
	got, err := env.Database.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ActualProvider != "claude" || got.ActualModel != "claude-sonnet-4-6" {
		t.Fatalf("run provider/model = %q/%q", got.ActualProvider, got.ActualModel)
	}
}

// The API launches executors with context.Background(), so a long recording
// delay must also end when the demo process shuts down, or Ctrl-C would hang
// for up to --run-duration.
func TestExecutorDelayEndsOnShutdown(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 28, 18, 0, 0, 0, time.UTC)
	root := t.TempDir()
	env, err := demo.CreateForProvider(ctx, "decision-run", "codex-main", root, now)
	if err != nil {
		t.Fatal(err)
	}
	defer env.Close()
	task, err := env.Database.GetTask(ctx, "demo-decision-task")
	if err != nil {
		t.Fatal(err)
	}
	run, err := env.Database.AdmitTask(ctx, "take-02", task.ID, "codex-main", "demo-revision", now)
	if err != nil {
		t.Fatal(err)
	}
	shutdown := make(chan struct{})
	executor := demo.Executor{Store: env.Database, Root: root, Now: func() time.Time { return now }, Delay: 10 * time.Minute, Shutdown: shutdown}
	done := make(chan error, 1)
	go func() {
		done <- executor.Execute(ctx, run, task, domain.ExecutionProfile{ProviderAccountID: "codex-main"})
	}()
	close(shutdown)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Execute returned nil after shutdown; want an interruption error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Execute ignored shutdown and kept waiting out the recording delay")
	}
}

func TestUnknownScenarioIsRejected(t *testing.T) {
	if _, err := demo.Create(context.Background(), "surprise", t.TempDir(), time.Now()); err == nil {
		t.Fatal("expected unknown scenario error")
	}
}

func TestMultiAccountScenarioKeepsEachAccountsOwnUsage(t *testing.T) {
	now := time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)
	env, err := demo.Create(context.Background(), "multi-account", t.TempDir(), now)
	if err != nil {
		t.Fatal(err)
	}
	defer env.Close()
	if err := config.ValidateAccountIdentities(env.Config.Providers); err != nil {
		t.Fatal(err)
	}
	for account, want := range map[string]string{"claude-main": "Max 20x", "claude-client": "Team", "claude-side": "Pro"} {
		got, _, err := env.Database.LatestSnapshot(context.Background(), account, "claude")
		if err != nil || got.Plan != want || got.Account != account {
			t.Fatalf("%s = %+v, %v", account, got, err)
		}
	}
}

// The API credits scene adds a synthetic credits account in its firesale
// window, with a pi job queued against it.
func TestAPICreditsScenarioShowsAnExpiringBalance(t *testing.T) {
	now := time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)
	env, err := demo.Create(context.Background(), "api-credits", t.TempDir(), now)
	if err != nil {
		t.Fatal(err)
	}
	defer env.Close()
	snapshot, _, err := env.Database.LatestSnapshot(context.Background(), "api-credits", config.ProviderAPICredits)
	if err != nil || snapshot.Credits == nil || snapshot.Credits.PromoRemaining != 62.4 || snapshot.Credits.PaidAvailable != 7.25 {
		t.Fatalf("snapshot = %+v, %v", snapshot, err)
	}
	if !env.Config.Providers["api-credits"].IsAPICredits() {
		t.Fatal("api-credits is not a credits account")
	}
	profiles, err := env.Database.ListProfiles(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, profile := range profiles {
		found = found || (profile.ProviderAccountID == "api-credits" && profile.HarnessType == "pi")
	}
	if !found {
		t.Fatal("no pi profile on the credits account")
	}
}

// The Claude credits scene is the same expiring balance on a synthetic
// Claude Console organization, with a claude-code job queued against it.
func TestClaudeCreditsScenarioShowsAnExpiringBalance(t *testing.T) {
	now := time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)
	env, err := demo.Create(context.Background(), "claude-credits", t.TempDir(), now)
	if err != nil {
		t.Fatal(err)
	}
	defer env.Close()
	snapshot, _, err := env.Database.LatestSnapshot(context.Background(), "claude-credits", config.ProviderAnthropicAPICredits)
	if err != nil || snapshot.Credits == nil || snapshot.Credits.PromoRemaining != 62.4 || snapshot.Credits.PaidAvailable != 7.25 {
		t.Fatalf("snapshot = %+v, %v", snapshot, err)
	}
	account := env.Config.Providers["claude-credits"]
	if account.APICreditsVendor() != config.APICreditsVendorAnthropic || account.APICredits == nil ||
		!config.ValidConsoleOrganizationID(account.APICredits.OrganizationID) {
		t.Fatalf("claude-credits = %+v", account)
	}
	if _, ok := env.Config.Providers["api-credits"]; ok {
		t.Fatal("the Claude scene also shows the OpenAI credits account")
	}
	profiles, err := env.Database.ListProfiles(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, profile := range profiles {
		found = found || (profile.ProviderAccountID == "claude-credits" && profile.HarnessType == "claude-code")
	}
	if !found {
		t.Fatal("no claude-code profile on the Claude credits account")
	}
}
