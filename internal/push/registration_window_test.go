package push

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/croutoncreations/redline/internal/store"
)

func TestFCMRegistrationWindow(t *testing.T) {
	for _, scenario := range []string{"fresh", "established", "ios", "other-provider", "future", "revoked", "rotated", "muted", "shutdown"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				started := time.Now()
				r := store.PushRegistration{DeviceSessionID: "phone", Platform: "android", Provider: "fcm", Token: "first", UpdatedAt: started}
				want := fcmRegistrationWindow
				switch scenario {
				case "ios":
					r.Platform = "ios"
					want = 0
				case "other-provider":
					r.Provider = "example"
					want = 0
				case "future":
					r.UpdatedAt = started.Add(time.Hour)
					want = 0
				case "established":
					r.UpdatedAt = started.Add(-time.Hour)
					want = 0
				}
				data := &memoryStore{registrations: []store.PushRegistration{r}}
				tr := &recordingTransport{gate: make(chan struct{})}
				close(tr.gate)
				d := NewDispatcher(data, "issuer", tr, nil)
				defer d.Close()
				done := make(chan int, 1)
				go func() { done <- d.Dispatch(t.Context(), 1, "run.started", true).Woken }()
				synctest.Wait()
				expected := "first"
				switch scenario {
				case "revoked", "rotated", "muted":
					time.Sleep(time.Second)
					data.mu.Lock()
					switch scenario {
					case "revoked":
						data.registrations = nil
						expected = ""
					case "rotated":
						data.registrations[0].Token = "second"
						data.registrations[0].UpdatedAt = time.Now()
						expected = "second"
						want += time.Second
					case "muted":
						data.registrations[0].Muted = "jobs"
						expected = ""
					}
					data.mu.Unlock()
				case "shutdown":
					d.Close()
					expected = ""
					want = 0
				}
				count := <-done
				if elapsed := time.Since(started); elapsed != want {
					t.Fatalf("delay %v, want %v", elapsed, want)
				}
				if expected == "" {
					if count != 0 || len(tr.tokens) != 0 {
						t.Fatal("unexpected wake")
					}
				} else if count != 1 || len(tr.tokens) != 1 || tr.tokens[0] != expected {
					t.Fatal("expected exactly one current registration")
				}
			})
		})
	}
}
