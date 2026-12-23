package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/nativeusage"
	"github.com/croutoncreations/redline/internal/store"
)

const resetSettingsURL = "/v1/providers/main/banked-resets/settings"

type resetSettingsBody struct {
	OnExpiry     string   `json:"on_expiry"`
	RedeemLead   string   `json:"redeem_lead"`
	RemindBefore []string `json:"remind_before"`
	Source       string   `json:"source"`
	Configured   struct {
		OnExpiry string `json:"on_expiry"`
		Source   string `json:"source"`
	} `json:"configured"`
	AutomaticAvailable bool   `json:"automatic_available"`
	Reason             string `json:"automatic_unavailable_reason"`
	Editable           bool   `json:"editable"`
}

func ownerResetSettings(t *testing.T, s *Server, method, body string) (int, resetSettingsBody, string) {
	t.Helper()
	r := httptest.NewRequest(method, "http://localhost"+resetSettingsURL, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	var parsed resetSettingsBody
	raw := w.Body.String()
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return w.Code, parsed, raw
}

func TestBankedResetSettingsPrecedence(t *testing.T) {
	s, db, _ := redemptionServer(t, "claude")
	s.config.UsageMonitor.Enabled = true
	if code, got, raw := ownerResetSettings(t, s, "GET", ""); code != 200 || got.Source != "default" || got.OnExpiry != "notify" ||
		got.RedeemLead != "1h" || !slices.Equal(got.RemindBefore, []string{"24h"}) || !got.Editable || !got.AutomaticAvailable {
		t.Fatalf("defaults: %d %s", code, raw)
	}
	p := s.config.Providers["main"]
	p.BankedResets = config.BankedResets{OnExpiry: "redeem", RedeemLead: "2h"}
	s.config.Providers["main"] = p
	if _, got, raw := ownerResetSettings(t, s, "GET", ""); got.Source != "config" || got.OnExpiry != "redeem" || got.RedeemLead != "2h" {
		t.Fatalf("config: %s", raw)
	}
	code, got, raw := ownerResetSettings(t, s, "PUT", `{"on_expiry":"off","redeem_lead":"90m","remind_before":["2d"]}`)
	if code != 200 || got.Source != "override" || got.OnExpiry != "off" || got.RedeemLead != "1h30m" ||
		!slices.Equal(got.RemindBefore, []string{"48h"}) || got.Configured.OnExpiry != "redeem" || got.Configured.Source != "config" {
		t.Fatalf("override: %d %s", code, raw)
	}
	// A new server on the same database is a restart.
	restarted := NewServerWithDependencies(s.config, db, s.now, nil, nil)
	if _, got, raw := ownerResetSettings(t, restarted, "GET", ""); got.Source != "override" || got.OnExpiry != "off" {
		t.Fatalf("after restart: %s", raw)
	}
	if code, got, raw := ownerResetSettings(t, restarted, "DELETE", ""); code != 200 || got.Source != "config" || got.OnExpiry != "redeem" {
		t.Fatalf("cleared: %d %s", code, raw)
	}
}

func TestBankedResetSettingsValidation(t *testing.T) {
	s, db, _ := redemptionServer(t, "claude")
	s.config.UsageMonitor.Enabled = true
	for _, body := range []string{
		`{}`, `{"on_expiry":"redeem","redeem_lead":"1h"}`, `{"on_expiry":"redeem","redeem_lead":"1h","remind_before":null}`,
		`{"on_expiry":"always","redeem_lead":"1h","remind_before":[]}`, `{"on_expiry":"notify","redeem_lead":"0s","remind_before":[]}`,
		`{"on_expiry":"notify","redeem_lead":"soon","remind_before":[]}`, `{"on_expiry":"notify","redeem_lead":"1h","remind_before":["-1h"]}`,
		`{"on_expiry":"notify","redeem_lead":"1h","remind_before":[],"extra":1}`,
	} {
		if code, _, raw := ownerResetSettings(t, s, "PUT", body); code != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", body, code, raw)
		}
	}
	const redeem = `{"on_expiry":"redeem","redeem_lead":"1h","remind_before":[]}`
	for want, change := range map[string]func(*config.Provider){
		"usage monitor": func(*config.Provider) { s.config.UsageMonitor.Enabled = false },
		"OpenUsage":     func(p *config.Provider) { p.UsageSource = "openusage" },
		"default login": func(*config.Provider) {
			s.config.Providers["other"] = config.Provider{Provider: "claude", UsageSource: "native"}
		},
	} {
		original := s.config.Providers["main"]
		p := original
		change(&p)
		s.config.Providers["main"] = p
		if _, got, raw := ownerResetSettings(t, s, "GET", ""); got.AutomaticAvailable || !strings.Contains(got.Reason, want) {
			t.Fatalf("%s: %s", want, raw)
		}
		if code, _, raw := ownerResetSettings(t, s, "PUT", redeem); code != http.StatusConflict || !strings.Contains(raw, want) {
			t.Fatalf("%s: %d %s", want, code, raw)
		}
		s.config.UsageMonitor.Enabled = true
		delete(s.config.Providers, "other")
		s.config.Providers["main"] = original
	}
	if _, err := db.BankedResetSettings(t.Context(), "main"); err == nil {
		t.Fatal("a refused change was saved")
	}
	p := s.config.Providers["main"]
	p.Provider = "cursor"
	s.config.Providers["main"] = p
	if code, _, raw := ownerResetSettings(t, s, "GET", ""); code != http.StatusBadRequest {
		t.Fatalf("unsupported provider: %d %s", code, raw)
	}
}

