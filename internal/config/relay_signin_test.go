package config

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/relay"
)

type fakeSignInIssuer struct {
	mu       sync.Mutex
	polls    []error
	result   relay.SignInResult
	labels   []string
	pollSeen int
}

func (f *fakeSignInIssuer) StartSignIn(_ context.Context, label string) (relay.SignInStart, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.labels = append(f.labels, label)
	return relay.SignInStart{DeviceCode: relay.NewSecret("device-secret"), UserCode: "BCDF-GHJK", VerificationURL: "https://account.croutonhq.com/device?code=BCDF-GHJK", ExpiresIn: 600, Interval: 5}, nil
}

func (f *fakeSignInIssuer) PollSignIn(context.Context, relay.Secret) (relay.SignInResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pollSeen++
	if len(f.polls) > 0 {
		err := f.polls[0]
		f.polls = f.polls[1:]
		return relay.SignInResult{}, err
	}
	return f.result, nil
}

func signInManager(t *testing.T, licenses *managerLicenseStore, issuer RelaySignInIssuer) (*RelayManager, context.CancelFunc) {
	t.Helper()
	initial := ResolvedRelay{RelayManagedState: RelayManagedState{Mode: RelayModeOff}, Readiness: RelayReadinessOff}
	state := NewRelayStateStore(t.TempDir() + "/relay-state.json")
	if err := state.Save(initial.RelayManagedState); err != nil {
		t.Fatal(err)
	}
	manager := NewRelayManager(RelayManagerOptions{
		State: state, Licenses: licenses, Coordinator: NewRelayCoordinator(initial), AttemptTimeout: time.Second,
		SignInIssuerFactory: func(string) (RelaySignInIssuer, error) { return issuer, nil },
		SignInInterval:      5 * time.Millisecond,
	})
	return manager, func() {}
}

