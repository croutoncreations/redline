package followups_test

import (
	"testing"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/followups"
)

func profiles() []domain.ExecutionProfile {
	return []domain.ExecutionProfile{
		{ID: "tc-katie", ProviderAccountID: "claude-katie", HarnessType: "claude-code", Repository: "/repos/toneclone"},
		{ID: "tc-steve", ProviderAccountID: "claude-steve", HarnessType: "claude-code", Repository: "/repos/toneclone/"},
		{ID: "tc-frank", ProviderAccountID: "claude-frank", HarnessType: "claude-code", Repository: "/repos/toneclone"},
		{ID: "nibit-joe", ProviderAccountID: "claude-joe", HarnessType: "claude-code", Repository: "/repos/nibit"},
	}
}

func accounts() map[string]followups.AccountState {
	return map[string]followups.AccountState{
		"claude-katie": {Label: "katie", WeeklyRemaining: 0.78, Known: true},
		"claude-steve": {Label: "steve", WeeklyRemaining: 0.97, Known: true},
		"claude-frank": {Label: "frank", WeeklyRemaining: 0.99, Known: true, Unavailable: "signed out"},
		"claude-joe":   {Label: "joe", WeeklyRemaining: 0.5, Known: true},
	}
}

func item() domain.Followup {
	return domain.Followup{ID: "fu_1", Repository: "/repos/toneclone", SourceProfile: "tc-katie", SourceAccount: "claude-katie"}
}

func TestTargetsListTheRepositorysProfilesWithAccountState(t *testing.T) {
	targets := followups.Targets(item(), profiles(), accounts())
	if len(targets) != 3 {
		t.Fatalf("targets = %+v", targets)
	}
	if targets[0].ProfileID != "tc-steve" || targets[len(targets)-1].ProfileID != "tc-frank" {
		t.Fatalf("most surplus first, unavailable last: %+v", targets)
	}
	for _, target := range targets {
		if target.ProfileID == "tc-katie" && !target.Source {
			t.Fatal("source run's profile should be marked")
		}
		if target.ProfileID == "tc-frank" && (target.Available || target.Reason != "signed out") {
			t.Fatalf("signed-out account should be unavailable with its reason: %+v", target)
		}
	}
}

func TestDefaultTargetResolution(t *testing.T) {
	for _, tt := range []struct {
		name   string
		policy followups.Settings
		want   string
	}{
		{"any account with surplus picks the most allowance left", followups.Settings{DefaultTarget: followups.TargetAnySurplus}, "tc-steve"},
		{"same as source", followups.Settings{DefaultTarget: followups.TargetSource}, "tc-katie"},
		{"a specific account", followups.Settings{DefaultTarget: "claude-katie"}, "tc-katie"},
		{"a specific account without a profile for the repo falls back to surplus", followups.Settings{DefaultTarget: "claude-joe"}, "tc-steve"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := followups.ResolveTarget(item(), "", tt.policy, profiles(), accounts())
			if err != nil || got.ProfileID != tt.want {
				t.Fatalf("got %+v err=%v, want %s", got, err, tt.want)
			}
		})
	}
}

func TestExplicitTargetMustBeAProfileForTheRepository(t *testing.T) {
	if got, err := followups.ResolveTarget(item(), "tc-katie", followups.Settings{}, profiles(), accounts()); err != nil || got.ProfileID != "tc-katie" {
		t.Fatalf("explicit = %+v err=%v", got, err)
	}
	if _, err := followups.ResolveTarget(item(), "nibit-joe", followups.Settings{}, profiles(), accounts()); err == nil {
		t.Fatal("a profile for another repository must be refused")
	}
	if _, err := followups.ResolveTarget(item(), "tc-frank", followups.Settings{}, profiles(), accounts()); err == nil {
		t.Fatal("an unavailable account must be refused")
	}
}

func TestNoProfileForTheRepositoryFallsBackToTheSourceProfile(t *testing.T) {
	orphan := item()
	orphan.Repository = "/repos/elsewhere"
	got, err := followups.ResolveTarget(orphan, "", followups.Settings{DefaultTarget: followups.TargetAnySurplus}, profiles(), accounts())
	if err != nil || got.ProfileID != "tc-katie" {
		t.Fatalf("got %+v err=%v", got, err)
	}
}

