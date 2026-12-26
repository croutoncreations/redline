package duet

import (
	"context"
	"github.com/croutoncreations/redline/internal/decision"
	"runtime"
	"strings"
	"testing"

	"time"

	"github.com/croutoncreations/redline/internal/config"
)

func TestDuetCredit(t *testing.T) {
	zone := time.FixedZone("PST", -8*3600)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, zone)
	s, err := parse("$162.54 / $500 used · Resets Fri 9 AM", now)
	if err != nil || s.Validate() != nil || s.Weekly.Remaining != 0.67492 || !s.Weekly.ResetsAt.Equal(time.Date(2026, 12, 18, 17, 0, 0, 0, time.UTC)) {
		t.Fatalf("%+v %v", s, err)
	}
	s, err = parse("$500.00 / $500 used · Resets Fri 9 AM", s.Weekly.ResetsAt.In(zone))
	if err != nil || s.Weekly.Remaining != 0 || s.Weekly.ResetsAt.Day() != 25 {
		t.Fatalf("%+v %v", s, err)
	}
	for _, line := range []string{"", "$1.00 / $0 used · Resets Fri 9 AM", "$500.01 / $500 used · Resets Fri 9 AM", "$1.00 / $500 used · Resets soon"} {
		if _, err := parse(line, now); err == nil {
			t.Errorf("accepted %q", line)
		}
	}
}

func TestDuetPromotion(t *testing.T) {
	end := time.Date(2027, 1, 9, 0, 0, 0, 0, time.FixedZone("PST", -8*3600))
	if Expired(end.Add(-time.Second)) || !Expired(end) {
		t.Fatal("wrong promotion boundary")
	}
	for line, want := range map[string]string{"$298.01 / $500 used": "$201.99 left", "$500.00 / $500 used": "$0.00 left"} {
		s, err := parse(line+" · Resets Fri 9 AM", end.Add(-time.Hour))
		if err != nil || Balance(s) != want {
			t.Fatal(line, err)
		}
	}
}

func TestDuetResetCrossingDST(t *testing.T) {
	zone, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	s, err := parse("$0.00 / $500 used · Resets Fri 9 AM", time.Date(2026, 10, 31, 19, 0, 0, 0, zone))
	if err != nil || !s.Weekly.ResetsAt.Equal(time.Date(2026, 11, 6, 17, 0, 0, 0, time.UTC)) {
		t.Fatal(s.Weekly, err)
	}
}

func TestDuetRequiresMac(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("non-macOS test")
	}
	s := Source{Now: func() time.Time { return time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC) }}
	_, _, err := s.Fetch(t.Context(), config.Provider{Provider: "duet", DuetIdentity: "expected"})
	if err == nil || !strings.Contains(err.Error(), "macOS") {
		t.Fatal(err)
	}
}

type recordingNext struct {
	calls    int
	provider config.Provider
}

func (r *recordingNext) Fetch(_ context.Context, p config.Provider) (decision.UsageSnapshot, []byte, error) {
	r.calls++
	r.provider = p
	return decision.UsageSnapshot{Provider: p.Provider}, []byte("raw"), nil
}

func TestSourceFetchDelegatesOnlyNonDuetProviders(t *testing.T) {
	next := &recordingNext{}
	s := Source{Next: next, Now: func() time.Time { return time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC) }}
	snap, raw, err := s.Fetch(t.Context(), config.Provider{Provider: "codex"})
	if err != nil || next.calls != 1 || snap.Provider != "codex" || string(raw) != "raw" {
		t.Fatalf("non-Duet provider not delegated: %+v %q %v calls=%d", snap, raw, err, next.calls)
	}
	// A Duet provider must never fall through to the next source, even when
	// the promotion has ended; it fails closed with no snapshot.
	snap, raw, err = s.Fetch(t.Context(), config.Provider{Provider: " Duet ", DuetIdentity: "me"})
	if err == nil || !strings.Contains(err.Error(), "ended") || next.calls != 1 || snap.Provider != "" || raw != nil {
		t.Fatalf("expired Duet fetch: %+v %v calls=%d", snap, err, next.calls)
	}
}

func TestPrepareFailsClosedBeforeLaunchingTheBridge(t *testing.T) {
	expired := func() time.Time { return time.Date(2027, 1, 9, 8, 0, 0, 0, time.UTC) }
	if cmd, err := Prepare(t.Context(), "", "run-1", "prompt", expired); err == nil || !strings.Contains(err.Error(), "add the Duet account again") || cmd.Name != "" {
		t.Fatalf("empty identity accepted: %+v %v", cmd, err)
	}
	if cmd, err := Prepare(t.Context(), "me", "run-1", "prompt", expired); err == nil || !strings.Contains(err.Error(), "ended") || cmd.Name != "" || cmd.Stdin != nil {
		t.Fatalf("expired promotion produced a command: %+v %v", cmd, err)
	}
}

func TestBalanceIgnoresNonDuetAndNonWeeklyAllowances(t *testing.T) {
	snapshot := decision.UsageSnapshot{Allowances: []decision.AllowanceWindow{
		{Key: "five_hour", SourceLabel: "Duet · $1.00 / $500 used"},
		{Key: "weekly", SourceLabel: "Claude · $1.00 / $500 used"},
		{Key: "weekly", SourceLabel: "Duet · garbage"},
		{Key: "weekly", SourceLabel: "Duet · $501.00 / $500 used"},
	}}
	if got := Balance(snapshot); got != "" {
		t.Fatalf("Balance = %q, want empty", got)
	}
	snapshot.Allowances = append(snapshot.Allowances, decision.AllowanceWindow{Key: "weekly", SourceLabel: "Duet · $0.05 / $1 used"})
	if got := Balance(snapshot); got != "$0.95 left" {
		t.Fatalf("Balance = %q", got)
	}
}
