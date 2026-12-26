package decision_test

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/decision"
)

// admissibleSnapshot is limitedSnapshot with one allowance, so each case below
// can break exactly one field of a snapshot that would otherwise dispatch.
func admissibleSnapshot() decision.UsageSnapshot {
	s := limitedSnapshot()
	s.Allowances = []decision.AllowanceWindow{{
		Key: "weekly", SourceLabel: "Weekly", Scope: "account", Role: "weekly",
		Remaining: 0.47, ResetsAt: now.Add(11 * time.Hour), PeriodDurationSeconds: 7 * 24 * 60 * 60,
	}}
	return s
}

// A snapshot that fails validation must never dispatch: Evaluate has to answer
// UNKNOWN and say why, whatever the remaining numbers look like.
func TestInvalidSnapshotNeverDispatches(t *testing.T) {
	if got := decision.Evaluate(input(admissibleSnapshot())); got.Decision != decision.Admit {
		t.Fatalf("baseline must dispatch for the cases to mean anything: %+v", got)
	}

	count := func(n int) *int { return &n }
	expiry := now.Add(24 * time.Hour)

	cases := map[string]struct {
		mutate func(*decision.UsageSnapshot)
		want   string
	}{
		"no provider":         {func(s *decision.UsageSnapshot) { s.Provider = "" }, "provider is required"},
		"no observation time": {func(s *decision.UsageSnapshot) { s.ObservedAt = time.Time{} }, "observation timestamp is required"},
		"no weekly reset":     {func(s *decision.UsageSnapshot) { s.Weekly.ResetsAt = time.Time{} }, "weekly reset timestamps are required"},
		"negative weekly period": {
			func(s *decision.UsageSnapshot) { s.Weekly.PeriodSeconds = -1 }, "allowance period cannot be negative",
		},
		"unreported weekly beside a weekly allowance": {
			func(s *decision.UsageSnapshot) { s.WeeklyUnavailable, s.Weekly = true, decision.UsageWindow{} },
			"cannot have a weekly allowance",
		},
		"no short reset": {
			func(s *decision.UsageSnapshot) { s.Short.ResetsAt = time.Time{} }, "short-window reset timestamp is required",
		},
		"NaN short remaining": {
			func(s *decision.UsageSnapshot) { s.Short.Remaining = math.NaN() }, "short remaining must be between 0 and 1",
		},
		"negative banked resets": {
			func(s *decision.UsageSnapshot) { s.BankedResets = count(-1) }, "banked resets cannot be negative",
		},
		"reset expiry without a reset count": {
			func(s *decision.UsageSnapshot) { s.BankedResetsExpireAt = &expiry }, "requires at least one banked reset",
		},
		"reset expiry with zero resets": {
			func(s *decision.UsageSnapshot) { s.BankedResets, s.BankedResetsExpireAt = count(0), &expiry },
			"requires at least one banked reset",
		},
		"reset detail without an id": {
			func(s *decision.UsageSnapshot) {
				s.BankedResetDetails = []decision.BankedReset{{ResetsLeft: 1}}
			},
			"banked reset details require an id",
		},
		"reset detail with negative resets left": {
			func(s *decision.UsageSnapshot) {
				s.BankedResetDetails = []decision.BankedReset{{ID: "r1", ResetsLeft: -1}}
			},
			"non-negative resets left",
		},
		"allowance without a key": {
			func(s *decision.UsageSnapshot) { s.Allowances[0].Key = "" }, "key, source label, scope, and role are required",
		},
		"allowance without a source label": {
			func(s *decision.UsageSnapshot) { s.Allowances[0].SourceLabel = "" }, "key, source label, scope, and role are required",
		},
		"allowance without a scope": {
			func(s *decision.UsageSnapshot) { s.Allowances[0].Scope = "" }, "key, source label, scope, and role are required",
		},
		"allowance without a role": {
			func(s *decision.UsageSnapshot) { s.Allowances[0].Role = "" }, "key, source label, scope, and role are required",
		},
		"duplicate allowance": {
			func(s *decision.UsageSnapshot) { s.Allowances = append(s.Allowances, s.Allowances[0]) },
			`duplicate allowance "weekly"`,
		},
		"unknown allowance scope": {
			func(s *decision.UsageSnapshot) { s.Allowances[0].Scope = "team" }, "scope must be account or model",
		},
		"unknown allowance role": {
			func(s *decision.UsageSnapshot) { s.Allowances[0].Role = "daily" }, "role must be short, weekly or monthly",
		},
		"allowance without a reset": {
			func(s *decision.UsageSnapshot) { s.Allowances[0].ResetsAt = time.Time{} }, "reset and period duration are required",
		},
		"allowance without a period": {
			func(s *decision.UsageSnapshot) { s.Allowances[0].PeriodDurationSeconds = 0 }, "reset and period duration are required",
		},
		"allowance over full": {
			func(s *decision.UsageSnapshot) { s.Allowances[0].Remaining = 1.01 }, "allowance remaining must be between 0 and 1",
		},
		"NaN allowance remaining": {
			func(s *decision.UsageSnapshot) { s.Allowances[0].Remaining = math.NaN() }, "allowance remaining must be between 0 and 1",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s := admissibleSnapshot()
			tc.mutate(&s)
			err := s.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate() = %v, want error containing %q", err, tc.want)
			}
			if got := decision.Evaluate(input(s)); got.Decision != decision.Unknown || got.Reason != err.Error() {
				t.Fatalf("Evaluate() = %q (%s), want UNKNOWN with reason %q", got.Decision, got.Reason, err)
			}
		})
	}
}

