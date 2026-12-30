package nativeusage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
)

const appWindows = `{"limitId":"codex","primary":{"usedPercent":25,"windowDurationMins":300,"resetsAt":1800000200},"secondary":{"usedPercent":40,"windowDurationMins":10080,"resetsAt":1800030000}}`
const appReport = `{"ordinaryUsageAllowed":true,"accountId":"private","rateLimits":{"limitId":"other"},"rateLimitsByLimitId":{"codex":` + appWindows + `},"rateLimitResetCredits":{"availableCount":5,"credits":[
 {"id":"one","status":"available","resetType":"codexRateLimits","expiresAt":1800012345},
 {"id":"one","status":"available","resetType":"codexRateLimits","expiresAt":1800012345},
 {"id":"bad","status":"redeemed","resetType":"codexRateLimits"},
 {"id":"old","status":"available","resetType":"codexRateLimits","expiresAt":1800000000},
 {"id":"next","status":"available","resetType":"codexRateLimits","expiresAt":null},
 {"id":"other","status":"available","resetType":"unknown"}]}}`

func appNow() time.Time { return time.Unix(1800000000, 0).UTC() }

func TestCodexAppServerWindows(t *testing.T) {
	s, raw, err := decodeCodexLimits([]byte(appReport), appNow())
	if err != nil || s.Weekly.Remaining != .6 || s.Short == nil || s.Short.Remaining != .75 || len(s.Allowances) != 2 || s.ObservedAt != appNow() || s.SourceStale || s.Source != "native" || s.Provider != "codex" {
		t.Fatalf("snapshot %+v, err %v", s, err)
	}
	if s.BankedResets == nil || *s.BankedResets != 5 || len(s.BankedResetDetails) != 2 || s.BankedResetsExpireAt == nil || s.BankedResetsExpireAt.Unix() != 1800012345 {
		t.Fatalf("capped details %+v", s)
	}
	if strings.Contains(string(raw), "private") || strings.Contains(string(raw), "one") || !strings.Contains(string(raw), "used_percent") {
		t.Fatalf("unsafe or missing raw usage: %s", raw)
	}
}

func TestCodexAppServerCount(t *testing.T) {
	for _, tc := range []struct {
		summary string
		want    int
	}{
		{"null", -1}, {`{}`, -1}, {`{"availableCount":0}`, 0}, {`{"availableCount":4,"credits":null}`, 4}, {`{"availableCount":3,"credits":[]}`, 3},
	} {
		s, _, err := decodeCodexLimits([]byte(`{"rateLimits":`+appWindows+`,"rateLimitResetCredits":`+tc.summary+`}`), appNow())
		if err != nil || tc.want < 0 && s.BankedResets != nil || tc.want >= 0 && (s.BankedResets == nil || *s.BankedResets != tc.want) {
			t.Errorf("summary %s: %+v, %v", tc.summary, s, err)
		}
	}
}

func TestCodexAppServerRejectsUnusable(t *testing.T) {
	for _, invalid := range []string{
		`"rateLimits":` + strings.Replace(appWindows, "1800000200", "1799999900", 1),
		`"rateLimits":` + strings.Replace(appWindows, "1800030000", "null", 1),
		`"rateLimits":` + strings.Replace(appWindows, "10080", "300", 1),
		`"rateLimits":` + strings.Replace(appWindows, `"usedPercent":25,`, "", 1),
		`"rateLimits":` + strings.Replace(appWindows, `"codex"`, `"other"`, 1),
		`"rateLimits":` + appWindows + `,"rateLimitsByLimitId":{"other":{}}`,
	} {
		if _, _, err := decodeCodexLimits([]byte("{"+invalid+"}"), appNow()); err == nil {
			t.Errorf("accepted %s", invalid)
		}
	}
}

func TestCodexAppServerPermission(t *testing.T) {
	for _, tc := range []struct {
		report string
		stale  bool
	}{
		{strings.Replace(appReport, `"ordinaryUsageAllowed":true,`, "", 1), true},
		{strings.Replace(appReport, "true", "null", 1), true},
		{strings.Replace(appReport, "true", "false", 1), true},
		{strings.Replace(appReport, `"primary"`, `"spendControlReached":true,"primary"`, 1), true},
		{strings.Replace(strings.Replace(appReport, "true", "false", 1), `"usedPercent":25`, `"usedPercent":100`, 1), true},
	} {
		s, _, err := decodeCodexLimits([]byte(tc.report), appNow())
		if err != nil || s.SourceStale != tc.stale || len(s.BankedResetDetails) != 2 {
			t.Errorf("stale=%v, details=%d, err=%v", s.SourceStale, len(s.BankedResetDetails), err)
		}
	}
}

func TestCodexAppServerWindowBounds(t *testing.T) {
	for _, tc := range []struct {
		reset, replace string
		valid          bool
	}{
		{"1800000200", "1800018000", true},
		{"1800030000", "1800604800", true},
		{"1800000200", "1800021600", false},
		{"1800030000", "1800691200", false},
		{"1800030000", "253402300799", false},
	} {
		_, _, err := decodeCodexLimits([]byte(strings.Replace(appReport, tc.reset, tc.replace, 1)), appNow())
		if (err == nil) != tc.valid {
			t.Errorf("reset %s: %v", tc.replace, err)
		}
	}
}

func TestCodexAppServerDeniedCannotProjectDispatch(t *testing.T) {
	r := strings.Replace(strings.Replace(appReport, "true", "false", 1), `"usedPercent":25`, `"usedPercent":100`, 1)
	s, _, err := decodeCodexLimits([]byte(r), appNow())
	if err != nil {
		t.Fatal(err)
	}
	input := decision.Input{Snapshot: s, Now: appNow(), MaxSnapshotAge: time.Minute, WindowWeeklyCost: .1, ForceFiresale: true}
	if decision.Evaluate(input).Decision == decision.Admit || decision.ProjectTriggerAt(input, time.Hour) != nil {
		t.Error("projected authorization from an exhausted short window")
	}
}

