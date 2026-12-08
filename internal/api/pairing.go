package api

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/pairing"
	"github.com/croutoncreations/redline/internal/relay"
)

func publicPairingRequest(r *http.Request) bool {
	return (r.Method == http.MethodGet && (r.URL.Path == "/pair" || r.URL.Path == "/assets/mobile/pair.js" || r.URL.Path == "/assets/mobile/mobile.css")) ||
		(r.Method == http.MethodPost && r.URL.Path == "/v1/pairing/redeem")
}

func randomPairingToken() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(bytes), nil
}

func (s *Server) createPairingToken(w http.ResponseWriter, r *http.Request) {
	if !requireOwner(w, r) {
		return
	}
	var request struct {
		Host      string `json:"host"`
		Port      int    `json:"port"`
		RelayOnly bool   `json:"relay_only"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeBoundedJSON(r, &request, 16<<10); err != nil {
			writeJSON(w, http.StatusBadRequest, problem{Error: "invalid pairing request: " + err.Error()})
			return
		}
	}
	options := pairing.Options{Host: request.Host, Port: request.Port, RelayOnly: request.RelayOnly || r.URL.Query().Get("relay_only") == "1"}
	// Derive both the public status and the route plan from exactly one
	// immutable snapshot. A second independent Status() call could observe a
	// newer generation and advertise its URL/session while only the readiness
	// happens to match, silently mixing two different configurations.
	snapshot := s.relayRuntime.Current()
	publicRelayState := snapshot.Readiness
	if s.relayManager != nil {
		publicRelayState = config.NewRelayStatus(snapshot).State
	}
	if publicRelayState != snapshot.Readiness {
		snapshot.Readiness = publicRelayState
		snapshot.Dial = false
		snapshot.Connected = false
	}
	plan, planErr := pairing.PlanRoutes(s.config.API.TrustedHosts, snapshot, options)
	noRoute := errors.Is(planErr, pairing.ErrNoRoute)
	if planErr != nil && !noRoute {
		var callerError *pairing.CallerError
		if errors.As(planErr, &callerError) {
			var unavailable *pairing.RelayUnavailableError
			if errors.As(callerError, &unavailable) {
				writeJSON(w, http.StatusBadRequest, problem{Code: string(unavailable.Reason), Error: callerError.Error()})
				return
			}
			writeJSON(w, http.StatusBadRequest, problem{Code: "invalid_request", Error: callerError.Error()})
			return
		}
		writeError(w, fmt.Errorf("plan pairing code: %w", planErr))
		return
	}
	var prepared pairing.PreparedPlan
	if !noRoute {
		var err error
		prepared, err = pairing.PrepareIdentity(plan, relay.DefaultKeypairPath(s.config.Relay.KeypairPath, s.config.Database))
		if err != nil {
			writeError(w, fmt.Errorf("prepare pairing identity: %w", err))
			return
		}
	}

	token, err := s.mintPairingToken()
	if err != nil {
		writeError(w, fmt.Errorf("generate pairing token: %w", err))
		return
	}
	expiresAt := s.now().UTC().Add(10 * time.Minute)
	s.pairingMu.Lock()
	s.sweepPairingLocked()
	s.pairing[token] = expiresAt
	s.pairingMu.Unlock()

	// The service composes the code, so the CLI, the menu bar and any later
	// surface all show the same one. Each used to build its own, and when the
	// format grew relay fields one of them was not told.
	//
	// A desktop with no route still gets its token: the web /pair page on
	// this machine redeems it from a browser. It just gets no URL, and the
	// empty route list says why.
	response := struct {
		Token        string                     `json:"pairing_token"`
		ExpiresAt    time.Time                  `json:"expires_at"`
		PairingURL   string                     `json:"pairing_url,omitempty"`
		Routes       []pairing.Route            `json:"routes"`
		Endpoint     string                     `json:"endpoint,omitempty"`
		RelayStatus  string                     `json:"relay_status"`
		RelayRefusal pairing.RelayRefusalReason `json:"relay_refusal,omitempty"`
	}{Token: token, ExpiresAt: expiresAt, Routes: []pairing.Route{}, RelayStatus: string(publicRelayState), RelayRefusal: plan.RelayRefusal}

	if !noRoute {
		code := prepared.Render(token)
		response.PairingURL = code.URL
		response.Routes = code.Routes
		response.Endpoint = code.Endpoint
	}
	writeJSON(w, http.StatusCreated, response)
}

func (s *Server) consumePairingToken(token string) bool {
	s.pairingMu.Lock()
	defer s.pairingMu.Unlock()
	expiresAt, ok := s.pairing[token]
	if ok {
		delete(s.pairing, token)
	}
	live := ok && expiresAt.After(s.now())
	if live {
		s.redeemed[token] = s.now().Add(redeemedMemory)
	}
	return live
}

// sweepPairingLocked forgets tokens and redeem records that are past their
// time. Called under pairingMu wherever the maps are written.
func (s *Server) sweepPairingLocked() {
	now := s.now()
	for token, expiry := range s.pairing {
		if !expiry.After(now) {
			delete(s.pairing, token)
		}
	}
	for token, until := range s.redeemed {
		if !until.After(now) {
			delete(s.redeemed, token)
		}
	}
}

// pairingStatus reports where a pairing token is in its life: pending,
// redeemed, or expired (which also covers "never issued" -- the two are
// indistinguishable and the remedy is the same, a new code).
//
// The token travels in a header. It is a full-access credential for ten
// minutes, and a path or query string lands in access logs. The caller must
// also hold the API token: knowing a pairing token is meant to let a phone
// spend it, not to unlock questions on the desktop.
func (s *Server) pairingStatus(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.Header.Get("X-Redline-Pairing-Token"))
	if token == "" {
		writeJSON(w, http.StatusBadRequest, problem{Error: "X-Redline-Pairing-Token header is required"})
		return
	}
	s.pairingMu.Lock()
	s.sweepPairingLocked()
	_, pending := s.pairing[token]
	_, redeemed := s.redeemed[token]
	s.pairingMu.Unlock()

	status := "expired"
	switch {
	case redeemed:
		status = "redeemed"
	case pending:
		status = "pending"
	}
	writeJSON(w, http.StatusOK, struct {
		Status string `json:"status"`
	}{Status: status})
}

func (s *Server) redeemPairingToken(w http.ResponseWriter, r *http.Request) {
	if !loopbackHost(r.Host) && requestScheme(r) != "https" {
		writeJSON(w, http.StatusBadRequest, problem{Error: "remote Redline dashboard pairing requires HTTPS"})
		return
	}
	var request struct {
		Token string `json:"pairing_token"`
		Name  string `json:"name"`
		Kind  string `json:"kind"`
	}
	if err := decodeBoundedJSON(r, &request, 16<<10); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
		return
	}
	if request.Kind == "" {
		request.Kind = "browser"
	}
	if request.Kind != "browser" && request.Kind != "mobile" {
		writeJSON(w, http.StatusBadRequest, problem{Error: "kind must be browser or mobile"})
		return
	}
	request.Name = cleanDeviceName(request.Name)
	if request.Name == "" {
		request.Name = "Paired device"
	}
	if request.Token == "" || !s.consumePairingToken(request.Token) {
		writeJSON(w, http.StatusUnauthorized, problem{Error: "invalid or expired Redline pairing token"})
		return
	}
	token, _, err := s.newDeviceSession(r, request.Name, request.Kind)
	if err != nil {
		writeError(w, err)
		return
	}
	// Pairing clients read the credential from Set-Cookie; preserve the 204 contract.
	s.setDashboardSessionCookie(w, r, token)
	w.WriteHeader(http.StatusNoContent)
}

// dashboardSessionTTL keeps a paired mobile browser signed in across app
// restarts; a session cookie would be dropped whenever the PWA is evicted.
const dashboardSessionTTL = 30 * 24 * time.Hour
