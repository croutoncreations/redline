package core

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// NotificationActionGate is called synchronously after the delivery fetch and
// before mutation. Native callers check that the same pairing is still saved.
// This exact interface must be declared here for gomobile proxying.
type NotificationActionGate interface{ Allowed() bool }

// PerformNotificationAction re-fetches the authenticated delivery and derives
// its target locally. Push metadata never supplies an account, URL or command.
// One eight-second push budget covers BOTH fetch and action, with no retry.
func (c *Client) PerformNotificationAction(deliveryID int64, action string, gate NotificationActionGate) error {
	if deliveryID <= 0 || deliveryID > 9007199254740991 || (action != "start" && action != "stop" && action != "queue") || gate == nil || !gate.Allowed() {
		return errors.New("notification action unavailable")
	}
	ctx, cancel := pushContext()
	defer cancel()
	ctx, route := withRoute(ctx)
	var deliveries []pushDelivery
	path := "/v1/notifications?after_id=" + strconv.FormatInt(deliveryID-1, 10) + "&limit=1"
	if err := c.get(ctx, path, &deliveries); err != nil {
		return err
	}
	if len(deliveries) != 1 || deliveries[0].ID != deliveryID {
		return errors.New("notification delivery unavailable")
	}
	delivery := deliveries[0]
	created, err := time.Parse(time.RFC3339Nano, delivery.CreatedAt)
	if err != nil || created.After(c.now().Add(5*time.Minute)) || c.now().Sub(created) > 24*time.Hour {
		return errors.New("notification action expired")
	}
	var payload struct {
		Data map[string]string `json:"data"`
	}
	if json.Unmarshal(delivery.Payload, &payload) != nil {
		return errors.New("invalid notification delivery")
	}
	// Use the route that fetched the delivery. A lost response to a mutation
	// is uncertain; replaying it on the other route could start a second sale.
	actionClient := *c
	if route.relayed {
		actionClient.baseURL = ""
	} else {
		actionClient.relay, actionClient.relayFull = nil, nil
	}
	if action == "queue" {
		// The Mac only supplies an ID for one important proposal that did
		// not require review. Recheck the policy on the Mac by omitting
		// "reviewed", "now" and all prompt/profile overrides.
		id := payload.Data["followup_id"]
		if delivery.EventType != "followup.proposed" || payload.Data["push"] != "true" || payload.Data["count"] != "1" ||
			id == "" || id == "." || id == ".." || len(id) > 512 || strings.Contains(id, "/") ||
			strings.IndexFunc(id, unicode.IsSpace) >= 0 || !gate.Allowed() {
			return errors.New("notification action unavailable")
		}
		return actionClient.do(ctx, http.MethodPost, "/v1/followups/"+url.PathEscape(id)+"/queue", struct{}{}, nil)
	}
	actual, target, duration, manual := notificationFiresaleAction(delivery.EventType, payload.Data)
	if actual != action || target == "" || !gate.Allowed() {
		return errors.New("notification action unavailable")
	}
	if !manual {
		return actionClient.do(ctx, http.MethodPost, "/v1/reset-signals/firesale", map[string]string{"announcement_key": target, "action": action}, nil)
	}
	if action == "stop" {
		return actionClient.do(ctx, http.MethodDelete, "/v1/firesales/"+url.PathEscape(target), nil, nil)
	}
	return actionClient.do(ctx, http.MethodPost, "/v1/firesales", map[string]string{"account": target, "until": duration}, nil)
}

func notificationFiresaleAction(event string, data map[string]string) (action, target, duration string, manual bool) {
	switch {
	case event == "firesale.started" && data["trigger"] == "manual":
		action, target, manual = "stop", data["account"], true
	case event == "reset.announced" && (data["kind"] == "PROMISED" || data["kind"] == "SCHEDULED") && data["retracted"] != "true":
		action, target = "start", data["key"]
		if data["manual_account"] != "" {
			target, manual, duration = data["manual_account"], true, data["manual_for"]
			if duration == "" {
				duration = "15m"
			}
			if duration != "15m" && duration != "2h" && duration != "weekly_reset" {
				return "", "", "", false
			}
		}
	case event == "firesale.started":
		action, target = "stop", data["announcement_key"]
	default:
		return "", "", "", false
	}
	if strings.TrimSpace(target) != target || len(target) > 512 || strings.ContainsAny(target, "\r\n") {
		return "", "", "", false
	}
	return
}

// AccountRefusalReason exposes only a desktop's bounded 400/404/409 explanation,
// never transport errors (which may contain URLs) or credential/auth diagnostics.
func AccountRefusalReason(err error) string {
	var api *apiError
	if !errors.As(err, &api) || (api.StatusCode != 400 && api.StatusCode != 404 && api.StatusCode != 409) {
		return ""
	}
	message := strings.TrimSpace(strings.TrimPrefix(api.Message, "account conflict: "))
	if len(message) > 2048 {
		return "The Mac refused this account change. Check the account on the Mac."
	}
	return message
}