func TestBankedResetSettingsPermissions(t *testing.T) {
	s, _, _ := redemptionServer(t, "claude")
	s.config.UsageMonitor.Enabled = true
	s.config.API.TrustedHosts = []string{"redline.example"}
	request := func(method, url, token string, cookie bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, url, strings.NewReader(`{"on_expiry":"redeem","redeem_lead":"1h","remind_before":[]}`))
		if cookie {
			r.AddCookie(&http.Cookie{Name: apiSessionCookie, Value: token})
		} else if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	const local, remote = "http://localhost" + resetSettingsURL, "http://redline.example" + resetSettingsURL
	opened := request("GET", "http://localhost/?access_token=secret", "", false)
	if len(opened.Result().Cookies()) != 1 {
		t.Fatalf("dashboard open: %d %s", opened.Code, opened.Body)
	}
	dashboard := opened.Result().Cookies()[0].Value
	post := func(path, body, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "http://localhost"+path, strings.NewReader(body))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	var minted struct {
		PairingToken string `json:"pairing_token"`
		Token        string `json:"token"`
	}
	if err := json.Unmarshal(post("/v1/pairing", "", "secret").Body.Bytes(), &minted); err != nil {
		t.Fatal(err)
	}
	redeemed := post("/v1/pairing/redeem", `{"pairing_token":"`+minted.PairingToken+`"}`, "")
	if len(redeemed.Result().Cookies()) != 1 {
		t.Fatalf("pairing: %d %s", redeemed.Code, redeemed.Body)
	}
	paired := redeemed.Result().Cookies()[0].Value
	if err := json.Unmarshal(post("/v1/devices/session", `{"name":"Phone"}`, "secret").Body.Bytes(), &minted); err != nil || minted.Token == "" {
		t.Fatalf("exchange: %v", err)
	}
	for _, tc := range []struct {
		name, url, token   string
		cookie, allow, may bool
	}{
		{"local dashboard", local, dashboard, true, false, true},
		{"local dashboard session used remotely", remote, dashboard, true, false, false},
		{"paired cookie", local, paired, true, false, false},
		{"paired bearer", remote, paired, false, false, false},
		{"exchanged phone", local, minted.Token, false, false, false},
		{"legacy cookie", local, "secret", true, false, false},
		{"paired with permission", remote, paired, false, true, true},
		{"owner", local, "secret", false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s.config.API.PairedDevices.AllowResetRedemption = tc.allow
			want := http.StatusForbidden
			if tc.may {
				want = http.StatusOK
			}
			for _, method := range []string{"PUT", "DELETE"} {
				if w := request(method, tc.url, tc.token, tc.cookie); w.Code != want {
					t.Fatalf("%s: %d %s", method, w.Code, w.Body)
				}
			}
			var got resetSettingsBody
			w := request("GET", tc.url, tc.token, tc.cookie)
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 || got.Editable != tc.may {
				t.Fatalf("GET: %d %s", w.Code, w.Body)
			}
		})
	}
	s.config.API.PairedDevices.AllowResetRedemption = false
	// Changing the setting must not widen what a dashboard session can do.
	if w := request("POST", "http://localhost/v1/providers/main/banked-resets/redeem", dashboard, true); w.Code != http.StatusForbidden {
		t.Fatalf("redeem: %d %s", w.Code, w.Body)
	}
	if w := request("PUT", local, "", false); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", w.Code)
	}
}

