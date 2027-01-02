package api

import (
	"context"
	"net/http"
	"path"
	"strings"
)

// iOS uses a distinct namespace rather than a header older desktops would
// ignore. This is a product data filter, not a replacement for authentication.
type iosScopeKey struct{}

func withIOSScope(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), iosScopeKey{}, true))
}
func iosScopedContext(ctx context.Context) bool { return ctx.Value(iosScopeKey{}) == true }
func iosScoped(r *http.Request) bool            { return iosScopedContext(r.Context()) }
func iosRestricted(provider string) bool {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "", "claude", "duet", "anthropic", "anthropic-api-credits", "openai-api-credits", "muse":
		return true
	}
	return false
}
func (s *Server) iosAllowedAccount(id string) bool {
	p, ok := s.cfg().Providers[id]
	return ok && !iosRestricted(p.Provider)
}

// Only audited routes may use this namespace. Match the same ServeMux
// pattern used for dispatch so new endpoints cannot opt in implicitly.
func (s *Server) serveIOS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	// Reject noncanonical paths before ServeMux can redirect the rewritten URL
	// into a legacy route. Account and job IDs are single path components.
	if path.Clean(r.URL.Path) != r.URL.Path || strings.Contains(strings.ToLower(r.URL.EscapedPath()), "%2f") {
		http.NotFound(w, r)
		return
	}
	r = withIOSScope(r.Clone(r.Context()))
	r.URL.Path = "/v1" + strings.TrimPrefix(r.URL.Path, "/v1/ios")
	r.URL.RawPath = ""
	_, pattern := s.mux.Handler(r)
	// Follow-ups are an optional extension absent from this desktop. Keep
	// returning 404 (InboxService.unsupported) until there are scoped
	// handlers for its jobs, runs, settings and notification actions.
	switch pattern {
	case "POST /v1/scheduler/enable", "POST /v1/scheduler/disable",
		"GET /v1/dashboard", "GET /v1/dashboard/events", "GET /v1/metrics/efficiency", "GET /v1/resets",
		"GET /v1/accounts", "POST /v1/accounts", "PATCH /v1/accounts/{account}", "DELETE /v1/accounts/{account}",
		"GET /v1/tasks", "POST /v1/tasks/{task}/{control}", "POST /v1/tasks/{task}/dispatch",
		"GET /v1/runs", "GET /v1/runs/{run}/events", "GET /v1/runs/{run}/logs", "POST /v1/runs/{run}/read", "POST /v1/runs/read-all",
		"GET /v1/firesales", "POST /v1/firesales", "DELETE /v1/firesales/{account}", "POST /v1/reset-signals/firesale",
		"GET /v1/notifications", "POST /v1/notifications/test", "PUT /v1/push/registration", "DELETE /v1/push/registration", "POST /v1/devices/session":
	case "GET /v1/accounts/discover/{provider}":
		if r.URL.Path != "/v1/accounts/discover/codex" {
			http.NotFound(w, r)
			return
		}
	case "GET /v1/providers/{provider}/candidates", "POST /v1/providers/{provider}/refresh", "POST /v1/providers/{provider}/{control}":
		parts := strings.Split(r.URL.Path, "/")
		if len(parts) != 5 || !s.iosAllowedAccount(parts[3]) {
			http.NotFound(w, r)
			return
		}
	default:
		http.NotFound(w, r)
		return
	}
	s.mux.ServeHTTP(w, r)
}

// The global switch would also start jobs the phone cannot see. Recheck
// after each stream update and again when processing the command.
func (s *Server) iosGlobalScheduling(ctx context.Context) bool {
	cfg := s.cfg()
	for _, p := range cfg.Providers {
		if iosRestricted(p.Provider) {
			return false
		}
	}
	tasks, err := s.store.ListTasks(ctx)
	if err != nil {
		return false
	}
	visible, err := s.iosTaskAccounts(ctx, tasks)
	return err == nil && len(tasks) == len(visible)
}
