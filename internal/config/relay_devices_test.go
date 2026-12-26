package config

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/relay"
)

// newDeviceTestManager is a connected hosted Mac whose issuer lists this Mac
// ("this-mac") and one other device ("other-mac").
func newDeviceTestManager(t *testing.T) (*RelayManager, *managerLicenseStore, *managerIssuer) {
	t.Helper()
	licenses := &managerLicenseStore{value: "hosted-secret"}
	issuer := &managerIssuer{devices: []relay.Activation{
		{ID: "other-mac", FirstSeen: time.Unix(1, 0)},
		{ID: "this-mac", FirstSeen: time.Unix(2, 0), Current: true},
	}}
	initial := ResolvedRelay{
		RelayManagedState: RelayManagedState{Mode: RelayModeHosted, URL: DefaultHostedRelayURL, IssuerURL: DefaultIssuerURL, SessionID: "managed-session-abcdefghij", Generation: 4},
		Readiness:         RelayReadinessActive, Dial: true, Connected: true,
		EntitlementToken: NewRelayEntitlementToken("runtime-authority"), RenewsAt: time.Now().Add(time.Minute), ExpiresAt: time.Now().Add(time.Hour),
	}
	manager, cancel := newTestRelayManager(t, initial, licenses, issuer, false)
	t.Cleanup(cancel)
	return manager, licenses, issuer
}

// requireLocalRelayUntouched asserts that this Mac kept its license, its
// durable hosted state and its live connection.
func requireLocalRelayUntouched(t *testing.T, manager *RelayManager, licenses *managerLicenseStore) {
	t.Helper()
	if licenses.value != "hosted-secret" || licenses.clears != 0 {
		t.Fatalf("license = %q clears=%d", licenses.value, licenses.clears)
	}
	state, exists, err := manager.state.Load()
	if err != nil || !exists || state.Mode != RelayModeHosted || state.Generation != 4 || state.Deactivation != nil {
		t.Fatalf("durable state = %#v exists=%v err=%v", state, exists, err)
	}
	if current := manager.Current(); !current.CanDial() || !current.Connected {
		t.Fatalf("live relay was interrupted: %#v", current)
	}
}

func TestRelayManagerDeactivateDeviceRemovesAnotherDeviceWithoutSigningThisMacOut(t *testing.T) {
	manager, licenses, issuer := newDeviceTestManager(t)
	if err := manager.DeactivateDevice(context.Background(), "other-mac"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(issuer.deleted, []string{"other-mac"}) {
		t.Fatalf("deleted = %v", issuer.deleted)
	}
	requireLocalRelayUntouched(t, manager, licenses)
}

func TestRelayManagerDeactivateDeviceOfThisMacAlsoClearsLocalAuthority(t *testing.T) {
	manager, licenses, issuer := newDeviceTestManager(t)
	if err := manager.DeactivateDevice(context.Background(), "this-mac"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(issuer.deleted, []string{"this-mac"}) {
		t.Fatalf("deleted = %v", issuer.deleted)
	}
	if licenses.value != "" {
		t.Fatal("license survived removing this Mac")
	}
	state, _, err := manager.state.Load()
	if err != nil || state.Mode != RelayModeOff || state.Deactivation != nil {
		t.Fatalf("durable state = %#v err=%v", state, err)
	}
	if current := manager.Current(); current.CanDial() || current.Connected || current.Readiness != RelayReadinessOff {
		t.Fatalf("live relay survived removing this Mac: %#v", current)
	}
}

func TestRelayManagerDeactivateDeviceFailuresLeaveThisMacSignedIn(t *testing.T) {
	unavailable := &relay.IssuerError{Kind: relay.IssuerUnavailable, Status: http.StatusServiceUnavailable, Retryable: true}
	for _, test := range []struct {
		name        string
		id          string
		listErr     error
		deleteErr   error
		wantCode    string
		wantDeleted []string
	}{
		{name: "malformed id", id: "../other-mac", wantCode: "invalid_request"},
		{name: "unlisted id", id: "someone-elses-mac", wantCode: "activation_not_found"},
		{name: "list fails", id: "other-mac", listErr: unavailable, wantCode: string(relay.IssuerUnavailable)},
		{name: "delete fails", id: "other-mac", deleteErr: unavailable, wantCode: string(relay.IssuerUnavailable), wantDeleted: []string{"other-mac"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			manager, licenses, issuer := newDeviceTestManager(t)
			issuer.activationsErr, issuer.deleteErr = test.listErr, test.deleteErr
			err := manager.DeactivateDevice(context.Background(), test.id)
			var management *RelayManagementError
			if !errors.As(err, &management) || management.Code != test.wantCode {
				t.Fatalf("error = %v, want code %q", err, test.wantCode)
			}
			if !slices.Equal(issuer.deleted, test.wantDeleted) {
				t.Fatalf("deleted = %v, want %v", issuer.deleted, test.wantDeleted)
			}
			requireLocalRelayUntouched(t, manager, licenses)
		})
	}
}
