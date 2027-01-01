package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/efficiency"
	"github.com/croutoncreations/redline/internal/nativeusage"
)

func TestIOSDashboardStatusLineNeverFallsBackToNative(t *testing.T) {
	s, db, _ := liveServer(t)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	file := filepath.Join(t.TempDir(), "status.json")
	other := s.config.Providers["other"]
	other.CodexAppServer = true
	s.config.Providers["other"] = other
	p := s.config.Providers["main"]
	p.ClaudeStatusLineFile = file
	s.config.Providers["main"] = p
	s.config.Providers["grants"] = config.Provider{Provider: config.ProviderAnthropicAPICredits, Label: "hidden grants"}
	s.config.Providers["duet"] = config.Provider{Provider: "duet", Label: "hidden duet"}
	source := nativeusage.ClaudeStatusLine{Now: s.now}
	input := fmt.Sprintf(`{"rate_limits":{"five_hour":{"used_percentage":22,"resets_at":%d},"seven_day":{"used_percentage":43,"resets_at":%d}}}`, s.now().Add(time.Hour).Unix(), s.now().Add(24*time.Hour).Unix())
	if _, err := source.Record(strings.NewReader(input), file); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveSnapshot(t.Context(), decision.UsageSnapshot{
		Account: "other", Provider: "codex", Source: "native", CodexAppServer: true, ObservedAt: s.now(),
		Weekly:             decision.UsageWindow{Remaining: .3, ResetsAt: s.now().Add(time.Hour)},
		BankedResetDetails: []decision.BankedReset{{ID: "codex-bank", ResetsLeft: 1, Clears: []string{"weekly"}}},
	}, nil); err != nil {
		t.Fatal(err)
	}
	fetch := func() dashboardResponse {
		w := send(t, s, "GET", "/v1/ios/dashboard", "")
		body := w.Body.String()
		if w.Code != 200 || strings.Contains(body, "hidden") || strings.Contains(body, `"id":"reset"`) || !strings.Contains(body, "codex-bank") {
			t.Fatalf("unexpected iOS dashboard: %d %s", w.Code, w.Body)
		}
		var response dashboardResponse
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		return response
	}
	view := fetch()
	if len(view.Providers) != 2 || view.ConfigPath != "" || len(view.Scheduler.Providers) != 0 || len(view.UsageMonitor.Providers) != 0 {
		t.Fatalf("unexpected fields: %+v", view)
	}
	var card dashboardProvider
	for _, item := range view.Providers {
		if item.ID == "main" {
			card = item
		}
	}
	if card.Snapshot == nil || card.Snapshot.Source != "claude-statusline" || card.Snapshot.Short == nil || card.Snapshot.Short.Remaining != .78 ||
		!card.SnapshotStale || card.Snapshot.SourceStale || card.BankedResetSettings != nil ||
		card.Scheduling != nil || card.Primer != nil || card.LatestDecision != nil || card.UsageSource.Active != "claude-statusline" {
		t.Fatalf("unexpected Claude card: %+v", card)
	}
	// The next request must not fall back to the persisted native snapshot.
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if got := fetch().Providers; len(got) != 1 || got[0].ID != "other" {
		t.Fatalf("fallback: %+v", got)
	}
	delete(s.config.Providers, "grants")
	delete(s.config.Providers, "duet")
	ordinary, err := s.dashboardData(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range ordinary.Providers {
		if item.ID == "main" && item.Snapshot != nil && len(item.Snapshot.BankedResetDetails) == 1 {
			return
		}
	}
	t.Fatal("desktop lost native Claude resets")
}

type iosFrameRecorder struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
}

func (w iosFrameRecorder) Flush() { w.cancel() }

