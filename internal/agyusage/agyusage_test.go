package agyusage_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/croutoncreations/redline/internal/agyusage"
	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/usage"
)

var observed = time.Date(2026, 12, 11, 22, 24, 0, 0, time.UTC)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func snapshot(t *testing.T, name, pool string) (decision.UsageSnapshot, error) {
	t.Helper()
	report, err := agyusage.ParseReport(fixture(t, name))
	if err != nil {
		return decision.UsageSnapshot{}, err
	}
	return agyusage.Snapshot(report, pool, observed)
}

func TestRealOutputMapsEachPoolToItsOwnWindows(t *testing.T) {
	for _, tc := range []struct {
		pool                  string
		weekly, short         float64
		weeklyReset, shortRst string
	}{
		{config.AntigravityPoolGemini, 0.9607698321342468, 0.843079149723053, "2026-12-18T20:16:45Z", "2026-12-12T01:16:45Z"},
		{config.AntigravityPoolPartner, 0.9999904632568359, 0.9999809861183167, "2026-12-18T20:17:02Z", "2026-12-12T01:17:02Z"},
	} {
		t.Run(tc.pool, func(t *testing.T) {
			got, err := snapshot(t, "usage-2026-12-11.json", tc.pool)
			if err != nil {
				t.Fatal(err)
			}
			if got.Provider != "antigravity" || !got.ObservedAt.Equal(observed) {
				t.Fatalf("snapshot = %+v", got)
			}
			if math.Abs(got.Weekly.Remaining-tc.weekly) > 1e-12 || got.Weekly.ResetsAt.Format(time.RFC3339) != tc.weeklyReset ||
				got.Weekly.PeriodSeconds != 7*24*3600 {
				t.Fatalf("weekly = %+v", got.Weekly)
			}
			if got.Short == nil || math.Abs(got.Short.Remaining-tc.short) > 1e-12 || got.Short.ResetsAt.Format(time.RFC3339) != tc.shortRst {
				t.Fatalf("short = %+v", got.Short)
			}
			if got.ShortWindowUnavailable || got.ShortWindowNotStarted || got.WeeklyUnavailable {
				t.Fatalf("flags = %+v", got)
			}
			if len(got.Allowances) != 2 || got.Allowances[0].Key != "weekly" || got.Allowances[1].Key != "session" {
				t.Fatalf("allowances = %+v", got.Allowances)
			}
		})
	}
}

// While a quota reset lands, a bucket can report more than all of its allowance.
// That reads as full; a value no refill explains is still an error.
func TestFractionAboveOneReadsAsFullOnlyWhenPlausible(t *testing.T) {
	for _, tc := range []struct {
		window string
		value  float64
		ok     bool
	}{
		{"weekly", 1.0000001, true},
		{"weekly", 1.84, true},
		{"5h", 1.02, true},
		{"weekly", 2.01, false},
		{"weekly", 96, false},
		{"5h", 84, false},
		{"weekly", -0.01, false},
	} {
		t.Run(fmt.Sprintf("%s %g", tc.window, tc.value), func(t *testing.T) {
			report, err := agyusage.ParseReport(fixture(t, "usage-2026-12-11.json"))
			if err != nil {
				t.Fatal(err)
			}
			buckets := report.Command.Data.Groups[0].Buckets
			for i := range buckets {
				if buckets[i].Window == tc.window {
					buckets[i].RemainingFraction = &tc.value
				}
			}
			got, err := agyusage.Snapshot(report, config.AntigravityPoolGemini, observed)
			if !tc.ok {
				if want := fmt.Sprintf("%g is out of range", tc.value); err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("err = %v, want it to mention %q", err, want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			remaining := got.Weekly.Remaining
			if tc.window == "5h" {
				remaining = got.Short.Remaining
			}
			if remaining != 1 {
				t.Fatalf("remaining = %v, want 1", remaining)
			}
		})
	}
}

func TestNoisePrefixIsSkipped(t *testing.T) {
	if _, err := snapshot(t, "noise-prefix.txt", config.AntigravityPoolGemini); err != nil {
		t.Fatal(err)
	}
}

// Every shape Redline has not seen working must fail closed: an error, which
// the scheduler turns into UNKNOWN, never a guessed number.
func TestUnexpectedOutputFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		fixture, pool, want string
	}{
		{"missing-fraction.json", config.AntigravityPoolGemini, "no remaining fraction"},
		{"missing-weekly-reset.json", config.AntigravityPoolGemini, "no reset time"},
		{"count-only.json", config.AntigravityPoolPartner, "count, not a fraction"},
		{"missing-partner-group.json", config.AntigravityPoolPartner, "did not report the partner pool"},
		{"status-error.json", config.AntigravityPoolGemini, "status ERROR"},
		{"unknown-window.json", config.AntigravityPoolGemini, `unfamiliar "daily" bucket`},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			_, err := snapshot(t, tc.fixture, tc.pool)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tc.want)
			}
		})
	}
	for _, raw := range []string{"", "not json", "Signed out.\n", `{"status":"SUCCESS"`} {
		if _, err := agyusage.ParseReport([]byte(raw)); err == nil {
			t.Errorf("ParseReport(%q) succeeded", raw)
		}
	}
}

