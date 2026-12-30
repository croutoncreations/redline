package api

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store/storetest"
)

func TestIOSBoundary(t *testing.T) {
	root := t.TempDir()
	db, err := storetest.Open(filepath.Join(root, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := NewServer(config.Config{AccountsFile: filepath.Join(root, "accounts.yaml"), Providers: map[string]config.Provider{
		"personal": {Provider: "codex", CodexAppServer: true}, "hidden-a": {Provider: "claude"}, "hidden-b": {Provider: "duet"}, "hidden-c": {Provider: "anthropic-api-credits"},
	}}, db, time.Now)
	defer s.push.Close()
	call := func(method, path, body string) string {
		r := httptest.NewRequest(method, "http://localhost/v1/"+path, strings.NewReader(body))
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if method == "GET" && (path == "accounts" || path == "ios/accounts" || strings.HasPrefix(path, "ios/notifications")) {
			if w.Code != 200 {
				t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
			}
		} else if w.Code != 404 && (strings.Contains(path, "followups") || w.Code != 403) {
			t.Errorf("%s should be blocked: %d %s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	if got := call("GET", "accounts", ""); !strings.Contains(got, "hidden-a") {
		t.Fatal("legacy account response changed")
	}
	if got := call("GET", "ios/accounts", ""); strings.Contains(got, "hidden-") || !strings.Contains(got, "personal") {
		t.Errorf("accounts: %s", got)
	}
	call("GET", "ios/accounts/discover/claude", "")
	call("POST", "ios/accounts", `{"id":"test","provider":"claude"}`)
	call("POST", "ios/providers/hidden-a/pause", "")
	call("GET", "ios/providers/hidden-a/candidates", "")
	call("GET", "ios/devices", "")
	// This desktop has no follow-ups API. Keep the same unsupported signal
	// that hides the optional Inbox until scoped handlers are available.
	for _, prefix := range []string{"", "ios/"} {
		for _, path := range []string{"followups", "followups/summary", "settings/followups"} {
			call("GET", prefix+path, "")
		}
		for _, path := range []string{"followups/read", "followups/1/queue"} {
			call("POST", prefix+path, "")
		}
	}
	for _, typ := range []string{domain.EventFiresaleStarted, domain.EventFiresaleEnded} {
		e := domain.NotificationEvent{Type: typ, ProviderAccountID: "personal", Data: map[string]string{
			"trigger": "reset_announcement", "announcement_key": "key", "account": "public-handle",
		}}
		if !s.iosNotificationAllowed(t.Context(), e) {
			t.Errorf("%s rejected public source", typ)
		}
		e.ProviderAccountID = "hidden-a"
		if s.iosNotificationAllowed(t.Context(), e) {
			t.Errorf("%s accepted hidden account", typ)
		}
		e.ProviderAccountID = "personal"
		e.Data["trigger"] = "manual"
		if s.iosNotificationAllowed(t.Context(), e) {
			t.Errorf("%s skipped manual account validation", typ)
		}
	}
	call("GET", "ios/x/../dashboard", "")
	call("GET", "ios/x/%2e%2e/dashboard", "")
	call("GET", "ios/providers/hidden-a%2Fcandidates", "")
	for _, id := range []string{"hidden-a", "hidden-c", "personal"} {
		e := domain.NotificationEvent{Type: domain.EventResetExpiring, ProviderAccountID: id, Message: id, Data: map[string]string{"collector": "codex-app-server"}}
		b, _ := json.Marshal(e)
		if _, err := db.CreateNotificationDelivery(t.Context(), e.Type, b, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if got := call("GET", "ios/notifications?after_id=0&limit=1", ""); strings.Contains(got, "hidden-") || !strings.Contains(got, "personal") {
		t.Errorf("notifications: %s", got)
	}
}

func TestIOSAnnouncementUsesFactsAndRetainsActions(t *testing.T) {
	e := domain.NotificationEvent{Type: domain.EventResetAnnounced, Message: "copied text", Data: map[string]string{
		"quote": "copied text", "quote_source": "original_post", "key": "codex-reset-id", "kind": "PROMISED", "window_end": "2026-12-29T11:00:00Z", "feeds": "codex-reset", "attribution": "Data: codex-reset.com",
	}}
	got := iosAnnouncement(e)
	if strings.Contains(got.Message, "copied text") || got.Data["quote"] != "" || !strings.Contains(got.Message, "11:00 UTC") || !strings.Contains(got.Message, "https://codex-reset.com/") || got.Data["key"] != "codex-reset-id" {
		t.Fatalf("unexpected scoped alert %+v", got)
	}
}

func TestIOSGlobalSchedulerRequiresVisibleAccounts(t *testing.T) {
	s, _, _ := liveServer(t)
	s.config.DemoScenario = "multi-account"
	for _, mixed := range []bool{true, false} {
		if !mixed {
			delete(s.config.Providers, "main")
		}
		w := send(t, s, "GET", "/v1/ios/dashboard?fields=scheduler", "")
		if w.Code != 200 || strings.Contains(w.Body.String(), `"scheduler"`) == mixed {
			t.Fatalf("mixed=%v: %s", mixed, w.Body)
		}
		w = send(t, s, "POST", "/v1/ios/scheduler/enable", "")
		if mixed && w.Code != 403 || !mixed && w.Code != 204 {
			t.Fatalf("mixed=%v: status %d %s", mixed, w.Code, w.Body)
		}
	}
}

func TestIOSAccountMutationsPreserveMixedDesktop(t *testing.T) {
	s, _, _ := liveServer(t)
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"PATCH", "/main", `{"label":"hidden"}`, 404},
		{"DELETE", "/main", "", 404},
		{"POST", "", `{"id":"ios-managed-fixture","provider":"codex","label":"iOS fixture","openusage_card":"codex@e5f6a7b8","usage_source":"openusage"}`, 201},
		{"PATCH", "/ios-managed-fixture", `{"label":"renamed"}`, 200},
		{"PATCH", "/ios-managed-fixture", `{"disabled":true}`, 200},
		{"PATCH", "/ios-managed-fixture", `{"disabled":false}`, 200},
		{"DELETE", "/ios-managed-fixture", "", 200},
	} {
		w := send(t, s, tc.method, "/v1/ios/accounts"+tc.path, tc.body)
		if w.Code != tc.status || strings.Contains(w.Body.String(), `"main"`) || strings.Contains(w.Body.String(), "claude") {
			t.Fatalf("scoped %s %s: %d %s", tc.method, tc.path, w.Code, w.Body)
		}
	}
	if s.cfg().Providers["main"].Provider != "claude" || len(s.cfg().Providers) != 2 {
		t.Fatal("hidden account changed")
	}
}

func TestAndroidScopeNotificationProvenance(t *testing.T) {
	s, db, _ := liveServer(t)
	p := s.config.Providers["other"]
	p.CodexAppServer = true
	s.config.Providers["other"] = p
	for _, e := range []domain.NotificationEvent{
		{Type: domain.EventResetExpiring, ProviderAccountID: "other", Message: "old collector"},
		{Type: domain.EventResetExpiring, ProviderAccountID: "main", Message: "private credit"},
		{Type: domain.EventResetExpiring, ProviderAccountID: "other", Message: "supported credit", Data: map[string]string{"collector": "codex-app-server"}},
		{Type: domain.EventResetAnnounced, Message: "public announcement"},
	} {
		b, _ := json.Marshal(e)
		if _, err := db.CreateNotificationDelivery(t.Context(), e.Type, b, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	w := send(t, s, "GET", "/v1/android/notifications?after_id=0&limit=2", "")
	b := w.Body.String()
	if w.Code != 200 || strings.Contains(b, "private credit") || strings.Contains(b, "old collector") || !strings.Contains(b, "supported credit") || !strings.Contains(b, "public announcement") {
		t.Fatalf("wrong mobile deliveries: %s", b)
	}
}

func TestAndroidAccountFilteringAndRefresh(t *testing.T) {
	s, _, _ := liveServer(t)
	s.config.Providers["private-card"] = config.Provider{Provider: "openai-api-credits"}
	s.config.Providers["claude-test"] = config.Provider{Provider: "claude"}
	s.config.Providers["legacy"] = config.Provider{Provider: "codex", UsageSource: "native"}
	for id, status := range map[string]int{"private-card": 404, "missing": 404, "legacy": 204, "claude-test": 204} {
		w := send(t, s, "POST", "/v1/android/providers/"+id+"/refresh", "")
		if w.Code != status {
			t.Errorf("%s: got %d, want %d", id, w.Code, status)
		}
	}
	w := send(t, s, "GET", "/v1/android/accounts", "")
	if w.Code != 200 || strings.Contains(w.Body.String(), "private-card") || !strings.Contains(w.Body.String(), "claude-test") {
		t.Fatalf("unexpected accounts: %d %s", w.Code, w.Body.String())
	}
	if s.mobileEventAllowed(domain.NotificationEvent{Type: domain.EventRunFailed, ProviderAccountID: "private-card"}) || s.mobileEventAllowed(domain.NotificationEvent{Type: "unknown"}) {
		t.Fatal("unexpected mobile delivery")
	}
}
