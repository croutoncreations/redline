package relay

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSignInStartReturnsTheCodeAndAnIssuerHostedVerificationPage(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/redline/v1/device" {
			t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["label"] != "Studio Mac" {
			t.Fatalf("label = %q", body["label"])
		}
		_, _ = w.Write([]byte(`{"device_code":"dev-secret","user_code":"BCDF-GHJK","verification_uri":"` + "https://" + r.Host + `/device","verification_uri_complete":"https://` + r.Host + `/device?code=BCDF-GHJK","expires_in":600,"interval":5}`))
	}))
	defer server.Close()
	client, err := NewIssuerClient(server.URL+"/api/redline", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	start, err := client.StartSignIn(t.Context(), "Studio Mac")
	if err != nil {
		t.Fatal(err)
	}
	if start.DeviceCode.Value() != "dev-secret" || start.UserCode != "BCDF-GHJK" || start.Interval != 5 || start.ExpiresIn != 600 {
		t.Fatalf("start = %+v", start)
	}
	if !strings.HasPrefix(start.VerificationURL, server.URL+"/device?code=") {
		t.Fatalf("verification = %q", start.VerificationURL)
	}
	if strings.Contains(start.DeviceCode.String(), "dev-secret") {
		t.Fatal("device code must print redacted")
	}
}

func TestSignInStartRefusesAVerificationPageOnAnotherOrigin(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"device_code":"d","user_code":"BCDF-GHJK","verification_uri":"https://evil.example/device","verification_uri_complete":"https://evil.example/device?code=BCDF-GHJK","expires_in":600,"interval":5}`))
	}))
	defer server.Close()
	client, _ := NewIssuerClient(server.URL+"/api/redline", server.Client())
	if _, err := client.StartSignIn(t.Context(), ""); err == nil {
		t.Fatal("expected a different-origin verification page to be refused")
	}
}

func TestPollSignInMapsPendingDeniedExpiredAndApproved(t *testing.T) {
	responses := []struct {
		status int
		body   string
	}{
		{428, `{"error":"authorization_pending","interval":5}`},
		{429, `{"error":"slow_down","interval":5}`},
		{403, `{"error":"access_denied"}`},
		{410, `{"error":"expired_token"}`},
		{200, `{"license_key":"chq_rl_secret","email":"a@example.com","seats":1}`},
	}
	index := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/redline/v1/device/token" {
			t.Fatalf("path %s", r.URL.Path)
		}
		response := responses[index]
		index++
		w.WriteHeader(response.status)
		_, _ = w.Write([]byte(response.body))
	}))
	defer server.Close()
	client, _ := NewIssuerClient(server.URL+"/api/redline", server.Client())
	for _, want := range []error{ErrSignInPending, ErrSignInSlowDown, ErrSignInDenied, ErrSignInExpired} {
		if _, err := client.PollSignIn(t.Context(), NewSecret("dev")); !errors.Is(err, want) {
			t.Fatalf("got %v, want %v", err, want)
		}
	}
	result, err := client.PollSignIn(t.Context(), NewSecret("dev"))
	if err != nil {
		t.Fatal(err)
	}
	if result.LicenseKey.Value() != "chq_rl_secret" || result.Email != "a@example.com" || result.Seats != 1 {
		t.Fatalf("result = %+v", result)
	}
}
