package api

import (
	"context"
	"net/http"
	"path"
	"strings"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/domain"
)

// Android shares the desktop job controls. Its telemetry routes are versioned
// separately so an old desktop can never silently return unfiltered readings.
type androidScopeKey struct{}

func androidScoped(ctx context.Context) bool { return ctx.Value(androidScopeKey{}) == true }
func mobileScoped(ctx context.Context) bool  { return androidScoped(ctx) || iosScopedContext(ctx) }

func (s *Server) serveAndroid(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if path.Clean(r.URL.Path) != r.URL.Path || strings.Contains(strings.ToLower(r.URL.EscapedPath()), "%2f") {
		http.NotFound(w, r)
		return
	}
	r = r.Clone(context.WithValue(r.Context(), androidScopeKey{}, true))
	r.URL.Path = "/v1" + strings.TrimPrefix(r.URL.Path, "/v1/android")
	r.URL.RawPath = ""
	_, pattern := s.mux.Handler(r)
	switch pattern {
	case "GET /v1/providers/{provider}/candidates", "GET /v1/accounts", "POST /v1/accounts", "GET /v1/accounts/discover/{provider}", "PATCH /v1/accounts/{account}", "DELETE /v1/accounts/{account}",
		"GET /v1/dashboard", "GET /v1/dashboard/events", "GET /v1/notifications", "GET /v1/metrics/efficiency", "GET /v1/resets",
		"POST /v1/tasks/{task}/dispatch", "POST /v1/providers/{provider}/refresh", "POST /v1/scheduler/enable", "POST /v1/scheduler/disable", "GET /v1/firesales", "POST /v1/firesales", "DELETE /v1/firesales/{account}":
		s.mux.ServeHTTP(w, r)
	default:
		http.NotFound(w, r)
	}
}

func desktopOnlyUsage(p config.Provider) bool {
	return iosRestricted(p.Provider)
}

func mobileReadingAllowed(p config.Provider, snapshot decision.UsageSnapshot) bool {
	if desktopOnlyUsage(p) {
		return false
	}
	if strings.EqualFold(p.Provider, "codex") {
		return (p.CodexAppServer && snapshot.CodexAppServer) || snapshot.Source == "openusage"
	}
	return true
}

// Announcements come from public feeds. Account-specific banked credit
// events need a supported collector, including when replaying past alerts.
func (s *Server) mobileEventAllowed(e domain.NotificationEvent) bool {
	// The desktop constructs these samples from fixed test data, with no provider reading.
	if e.Data["test"] == "true" {
		return true
	}
	for _, id := range []string{e.ProviderAccountID, e.Data["manual_account"]} {
		if id != "" {
			p, ok := s.cfg().Providers[id]
			if !ok || !androidAccountVisible(p.Provider) {
				return false
			}
		}
	}
	switch e.Type {
	case domain.EventResetExpiring, domain.EventResetRedeemed, domain.EventResetRedeemFailed:
		p, ok := s.cfg().Providers[e.ProviderAccountID]
		return ok && p.CodexAppServer && e.Data["collector"] == "codex-app-server"
	case domain.EventRunStarted, domain.EventRunCompleted, domain.EventRunFailed, domain.EventFiresaleStarted, domain.EventFiresaleEnded, domain.EventResetAnnounced:
		return true
	}
	return false
}
