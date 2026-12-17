package config

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/croutoncreations/redline/internal/relay"
)

// RelaySignInIssuer is the issuer surface for "Sign in on this Mac".
type RelaySignInIssuer interface {
	StartSignIn(context.Context, string) (relay.SignInStart, error)
	PollSignIn(context.Context, relay.Secret) (relay.SignInResult, error)
}

type RelaySignInPhase string

const (
	RelaySignInIdle     RelaySignInPhase = "idle"
	RelaySignInWaiting  RelaySignInPhase = "waiting"
	RelaySignInComplete RelaySignInPhase = "complete"
	RelaySignInDenied   RelaySignInPhase = "denied"
	RelaySignInExpired  RelaySignInPhase = "expired"
	RelaySignInFailed   RelaySignInPhase = "failed"
)

// RelaySignInStatus is public (API/CLI/menu bar). It never contains the device
// code or the credential; the user code is shown so the person can match it.
type RelaySignInStatus struct {
	Phase           RelaySignInPhase `json:"phase"`
	UserCode        string           `json:"user_code,omitempty"`
	VerificationURL string           `json:"verification_url,omitempty"`
	ExpiresAt       *time.Time       `json:"expires_at,omitempty"`
	Email           string           `json:"email,omitempty"`
	Error           string           `json:"error,omitempty"`
	Relay           *RelayStatus     `json:"relay,omitempty"`
}

type relaySignIn struct {
	mu     sync.Mutex
	status RelaySignInStatus
	cancel context.CancelFunc
	id     uint64
}

// SignInIssuerFactory lets the service and tests choose the issuer used for
// sign-in; it defaults to the hosted issuer.
func (m *RelayManager) signInIssuer() (RelaySignInIssuer, error) {
	if m.signInFactory != nil {
		return m.signInFactory(DefaultIssuerURL)
	}
	return relay.NewIssuerClient(DefaultIssuerURL, nil)
}

// StartSignIn begins "Sign in on this Mac". Any earlier sign-in is cancelled.
// Approval in the browser completes in the background: the received credential
// goes straight to Configure (hosted mode), exactly like an activation key.
func (m *RelayManager) StartSignIn(ctx context.Context, label string) (RelaySignInStatus, error) {
	request, err := ValidateRelayConfiguration(RelayConfigureRequest{Mode: RelayModeHosted, Label: label})
	if err != nil {
		return RelaySignInStatus{}, err
	}
	if err := m.beginOperation(); err != nil {
		return RelaySignInStatus{}, err
	}
	defer m.endOperation()
	issuer, err := m.signInIssuer()
	if err != nil {
		return RelaySignInStatus{}, &RelayManagementError{Code: "issuer_unavailable", Err: errors.New("relay issuer is unavailable")}
	}
	start, err := issuer.StartSignIn(ctx, request.Label)
	if err != nil {
		return RelaySignInStatus{}, managementIssuerError(err)
	}
	expiresAt := m.now().Add(time.Duration(start.ExpiresIn) * time.Second)
	status := RelaySignInStatus{Phase: RelaySignInWaiting, UserCode: start.UserCode, VerificationURL: start.VerificationURL, ExpiresAt: &expiresAt}

	m.signIn.mu.Lock()
	if m.signIn.cancel != nil {
		m.signIn.cancel()
	}
	m.signIn.id++
	id := m.signIn.id
	pollCtx, cancel := context.WithDeadline(context.Background(), expiresAt)
	m.signIn.cancel = cancel
	m.signIn.status = status
	m.signIn.mu.Unlock()

	if err := m.beginOperation(); err != nil {
		cancel()
		return RelaySignInStatus{}, err
	}
	go func() {
		defer m.endOperation()
		defer cancel()
		m.pollSignIn(pollCtx, id, issuer, start, request.Label)
	}()
	return status, nil
}

