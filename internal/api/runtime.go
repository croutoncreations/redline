package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/hermes"
)

func (s *Server) discoverRuntimeImports(w http.ResponseWriter, _ *http.Request) {
	result := make([]domain.RuntimeConnection, 0, 1)
	if connection, err := hermes.DiscoverDesktopConnection(); err == nil {
		result = append(result, connection)
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) listRuntimeConnections(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListRuntimeConnections(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	if items == nil {
		items = []domain.RuntimeConnection{}
	}
	for i := range items {
		items[i] = runtimeConnectionFor(r, items[i])
	}
	writeJSON(w, http.StatusOK, items)
}

// runtimeConnectionFor hides callback_store from a paired device. The store is
// opaque JSON forwarded to Growth Bot and may hold a credential or a status
// URL that finishes the run. The owner still reads and writes the stored value.
func runtimeConnectionFor(r *http.Request, item domain.RuntimeConnection) domain.RuntimeConnection {
	if isPairedDevice(r) {
		item.CallbackStore = ""
	}
	return item
}

type runtimeConnectionCreate struct {
	ID                string          `json:"id"`
	Runtime           string          `json:"runtime"`
	Transport         string          `json:"transport"`
	URL               string          `json:"url"`
	CredentialSource  string          `json:"credential_source"`
	CredentialRef     string          `json:"credential_ref"`
	DesktopConfigPath string          `json:"desktop_config_path"`
	CallbackBaseURL   string          `json:"callback_base_url"`
	TimeoutSeconds    int             `json:"timeout_seconds"`
	CallbackStore     json.RawMessage `json:"callback_store"`
	MaxConcurrentRuns int             `json:"max_concurrent_runs"`
	// CreatedAt is accepted so Hermes Desktop import can POST the discovery
	// object unchanged. The stored timestamp stays server-owned.
	CreatedAt string `json:"created_at"`
}

func (s *Server) createRuntimeConnection(w http.ResponseWriter, r *http.Request) {
	var request runtimeConnectionCreate
	if err := decodeJSON(r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
		return
	}
	storeJSON, err := encodeCallbackStore(request.CallbackStore)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: "callback_store must be JSON"})
		return
	}
	item := domain.RuntimeConnection{
		ID: request.ID, Runtime: request.Runtime, Transport: request.Transport, URL: request.URL,
		CredentialSource: request.CredentialSource, CredentialRef: request.CredentialRef,
		DesktopConfigPath: request.DesktopConfigPath, CallbackBaseURL: request.CallbackBaseURL,
		TimeoutSeconds: request.TimeoutSeconds, CallbackStore: storeJSON,
		MaxConcurrentRuns: request.MaxConcurrentRuns, CreatedAt: s.now().UTC(),
	}
	if isPairedDevice(r) && !deviceMayCreateRuntimeConnection(item) {
		writeJSON(w, http.StatusForbidden, problem{Error: runtimeCredentialOwnerOnly})
		return
	}
	if item.MaxConcurrentRuns == 0 {
		item.MaxConcurrentRuns = 1
	}
	if err := s.store.CreateRuntimeConnection(r.Context(), item, item.CreatedAt); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, runtimeConnectionFor(r, item))
}

