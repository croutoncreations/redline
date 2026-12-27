package api

import (
	"net/http"
	"sync"
)

// Match NotificationCategory in RedlineKit. These switches affect presentation
// on this Mac only. Never accept arbitrary UserDefaults keys from clients.
var macAlertDefaults = map[string]bool{
	"banked_resets": true, "reset_announcements": true, "accounts": true,
	"job_failed": true, "scheduler_errors": false, "firesales": true,
	"job_started": true, "job_completed": true,
}

type macAlertSettings struct {
	mu   sync.Mutex
	demo map[string]bool
}

func (s *Server) macAlerts(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	prefs := &s.macAlertSettings
	if prefs.demo == nil {
		p := requestPrincipal(r)
		allowed := false
		if loopbackRemote(r.RemoteAddr) && loopbackHost(r.Host) {
			allowed = p.owner
			if !allowed && p.deviceID != "" {
				var err error
				allowed, err = s.store.IsLocalDashboardSession(r.Context(), p.deviceID)
				if err != nil {
					writeJSON(w, 500, problem{Error: "Could not verify the local dashboard session."})
					return
				}
			}
		}
		if !allowed {
			writeJSON(w, 403, problem{Error: "Open the dashboard from the Redline menu on this Mac to manage alerts."})
			return
		}
	}
	var change struct {
		Category string `json:"category"`
		Enabled  *bool  `json:"enabled"`
	}
	if r.Method == http.MethodPatch {
		if err := decodeJSON(r, &change); err != nil {
			writeJSON(w, 400, problem{Error: "Expected a notification category and a boolean enabled value."})
			return
		}
		if _, ok := macAlertDefaults[change.Category]; !ok || change.Enabled == nil {
			writeJSON(w, 400, problem{Error: "Choose an existing alert and turn it on or off."})
			return
		}
	}
	prefs.mu.Lock()
	defer prefs.mu.Unlock()
	if prefs.demo != nil {
		if change.Enabled != nil {
			prefs.demo[change.Category] = *change.Enabled
		}
		writeJSON(w, 200, prefs.demo)
		return
	}
	values, err := macPreferences(change.Category, change.Enabled)
	if err != nil {
		writeJSON(w, 503, problem{Error: err.Error()})
		return
	}
	writeJSON(w, 200, values)
}
