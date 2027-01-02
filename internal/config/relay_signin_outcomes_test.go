package config

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/relay"
)

func TestRelaySignInKeepsPollingThroughARetryableIssuerError(t *testing.T) {
	licenses := &managerLicenseStore{}
	issuer := &fakeSignInIssuer{
		polls:  []error{&relay.IssuerError{Kind: relay.IssuerUnavailable, Status: 503, Retryable: true}, relay.ErrSignInPending},
		result: relay.SignInResult{LicenseKey: relay.NewSecret("RDLN-signed-in"), Email: "jon@example.com"},
	}
	manager, stop := signInManager(t, licenses, issuer)
	defer stop()

	if _, err := manager.StartSignIn(t.Context(), "Studio Mac"); err != nil {
		t.Fatal(err)
	}
	waitForSignIn(t, manager, RelaySignInComplete)
	if !slices.Equal(licenses.replacements, []string{"RDLN-signed-in"}) {
		t.Fatalf("stored credentials = %v", licenses.replacements)
	}
}

func TestRelaySignInStopsOnATerminalPollErrorWithoutStoringACredential(t *testing.T) {
	for _, test := range []struct {
		name  string
		err   error
		phase RelaySignInPhase
	}{
		{"code expired at the issuer", relay.ErrSignInExpired, RelaySignInExpired},
		{"non-retryable issuer error", &relay.IssuerError{Kind: relay.IssuerInvalidResponse, Status: 400}, RelaySignInFailed},
		{"unclassified error", errors.New("transport detail device-secret"), RelaySignInFailed},
	} {
		t.Run(test.name, func(t *testing.T) {
			licenses := &managerLicenseStore{}
			// A poll after the terminal error would succeed and store this.
			issuer := &fakeSignInIssuer{polls: []error{test.err}, result: relay.SignInResult{LicenseKey: relay.NewSecret("RDLN-must-not-store")}}
			manager, stop := signInManager(t, licenses, issuer)
			defer stop()

			if _, err := manager.StartSignIn(t.Context(), "Studio Mac"); err != nil {
				t.Fatal(err)
			}
			status := waitForSignIn(t, manager, test.phase)
			manager.operations.Wait()
			if status.Error == "" || strings.Contains(status.Error, "device-secret") {
				t.Fatalf("status error = %q", status.Error)
			}
			if issuer.pollSeen != 1 || len(licenses.replacements) != 0 {
				t.Fatalf("polls = %d, stored credentials = %v", issuer.pollSeen, licenses.replacements)
			}
			if mode := manager.Status().Mode; mode != RelayModeOff {
				t.Fatalf("relay mode = %q", mode)
			}
		})
	}
}

// supersededSignInIssuer holds the first sign-in's poll until released, then
// approves it, as a browser approval arriving late would. Later sign-ins are
// approved at once.
type supersededSignInIssuer struct {
	mu        sync.Mutex
	starts    int
	firstPoll chan struct{}
	release   chan struct{}
}

func (f *supersededSignInIssuer) StartSignIn(context.Context, string) (relay.SignInStart, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.starts++
	code := "first"
	if f.starts > 1 {
		code = "second"
	}
	return relay.SignInStart{DeviceCode: relay.NewSecret(code), ExpiresIn: 600, Interval: 5}, nil
}

func (f *supersededSignInIssuer) PollSignIn(_ context.Context, code relay.Secret) (relay.SignInResult, error) {
	if code.Value() == "first" {
		close(f.firstPoll)
		<-f.release
	}
	return relay.SignInResult{LicenseKey: relay.NewSecret("RDLN-" + code.Value()), Email: code.Value() + "@example.com"}, nil
}

func TestRelaySignInLateApprovalCannotReplaceANewerSignIn(t *testing.T) {
	licenses := &managerLicenseStore{}
	issuer := &supersededSignInIssuer{firstPoll: make(chan struct{}), release: make(chan struct{})}
	release := sync.OnceFunc(func() { close(issuer.release) })
	defer release()
	manager, stop := signInManager(t, licenses, issuer)
	defer stop()

	if _, err := manager.StartSignIn(t.Context(), "Studio Mac"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-issuer.firstPoll:
	case <-time.After(2 * time.Second):
		t.Fatal("first sign-in never polled")
	}
	if _, err := manager.StartSignIn(t.Context(), "Studio Mac"); err != nil {
		t.Fatal(err)
	}
	waitForSignIn(t, manager, RelaySignInComplete)

	release()
	// Wait for both polling goroutines, so the late approval has been handled.
	// CloseAdmission would also cancel the sign-in and reset the status.
	manager.operations.Wait()
	if !slices.Equal(licenses.replacements, []string{"RDLN-second"}) {
		t.Fatalf("stored credentials = %v", licenses.replacements)
	}
	if status := manager.SignInStatus(); status.Phase != RelaySignInComplete || status.Email != "second@example.com" {
		t.Fatalf("status = %+v", status)
	}
}