func (s *Server) getRuntimeConnection(w http.ResponseWriter, r *http.Request) {
	item, err := s.store.GetRuntimeConnection(r.Context(), r.PathValue("connection"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, runtimeConnectionFor(r, item))
}

type runtimeConnectionUpdate struct {
	Runtime           *string         `json:"runtime"`
	Transport         *string         `json:"transport"`
	URL               *string         `json:"url"`
	CredentialSource  *string         `json:"credential_source"`
	CredentialRef     *string         `json:"credential_ref"`
	DesktopConfigPath *string         `json:"desktop_config_path"`
	CallbackBaseURL   *string         `json:"callback_base_url"`
	TimeoutSeconds    *int            `json:"timeout_seconds"`
	CallbackStore     json.RawMessage `json:"callback_store"`
	MaxConcurrentRuns *int            `json:"max_concurrent_runs"`
}

// isPairedDevice reports a device-scoped principal. Requests that carry no
// principal (no API token configured) are not restricted here.
func isPairedDevice(r *http.Request) bool {
	p := requestPrincipal(r)
	return p.valid() && !p.owner
}

// runtimeCredentialOwnerOnly explains why a paired device cannot aim a
// connection's stored credential or completion route somewhere new. A
// connection's URL together with its credential source decides where a Gateway
// secret is sent. For Grok Bot, callback_base_url and callback_store decide
// who may finish the run, so a lost or compromised paired device must not be
// able to redirect either destination.
const runtimeCredentialOwnerOnly = "pointing a runtime connection at a URL, credential, or callback destination requires the owner API bearer token"

// deviceMayCreateRuntimeConnection allows a paired device to add only the
// Hermes Desktop import, which carries no credential reference and is
// resolved from the local Desktop configuration.
func deviceMayCreateRuntimeConnection(item domain.RuntimeConnection) bool {
	if item.CredentialSource != "hermes_desktop" || item.CredentialRef != "" {
		return false
	}
	// A Hermes import must not park a Grok Bot completion destination that a
	// later conversion could activate without the owner choosing it.
	if strings.TrimSpace(item.CallbackBaseURL) != "" || strings.TrimSpace(item.CallbackStore) != "" {
		return false
	}
	discovered, err := hermes.DiscoverDesktopConnection()
	return err == nil && strings.TrimSpace(item.URL) == discovered.URL &&
		(item.DesktopConfigPath == "" || item.DesktopConfigPath == discovered.DesktopConfigPath)
}

func (u runtimeConnectionUpdate) changesCredentialRouting(current domain.RuntimeConnection) bool {
	changed := func(next *string, now string) bool { return next != nil && *next != now }
	if changed(u.Transport, current.Transport) || changed(u.URL, current.URL) ||
		changed(u.CredentialSource, current.CredentialSource) || changed(u.CredentialRef, current.CredentialRef) ||
		changed(u.DesktopConfigPath, current.DesktopConfigPath) ||
		changed(u.CallbackBaseURL, current.CallbackBaseURL) {
		return true
	}
	// A paired device may not set, replace, or clear the polling destination.
	return len(u.CallbackStore) > 0 && string(u.CallbackStore) != "null"
}

func (s *Server) updateRuntimeConnection(w http.ResponseWriter, r *http.Request) {
	var request runtimeConnectionUpdate
	if err := decodeJSON(r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
		return
	}
	item, err := s.store.GetRuntimeConnection(r.Context(), r.PathValue("connection"))
	if err != nil {
		writeError(w, err)
		return
	}
	checked := item
	if isPairedDevice(r) && request.changesCredentialRouting(item) {
		writeJSON(w, http.StatusForbidden, problem{Error: runtimeCredentialOwnerOnly})
		return
	}
	if request.Runtime != nil {
		item.Runtime = *request.Runtime
	}
	if request.Transport != nil {
		item.Transport = *request.Transport
	}
	if request.URL != nil {
		item.URL = *request.URL
	}
	if request.CredentialSource != nil {
		item.CredentialSource = *request.CredentialSource
	}
	if request.CredentialRef != nil {
		item.CredentialRef = *request.CredentialRef
	}
	if request.DesktopConfigPath != nil {
		item.DesktopConfigPath = *request.DesktopConfigPath
	}
	if request.CallbackBaseURL != nil {
		item.CallbackBaseURL = *request.CallbackBaseURL
	}
	if request.TimeoutSeconds != nil {
		item.TimeoutSeconds = *request.TimeoutSeconds
	}
	if len(request.CallbackStore) > 0 && string(request.CallbackStore) != "null" {
		encoded, err := encodeCallbackStore(request.CallbackStore)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, problem{Error: "callback_store must be JSON"})
			return
		}
		item.CallbackStore = encoded
	}
	if request.MaxConcurrentRuns != nil {
		item.MaxConcurrentRuns = *request.MaxConcurrentRuns
	}
	if item.MaxConcurrentRuns == 0 {
		item.MaxConcurrentRuns = 1
	}
	// Write only if the row still matches the copy this request read. Otherwise
	// an overlapping update could restore an older callback destination or
	// concurrency limit.
	err = s.store.UpdateRuntimeConnectionIfRoutingUnchanged(r.Context(), item, checked)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, runtimeConnectionFor(r, item))
}

