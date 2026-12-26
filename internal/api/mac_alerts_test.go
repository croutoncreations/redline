package api

import (
	"context"
	"encoding/json"
	"maps"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMacAlerts(t *testing.T) {
	s, _, _ := redemptionServer(t, "claude")
	s.macAlertSettings.demo = maps.Clone(macAlertDefaults)
	call := func(method, body string, want int) map[string]bool {
		t.Helper()
		r := httptest.NewRequest(method, "http://localhost/v1/notifications/mac", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer secret")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s got %d want %d", method, w.Code, want)
		}
		var values map[string]bool
		if want == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &values); err != nil {
				t.Fatal(err)
			}
		}
		return values
	}
	initial := call("GET", "", 200)
	if len(initial) != 8 || initial["scheduler_errors"] || !initial["job_failed"] {
		t.Fatal("wrong defaults")
	}
	for _, body := range []string{`{"category":"job_failed"}`, `{"category":"other","enabled":false}`, `{"category":"job_started","enabled":null}`, `{"category":"job_started","enabled":"false"}`} {
		call("PATCH", body, 400)
	}
	call("PATCH", `{"category":"job_failed","enabled":false}`, 200)
	initial["job_failed"] = false
	if !maps.Equal(initial, call("GET", "", 200)) || !macAlertDefaults["job_failed"] {
		t.Fatal("change leaked")
	}
}

func TestMacAlertsDenyRemoteAndPairedSessions(t *testing.T) {
	s, _, _ := redemptionServer(t, "claude")
	s.config.API.PairedDevices.AllowResetRedemption = true
	for _, host := range []string{"localhost", "example.org"} {
		for _, method := range []string{"GET", "PATCH"} {
			r := httptest.NewRequest(method, "http://"+host+"/v1/notifications/mac", nil)
			p := principal{deviceID: "non-local-session", owner: host != "localhost"}
			w := httptest.NewRecorder()
			s.macAlerts(w, r.WithContext(context.WithValue(r.Context(), principalContextKey{}, p)))
			if w.Code != 403 {
				t.Fatalf("%s %s returned %d", method, host, w.Code)
			}
		}
	}
}