func TestOtherPoolIsUnaffectedByABrokenPool(t *testing.T) {
	// Gemini's weekly fraction is missing; the partner pool still reads.
	if _, err := snapshot(t, "missing-fraction.json", config.AntigravityPoolPartner); err != nil {
		t.Fatal(err)
	}
}

func TestShortWindowWithoutResetIsNotStartedOnlyWhenFull(t *testing.T) {
	got, err := snapshot(t, "short-not-started.json", config.AntigravityPoolGemini)
	if err != nil {
		t.Fatal(err)
	}
	if got.Short != nil || !got.ShortWindowNotStarted || got.ShortWindowUnavailable {
		t.Fatalf("full window without reset = %+v", got)
	}
	got, err = snapshot(t, "short-missing-reset.json", config.AntigravityPoolGemini)
	if err != nil {
		t.Fatal(err)
	}
	if got.Short != nil || got.ShortWindowNotStarted || !got.ShortWindowUnavailable {
		t.Fatalf("partly used window without reset = %+v", got)
	}
}

// Real output from 2026-12-18, just after the partner pool's weekly reset:
// both of its buckets are full and carry no reset time until first use.
func TestUntouchedPoolReadsAsNotStartedAndHolds(t *testing.T) {
	const fixtureName = "usage-2026-12-18-partner-untouched.json"
	got, err := snapshot(t, fixtureName, config.AntigravityPoolPartner)
	if err != nil {
		t.Fatal(err)
	}
	if !got.WeeklyUnavailable || got.Weekly != (decision.UsageWindow{}) {
		t.Fatalf("weekly = %+v, unavailable = %v; want no weekly number and no invented reset", got.Weekly, got.WeeklyUnavailable)
	}
	if got.Short != nil || !got.ShortWindowNotStarted || got.ShortWindowUnavailable {
		t.Fatalf("short = %+v, flags = %+v", got.Short, got)
	}
	if len(got.Allowances) != 0 {
		t.Fatalf("allowances = %+v, want none without a reset", got.Allowances)
	}
	// No reset means no pace: the account reads, but work stays held.
	result := decision.Evaluate(decision.Input{Snapshot: got, Now: observed, MaxSnapshotAge: time.Hour, WindowWeeklyCost: 0.1})
	if result.Decision != decision.Unknown {
		t.Fatalf("decision = %+v, want UNKNOWN", result)
	}

	// The pool that has been used still reads in full.
	used, err := snapshot(t, fixtureName, config.AntigravityPoolGemini)
	if err != nil {
		t.Fatal(err)
	}
	if used.WeeklyUnavailable || used.Weekly.ResetsAt.Format(time.RFC3339) != "2026-12-25T20:16:45Z" || used.Short == nil {
		t.Fatalf("gemini = %+v", used)
	}
}

func TestRenamedBucketIDsFallBackToGroupName(t *testing.T) {
	got, err := snapshot(t, "renamed-ids.json", config.AntigravityPoolGemini)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(got.Weekly.Remaining-0.9607698321342468) > 1e-12 {
		t.Fatalf("weekly = %+v", got.Weekly)
	}
}

// A snapshot whose 5-hour window is unreadable must never admit work.
func TestUnreadableShortWindowIsUnknown(t *testing.T) {
	got, err := snapshot(t, "short-missing-reset.json", config.AntigravityPoolGemini)
	if err != nil {
		t.Fatal(err)
	}
	result := decision.Evaluate(decision.Input{Snapshot: got, Now: observed, MaxSnapshotAge: time.Hour, WindowWeeklyCost: 0.1})
	if result.Decision != decision.Unknown {
		t.Fatalf("decision = %+v", result)
	}
}

type fakeAgy struct {
	login     string
	loginCode int
	usage     []byte
	usageCode int
	usageErr  error
	calls     map[string]int
}