func (s *Server) deleteRuntimeConnection(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteRuntimeConnection(r.Context(), r.PathValue("connection")); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) discoverRuntimeConnection(w http.ResponseWriter, r *http.Request) {
	var options hermes.DiscoveryOptions
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &options); err != nil {
			writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
			return
		}
	}
	item, err := s.store.GetRuntimeConnection(r.Context(), r.PathValue("connection"))
	if err != nil {
		writeError(w, err)
		return
	}
	if item.Runtime != "hermes" {
		writeJSON(w, http.StatusBadRequest, problem{Error: "runtime discovery is not supported"})
		return
	}
	result, err := s.hermes.Discover(r.Context(), item)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result.View(options))
}

func (s *Server) listRuntimeJobs(w http.ResponseWriter, r *http.Request) {
	item, ok := s.hermesRuntimeConnection(w, r)
	if !ok {
		return
	}
	jobs, err := s.hermes.ListJobs(r.Context(), item)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, jobs)
}

func (s *Server) triggerRuntimeJob(w http.ResponseWriter, r *http.Request) {
	item, ok := s.hermesRuntimeConnection(w, r)
	if !ok {
		return
	}
	job, err := s.hermes.TriggerJob(r.Context(), item, r.PathValue("job"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) hermesRuntimeConnection(w http.ResponseWriter, r *http.Request) (domain.RuntimeConnection, bool) {
	item, err := s.store.GetRuntimeConnection(r.Context(), r.PathValue("connection"))
	if err != nil {
		writeError(w, err)
		return domain.RuntimeConnection{}, false
	}
	if item.Runtime != "hermes" {
		writeJSON(w, http.StatusBadRequest, problem{Error: "runtime jobs are only supported for Hermes"})
		return domain.RuntimeConnection{}, false
	}
	return item, true
}

func (s *Server) listAgentContexts(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListAgentContexts(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	if items == nil {
		items = []domain.AgentContext{}
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) createAgentContext(w http.ResponseWriter, r *http.Request) {
	var item domain.AgentContext
	if err := decodeJSON(r, &item); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
		return
	}
	if _, err := s.store.GetRuntimeConnection(r.Context(), item.RuntimeConnectionID); err != nil {
		writeError(w, err)
		return
	}
	item.CreatedAt = s.now().UTC()
	// The store applies these to its own copy, so the response needs them too.
	if item.SessionMode == "" {
		item.SessionMode = "isolated"
	}
	if item.MaxConcurrentRuns == 0 {
		item.MaxConcurrentRuns = 1
	}
	if err := s.store.CreateAgentContext(r.Context(), item, item.CreatedAt); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) getAgentContext(w http.ResponseWriter, r *http.Request) {
	item, err := s.store.GetAgentContext(r.Context(), r.PathValue("context"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

type agentContextUpdate struct {
	RuntimeConnectionID *string `json:"runtime_connection_id"`
	Profile             *string `json:"profile"`
	Agent               *string `json:"agent"`
	Project             *string `json:"project"`
	WorkingDirectory    *string `json:"working_directory"`
	SessionMode         *string `json:"session_mode"`
	MaxConcurrentRuns   *int    `json:"max_concurrent_runs"`
}

func (s *Server) updateAgentContext(w http.ResponseWriter, r *http.Request) {
	var request agentContextUpdate
	if err := decodeJSON(r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
		return
	}
	item, err := s.store.GetAgentContext(r.Context(), r.PathValue("context"))
	if err != nil {
		writeError(w, err)
		return
	}
	if request.RuntimeConnectionID != nil {
		item.RuntimeConnectionID = *request.RuntimeConnectionID
	}
	if request.Profile != nil {
		item.Profile = *request.Profile
	}
	if request.Agent != nil {
		item.Agent = *request.Agent
	}
	if request.Project != nil {
		item.Project = *request.Project
	}
	if request.WorkingDirectory != nil {
		item.WorkingDirectory = *request.WorkingDirectory
	}
	if request.SessionMode != nil {
		item.SessionMode = *request.SessionMode
	}
	if request.MaxConcurrentRuns != nil {
		item.MaxConcurrentRuns = *request.MaxConcurrentRuns
	}
	if item.MaxConcurrentRuns == 0 {
		item.MaxConcurrentRuns = 1
	}
	if _, err := s.store.GetRuntimeConnection(r.Context(), item.RuntimeConnectionID); err != nil {
		writeError(w, err)
		return
	}
	if err := s.store.UpdateAgentContext(r.Context(), item); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) deleteAgentContext(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteAgentContext(r.Context(), r.PathValue("context")); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
