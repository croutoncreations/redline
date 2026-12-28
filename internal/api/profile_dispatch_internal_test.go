package api

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/domain"
)

// A run on a profile account starts Claude Code with that profile; a run on
// any other account never carries one, even if the stored value had one.
func TestRunsCarryTheirAccountsClaudeProfile(t *testing.T) {
	stored := domain.ExecutionProfile{ID: "p", HarnessType: "claude-code", ClaudeConfigDir: "/stale"}
	got := profileForAccount(stored, config.Provider{Provider: "claude", ClaudeConfigDir: "/Users/x/.claude-cc-alpha/"})
	if got.ClaudeConfigDir != "/Users/x/.claude-cc-alpha" {
		t.Fatalf("profile account run dir = %q", got.ClaudeConfigDir)
	}
	for _, account := range []config.Provider{{Provider: "claude"}, {Provider: "codex", ClaudeConfigDir: "/x"}} {
		if got := profileForAccount(stored, account); got.ClaudeConfigDir != "" {
			t.Fatalf("%+v: run dir = %q, want none", account, got.ClaudeConfigDir)
		}
	}
}

// Only Claude Code runs on a profile account's login; anything else would
// spend another login while being scheduled against this one.
func TestProfileAccountsAcceptOnlyClaudeCodeRuns(t *testing.T) {
	account := config.Provider{Provider: "claude", ClaudeConfigDir: "/Users/x/.claude-cc-alpha"}
	if err := profileHarnessFitsAccount(domain.ExecutionProfile{HarnessType: "claude-code"}, account); err != nil {
		t.Fatal(err)
	}
	for _, harness := range []string{"command", "pi", "codex-cli", "hermes", "grok-bot"} {
		err := profileHarnessFitsAccount(domain.ExecutionProfile{ProviderAccountID: "claude-alpha", HarnessType: harness}, account)
		if err == nil || !strings.Contains(err.Error(), "must use the claude-code harness") {
			t.Fatalf("%s: err = %v", harness, err)
		}
	}
	if err := profileHarnessFitsAccount(domain.ExecutionProfile{HarnessType: "command"}, config.Provider{Provider: "claude"}); err != nil {
		t.Fatalf("a default-login account may use any harness: %v", err)
	}
}

// An Antigravity account runs only agy, and only models from its own pool;
// agy runs on nothing else.
func TestAntigravityAccountsRunAgyOnModelsFromTheirPool(t *testing.T) {
	gemini := config.Provider{Provider: "antigravity", AntigravityPool: "gemini"}
	partner := config.Provider{Provider: "antigravity", AntigravityPool: "partner"}
	for _, tc := range []struct {
		account config.Provider
		harness string
		model   string
		want    string // "" means accepted
	}{
		{gemini, "antigravity", "gemini-4-hydrogen-low", ""},
		{gemini, "antigravity", "gemini-pro-orchestrator", ""},
		{partner, "antigravity", "claude-opus-5-5-high", ""},
		{gemini, "antigravity", "claude-sonnet-5-5-low", "draws on the other pool"},
		{partner, "antigravity", "gemini-4-neon-high", "draws on the other pool"},
		{gemini, "antigravity", "default", "must name an agy model"},
		{gemini, "antigravity", "", "must name an agy model"},
		{gemini, "antigravity", "mystery-model", "must name an agy model"},
		{gemini, "command", "", "its harness must be antigravity"},
		{partner, "claude-code", "claude-opus-5-5-high", "its harness must be antigravity"},
		{config.Provider{Provider: "claude"}, "antigravity", "claude-opus-5-5-high", "runs only on an antigravity account"},
	} {
		err := profileHarnessFitsAccount(domain.ExecutionProfile{ProviderAccountID: "x", HarnessType: tc.harness, Model: tc.model}, tc.account)
		if (tc.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tc.want)) {
			t.Fatalf("%s %s on %s: err = %v, want %q", tc.harness, tc.model, tc.account.AntigravityPool, err, tc.want)
		}
	}
}

