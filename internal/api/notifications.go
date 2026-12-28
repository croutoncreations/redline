package api

import (
	"net/http"
	"sort"
	"strings"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/notification"
)

func (s *Server) testNotification(w http.ResponseWriter, r *http.Request) {
	if !requireOwner(w, r) {
		return
	}
	var body *struct {
		Event    string `json:"event"`
		Provider string `json:"provider"`
		Push     bool   `json:"push"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
		return
	}
	if body == nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: "request body must be an object"})
		return
	}
	if body.Event == "" {
		body.Event = domain.EventResetExpiring
	}
	explicitProvider := body.Provider != ""
	if body.Provider == "" {
		ids := make([]string, 0, len(s.cfg().Providers))
		for id := range s.cfg().Providers {
			if !iosScoped(r) || s.iosAllowedAccount(id) {
				ids = append(ids, id)
			}
		}
		sort.Strings(ids)
		if len(ids) > 0 {
			body.Provider = ids[0]
		}
		for _, id := range ids {
			if strings.EqualFold(s.cfg().Providers[id].Provider, "codex") {
				body.Provider = id
				break
			}
		}
	}
	if iosScoped(r) && (!s.iosAllowedAccount(body.Provider) || body.Event != domain.EventResetAnnounced) {
		http.NotFound(w, r)
		return
	}
	provider, ok := s.cfg().Providers[body.Provider]
	if !ok {
		writeJSON(w, http.StatusBadRequest, problem{Error: "provider is not configured"})
		return
	}
	sampleAccount := body.Provider
	if body.Event == domain.EventResetAnnounced && !explicitProvider {
		sampleAccount = ""
	}
	event, err := notification.Sample(body.Event, sampleAccount, provider.Provider, s.now())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
		return
	}
	if !s.cfg().Notifications.Enabled {
		writeJSON(w, http.StatusConflict, problem{Error: "notifications are disabled; set notifications.enabled: true in your config (command may be empty for native Mac alerts)"})
		return
	}
	service, ok := s.notifier.(notification.Service)
	if !ok {
		service = configuredNotifier(s.cfg(), s.store, s.now)
		defer service.Push.Close()
	}
	var delivery domain.NotificationDelivery
	if body.Push {
		delivery, err = service.TestPush(r.Context(), event)
	} else {
		delivery, err = service.Test(r.Context(), event)
	}
	if err != nil && delivery.ID == 0 {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, delivery)
}
