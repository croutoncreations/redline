package api_test

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/api"
	"github.com/croutoncreations/redline/internal/demo"
	"github.com/croutoncreations/redline/internal/store/storetest"
)

func TestDashboardLaunch(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cfg := testConfig("http://unused")
	cfg.APIToken = "synthetic-dashboard-launch-test-credential"
	now := apiNow
	server := api.NewServer(cfg, db, func() time.Time { return now })
	const origin = "http://127.0.0.1:7436"
	const launch = "/v1/dashboard/launch"
	const redeem = launch + "/redeem"
	request := func(path, bearer, code, source, ip string, cookie *http.Cookie, status int) *httptest.ResponseRecorder {
		t.Helper()
		method := "POST"
		if path == "/launch" || path == "/launch.js" || path == "/v1/notifications/mac" {
			method = "GET"
		}
		req := httptest.NewRequest(method, origin+path, nil)
		req.RemoteAddr = "127.0.0.1:54321"
		if ip != "" {
			req.RemoteAddr = ip
		}
		if source != "" {
			req.Header.Set("Origin", source)
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if code != "" {
			req.Header.Set("X-Redline-Launch", code)
		}
		w := httptest.NewRecorder()
		server.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s: status %d, want %d", path, w.Code, status)
		}
		if status < 300 && w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("cacheable response")
		}
		if strings.Contains(w.Body.String(), cfg.APIToken) {
			t.Fatal("owner credential in response")
		}
		return w
	}
	issue := func() string {
		t.Helper()
		w := request(launch, cfg.APIToken, "", "", "", nil, 201)
		var data struct{ Code string }
		if json.Unmarshal(w.Body.Bytes(), &data) != nil || len(data.Code) != 43 {
			t.Fatal("missing code")
		}
		return data.Code
	}
	request("/launch", "", "", "", "", nil, 200)
	request("/launch.js", "", "", "", "", nil, 200)
	request(launch, "", "", "", "", nil, 401)
	request(launch, cfg.APIToken, "", "", "192.0.2.1:1030", nil, 403)
	code := issue()
	request(redeem, "", code, "https://example.com", "", nil, 403)
	request(redeem, "", code, "", "", nil, 401)
	request(redeem, "", code, origin, "192.0.2.1:1030", nil, 403)
	request(redeem, "", cfg.APIToken, origin, "", nil, 401)
	cookies := request(redeem, "", code, origin, "", nil, 204).Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].Value == cfg.APIToken {
		t.Fatal("expected browser cookie")
	}
	request(redeem, "", code, origin, "", cookies[0], 401)
	request(launch, "", "", "", "", cookies[0], 403)
	again := request(redeem, "", issue(), origin, "", cookies[0], 204).Result().Cookies()
	if len(again) != 1 || again[0].Value != cookies[0].Value {
		t.Fatal("session not reused")
	}
	sessions, err := db.DeviceSessions(t.Context())
	if err != nil || len(sessions) != 1 {
		t.Fatal("expected one browser session")
	}
	if local, err := db.IsLocalDashboardSession(t.Context(), sessions[0].ID); err != nil || local {
		t.Fatalf("launcher session gained local settings access: local=%v err=%v", local, err)
	}
	request("/v1/notifications/mac", "", "", origin, "", again[0], http.StatusForbidden)
	checkSettings := func(cookie *http.Cookie, wantEditable bool) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, origin+"/v1/providers/claude-main/banked-resets/settings", nil)
		req.RemoteAddr = "127.0.0.1:54321"
		req.AddCookie(cookie)
		w := httptest.NewRecorder()
		server.ServeHTTP(w, req)
		var settings struct{ Editable *bool }
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &settings) != nil || settings.Editable == nil || *settings.Editable != wantEditable {
			t.Fatalf("expected reset settings editable=%t, status=%d", wantEditable, w.Code)
		}
	}
	checkSettings(again[0], false)
	// Opening a link in a browser signed in from the Mac app keeps its
	// existing settings privileges. It must not replace the local cookie.
	signedIn := httptest.NewRecorder()
	server.ServeHTTP(signedIn, httptest.NewRequest(http.MethodGet, origin+"/?access_token="+cfg.APIToken, nil))
	localCookies := signedIn.Result().Cookies()
	if len(localCookies) != 1 {
		t.Fatal("expected local sign-in cookie")
	}
	reused := request(redeem, "", issue(), origin, "", localCookies[0], 204).Result().Cookies()
	if len(reused) != 1 || reused[0].Value != localCookies[0].Value {
		t.Fatal("local session not reused")
	}
	checkSettings(reused[0], true)
	// A revoked device is no longer authorized. A fresh owner-issued code
	// can establish a different session without restoring the revoked one.
	if err := db.RevokeDeviceSession(t.Context(), sessions[0].ID, now); err != nil {
		t.Fatal(err)
	}
	replacement := request(redeem, "", issue(), origin, "", cookies[0], 204).Result().Cookies()
	if len(replacement) != 1 || replacement[0].Value == cookies[0].Value {
		t.Fatal("revoked cookie not replaced")
	}
	request(launch, "", "", "", "", cookies[0], 401)
	legacy := &http.Cookie{Name: cookies[0].Name, Value: cfg.APIToken}
	migrated := request(redeem, "", issue(), origin, "", legacy, 204).Result().Cookies()
	if len(migrated) != 1 || migrated[0].Value == cfg.APIToken {
		t.Fatal("legacy cookie retained owner token")
	}
	expired := issue()
	now = now.Add(30 * time.Second)
	request(redeem, "", expired, origin, "", nil, 401)
	for i := 0; i < 64; i++ {
		issue()
	}
	request(launch, cfg.APIToken, "", "", "", nil, 429)
	now = now.Add(time.Minute)
	issue()
}

// Test real records, not just the presence of JSON keys in empty fixtures.
func TestUnfilteredDashboardAndStreamRetainJobsAndRuns(t *testing.T) {
	t.Parallel()
	env, err := demo.CreateForProvider(t.Context(), "overview", "claude-main", t.TempDir(), apiNow)
	if err != nil {
		t.Fatal(err)
	}
	defer env.Close()
	server := httptest.NewServer(api.NewDemoServer(env.Config, env.Database, func() time.Time { return apiNow }, env.Snapshots, nil, nil))
	defer server.Close()
	for _, path := range []string{"/v1/dashboard", "/v1/dashboard/events"} {
		resp, err := server.Client().Get(server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		reader := bufio.NewReader(resp.Body)
		if strings.HasSuffix(path, "events") {
			event, err := reader.ReadString('\n')
			if err != nil || event != "event: dashboard\n" {
				resp.Body.Close()
				t.Fatalf("bad event header: %v", err)
			}
		}
		line, err := reader.ReadString('\n')
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		var snapshot struct{ Tasks, Runs []json.RawMessage }
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &snapshot); err != nil {
			t.Fatal(err)
		}
		if len(snapshot.Tasks) == 0 || len(snapshot.Runs) == 0 {
			t.Fatalf("%s lost job or run records", path)
		}
	}
}