func (f *fakeAgy) run(_ context.Context, binary string, args ...string) (int, []byte, error) {
	if f.calls == nil {
		f.calls = map[string]int{}
	}
	key := strings.Join(args, " ")
	f.calls[key]++
	switch key {
	case "login --status":
		return f.loginCode, []byte(f.login), nil
	case "usage --json":
		return f.usageCode, f.usage, f.usageErr
	case "--version":
		return 0, []byte("1.5.29\n"), nil
	}
	return 2, nil, nil
}

type nextSource struct{ called int }

func (n *nextSource) Name() string { return "native" }
func (n *nextSource) Fetch(context.Context, config.Provider) (decision.UsageSnapshot, []byte, error) {
	n.called++
	return decision.UsageSnapshot{}, nil, errors.New("next")
}

func newSource(agy *fakeAgy, now *time.Time) (*agyusage.UsageSource, *nextSource) {
	next := &nextSource{}
	return &agyusage.UsageSource{Next: next, Run: agy.run, Now: func() time.Time { return *now }}, next
}

var gemini = config.Provider{Provider: "antigravity", AntigravityPool: "gemini"}
var partner = config.Provider{Provider: "antigravity", AntigravityPool: "partner"}

func TestSourceReadsBothPoolsFromOneCall(t *testing.T) {
	now := observed
	agy := &fakeAgy{login: "Signed in as someone@example.com (Google OAuth).\n", usage: fixture(t, "usage-2026-12-11.json")}
	source, next := newSource(agy, &now)
	g, raw, err := source.Fetch(t.Context(), gemini)
	if err != nil {
		t.Fatal(err)
	}
	p, _, err := source.Fetch(t.Context(), partner)
	if err != nil {
		t.Fatal(err)
	}
	if g.Weekly.Remaining == p.Weekly.Remaining || g.Source != "native" {
		t.Fatalf("gemini %+v partner %+v", g, p)
	}
	// login --status runs before each read, and again after the one fresh
	// usage call so a switch during it cannot be cached.
	if agy.calls["usage --json"] != 1 || agy.calls["login --status"] != 3 || next.called != 0 {
		t.Fatalf("calls = %v next = %d", agy.calls, next.called)
	}
	if strings.Contains(string(raw), "@") || !strings.Contains(string(raw), `"agy_version":"1.5.29"`) {
		t.Fatalf("raw payload = %s", raw)
	}
	now = now.Add(time.Minute)
	if _, _, err := source.Fetch(t.Context(), gemini); err != nil || agy.calls["usage --json"] != 2 {
		t.Fatalf("after the cache expired: err=%v calls=%v", err, agy.calls)
	}
}

func TestSourcePassesOtherProvidersThrough(t *testing.T) {
	now := observed
	source, next := newSource(&fakeAgy{}, &now)
	_, _, _ = source.Fetch(t.Context(), config.Provider{Provider: "claude"})
	if next.called != 1 {
		t.Fatal("claude was not passed through")
	}
}

func TestSignedOutAndAccountChangesHoldScheduling(t *testing.T) {
	now := observed
	agy := &fakeAgy{login: "Signed in as first@example.com (Google OAuth).\n", usage: fixture(t, "usage-2026-12-11.json")}
	source, _ := newSource(agy, &now)
	if _, _, err := source.Fetch(t.Context(), gemini); err != nil {
		t.Fatal(err)
	}

	agy.login, agy.loginCode = "Not signed in.\n", 1
	_, _, err := source.Fetch(t.Context(), gemini)
	if usage.FailureReason(err) != usage.ReasonSignedOut {
		t.Fatalf("signed out: err = %v reason %q", err, usage.FailureReason(err))
	}

	agy.login, agy.loginCode = "Signed in as second@example.com (Google OAuth).\n", 0
	_, _, err = source.Fetch(t.Context(), gemini)
	if usage.FailureReason(err) != agyusage.ReasonAccountChanged {
		t.Fatalf("other account: err = %v", err)
	}
	if strings.Contains(err.Error(), "@") {
		t.Fatalf("error names an account: %v", err)
	}

	agy.login = "Signed in as FIRST@example.com (Google OAuth).\n"
	if _, _, err := source.Fetch(t.Context(), gemini); err != nil {
		t.Fatalf("back on the first account: %v", err)
	}

	fresh, _ := newSource(&fakeAgy{login: "Signed in as x@example.com (API key).\n", usage: fixture(t, "usage-2026-12-11.json")}, &now)
	if _, _, err := fresh.Fetch(t.Context(), gemini); err == nil || usage.FailureReason(err) != usage.ReasonSignedOut {
		t.Fatalf("API key login: err = %v", err)
	}
	unreadable, _ := newSource(&fakeAgy{login: "Something new\n", usage: fixture(t, "usage-2026-12-11.json")}, &now)
	if _, _, err := unreadable.Fetch(t.Context(), gemini); err == nil {
		t.Fatal("an unreadable login status was accepted")
	}
}

