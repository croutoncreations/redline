package api

import (
	"net/http"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/discovery"
	"github.com/croutoncreations/redline/internal/duet"
)

const harnessCatalogTTL = 5 * time.Minute

func (s *Server) profileOptions(w http.ResponseWriter, r *http.Request) {
	refresh := strings.EqualFold(r.URL.Query().Get("refresh"), "true")
	s.catalogMu.Lock()

	if refresh || s.catalogAt.IsZero() || s.now().Sub(s.catalogAt) >= harnessCatalogTTL {
		s.catalog = s.discovery.Discover(r.Context())
		s.catalogAt = s.now()
	}
	catalog := s.catalog
	s.catalogMu.Unlock()
	// Discovery must not interact with the app or refresh its usage.
	for id, p := range s.config.Providers {
		if !p.IsDuet() || duet.Expired(s.now()) {
			continue
		}
		h := discovery.Harness{ID: "duet", Installed: runtime.GOOS == "darwin", Label: "Claude Duet (opt-in beta, macOS only)"}
		status := s.usageSources.Status(id)
		if h.Installed && status.LastError == "" && s.liveAccountStatus(id, p, status.Reason, status.LastError) == "ok" {
			h.Authentication = "authenticated"
		} else {
			h.Error = duet.Guidance
		}
		catalog.Harnesses = append(slices.Clone(catalog.Harnesses), h)
		break
	}
	writeJSON(w, http.StatusOK, catalog)
}