func (m *RelayManager) pollSignIn(ctx context.Context, id uint64, issuer RelaySignInIssuer, start relay.SignInStart, label string) {
	interval := time.Duration(start.Interval) * time.Second
	if m.signInInterval > 0 {
		interval = m.signInInterval
	}
	for {
		select {
		case <-ctx.Done():
			m.finishSignIn(id, RelaySignInStatus{Phase: RelaySignInExpired, Error: "The sign-in code expired. Start again."})
			return
		case <-time.After(interval):
		}
		result, err := issuer.PollSignIn(ctx, start.DeviceCode)
		switch {
		case errors.Is(err, relay.ErrSignInPending):
			continue
		case errors.Is(err, relay.ErrSignInSlowDown):
			interval += 5 * time.Second
			continue
		case errors.Is(err, relay.ErrSignInDenied):
			m.finishSignIn(id, RelaySignInStatus{Phase: RelaySignInDenied, Error: "Sign-in was cancelled in the browser."})
			return
		case errors.Is(err, relay.ErrSignInExpired):
			m.finishSignIn(id, RelaySignInStatus{Phase: RelaySignInExpired, Error: "The sign-in code expired. Start again."})
			return
		case err != nil:
			var issuerErr *relay.IssuerError
			if errors.As(err, &issuerErr) && issuerErr.Retryable && ctx.Err() == nil {
				continue
			}
			m.finishSignIn(id, RelaySignInStatus{Phase: RelaySignInFailed, Error: "Couldn't reach Crouton HQ to finish signing in. Try again."})
			return
		}
		if !m.signInCurrent(id) {
			return
		}
		if ctx.Err() != nil {
			m.finishSignIn(id, RelaySignInStatus{Phase: RelaySignInExpired, Error: "The sign-in code expired. Start again."})
			return
		}
		configureCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		relayStatus, cancelled, err := m.configureForSignIn(configureCtx, id, RelayConfigureRequest{Mode: RelayModeHosted, LicenseKey: result.LicenseKey.Value(), Label: label})
		cancel()
		if !m.signInCurrent(id) {
			return
		}
		if cancelled {
			m.finishSignIn(id, RelaySignInStatus{Phase: RelaySignInExpired, Error: "The sign-in code expired. Start again."})
			return
		}
		if err != nil {
			code := "configure_failed"
			var management *RelayManagementError
			if errors.As(err, &management) {
				code = management.Code
			}
			m.finishSignIn(id, RelaySignInStatus{Phase: RelaySignInFailed, Email: result.Email, Error: "Signed in, but the relay couldn't be set up (" + code + ")."})
			return
		}
		m.finishSignIn(id, RelaySignInStatus{Phase: RelaySignInComplete, Email: result.Email, Relay: &relayStatus})
		return
	}
}

func (m *RelayManager) signInCurrent(id uint64) bool {
	m.signIn.mu.Lock()
	defer m.signIn.mu.Unlock()
	return m.signIn.id == id
}

func (m *RelayManager) finishSignIn(id uint64, status RelaySignInStatus) {
	m.signIn.mu.Lock()
	defer m.signIn.mu.Unlock()
	if m.signIn.id == id {
		m.signIn.status = status
	}
}

func (m *RelayManager) SignInStatus() RelaySignInStatus {
	m.signIn.mu.Lock()
	defer m.signIn.mu.Unlock()
	if m.signIn.status.Phase == "" {
		return RelaySignInStatus{Phase: RelaySignInIdle}
	}
	return m.signIn.status
}

func (m *RelayManager) CancelSignIn() RelaySignInStatus {
	m.signIn.mu.Lock()
	defer m.signIn.mu.Unlock()
	if m.signIn.cancel != nil {
		m.signIn.cancel()
		m.signIn.cancel = nil
	}
	m.signIn.id++
	m.signIn.status = RelaySignInStatus{Phase: RelaySignInIdle}
	return m.signIn.status
}
