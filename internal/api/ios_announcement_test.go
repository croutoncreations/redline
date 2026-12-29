package api

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/resetsignal"
	"github.com/croutoncreations/redline/internal/store/storetest"
)

// The iPhone's copy of an announcement drops quoted posts, not the words
// Redline wrote itself.
func TestIOSAnnouncementKeepsRedlineWording(t *testing.T) {
	root := t.TempDir()
	db, err := storetest.Open(filepath.Join(root, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := NewServer(config.Config{
		Providers:     map[string]config.Provider{"personal": {Provider: "codex"}},
		Notifications: config.Notifications{Enabled: true, Events: []string{domain.EventResetAnnounced}},
		APIToken:      "secret",
		ResetSignals:  config.ResetSignals{Enabled: true},
	}, db, time.Now)
	defer s.push.Close()

	call := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1"+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer secret")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	// delivered reads the one alert after the cursor, as the phone does.
	delivered := func(after int64) (int64, domain.NotificationEvent) {
		t.Helper()
		w := call("GET", "/v1/ios/notifications?after_id="+strconv.FormatInt(after, 10), "")
		var rows []domain.NotificationDelivery
		if err := json.Unmarshal(w.Body.Bytes(), &rows); err != nil || len(rows) != 1 {
			t.Fatalf("notifications: %d %s", w.Code, w.Body)
		}
		var event domain.NotificationEvent
		if err := json.Unmarshal(rows[0].Payload, &event); err != nil {
			t.Fatal(err)
		}
		return rows[0].ID, event
	}

	var last int64
	for _, tc := range []struct{ name, body, want string }{
		{"global sample", `{"event":"reset.announced"}`, "No real reset happened."},
		{"account sample", `{"event":"reset.announced","provider":"personal"}`, "Nothing starts unless you tap it."},
	} {
		if w := call("POST", "/v1/ios/notifications/test", tc.body); w.Code != 200 {
			t.Fatalf("%s: %d %s", tc.name, w.Code, w.Body)
		}
		id, event := delivered(last)
		last = id
		if !strings.Contains(event.Message, tc.want) {
			t.Errorf("%s reads like a real reset: %q", tc.name, event.Message)
		}
	}

	now := time.Now().UTC()
	end := now.Add(time.Hour)
	live := s.resetAnnouncementNotification(resetsignal.Announcement{
		Key: "live", Kind: resetsignal.KindPromised, Account: "thsottiaux", WindowEnd: &end,
		Quote: "copied post", QuoteSource: "original_post", Feeds: []string{"resetbeacon"},
	}, now)
	if live.Data["firesale_action"] != "start" {
		t.Fatalf("expected a startable announcement, got %+v", live.Data)
	}
	if err := s.notifier.Notify(t.Context(), live); err != nil {
		t.Fatal(err)
	}
	_, event := delivered(last)
	if strings.Contains(event.Message, "copied post") {
		t.Errorf("post excerpt forwarded: %q", event.Message)
	}
	if !strings.Contains(event.Message, "Start a firesale to run queued work before it lands.") {
		t.Errorf("firesale invitation dropped: %q", event.Message)
	}
}