// A snapshot with credits is evaluated on a separate path, which must refuse
// bad dollar amounts too: NaN and negative values compare false against a
// floor, so they could otherwise slip past it.
func TestInvalidCreditAmountsNeverDispatch(t *testing.T) {
	expiry := now.Add(24 * time.Hour)
	valid := func() decision.UsageSnapshot {
		return decision.UsageSnapshot{
			Provider: "claude", ObservedAt: now, WeeklyUnavailable: true,
			Credits: &decision.CreditsBalance{PromoRemaining: 10, PromoGranted: 20, NextExpiring: 10, PaidAvailable: 5, ExpiresAt: &expiry},
		}
	}
	if err := valid().Validate(); err != nil {
		t.Fatalf("baseline credits snapshot: %v", err)
	}
	check := func(t *testing.T, s decision.UsageSnapshot, want string) {
		t.Helper()
		if err := s.Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("Validate() = %v, want error containing %q", err, want)
		}
		if got := decision.Evaluate(input(s)); got.Decision != decision.Unknown || !strings.Contains(got.Reason, want) {
			t.Fatalf("Evaluate() = %q (%s), want UNKNOWN because %q", got.Decision, got.Reason, want)
		}
	}

	fields := map[string]func(*decision.CreditsBalance) *float64{
		"promo remaining":   func(c *decision.CreditsBalance) *float64 { return &c.PromoRemaining },
		"promo granted":     func(c *decision.CreditsBalance) *float64 { return &c.PromoGranted },
		"next expiring":     func(c *decision.CreditsBalance) *float64 { return &c.NextExpiring },
		"paid available":    func(c *decision.CreditsBalance) *float64 { return &c.PaidAvailable },
		"min promo balance": func(c *decision.CreditsBalance) *float64 { return &c.MinPromoBalance },
	}
	for name, field := range fields {
		for _, bad := range []float64{-0.01, math.NaN(), math.Inf(1)} {
			t.Run(fmt.Sprintf("%s %v", name, bad), func(t *testing.T) {
				s := valid()
				*field(s.Credits) = bad
				check(t, s, "credit amounts must be finite and non-negative")
			})
		}
	}
	t.Run("promo credit without an expiry", func(t *testing.T) {
		s := valid()
		s.Credits.ExpiresAt = nil
		check(t, s, "promotional credit requires an expiry")
	})
}
