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
