package push

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/croutoncreations/redline/internal/store"
)

// The relay holds APNs and FCM secrets separately and answers 501 only for the
// provider it lacks, so that answer must not silence the other one.
func TestUnconfiguredProviderDoesNotSuppressOtherProviders(t *testing.T) {
	for _, tt := range []struct {
		name, missing, working string
		remedy                 []string
	}{
		{"no APNs keys", "apns", "fcm", []string{"APNS_AUTH_KEY_P8", "APNS_KEY_ID", "APNS_TEAM_ID", "APNS_TOPIC"}},
		{"no Firebase secrets", "fcm", "apns", []string{"FCM_SERVICE_ACCOUNT_JSON", "FCM_PROJECT_ID"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var wake Wake
				if err := json.NewDecoder(r.Body).Decode(&wake); err != nil {
					t.Error(err)
				}
				if wake.Provider == tt.missing {
					w.WriteHeader(http.StatusNotImplemented)
					return
				}
				w.WriteHeader(http.StatusAccepted)
			}))
			defer relay.Close()
			data := &memoryStore{registrations: []store.PushRegistration{
				{DeviceSessionID: "unconfigured", Provider: tt.missing, Platform: "ios", Token: "a"},
			}}
			var logs bytes.Buffer
			d := NewDispatcher(data, "issuer", &RelayTransport{BaseURL: relay.URL, AuthToken: "s"}, log.New(&logs, "", 0))
			defer d.Close()
			// The unconfigured provider is tried first and starts its backoff.
			if r := d.Dispatch(t.Context(), 1, "reset.announced", true); r.Configured || r.Woken != 0 {
				t.Fatalf("unconfigured provider: %+v", r)
			}
			data.mu.Lock()
			data.registrations = append(data.registrations,
				store.PushRegistration{DeviceSessionID: "configured", Provider: tt.working, Platform: "android", Token: "b"})
			data.mu.Unlock()
			for id := int64(2); id <= 3; id++ {
				if r := d.Dispatch(t.Context(), id, "reset.announced", true); r.Woken != 1 {
					t.Fatalf("delivery %d: the %s device was not woken: %+v", id, tt.working, r)
				}
			}
			// Wakes that succeed for one provider do not make the other's
			// continuing outage look new.
			if n := strings.Count(logs.String(), "push not configured"); n != 1 {
				t.Fatalf("one outage logged %d times:\n%s", n, &logs)
			}
			for _, want := range tt.remedy {
				if !strings.Contains(logs.String(), want) {
					t.Errorf("log does not mention %s:\n%s", want, &logs)
				}
			}
		})
	}
}