func TestTheDefaultStaysOnTheSourcesKindOfProfile(t *testing.T) {
	all := []domain.ExecutionProfile{
		{ID: "cursor-smoke", ProviderAccountID: "cursor-main", HarnessType: "cursor-agent", Model: "auto", Repository: "/repos/redline"},
		{ID: "katie-haiku-smoke", ProviderAccountID: "claude-katie", HarnessType: "claude-code", Model: "haiku", Repository: "/repos/redline"},
		{ID: "redline-cc-katie", ProviderAccountID: "claude-katie", HarnessType: "claude-code", Model: "sonnet", HarnessArgs: []string{"--append-system-prompt-file", "/p.md"}, Repository: "/repos/redline"},
		{ID: "redline-cc-frank", ProviderAccountID: "claude-frank", HarnessType: "claude-code", Model: "sonnet", HarnessArgs: []string{"--append-system-prompt-file", "/p.md"}, Repository: "/repos/redline"},
	}
	state := map[string]followups.AccountState{
		"cursor-main":  {Label: "cursor", WeeklyRemaining: 0.98, Known: true},
		"claude-katie": {Label: "katie", WeeklyRemaining: 0.91, Known: true},
		"claude-frank": {Label: "frank", WeeklyRemaining: 0.68, Known: true},
	}
	source := domain.Followup{ID: "fu_1", Repository: "/repos/redline", SourceProfile: "redline-cc-frank", SourceAccount: "claude-frank"}
	got, err := followups.ResolveTarget(source, "", followups.Settings{DefaultTarget: followups.TargetAnySurplus}, all, state)
	if err != nil || got.ProfileID != "redline-cc-katie" {
		t.Fatalf("got %+v err=%v, want redline-cc-katie (same harness, model and args as the source, most surplus)", got, err)
	}
	// An explicit pick can still choose anything for the repository.
	if got, err := followups.ResolveTarget(source, "cursor-smoke", followups.Settings{DefaultTarget: followups.TargetAnySurplus}, all, state); err != nil || got.ProfileID != "cursor-smoke" {
		t.Fatalf("explicit pick = %+v err=%v", got, err)
	}
	// In the picker, profiles like the source come first.
	targets := followups.Targets(source, all, state)
	if targets[0].ProfileID != "redline-cc-katie" || targets[1].ProfileID != "redline-cc-frank" || !targets[0].SameKind || targets[2].SameKind {
		t.Fatalf("picker order = %v", targets)
	}
}

func TestAnySurplusPrefersAnAccountThatWouldRunNow(t *testing.T) {
	all := []domain.ExecutionProfile{
		{ID: "redline-cc-joe", ProviderAccountID: "claude-joe", HarnessType: "claude-code", Model: "sonnet", Repository: "/repos/redline"},
		{ID: "redline-cc-steve", ProviderAccountID: "claude-steve", HarnessType: "claude-code", Model: "sonnet", Repository: "/repos/redline"},
	}
	state := map[string]followups.AccountState{
		// Joe has the most left but its week resets far off, so nothing runs there yet.
		"claude-joe":   {Label: "joe", WeeklyRemaining: 0.98, Known: true, Waiting: "no pace threshold matched"},
		"claude-steve": {Label: "steve", WeeklyRemaining: 0.92, Known: true},
	}
	item := domain.Followup{ID: "fu_1", Repository: "/repos/redline", SourceProfile: "redline-cc-steve"}
	got, err := followups.ResolveTarget(item, "", followups.Settings{DefaultTarget: followups.TargetAnySurplus}, all, state)
	if err != nil || got.ProfileID != "redline-cc-steve" {
		t.Fatalf("got %+v err=%v, want steve (running now)", got, err)
	}
	// When every account is waiting, it still picks the most allowance left.
	state["claude-steve"] = followups.AccountState{Label: "steve", WeeklyRemaining: 0.92, Known: true, Waiting: "cooldown"}
	if got, _ := followups.ResolveTarget(item, "", followups.Settings{DefaultTarget: followups.TargetAnySurplus}, all, state); got.ProfileID != "redline-cc-joe" {
		t.Fatalf("all waiting: got %s", got.ProfileID)
	}
}
