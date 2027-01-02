package hermes_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/hermes"
)

// A Gateway behind a proxy can be configured as https://user:password@host.
// Errors are stored on runs and shown on other devices, so they must name the
// request without that login.
func TestGatewayErrorsDoNotRepeatURLCredentials(t *testing.T) {
	const user, password = "proxy-user-secret", "proxy-password-secret"
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer refusing.Close()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()

	withLogin := func(url string) string {
		return strings.Replace(url, "://", "://"+user+":"+password+"@", 1)
	}
	for name, gatewayURL := range map[string]string{
		"refused request":    withLogin(refusing.URL),
		"unreachable":        withLogin(closed.URL),
		"username only":      strings.Replace(closed.URL, "://", "://"+user+"@", 1),
		"unsupported scheme": "wss://" + user + ":" + password + "@gateway.example",
		"missing scheme":     user + ":" + password + "@gateway.example",
		"unparsable":         "https://" + user + ":" + password + "%zz@gateway.example",
	} {
		t.Run(name, func(t *testing.T) {
			connection := domain.RuntimeConnection{ID: "test", Runtime: "hermes", Transport: "gateway", URL: gatewayURL}
			client := hermes.Client{}
			_, discoverErr := client.Discover(context.Background(), connection)
			_, triggerErr := client.TriggerJob(context.Background(), connection, "job-1")
			_, runErr := client.Run(context.Background(), hermes.RunRequest{Prompt: "hello", Connection: connection})
			for operation, err := range map[string]error{"discover": discoverErr, "trigger": triggerErr, "run": runErr} {
				if err == nil {
					t.Fatalf("%s: expected an error", operation)
				}
				for _, secret := range []string{user, password} {
					if strings.Contains(err.Error(), secret) {
						t.Errorf("%s error repeats the Gateway login: %v", operation, err)
					}
				}
			}
		})
	}
}
