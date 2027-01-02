package api

import (
	"net/http"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/discovery"
	"github.com/croutoncreations/redline/internal/duet"
	"github.com/croutoncreations/redline/internal/muse"
)

const harnessCatalogTTL = 5 * time.Minute

func (s *Server) profileOptions(w http.ResponseWriter, r *http.Request) {
	refresh := strings.EqualFold(r.URL.Query().Get("refresh"), "true")
	// Discovery runs CLIs and can take a while. discoverMu keeps it to one at
	// a time; catalogMu is not held meanwhile, because account changes need it.
	s.discoverMu.Lock()
	s.catalogMu.Lock()
	catalog, discoverer, generation := s.catalog, s.discovery, s.catalogGeneration
	stale := refresh || s.catalogAt.IsZero() || s.now().Sub(s.catalogAt) >= harnessCatalogTTL
	s.catalogMu.Unlock()
	if stale {
		catalog = discoverer.Discover(r.Context())
		s.catalogMu.Lock()
		// A caller that went away killed the discovery commands, so the
		// catalog reports failures that are not the harnesses' own.
		if s.catalogGeneration == generation && r.Context().Err() == nil {
			s.catalog, s.catalogAt = catalog, s.now()
		}
		s.catalogMu.Unlock()
	}
	s.discoverMu.Unlock()
	// Discovery must not interact with the app or refresh its usage.
	for id, p := range s.cfg().Providers {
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
	// Catalog refreshes must never start a Muse session.
	for id, p := range s.cfg().Providers {
		if !p.IsMuse() {
			continue
		}
		h := discovery.Harness{ID: "muse", Label: "Muse personal assistant (beta)", Installed: muse.Installed()}
		status := s.usageSources.Status(id)
		if h.Installed && status.LastError == "" && s.liveAccountStatus(id, p, status.Reason, status.LastError) == "ok" {
			h.Authentication = "authenticated"
		} else {
			h.Error = muse.Guidance
		}
		catalog.Harnesses = append(slices.Clone(catalog.Harnesses), h)
		break
	}
	writeJSON(w, http.StatusOK, catalog)
}