func TestCodexAppServerRPCBackoff(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	for _, tc := range []struct {
		rpc     string
		limited bool
	}{
		{`{"code":-32001,"message":"private"}`, true},
		{`{"code":-32603,"message":"private","data":{"httpStatusCode":429}}`, true},
		{`{"code":-32603,"message":"private","data":{"codexErrorInfo":{"httpConnectionFailed":{"httpStatusCode":429}}}}`, true},
		{`{"code":-32603,"message":"private","data":{"codexErrorInfo":"rateLimitExceeded"}}`, true},
		{`{"code":-32603,"message":"private HTTP 429 unrelated"}`, false},
		{`{"code":-32603,"message":"private","data":{"httpStatusCode":401}}`, false},
	} {
		c := fakeCodex(t, `read -r init; echo '{"id":1,"error":`+tc.rpc+`}'`)
		_, raw, err := c.Fetch(t.Context(), config.Provider{Provider: "codex"})
		var rate interface {
			RateLimited() bool
			RetryAfter() time.Duration
		}
		if err == nil || strings.Contains(err.Error(), "private") || len(raw) > 0 || (errors.As(err, &rate) && rate.RateLimited()) != tc.limited {
			t.Errorf("expected limited=%t, got %v", tc.limited, err)
		}
	}
}

func fakeCodex(t *testing.T, script string) CodexAppServer {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	binary := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nset -eu\n"+script), 0700); err != nil {
		t.Fatal(err)
	}
	return CodexAppServer{Binary: binary, Now: appNow}
}

func TestCodexAppServerProtocol(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	const handshake = `[ "$1" = app-server ]
 read -r frame; echo "$frame"|grep -q '"method":"initialize"'
 echo '{"id":1,"result":{"userAgent":"Codex"}}'
 read -r frame; echo "$frame"|grep -q '"method":"initialized"'
 read -r frame; echo "$frame"|grep -q '"method":"account/read"'
 echo '{"id":2,"result":{"account":{"type":"chatgpt","email":"private"}}}'
 read -r frame; echo "$frame"|grep -q '"method":"account/rateLimits/read"'
 echo '{"method":"account/updated","params":{"reason":"workspaceRoutingReady","authMode":"chatgpt"}}'
 echo '{"method":"account/rateLimits/updated","params":{}}'
 `
	p := config.Provider{Provider: "codex"}
	c := fakeCodex(t, handshake+`echo '{"id":3,"result":`+strings.ReplaceAll(appReport, "\n", "")+`}'`)
	if _, _, err := c.Fetch(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	report, err := c.BankedResets(t.Context(), p)
	if err != nil || report == nil || report.Available != 5 || len(report.Details) != 2 {
		t.Fatalf("resets %+v, %v", report, err)
	}
	for _, dir := range []string{t.TempDir(), t.TempDir()} {
		prof := p
		prof.CodexHome = dir
		prof.CodexAppServer = true
		if _, _, err := c.Fetch(t.Context(), prof); err == nil {
			t.Fatal("accepted unconfirmed profile")
		}
		script := `[ "$CODEX_HOME" = "` + dir + `" ]
` + strings.Replace(handshake, `"userAgent":"Codex"`, `"codexHome":"`+dir+`"`, 1) + `echo '{"id":3,"result":` + strings.ReplaceAll(appReport, "\n", "") + `}'`
		if got, _, err := fakeCodex(t, script).Fetch(t.Context(), prof); err != nil || !got.CodexAppServer {
			t.Fatalf("profile: %v", err)
		}
	}
	p.OpenUsageCard = "codex@other"
	if _, _, err := c.Fetch(t.Context(), p); err == nil {
		t.Error("used default login for another card")
	}
	p.OpenUsageCard = ""
	for _, script := range []string{
		handshake + `echo '{"id":3,"error":{"message":"private"}}'`,
		strings.Replace(handshake, `"userAgent":"Codex"`, `"codexHome":"different"`, 1) + `echo '{"id":3,"result":` + strings.ReplaceAll(appReport, "\n", "") + `}'`,
		strings.Replace(handshake, `"account":`, `"workspaceRouting":{"chatgptAccountId":"different"},"account":`, 1) + `echo '{"id":3,"result":` + strings.ReplaceAll(appReport, "\n", "") + `}'`,
		strings.Replace(handshake, "workspaceRoutingReady", "unknown", 1) + `echo '{"id":3,"result":` + strings.ReplaceAll(appReport, "\n", "") + `}'`,
		strings.Replace(handshake, "chatgpt", "apiKey", 1) + `echo '{"id":3,"result":` + strings.ReplaceAll(appReport, "\n", "") + `}'`,
		`echo private >&2; exit 1`,
	} {
		if _, raw, err := fakeCodex(t, script).Fetch(t.Context(), p); err == nil || strings.Contains(err.Error(), "private") || len(raw) > 0 {
			t.Errorf("failure leaked details or was ignored: %v", err)
		}
	}
	t.Setenv("CODEX_HOME", t.TempDir())
	if _, _, err := c.Fetch(t.Context(), p); err == nil {
		t.Error("used a non-default CODEX_HOME")
	}
	t.Setenv("CODEX_HOME", "")
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, _, err := fakeCodex(t, "sleep 15").Fetch(ctx, p); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("deadline: %v", err)
	}
}
