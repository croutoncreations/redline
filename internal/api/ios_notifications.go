package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/resetsignal"
)

// Apply the same decision before a push wake and before fetching its text.
// Announcements are global Codex events. Their account field names a public
// source, not the desktop account. A sample may still target a manual action.
func (s *Server) iosNotificationAllowed(ctx context.Context, e domain.NotificationEvent) bool {
	if id := e.Data["manual_account"]; id != "" && !s.iosAllowedAccount(id) {
		return false
	}
	if e.ProviderAccountID != "" && !s.iosAllowedAccount(e.ProviderAccountID) {
		return false
	}
	if e.TaskID != "" && !s.iosAllowedTask(ctx, e.TaskID) {
		return false
	}
	if e.RunID != "" && !s.iosAllowedRun(ctx, e.RunID) {
		return false
	}
	if e.Type == domain.EventResetAnnounced {
		return true
	}
	// notifyResetFiresale puts the public announcer in account. Require
	// the validated local account for both start and end events.
	if (e.Type == domain.EventFiresaleStarted || e.Type == domain.EventFiresaleEnded) && e.Data["trigger"] == "reset_announcement" {
		return e.ProviderAccountID != ""
	}
	if id := e.Data["account"]; id != "" && !s.iosAllowedAccount(id) {
		return false
	}
	return e.ProviderAccountID != "" || e.RunID != "" || e.TaskID != ""
}

// Build alert text from the event facts instead of forwarding post excerpts.
// Keep the action key, timing, uncertainty, source URL and tracker attribution.
func iosAnnouncement(e domain.NotificationEvent) domain.NotificationEvent {
	data := e.Data
	// A sample quotes no post: its text is Redline's own, and rebuilding it
	// from facts would make it read like a real reset.
	if data["quote"] == "" || data["test"] == "true" {
		return e
	}
	a := resetsignal.Announcement{Kind: resetsignal.Kind(data["kind"]), Account: data["account"], Feeds: strings.Split(data["feeds"], ","), Attribution: data["attribution"], WindowCertainty: resetsignal.WindowCertainty(data["window_certainty"])}
	if end, err := time.Parse(time.RFC3339, data["window_end"]); err == nil {
		a.WindowEnd = &end
	}
	e.Message = a.Notification(e.OccurredAt, data["retracted"] == "true").Message
	if data["firesale_action"] == "start" {
		e.Message += firesaleInvitation
	}
	delete(data, "quote")
	delete(data, "quote_source")
	return e
}

// Read past hidden rows before applying the page size. Otherwise a page of
// excluded events can permanently strand later eligible notifications.
func (s *Server) mobileDeliveries(ctx context.Context, after int64, limit int) ([]domain.NotificationDelivery, error) {
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 200)
	out := make([]domain.NotificationDelivery, 0, limit)
	for {
		page, err := s.store.ListNotificationDeliveriesAfter(ctx, after, 200)
		if err != nil {
			return nil, err
		}
		for _, d := range page {
			after = d.ID
			var e domain.NotificationEvent
			if json.Unmarshal(d.Payload, &e) != nil || e.Type != d.EventType || !s.mobileEventAllowed(e) || (iosScopedContext(ctx) && !s.iosNotificationAllowed(ctx, e)) {
				continue
			}
			if e.Type == domain.EventResetAnnounced {
				e = iosAnnouncement(e)
			}
			d.Payload, err = json.Marshal(e)
			if err != nil {
				return nil, err
			}
			d.LastError = ""
			out = append(out, d)
			if len(out) == limit {
				return out, nil
			}
		}
		if len(page) < 200 {
			return out, nil
		}
	}
}

func (s *Server) mobileLatestDelivery(w http.ResponseWriter, r *http.Request) {
	// The phone requests this only to initialize its delivery cursor. No alert
	// contents are required, even if the most recent delivery was scoped out.
	id, err := s.store.LatestNotificationID(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, []map[string]int64{{"id": id}})
}
