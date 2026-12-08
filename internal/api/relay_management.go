package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/relay"
)

func validRelayActivationRequestPath(r *http.Request) bool {
	if r.URL.RawQuery != "" || r.URL.Fragment != "" {
		return false
	}
	const prefix = "/v1/relay/devices/"
	escaped := r.URL.EscapedPath()
	if strings.Contains(strings.ToLower(escaped), "%") {
		return false
	}
	id := strings.TrimPrefix(escaped, prefix)
	if id == "" || len(id) > 512 {
		return false
	}
	for _, character := range id {
		if (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') || (character >= '0' && character <= '9') || character == '_' || character == '-' {
			continue
		}
		return false
	}
	return true
}

func (s *Server) relayStatus(w http.ResponseWriter, _ *http.Request) {
	if s.relayManager == nil {
		writeJSON(w, http.StatusServiceUnavailable, problem{Code: "management_unavailable", Error: "relay management is unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, s.relayManager.Status())
}

func (s *Server) configureRelay(w http.ResponseWriter, r *http.Request) {
	if s.relayManager == nil {
		writeJSON(w, http.StatusServiceUnavailable, problem{Code: "management_unavailable", Error: "relay management is unavailable"})
		return
	}
	var request config.RelayConfigureRequest
	if err := decodeJSON(r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Code: "invalid_request", Error: err.Error()})
		return
	}
	status, err := s.relayManager.Configure(r.Context(), request)
	if err != nil {
		writeRelayManagementError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) relayDevices(w http.ResponseWriter, r *http.Request) {
	if s.relayManager == nil {
		writeJSON(w, http.StatusServiceUnavailable, problem{Code: "management_unavailable", Error: "relay management is unavailable"})
		return
	}
	devices, err := s.relayManager.Devices(r.Context())
	if err != nil {
		writeRelayManagementError(w, err)
		return
	}
	if devices == nil {
		devices = []relay.Activation{}
	}
	writeJSON(w, http.StatusOK, struct {
		Devices []relay.Activation `json:"devices"`
	}{Devices: devices})
}

func (s *Server) deactivateRelayDevice(w http.ResponseWriter, r *http.Request) {
	if !validRelayActivationRequestPath(r) {
		writeJSON(w, http.StatusBadRequest, problem{Code: "invalid_request", Error: "activation id is malformed"})
		return
	}
	if s.relayManager == nil {
		writeJSON(w, http.StatusServiceUnavailable, problem{Code: "management_unavailable", Error: "relay management is unavailable"})
		return
	}
	if err := s.relayManager.DeactivateDevice(r.Context(), r.PathValue("id")); err != nil {
		writeRelayManagementError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) relayPortal(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.relayManager == nil {
		writeJSON(w, http.StatusServiceUnavailable, problem{Code: "management_unavailable", Error: "relay management is unavailable"})
		return
	}
	portal, err := s.relayManager.Portal(r.Context())
	if err != nil {
		writeRelayManagementError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		URL string `json:"url"`
	}{URL: portal.String()})
}

func (s *Server) deactivateRelay(w http.ResponseWriter, r *http.Request) {
	if s.relayManager == nil {
		writeJSON(w, http.StatusServiceUnavailable, problem{Code: "management_unavailable", Error: "relay management is unavailable"})
		return
	}
	status, err := s.relayManager.Deactivate(r.Context())
	if err != nil {
		writeRelayManagementError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func writeRelayManagementError(w http.ResponseWriter, err error) {
	code, status := "internal_error", http.StatusInternalServerError
	var management *config.RelayManagementError
	if errors.As(err, &management) {
		code = management.Code
		switch code {
		case "invalid_request":
			status = http.StatusBadRequest
		case "invalid_key":
			status = http.StatusUnprocessableEntity
		case "needs_license", "lapsed", "no_seat", "not_hosted", "deactivation_pending", "license_key_required":
			status = http.StatusConflict
		case "activation_not_found", "not_found":
			status = http.StatusNotFound
		case "activation_conflict", "conflict":
			status = http.StatusConflict
		case "rate_limited":
			status = http.StatusTooManyRequests
		case "invalid_response":
			status = http.StatusBadGateway
		case "issuer_unavailable", "unavailable", "secure_store_unavailable", "state_unavailable", "controller_unavailable", "compensation_failed", "management_closing", "pending":
			status = http.StatusServiceUnavailable
		}
	}
	writeJSON(w, status, problem{Code: code, Error: err.Error()})
}
