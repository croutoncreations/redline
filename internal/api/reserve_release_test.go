package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/api"
	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store/storetest"
)

func claudeWindowsPayload(short float64, shortIn time.Duration, week float64, weekIn time.Duration) string {
	return fmt.Sprintf(`{"providerId":"claude","fetchedAt":%q,"lines":[
    {"type":"progress","label":"Session","used":%f,"limit":100,"periodDurationMs":18000000,"resetsAt":%q},
    {"type":"progress","label":"Weekly","used":%f,"limit":100,"periodDurationMs":604800000,"resetsAt":%q}]}`,
		apiNow.Format(time.RFC3339Nano), (1-short)*100, apiNow.Add(shortIn).Format(time.RFC3339Nano),
		(1-week)*100, apiNow.Add(weekIn).Format(time.RFC3339Nano))
}

func sparkPayload(short float64, shortIn time.Duration, sparkWeek float64, sparkWeekIn time.Duration, week float64, weekIn time.Duration) string {
	return fmt.Sprintf(`{"providerId":"codex","fetchedAt":%q,"lines":[
    {"type":"progress","label":"Weekly","used":%f,"limit":100,"periodDurationMs":604800000,"resetsAt":%q},
    {"type":"progress","label":"Spark","used":%f,"limit":100,"periodDurationMs":18000000,"resetsAt":%q},
    {"type":"progress","label":"Spark Weekly","used":%f,"limit":100,"periodDurationMs":604800000,"resetsAt":%q}]}`,
		apiNow.Format(time.RFC3339Nano), (1-week)*100, apiNow.Add(weekIn).Format(time.RFC3339Nano),
		(1-short)*100, apiNow.Add(shortIn).Format(time.RFC3339Nano),
		(1-sparkWeek)*100, apiNow.Add(sparkWeekIn).Format(time.RFC3339Nano))
}

// The decision and the per-job budget check must agree: a RUN has to be able
// to start a job, and a job must not start when the account says WAIT.
func TestReserveReleaseStartsAJobThroughTheAPI(t *testing.T) {
	t.Parallel()
	const day = 24 * time.Hour
	off := func(cfg *config.Config) {
		policy := cfg.Policies["standard"]
		policy.ReserveReleaseBefore5hReset, policy.ReserveReleaseBeforeWeeklyReset = "0", "0"
		cfg.Policies["standard"] = policy
	}
	for _, tt := range []struct {
		name      string
		payload   string
		configure func(*config.Config)
		wantRun   bool
		release   decision.ReserveRelease
	}{
		{"5h just outside", claudeWindowsPayload(.20, time.Hour+time.Second, .9, 2*day), nil, false, ""},
		{"5h at the lead", claudeWindowsPayload(.20, time.Hour, .9, 2*day), nil, true, decision.ReleaseShortReset},
		{"5h nearly empty", claudeWindowsPayload(.01, time.Hour, .9, 2*day), nil, false, decision.ReleaseShortReset},
		{"5h near, week on pace", claudeWindowsPayload(.20, time.Hour, .1, 2*day), nil, false, decision.ReleaseShortReset},
		{"week just outside", claudeWindowsPayload(.20, 4*time.Hour, .05, time.Hour+time.Second), nil, false, ""},
		{"week at the lead", claudeWindowsPayload(.20, 4*time.Hour, .05, time.Hour), nil, true, decision.ReleaseWeeklyReset},
		{"turned off", claudeWindowsPayload(.20, time.Minute, .9, time.Minute), off, false, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			usage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprint(w, tt.payload) }))
			t.Cleanup(usage.Close)
			db, err := storetest.Open(filepath.Join(t.TempDir(), "redline.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			cfg := testConfig(usage.URL)
			if tt.configure != nil {
				tt.configure(&cfg)
			}
			server := httptest.NewServer(api.NewServerWithDependencies(cfg, db, func() time.Time { return apiNow }, fakeExecutor{
				execute: func(context.Context, domain.Run, domain.Task, domain.ExecutionProfile) error { return nil },
			}, fakeRevisionResolver{}))
			t.Cleanup(server.Close)
			createClaudeCandidate(t, db, "opus-profile", "opus", "", "backlog", 50)
			result := postJSON[schedulerResponseForTest](t, server.URL+"/v1/scheduler/execute", map[string]any{"provider_account_id": "claude-main"})
			if ran := result.Run != nil; ran != tt.wantRun || (result.Result.Decision == decision.Admit) != tt.wantRun {
				t.Fatalf("started=%v decision=%s (%s) rejections=%v, want run=%v", result.Run != nil, result.Result.Decision, result.Result.Reason, result.Result.CandidateRejections, tt.wantRun)
			}
			if result.Result.ReserveReleased != tt.release {
				t.Fatalf("released = %q, want %q", result.Result.ReserveReleased, tt.release)
			}
		})
	}
}