func TestIOSDashboardStreamDoesNotIncludeNativeClaude(t *testing.T) {
	s, _, _ := liveServer(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, "GET", "http://127.0.0.1/v1/ios/dashboard/events?fields=providers,scheduler,usage_monitor,attempts", nil)
	w := iosFrameRecorder{httptest.NewRecorder(), cancel}
	s.ServeHTTP(w, req)
	body := w.Body.String()
	if !strings.Contains(body, `"id":"other"`) || strings.Contains(body, "claude") || strings.Contains(body, `"main"`) {
		t.Fatalf("stream: %s", body)
	}
}

func TestIOSEfficiencyExcludesRestrictedHistoryFromTotals(t *testing.T) {
	s, db, _ := liveServer(t)
	for account, provider := range map[string]string{"main": "claude", "other": "codex"} {
		reset := s.now().Add(-24 * time.Hour)
		for _, reading := range []struct {
			offset, period time.Duration
			amount         float64
		}{{-5 * 24 * time.Hour, 0, .9}, {-10 * time.Minute, 0, .4}, {5 * time.Minute, 7 * 24 * time.Hour, 1}} {
			if err := db.SaveSnapshot(t.Context(), decision.UsageSnapshot{Account: account, Provider: provider, Source: "native", CodexAppServer: provider == "codex", ObservedAt: reset.Add(reading.offset), Weekly: decision.UsageWindow{Remaining: reading.amount, ResetsAt: reset.Add(reading.period)}}, nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	request := func(path string) *httptest.ResponseRecorder {
		return send(t, s, "GET", "/v1/ios/metrics/efficiency"+path, "")
	}
	w := request("")
	var report efficiency.Report
	if err := json.Unmarshal(w.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Groups) != 1 || len(report.Groups[0].Accounts) != 1 || report.Groups[0].Accounts[0].ProviderAccountID != "other" || report.Groups[0].Totals.Windows != 1 {
		t.Fatalf("report: %s", w.Body)
	}
	if w := request("?provider=main"); w.Code != http.StatusNotFound {
		t.Fatalf("status %d, body %s", w.Code, w.Body)
	}
}

func TestIOSManualFiresalesRejectRestrictedStartStopAndHideActive(t *testing.T) {
	s, db, _ := liveServer(t)
	request := func(method, account, body string) *httptest.ResponseRecorder {
		path := "/v1/ios/firesales"
		if account != "" {
			path += "/" + account
		}
		return send(t, s, method, path, body)
	}
	if w := request("POST", "", `{"account":"main","until":"15m"}`); w.Code != 404 {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	if _, _, err := db.StartManualFiresale(t.Context(), "main", s.now(), s.now().Add(time.Hour), "owner", nil); err != nil {
		t.Fatal(err)
	}
	if w := request("GET", "", ""); w.Code != 200 || strings.Contains(w.Body.String(), "main") || !strings.Contains(w.Body.String(), "other") {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	if w := request("DELETE", "main", ""); w.Code != 404 {
		t.Fatalf("stop: %d %s", w.Code, w.Body)
	}
	if _, err := db.ActiveManualFiresaleFor(t.Context(), "main"); err != nil {
		t.Fatal(err)
	}
	if w := request("POST", "", `{"account":"other","until":"15m"}`); w.Code != 201 {
		t.Fatalf("start allowed: %d %s", w.Code, w.Body)
	}
	if w := request("DELETE", "other", ""); w.Code != 204 {
		t.Fatalf("stop allowed: %d %s", w.Code, w.Body)
	}
}

func TestAndroidScopeFiltersCollectorsAcrossAccounts(t *testing.T) {
	s, db, _ := liveServer(t)
	for _, id := range []string{"work", "private"} {
		s.config.Providers[id] = config.Provider{Provider: "codex", CodexAppServer: true}
		snap := decision.UsageSnapshot{Account: id, Provider: "codex", Source: "native", CodexAppServer: id == "work", ObservedAt: s.now(), Weekly: decision.UsageWindow{Remaining: .4, ResetsAt: s.now().Add(time.Hour)}, BankedResetDetails: []decision.BankedReset{{ID: id + "-bank", ResetsLeft: 1, Clears: []string{"weekly"}}}}
		if err := db.SaveSnapshot(t.Context(), snap, nil); err != nil {
			t.Fatal(err)
		}
	}
	s.config.Providers["console"] = config.Provider{Provider: config.ProviderAPICredits, Label: "hidden-console"}
	// A desktop-only sale must neither appear on Android nor accept changes there.
	if _, _, err := db.StartManualFiresale(t.Context(), "console", s.now(), s.now().Add(time.Hour), "owner", nil); err != nil {
		t.Fatal(err)
	}
	if w := send(t, s, "GET", "/v1/android/firesales", ""); w.Code != 200 || strings.Contains(w.Body.String(), "console") || !strings.Contains(w.Body.String(), `"account":"work"`) {
		t.Fatalf("firesales: %d %s", w.Code, w.Body.String())
	}
	if w := send(t, s, "POST", "/v1/android/firesales", `{"account":"console","until":"15m"}`); w.Code != 404 {
		t.Fatalf("start hidden: %d", w.Code)
	}
	if w := send(t, s, "DELETE", "/v1/android/firesales/console", ""); w.Code != 404 {
		t.Fatalf("stop hidden: %d", w.Code)
	}
	if w := send(t, s, "GET", "/v1/firesales", ""); !strings.Contains(w.Body.String(), "hidden-console") {
		t.Fatal("desktop sale lost")
	}
	for _, scope := range []string{"android", "ios"} {
		w := send(t, s, "GET", "/v1/"+scope+"/dashboard?fields=providers,scheduler", "")
		b := w.Body.String()
		if w.Code != 200 || strings.Contains(b, "private-bank") || strings.Contains(b, "hidden-console") || strings.Contains(b, `"id":"reset"`) || !strings.Contains(b, "work-bank") || !strings.Contains(b, `"id":"private"`) {
			t.Fatalf("bad %s scope: %s", scope, b)
		}
		if scope == "android" && (!strings.Contains(b, `"id":"main"`) || !strings.Contains(b, `"scheduler"`)) {
			t.Fatal("lost Android account or scheduler")
		}
	}
	if w := send(t, s, "GET", "/v1/dashboard?fields=providers", ""); !strings.Contains(w.Body.String(), "private-bank") {
		t.Fatal("desktop data lost")
	}
}

func TestAndroidScopeClaudeProfileGuidance(t *testing.T) {
	s, _, _ := liveServer(t)
	s.config.Providers["secondary"] = config.Provider{Provider: "claude", ClaudeConfigDir: "/private/example-profile"}
	for _, path := range []string{"/v1/accounts", "/v1/android/accounts"} {
		w := send(t, s, "GET", path, "")
		if w.Code != 200 || !strings.Contains(w.Body.String(), "secondary") || strings.Contains(w.Body.String(), "example-profile") != (path == "/v1/accounts") {
			t.Fatalf("incorrect profile visibility for %s (status %d)", path, w.Code)
		}
	}
}

// Android gets no profile path, but still has to learn that the account is not
// the computer's default Claude login.
func TestAndroidScopeSaysWhichAccountsAreClaudeProfiles(t *testing.T) {
	s, _, _ := liveServer(t)
	s.config.Providers["default-login"] = config.Provider{Provider: "claude"}
	s.config.Providers["secondary"] = config.Provider{Provider: "claude", ClaudeConfigDir: "/private/example-profile"}
	w := send(t, s, "GET", "/v1/android/accounts", "")
	if w.Code != 200 || strings.Contains(w.Body.String(), "example-profile") {
		t.Fatalf("accounts: %d %s", w.Code, w.Body.String())
	}
	var response struct {
		Accounts []struct {
			ID            string `json:"id"`
			ClaudeProfile bool   `json:"claude_profile"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, a := range response.Accounts {
		got[a.ID] = a.ClaudeProfile
	}
	if !got["secondary"] || got["default-login"] {
		t.Fatalf("claude_profile = %v", got)
	}
}
