package push

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The relay answers APNs wakes with the same codes it uses for FCM, so the
// logged remedy has to follow the registration's provider.
func TestRelayTransportExplainsAPNsFailuresWithAPNsRemedies(t *testing.T) {
	cases := []struct {
		status int
		code   string
		want   []string
	}{
		{502, "push_upstream_auth", []string{"APNS_AUTH_KEY_P8", "APNS_KEY_ID", "APNS_TEAM_ID"}},
		{503, "push_upstream_unavailable", []string{"APNs", "not retried"}},
		// The relay also reports a failed fetch to APNs (DNS, TLS, socket) this way.
		{502, "push_upstream_error", []string{"can reach APNs", "APNS_AUTH_KEY_P8", "APNS_TOPIC", "relay logs"}},
		{400, "unsupported_provider", []string{"update the relay", "accepts fcm, apns and apns_sandbox"}},
	}
	for _, provider := range []string{"apns", "apns_sandbox"} {
		for _, test := range cases {
			t.Run(provider+" "+test.code, func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(test.status)
					_, _ = w.Write([]byte(`{"code":"` + test.code + `"}`))
				}))
				defer server.Close()
				transport := &RelayTransport{BaseURL: server.URL, AuthToken: "auth-secret"}
				err := transport.Wake(context.Background(), Wake{Provider: provider, Platform: "ios", Token: "device-secret"})
				if err == nil {
					t.Fatal("expected an error")
				}
				got := err.Error()
				for _, want := range append(test.want, test.code) {
					if !strings.Contains(got, want) {
						t.Errorf("error %q does not mention %q", got, want)
					}
				}
				if strings.Contains(got, "FCM") || strings.Contains(got, "accepts only fcm") {
					t.Errorf("error %q sends an APNs operator to FCM", got)
				}
			})
		}
	}
}