func waitForSignIn(t *testing.T, manager *RelayManager, phase RelaySignInPhase) RelaySignInStatus {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if status := manager.SignInStatus(); status.Phase == phase {
			return status
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("sign-in phase = %q, want %q", manager.SignInStatus().Phase, phase)
	return RelaySignInStatus{}
}

func TestRelaySignInStoresTheIssuedCredentialAndConfiguresHostedRelay(t *testing.T) {
	licenses := &managerLicenseStore{}
	issuer := &fakeSignInIssuer{polls: []error{relay.ErrSignInPending, relay.ErrSignInPending}, result: relay.SignInResult{LicenseKey: relay.NewSecret("chq_rl_issued"), Email: "a@example.com", Seats: 1}}
	manager, cancel := signInManager(t, licenses, issuer)
	defer cancel()

	started, err := manager.StartSignIn(context.Background(), "Studio Mac")
	if err != nil {
		t.Fatal(err)
	}
	if started.Phase != RelaySignInWaiting || started.UserCode != "BCDF-GHJK" || !strings.HasPrefix(started.VerificationURL, "https://account.croutonhq.com/device") {
		t.Fatalf("started = %#v", started)
	}
	done := waitForSignIn(t, manager, RelaySignInComplete)
	if done.Email != "a@example.com" || done.Relay == nil || done.Relay.Mode != RelayModeHosted {
		t.Fatalf("done = %#v", done)
	}
	if licenses.value != "chq_rl_issued" {
		t.Fatalf("credential not stored in the secure store")
	}
	state, _, _ := manager.state.Load()
	if state.Mode != RelayModeHosted || state.Label != "Studio Mac" || state.IssuerURL != DefaultIssuerURL {
		t.Fatalf("state = %#v", state)
	}
	if issuer.labels[0] != "Studio Mac" {
		t.Fatalf("label sent = %q", issuer.labels[0])
	}
}

func TestRelaySignInStatusNeverContainsTheDeviceCodeOrCredential(t *testing.T) {
	issuer := &fakeSignInIssuer{result: relay.SignInResult{LicenseKey: relay.NewSecret("chq_rl_issued")}}
	manager, cancel := signInManager(t, &managerLicenseStore{}, issuer)
	defer cancel()
	started, _ := manager.StartSignIn(context.Background(), "")
	finished := waitForSignIn(t, manager, RelaySignInComplete)
	for _, status := range []RelaySignInStatus{started, finished} {
		raw, _ := json.Marshal(status)
		if strings.Contains(string(raw), "device-secret") || strings.Contains(string(raw), "chq_rl_issued") {
			t.Fatalf("status leaked a secret: %s", raw)
		}
	}
}

func TestRelaySignInReportsDeniedAndLeavesTheRelayOff(t *testing.T) {
	licenses := &managerLicenseStore{}
	issuer := &fakeSignInIssuer{polls: []error{relay.ErrSignInDenied}}
	manager, cancel := signInManager(t, licenses, issuer)
	defer cancel()
	if _, err := manager.StartSignIn(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	waitForSignIn(t, manager, RelaySignInDenied)
	if licenses.value != "" {
		t.Fatal("denied sign-in stored a credential")
	}
	if state, _, _ := manager.state.Load(); state.Mode != RelayModeOff {
		t.Fatalf("relay mode = %q", state.Mode)
	}
}

func TestRelaySignInCancelStopsPollingAndShutdownDoesNotWaitForApproval(t *testing.T) {
	issuer := &fakeSignInIssuer{polls: make([]error, 10000)}
	for i := range issuer.polls {
		issuer.polls[i] = relay.ErrSignInPending
	}
	manager, cancel := signInManager(t, &managerLicenseStore{}, issuer)
	defer cancel()
	if _, err := manager.StartSignIn(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	if err := manager.CloseAdmission(ctx); err != nil {
		t.Fatalf("shutdown waited on a pending sign-in: %v", err)
	}
	if phase := manager.SignInStatus().Phase; phase != RelaySignInIdle {
		t.Fatalf("phase after shutdown = %q", phase)
	}
}

func TestRelaySignInRejectsAMalformedLabelBeforeCallingTheIssuer(t *testing.T) {
	issuer := &fakeSignInIssuer{}
	manager, cancel := signInManager(t, &managerLicenseStore{}, issuer)
	defer cancel()
	if _, err := manager.StartSignIn(context.Background(), "bad\nlabel"); err == nil {
		t.Fatal("expected invalid label error")
	}
	if len(issuer.labels) != 0 {
		t.Fatal("issuer called for an invalid label")
	}
}

func TestRelaySignInCancellationPreventsPendingConfigureMutation(t *testing.T) {
	licenses := &managerLicenseStore{}
	polled := make(chan struct{}, 1)
	issuer := &blockingSignInIssuer{
		result: relay.SignInResult{LicenseKey: relay.NewSecret("chq_rl_cancelled"), Email: "a@example.com"},
		polled: polled,
	}
	manager, cancel := signInManager(t, licenses, issuer)
	defer cancel()

	// Hold the serialized mutation lock so the background poll reaches
	// configureForSignIn and blocks on m.mutations before cancelling.
	manager.mutations.Lock()
	if _, err := manager.StartSignIn(context.Background(), "Cancelled Mac"); err != nil {
		manager.mutations.Unlock()
		t.Fatal(err)
	}
	<-polled
	manager.CancelSignIn()
	manager.mutations.Unlock()

	ctx, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	if err := manager.CloseAdmission(ctx); err != nil {
		t.Fatalf("CloseAdmission = %v", err)
	}
	if licenses.value != "" {
		t.Fatalf("cancelled sign-in persisted credential %q", licenses.value)
	}
	if state, _, _ := manager.state.Load(); state.Mode != RelayModeOff {
		t.Fatalf("cancelled sign-in changed relay mode to %q", state.Mode)
	}
}

type blockingSignInIssuer struct {
	result relay.SignInResult
	polled chan struct{}
}

func (f *blockingSignInIssuer) StartSignIn(context.Context, string) (relay.SignInStart, error) {
	return relay.SignInStart{DeviceCode: relay.NewSecret("device-secret"), UserCode: "BCDF-GHJK", VerificationURL: "https://account.croutonhq.com/device?code=BCDF-GHJK", ExpiresIn: 600, Interval: 5}, nil
}

func (f *blockingSignInIssuer) PollSignIn(context.Context, relay.Secret) (relay.SignInResult, error) {
	select {
	case f.polled <- struct{}{}:
	default:
	}
	return f.result, nil
}