// A run on an Antigravity account uses the agy the account reads usage
// with; no other run carries an agy path.
func TestRunsCarryTheirAccountsAgyPath(t *testing.T) {
	stored := domain.ExecutionProfile{ID: "p", HarnessType: "antigravity", AgyPath: "/stale"}
	got := profileForAccount(stored, config.Provider{Provider: "antigravity", AntigravityPool: "gemini", AgyPath: "/opt/agy/bin/agy"})
	if got.AgyPath != "/opt/agy/bin/agy" {
		t.Fatalf("agy path = %q", got.AgyPath)
	}
	if got := profileForAccount(stored, config.Provider{Provider: "antigravity", AntigravityPool: "gemini"}); got.AgyPath != "" {
		t.Fatalf("agy path without agy_path = %q, want PATH lookup", got.AgyPath)
	}
	if got := profileForAccount(stored, config.Provider{Provider: "codex"}); got.AgyPath != "" {
		t.Fatalf("codex run agy path = %q", got.AgyPath)
	}
}

func TestDuetAccountRequiresNativeHarness(t *testing.T) {
	acct := config.Provider{Provider: "duet", DuetIdentity: "fingerprint"}
	p := domain.ExecutionProfile{HarnessType: "duet", Model: "default"}
	if err := profileHarnessFitsAccount(p, acct); err != nil {
		t.Fatal(err)
	}
	if profileForAccount(p, acct).DuetIdentity != "fingerprint" {
		t.Fatal("missing account binding")
	}
	if profileHarnessFitsAccount(p, config.Provider{Provider: "claude"}) == nil {
		t.Fatal("allowed a Claude account")
	}
	p.Model = "other"
	if profileHarnessFitsAccount(p, acct) == nil {
		t.Fatal("accepted unsupported model")
	}
	p.Model = "default"
	p.HarnessType = "claude-code"
	if profileHarnessFitsAccount(p, acct) == nil {
		t.Fatal("would spend Claude Code quota")
	}
}

func TestDuetExpiredDispatchAndDiscovery(t *testing.T) {
	s, _, _ := redemptionServer(t, "duet")
	end := time.Date(2027, 1, 9, 8, 0, 0, 0, time.UTC)
	for _, now := range []time.Time{end.Add(-time.Second), end} {
		s.now = func() time.Time { return now }
		s.catalogAt = now
		w := httptest.NewRecorder()
		s.profileOptions(w, httptest.NewRequest("GET", "/v1/profile-options", nil))
		if strings.Contains(w.Body.String(), `"id":"duet"`) != now.Before(end) {
			t.Fatal(w.Body.String())
		}
	}
	response, admitted, err := s.dispatchCore(t.Context(), schedulerRequest{ProviderAccountID: "main"}, "manual-task")
	if err != nil || admitted || response.Result.Reason != "Claude Duet promotion has ended" {
		t.Fatalf("dispatch %v %v %v", response.Result, admitted, err)
	}
}

func TestMuseProfileBoundToAssistant(t *testing.T) {
	account := config.Provider{Provider: "muse", MuseIdentity: "linked"}
	good := domain.ExecutionProfile{HarnessType: "muse", Model: "default"}
	if err := profileHarnessFitsAccount(good, account); err != nil {
		t.Fatal(err)
	}
	if profileForAccount(good, account).MuseIdentity != "linked" {
		t.Fatal("lost binding")
	}
	if err := profileHarnessFitsAccount(good, config.Provider{Provider: "codex"}); err == nil {
		t.Fatal("cross-account send allowed")
	}
	for _, p := range []domain.ExecutionProfile{{HarnessType: "command"}, {HarnessType: "muse", Model: "other"}, {HarnessType: "muse", HarnessArgs: []string{"--thread"}}, {HarnessType: "muse", HarnessCommand: "muse-cli"}} {
		if err := profileHarnessFitsAccount(p, account); err == nil {
			t.Fatalf("allowed %#v", p)
		}
	}
}