// Spark has its own five-hour window, so only its own reset (or a week that is
// really ending) releases its reserve.
func TestReserveReleaseForAModelShortPool(t *testing.T) {
	t.Parallel()
	const day = 24 * time.Hour
	for _, tt := range []struct {
		name    string
		payload string
		wantRun bool
	}{
		{"own reset just outside", sparkPayload(.20, time.Hour+time.Second, .8, 2*day, .8, 2*day), false},
		{"own reset at the lead", sparkPayload(.20, time.Hour, .8, 2*day, .8, 2*day), true},
		{"nearly empty", sparkPayload(.01, time.Hour, .8, 2*day, .8, 2*day), false},
		{"own week ending", sparkPayload(.20, 4*time.Hour, .8, time.Hour, .8, 2*day), true},
		{"expired reading, account week ending", sparkPayload(.20, -time.Minute, .8, 2*day, .8, 30*time.Minute), false},
		{"account week ending", sparkPayload(.20, 4*time.Hour, .8, 2*day, .8, time.Hour), true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			server, db := newAPIServer(t, tt.payload)
			createCodexCandidate(t, db, "spark-profile", "gpt-5.3-codex-spark", "spark-task")
			result := postJSON[schedulerResponseForTest](t, server.URL+"/v1/scheduler/evaluate", map[string]any{"provider_account_id": "codex-main"})
			if ran := result.SelectedTask != nil; ran != tt.wantRun {
				t.Fatalf("selected=%v rejections=%v, want run=%v", ran, result.Result.CandidateRejections, tt.wantRun)
			}
			if !tt.wantRun && !strings.Contains(result.Result.CandidateRejections[0].Reason, "model:spark:short") {
				t.Fatalf("rejections = %v", result.Result.CandidateRejections)
			}
		})
	}
}

// Clients draw scheduling.rolling_reserve as the line Redline stops at, so it
// is the reserve in force now, not the configured one.
func TestDashboardSendsTheReserveInForce(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name        string
		shortIn     time.Duration
		wantReserve float64
		wantRelease decision.ReserveRelease
	}{
		{"held", time.Hour + time.Second, .25, ""},
		{"released", time.Hour, 0, decision.ReleaseShortReset},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			server, _ := newAPIServer(t, claudeWindowsPayload(.20, tt.shortIn, .9, 48*time.Hour))
			postJSON[schedulerResponseForTest](t, server.URL+"/v1/scheduler/evaluate", map[string]any{"provider_account_id": "claude-main"})
			resp, err := http.Get(server.URL + "/v1/dashboard")
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			var got struct {
				Providers []struct {
					ID         string `json:"id"`
					Scheduling struct {
						RollingReserve  *float64                `json:"rolling_reserve"`
						ReserveReleased decision.ReserveRelease `json:"reserve_released"`
					} `json:"scheduling"`
					LatestDecision struct {
						ReserveReleased decision.ReserveRelease `json:"reserve_released"`
					} `json:"latest_decision"`
				} `json:"providers"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
				t.Fatal(err)
			}
			for _, provider := range got.Providers {
				if provider.ID != "claude-main" {
					continue
				}
				s := provider.Scheduling
				if s.RollingReserve == nil || *s.RollingReserve != tt.wantReserve || s.ReserveReleased != tt.wantRelease || provider.LatestDecision.ReserveReleased != tt.wantRelease {
					t.Fatalf("scheduling = %+v, latest = %+v", s, provider.LatestDecision)
				}
				return
			}
			t.Fatal("claude-main missing")
		})
	}
}

// A Fable job also spends the account's windows, so Fable's own week ending is
// no reason to start one the account holds. When the account's week is ending,
// the account's own decision admits it.
func TestFablePoolEndingDoesNotOverrideTheAccount(t *testing.T) {
	t.Parallel()
	payload := func(short, week float64, weekIn time.Duration, fable float64) string {
		return strings.Replace(claudeWindowsPayload(short, 4*time.Hour, week, weekIn), `"lines":[`, fmt.Sprintf(
			`"lines":[{"type":"progress","label":"Fable","used":%f,"limit":100,"periodDurationMs":604800000,"resetsAt":%q},`,
			(1-fable)*100, apiNow.Add(30*time.Minute).Format(time.RFC3339Nano)), 1)
	}
	noReserve := func(cfg *config.Config) {
		policy := cfg.Policies["standard"]
		policy.RollingReserve, policy.TriggerMargin = 0, .5
		cfg.Policies["standard"] = policy
	}
	for _, tt := range []struct {
		name      string
		payload   string
		configure func(*config.Config)
		wantRun   bool
	}{
		{"account on pace", payload(.80, .10, 72*time.Hour, .02), nil, false},
		{"account week used up", payload(.80, .004, 30*time.Minute, .05), nil, false},
		{"no reserve, 5h nearly empty", payload(.015, .05, 30*time.Minute, .05), noReserve, false},
		{"account week ending", payload(.80, .05, 30*time.Minute, .05), nil, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			server, db := newAPIServerConfigured(t, tt.payload, tt.configure)
			createClaudeCandidate(t, db, "fable-profile", "fable", "fable", "fable-task", 50)
			result := postJSON[schedulerResponseForTest](t, server.URL+"/v1/scheduler/evaluate", map[string]any{"provider_account_id": "claude-main"})
			if ran := result.SelectedTask != nil; ran != tt.wantRun {
				t.Fatalf("selected=%v decision=%s (%s) pools=%+v, want run=%v", ran, result.Result.Decision, result.Result.Reason, result.Result.PoolResults, tt.wantRun)
			}
		})
	}
}
