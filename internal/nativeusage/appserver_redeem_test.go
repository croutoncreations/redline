package nativeusage

import (
	"errors"
	"strings"
	"testing"

	"github.com/croutoncreations/redline/internal/config"
)

func TestAppServerRedeem(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	p := config.Provider{Provider: "codex", CodexAppServer: true}
	const hello = `read -r init; echo '{"id":1,"result":{"userAgent":"codex"}}'
read -r initialized
read -r account; echo '{"id":2,"result":{"account":{"type":"chatgpt"}}}'
read -r limits; echo "$limits" |grep -q 'account/rateLimits/read'
echo '{"id":3,"result":{"accountId":"demo"}}'
`
	r := NewRedeemer(nil)
	r.appServer = fakeCodex(t, hello)
	if _, err := r.Prepare(t.Context(), p, "specific-credit", false); err == nil {
		t.Fatal("prepared a new request without verifying the selected credit")
	}
	// Only initial preparation needs the credit to still be listed. Replays
	// must work after a successful consumption whose response was lost.
	r.appServer = fakeCodex(t, strings.Replace(hello, `"accountId":"demo"`, `"accountId":"demo","rateLimitResetCredits":{"availableCount":1,"credits":[{"id":"specific-credit","status":"available","resetType":"codexRateLimits"}]}`, 1))
	req, err := r.Prepare(t.Context(), p, "specific-credit", false)
	if err != nil || req.RequestID != appServerPrefix+codexRequestKey("demo", "specific-credit") {
		t.Fatalf("prepare: %+v %v", req, err)
	}
	for answer, want := range map[string]string{"reset": "redeemed", "alreadyRedeemed": "redeemed", "nothingToReset": "nothing_to_reset", "noCredit": "gone", "private": ""} {
		r.appServer = fakeCodex(t, hello+`read -r consume
echo "$consume"|grep -q 'account/rateLimitResetCredit/consume'
echo "$consume"|grep -q '"creditId":"specific-credit"'
echo "$consume"|grep -q '"idempotencyKey":"`+strings.TrimPrefix(req.RequestID, appServerPrefix)+`"'
echo '{"id":4,"result":{"outcome":"`+answer+`"}}'
`)
		got, err := r.Redeem(t.Context(), p, req)
		if want == "" {
			if !errors.Is(err, ErrIndeterminate) || strings.Contains(err.Error(), answer) {
				t.Fatal(err)
			}
		} else if err != nil || got.Outcome != want {
			t.Fatalf("%s: %+v %v", answer, got, err)
		}
	}
	req.RequestID = RedemptionRetryKey(req.RequestID, 3)
	if !matchesCodexRequest("demo", req) || matchesCodexRequest("other", req) {
		t.Fatal("retry not pinned to original account")
	}
	r.appServer = fakeCodex(t, strings.Replace(hello, "demo", "other", 1)+`read -r consume; echo '{"id":4,"result":{"outcome":"reset"}}'`)
	if _, err := r.Redeem(t.Context(), p, req); err == nil || errors.Is(err, ErrIndeterminate) {
		t.Fatalf("expected account mismatch before consume: %v", err)
	}
	r.appServer = fakeCodex(t, hello+`read -r consume; echo '{"id":4,"result":{"outcome":"reset"}}'`)
	req.DryRun = true
	got, err := r.Redeem(t.Context(), p, req)
	if err != nil || got.Outcome != "dry_run_ok" || got.ResetID == "specific-credit" {
		t.Fatalf("unsafe dry run: %+v %v", got, err)
	}
}

func TestAppServerOptInIgnoresLegacyCredentials(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	t.Setenv("PATH", t.TempDir())
	c := Client{}
	p := config.Provider{Provider: "codex", CodexAppServer: true}
	_, _, err := c.Fetch(t.Context(), p)
	if err == nil || strings.Contains(err.Error(), "native credentials") {
		t.Errorf("unexpected fallback: %v", err)
	}
	_, err = c.BankedResets(t.Context(), p)
	if err == nil || strings.Contains(err.Error(), "native credentials") {
		t.Errorf("unexpected fallback: %v", err)
	}
}

func TestPendingCodexKeyCannotCrossTransports(t *testing.T) {
	for _, useCLI := range []bool{true, false} {
		p := config.Provider{Provider: "codex", CodexAppServer: useCLI}
		r := NewRedeemer(nil)
		r.appServer.Binary = "no-such-test-cli"
		k := codexRequestKey("demo", "credit")
		if !useCLI {
			k = "appserver-" + k
		}
		for _, key := range []string{k, RedemptionRetryKey(k, 1)} {
			if _, err := r.Redeem(t.Context(), p, RedeemRequest{RequestID: key, ResetID: "credit"}); err == nil || !strings.Contains(err.Error(), "original Codex collector") {
				t.Fatalf("cross-transport retry did not stop before authentication: %v", err)
			}
		}
	}
}
