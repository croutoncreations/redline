// Package followups holds the rules for follow-ups that are not storage:
// which account a follow-up runs on, the owner's settings, and reading the
// proposals a run writes.
package followups

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/croutoncreations/redline/internal/domain"
)

const (
	// TargetAnySurplus queues on the repository's profile whose account has
	// the most allowance left.
	TargetAnySurplus = "any"
	// TargetSource queues on the profile of the run that proposed it.
	TargetSource = "source"
)

// AccountState is what the account picker shows about one account.
type AccountState struct {
	Label           string
	WeeklyRemaining float64
	// Known is false when Redline has no usable reading for the account.
	Known bool
	// Unavailable is a short reason the account cannot run work now
	// ("paused", "signed out"); empty when it can.
	Unavailable string
	// Waiting is why the scheduler isn't running work on the account right
	// now ("no pace threshold matched"); empty when it would. A queued job
	// still runs there later.
	Waiting string
}

// Target is one place a follow-up can run.
type Target struct {
	ProfileID       string  `json:"profile_id"`
	AccountID       string  `json:"account_id"`
	AccountLabel    string  `json:"account_label"`
	HarnessType     string  `json:"harness_type"`
	Model           string  `json:"model,omitempty"`
	WeeklyRemaining float64 `json:"weekly_remaining"`
	Known           bool    `json:"known"`
	Available       bool    `json:"available"`
	Reason          string  `json:"reason,omitempty"`
	Source          bool    `json:"source"`
	// RunsNow: the account would start work now; otherwise Waiting says why.
	RunsNow bool   `json:"runs_now"`
	Waiting string `json:"waiting,omitempty"`
	// SameKind: the same harness, model and arguments as the profile that
	// proposed it, so the job runs the way the proposing job expected.
	SameKind bool `json:"same_kind"`
}

// Targets lists the profiles that work on the follow-up's repository, most
// allowance left first and unavailable accounts last. Without a repository,
// or when no profile matches it, the source run's profile is the only target.
func Targets(item domain.Followup, profiles []domain.ExecutionProfile, accounts map[string]AccountState) []Target {
	targets := make([]Target, 0)
	var source *domain.ExecutionProfile
	for i := range profiles {
		if profiles[i].ID == item.SourceProfile {
			source = &profiles[i]
		}
	}
	add := func(profile domain.ExecutionProfile) {
		state := accounts[profile.ProviderAccountID]
		label := state.Label
		if label == "" {
			label = profile.ProviderAccountID
		}
		targets = append(targets, Target{
			ProfileID: profile.ID, AccountID: profile.ProviderAccountID, AccountLabel: label,
			HarnessType: profile.HarnessType, Model: profile.Model,
			WeeklyRemaining: state.WeeklyRemaining, Known: state.Known,
			Available: state.Unavailable == "", Reason: state.Unavailable,
			RunsNow: state.Unavailable == "" && state.Waiting == "", Waiting: state.Waiting,
			Source:   profile.ID == item.SourceProfile,
			SameKind: source != nil && sameKind(*source, profile),
		})
	}
	repo := cleanRepo(item.Repository)
	if item.ProfileID != "" {
		for _, profile := range profiles {
			if profile.ID == item.ProfileID && repo == "" {
				repo = cleanRepo(profile.Repository)
			}
		}
	}
	if repo != "" {
		for _, profile := range profiles {
			if cleanRepo(profile.Repository) == repo {
				add(profile)
			}
		}
	}
	if len(targets) == 0 {
		for _, profile := range profiles {
			if profile.ID == item.SourceProfile {
				add(profile)
			}
		}
	}
	sort.SliceStable(targets, func(i, j int) bool {
		a, b := targets[i], targets[j]
		if a.Available != b.Available {
			return a.Available
		}
		if a.SameKind != b.SameKind {
			return a.SameKind
		}
		if a.Known != b.Known {
			return a.Known
		}
		return a.WeeklyRemaining > b.WeeklyRemaining
	})
	return targets
}

// ResolveTarget picks where a follow-up runs: the explicitly chosen profile,
// or the owner's default.
func ResolveTarget(
	item domain.Followup,
	explicit string,
	settings Settings,
	profiles []domain.ExecutionProfile,
	accounts map[string]AccountState,
) (Target, error) {
	targets := Targets(item, profiles, accounts)
	if len(targets) == 0 {
		return Target{}, fmt.Errorf("no profile can run this follow-up: add a profile for %s", displayRepo(item.Repository))
	}
	if explicit != "" {
		for _, target := range targets {
			if target.ProfileID == explicit {
				if !target.Available {
					return Target{}, fmt.Errorf("account %s can't run work now: %s", target.AccountLabel, target.Reason)
				}
				return target, nil
			}
		}
		return Target{}, fmt.Errorf("profile %q must be one of this follow-up's profiles", explicit)
	}
	switch settings.DefaultTarget {
	case TargetSource:
		for _, target := range targets {
			if target.Source && target.Available {
				return target, nil
			}
		}
	case "", TargetAnySurplus:
	default:
		for _, target := range targets {
			if target.AccountID == settings.DefaultTarget && target.Available {
				return target, nil
			}
		}
	}
	// Any account with surplus: targets are ordered by allowance left. An
	// account that would run work now beats one that is waiting, so a queued
	// follow-up doesn't sit behind an account whose week resets far off.
	for _, target := range targets {
		if target.RunsNow && (target.SameKind || !anySameKind(targets)) {
			return target, nil
		}
	}
	for _, target := range targets {
		if target.Available {
			return target, nil
		}
	}
	return Target{}, fmt.Errorf("no account can run this follow-up now: %s", targets[0].Reason)
}

func cleanRepo(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	return filepath.Clean(path)
}

func displayRepo(path string) string {
	if path == "" {
		return "its repository"
	}
	return filepath.Base(path)
}

// sameKind compares what a job runs with, not where: harness, model and
// harness arguments (which carry policies such as the testing policy).
func sameKind(a, b domain.ExecutionProfile) bool {
	if a.HarnessType != b.HarnessType || a.Model != b.Model || len(a.HarnessArgs) != len(b.HarnessArgs) {
		return false
	}
	for i := range a.HarnessArgs {
		if a.HarnessArgs[i] != b.HarnessArgs[i] {
			return false
		}
	}
	return true
}

func anySameKind(targets []Target) bool {
	for _, target := range targets {
		if target.SameKind && target.Available && target.RunsNow {
			return true
		}
	}
	return false
}