func TestFailedUsageCallsAreNotCached(t *testing.T) {
	now := observed
	agy := &fakeAgy{login: "Signed in as a@example.com (Google OAuth).\n", usage: fixture(t, "usage-2026-12-11.json"), usageCode: 1}
	source, _ := newSource(agy, &now)
	if _, _, err := source.Fetch(t.Context(), gemini); err == nil {
		t.Fatal("a non-zero exit was accepted")
	}
	agy.usageCode = 0
	if _, _, err := source.Fetch(t.Context(), gemini); err != nil {
		t.Fatalf("retry: %v", err)
	}
}

func TestParseLoginStatus(t *testing.T) {
	email, method, ok := agyusage.ParseLoginStatus([]byte("Signed in as a.b+c@gmail.com (Google OAuth).\n"))
	if !ok || email != "a.b+c@gmail.com" || method != "Google OAuth" {
		t.Fatalf("%q %q %v", email, method, ok)
	}
}

// Two agy binaries may hold two different Google logins; each is pinned to
// its own first account.
func TestEachBinaryPinsItsOwnAccount(t *testing.T) {
	now := observed
	usage := fixture(t, "usage-2026-12-11.json")
	run := func(_ context.Context, binary string, args ...string) (int, []byte, error) {
		switch strings.Join(args, " ") {
		case "login --status":
			return 0, []byte("Signed in as " + filepath.Base(binary) + "@example.com (Google OAuth).\n"), nil
		case "usage --json":
			return 0, usage, nil
		}
		return 0, []byte("1\n"), nil
	}
	source := &agyusage.UsageSource{Next: &nextSource{}, Run: run, Now: func() time.Time { return now }}
	for _, path := range []string{"/a/agy", "/b/agy2", "/a/agy"} {
		if _, _, err := source.Fetch(t.Context(), config.Provider{Provider: "antigravity", AntigravityPool: "gemini", AgyPath: path}); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
}

// A switch to another account while usage is being read is caught before
// the numbers are cached or returned.
func TestAccountSwitchDuringReadIsNotCached(t *testing.T) {
	now := observed
	logins := 0
	usage := fixture(t, "usage-2026-12-11.json")
	run := func(_ context.Context, _ string, args ...string) (int, []byte, error) {
		switch strings.Join(args, " ") {
		case "login --status":
			logins++
			if logins == 2 {
				return 0, []byte("Signed in as other@example.com (Google OAuth).\n"), nil
			}
			return 0, []byte("Signed in as first@example.com (Google OAuth).\n"), nil
		case "usage --json":
			return 0, usage, nil
		}
		return 0, []byte("1\n"), nil
	}
	source := &agyusage.UsageSource{Next: &nextSource{}, Run: run, Now: func() time.Time { return now }}
	if _, _, err := source.Fetch(t.Context(), gemini); usageReason(err) != agyusage.ReasonAccountChanged {
		t.Fatalf("err = %v", err)
	}
}

func usageReason(err error) string { return usage.FailureReason(err) }

// The CLI version stored beside a snapshot is cut to 40 bytes; the cut must
// not split a multi-byte character into invalid UTF-8.
func TestLongVersionIsTruncatedOnARuneBoundary(t *testing.T) {
	usage := fixture(t, "usage-2026-12-11.json")
	version := "v" + strings.Repeat("é", 30) // byte 40 falls inside a character
	run := func(_ context.Context, _ string, args ...string) (int, []byte, error) {
		switch strings.Join(args, " ") {
		case "login --status":
			return 0, []byte("Signed in as a@example.com (Google OAuth).\n"), nil
		case "usage --json":
			return 0, usage, nil
		}
		return 0, []byte(version + "\n"), nil
	}
	source := &agyusage.UsageSource{Next: &nextSource{}, Run: run, Now: func() time.Time { return observed }}
	_, raw, err := source.Fetch(t.Context(), gemini)
	if err != nil {
		t.Fatal(err)
	}
	var stored struct {
		AgyVersion string `json:"agy_version"`
	}
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsRune(stored.AgyVersion, utf8.RuneError) || !utf8.ValidString(stored.AgyVersion) || stored.AgyVersion == "" {
		t.Fatalf("version = %q", stored.AgyVersion)
	}
}
