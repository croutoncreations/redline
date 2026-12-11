package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/croutoncreations/redline/internal/store"
)

func (s *Server) getDigest(w http.ResponseWriter, r *http.Request) {
	s.sweepFollowups(r.Context())
	generatedAt := s.now().UTC().Format(time.RFC3339Nano)
	digest, err := s.store.RunDigest(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	digest.GeneratedAt = generatedAt
	digest.CacheScope = s.digestCacheScope
	writeJSON(w, http.StatusOK, digest)
}

func (s *Server) checkDigest(w http.ResponseWriter, r *http.Request) {
	var request struct {
		ThroughSequence *int64  `json:"through_sequence"`
		CacheScope      *string `json:"cache_scope"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
		return
	}
	if request.CacheScope != nil && *request.CacheScope != s.digestCacheScope {
		writeJSON(w, http.StatusConflict, problem{Error: "digest belongs to another server instance; refresh before acknowledging"})
		return
	}
	if request.ThroughSequence == nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: "through_sequence is required"})
		return
	}
	if err := s.store.AcknowledgeDigest(r.Context(), *request.ThroughSequence, s.now()); err != nil {
		if errors.Is(err, store.ErrDigestSequence) {
			writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
			return
		}
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"checked": true})
}