// Redemption, reminders and the scheduling horizon must follow the override,
// in both directions, whatever the config file says.
func TestBankedResetOverrideReachesEveryUser(t *testing.T) {
	for _, tc := range []struct{ configured, override string }{{"notify", "redeem"}, {"redeem", "notify"}, {"redeem", "off"}} {
		t.Run(tc.configured+" to "+tc.override, func(t *testing.T) {
			s, db, snapshot := redemptionServer(t, "claude")
			s.config.UsageMonitor.Enabled = true
			s.config.Notifications = config.Notifications{Enabled: true, Events: []string{domain.EventResetExpiring}}
			notifier := &redemptionNotifier{}
			s.notifier = notifier
			spent := 0
			s.redeemer = testRedeemer{
				prepare: func() nativeusage.RedeemRequest {
					return nativeusage.RedeemRequest{ResetID: "reset", RequestID: "key"}
				},
				redeem: func(nativeusage.RedeemRequest) (nativeusage.RedeemResult, error) {
					spent++
					return nativeusage.RedeemResult{Outcome: "redeemed", ResetID: "reset", RequestID: "key"}, nil
				},
			}
			p := s.config.Providers["main"]
			p.BankedResets = config.BankedResets{OnExpiry: tc.configured, RedeemLead: "1m", RemindBefore: []string{}}
			s.config.Providers["main"] = p
			// The reset expires in 3h: only the override's lead makes it due.
			expires := snapshot.ObservedAt.Add(3 * time.Hour)
			snapshot.BankedResetDetails[0].ExpiresAt = &expires
			if err := db.SaveBankedResetSettings(t.Context(), store.BankedResetSettings{
				ProviderAccountID: "main", Login: config.MeteringIdentity(p), OnExpiry: tc.override, RedeemLead: "4h", UpdatedAt: s.now(),
			}); err != nil {
				t.Fatal(err)
			}
			events, err := s.providerResetEvents(t.Context(), "main", snapshot)
			if err != nil {
				t.Fatal(err)
			}
			shortened := slices.ContainsFunc(events, func(e decision.ResetEvent) bool { return e.Source == decision.ResetBankedReset })
			s.handleExpiringBankedResets(t.Context(), "main", p, snapshot)
			reminded := len(notifier.events) == 1 && notifier.events[0].Data["action"] == "redeem_now" && notifier.events[0].Data["lead"] == "4h"
			if redeem := tc.override == "redeem"; shortened != redeem || (spent == 1) != redeem || reminded != (tc.override == "notify") {
				t.Fatalf("shortened=%v spent=%d notifications=%+v", shortened, spent, notifier.events)
			}
		})
	}
}

// An account ID can be removed and later given to a different login, through
// the API, the CLI or the config file. Permission to spend must not follow it.
func TestBankedResetOverrideDoesNotFollowAReusedID(t *testing.T) {
	s, _, snapshot := redemptionServer(t, "claude")
	s.config.UsageMonitor.Enabled = true
	if code, _, raw := ownerResetSettings(t, s, "PUT", `{"on_expiry":"redeem","redeem_lead":"4h","remind_before":[]}`); code != 200 {
		t.Fatalf("save: %d %s", code, raw)
	}
	original := s.config.Providers["main"]
	other := original
	other.ClaudeConfigDir = t.TempDir()
	s.config.Providers["main"] = other
	if _, got, raw := ownerResetSettings(t, s, "GET", ""); got.Source != "default" || got.OnExpiry != "notify" {
		t.Fatalf("other login inherited the override: %s", raw)
	}
	if events, err := s.providerResetEvents(t.Context(), "main", snapshot); err != nil || len(events) != 1 {
		t.Fatalf("events=%+v err=%v", events, err)
	}
	// The same login keeps its choice, for example after moving between files.
	original.Label = "Renamed"
	s.config.Providers["main"] = original
	if _, got, raw := ownerResetSettings(t, s, "GET", ""); got.Source != "override" || got.OnExpiry != "redeem" {
		t.Fatalf("same login lost the override: %s", raw)
	}
}

func TestBankedResetOverrideChangesEarlyReminders(t *testing.T) {
	s, _, snapshot := redemptionServer(t, "claude")
	s.config.UsageMonitor.Enabled = true
	s.config.Notifications = config.Notifications{Enabled: true, Events: []string{domain.EventResetExpiring}}
	notifier := &redemptionNotifier{}
	s.notifier = notifier
	expires := snapshot.ObservedAt.Add(30 * time.Hour)
	snapshot.BankedResetDetails[0].ExpiresAt = &expires
	p := s.config.Providers["main"]
	s.handleExpiringBankedResets(t.Context(), "main", p, snapshot)
	if len(notifier.events) != 0 {
		t.Fatalf("default 24h reminder sent early: %+v", notifier.events)
	}
	if code, _, raw := ownerResetSettings(t, s, "PUT", `{"on_expiry":"off","redeem_lead":"1h","remind_before":["2d"]}`); code != 200 {
		t.Fatalf("save: %d %s", code, raw)
	}
	s.handleExpiringBankedResets(t.Context(), "main", p, snapshot)
	if len(notifier.events) != 1 || notifier.events[0].Data["action"] != "remind" || notifier.events[0].Data["lead"] != "48h" {
		t.Fatalf("events=%+v", notifier.events)
	}
}
