package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// RegisterPush associates this paired device with a push provider token.
func (c *Client) RegisterPush(platform, provider, token string) error {
	return c.registerPush(platform, provider, token, "", nil)
}

// RegisterPushWithStatus also reports the desktop's local delivery configuration.
// Older desktops accept the registration but omit status.
func (c *Client) RegisterPushWithStatus(platform, provider, token string) (string, error) {
	return c.pushStatus(platform, provider, token, nil)
}

// RegisterFilteredPush requests a comma-separated set of muted categories.
// The delivery status has an |unfiltered suffix if the desktop accepted
// the token without confirming the requested category choices.
func (c *Client) RegisterFilteredPush(platform, provider, token, muted string) (string, error) {
	return c.pushStatus(platform, provider, token, &muted)
}

func (c *Client) pushStatus(platform, provider, token string, muted *string) (string, error) {
	var status struct {
		Delivery string  `json:"delivery"`
		Muted    *string `json:"muted"`
	}
	query := "?status=1"
	if muted != nil {
		query += "&muted=" + url.QueryEscape(*muted)
	}
	if err := c.registerPush(platform, provider, token, query, &status); err != nil {
		return "", err
	}
	switch status.Delivery {
	case "configured", "push_unavailable", "notifications_disabled":
	default:
		status.Delivery = "unknown"
	}
	if muted != nil && (status.Muted == nil || *status.Muted != *muted) {
		return status.Delivery + "|unfiltered", nil
	}
	return status.Delivery, nil
}

func (c *Client) registerPush(platform, provider, token, query string, output any) error {
	ctx, cancel := context.WithTimeout(context.Background(), defaultTimeout)
	defer cancel()
	return c.do(ctx, http.MethodPut, "/v1/push/registration"+query, map[string]string{
		"platform": platform, "provider": provider, "token": token,
	}, output)
}

// IsExchangeRefused reports that the desktop answered a device-session
// exchange with a definitive refusal (a 4xx: the credential is already a
// device session, or the desktop predates the endpoint). Transport failures,
// timeouts and server errors are not refusals: the exchange should be
// retried later rather than given up on.
func IsExchangeRefused(err error) bool {
	var api *apiError
	return errors.As(err, &api) && api.StatusCode >= 400 && api.StatusCode < 500
}

// ExchangeDeviceSession trades the owner credential a phone received from a
// pre-device-session pairing for its own scoped device session, returning the
// new token. The caller stores it in place of the old one. An error (including
// 403 when the credential is already a device session) means keep the current
// credential.
func (c *Client) ExchangeDeviceSession(name string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), defaultTimeout)
	defer cancel()
	var response struct {
		Token string `json:"token"`
	}
	if err := c.do(ctx, http.MethodPost, "/v1/devices/session", map[string]string{"name": name, "kind": "mobile"}, &response); err != nil {
		return "", err
	}
	if response.Token == "" {
		return "", fmt.Errorf("the desktop returned no device credential")
	}
	return response.Token, nil
}

// PushRegistrationMissing reports only an explicit negative response.
// Older desktops lack this GET route; retain the usual refresh schedule.
func (c *Client) PushRegistrationMissing() (bool, error) {
	ctx, cancel := pushContext()
	defer cancel()
	var result struct {
		Registered *bool `json:"registered"`
	}
	status, err := c.doWithStatus(ctx, http.MethodGet, "/v1/push/registration", nil, &result)
	if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if result.Registered == nil {
		return false, fmt.Errorf("missing push registration status")
	}
	return !*result.Registered, nil
}

// UnregisterPush removes this paired device's push registration.
func (c *Client) UnregisterPush() error {
	ctx, cancel := context.WithTimeout(context.Background(), defaultTimeout)
	defer cancel()
	return c.do(ctx, http.MethodDelete, "/v1/push/registration", nil, nil)
}

type pushDelivery struct {
	ID        int64           `json:"id"`
	EventType string          `json:"event_type"`
	CreatedAt string          `json:"created_at"`
	Payload   json.RawMessage `json:"payload"`
}

// pushContext leaves five seconds for a relay after a hung direct attempt,
// within the Android service/receiver's nine-second lifetime.
func pushContext() (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	return context.WithValue(ctx, directAttemptTimeoutKey{}, 3*time.Second), cancel
}

// FetchNotificationsAfter returns an ascending page of deliveries as a JSON
// array, flattening the event payload into title, message and string data.
func (c *Client) FetchNotificationsAfter(afterID int64, limit int) (string, error) {
	ctx, cancel := pushContext()
	defer cancel()
	var deliveries []pushDelivery
	path := "/v1/notifications?after_id=" + strconv.FormatInt(afterID, 10) + "&limit=" + strconv.Itoa(limit)
	if err := c.get(ctx, path, &deliveries); err != nil {
		return "", err
	}
	type notification struct {
		ID        int64             `json:"id"`
		EventType string            `json:"event_type"`
		Title     string            `json:"title"`
		Message   string            `json:"message"`
		Data      map[string]string `json:"data"`
		CreatedAt string            `json:"created_at"`
	}
	items := make([]notification, 0, len(deliveries))
	for _, delivery := range deliveries {
		var item notification
		if len(delivery.Payload) > 0 {
			if err := json.Unmarshal(delivery.Payload, &item); err != nil {
				return "", fmt.Errorf("decode notification payload: %w", err)
			}
		}
		item.ID, item.EventType, item.CreatedAt = delivery.ID, delivery.EventType, delivery.CreatedAt
		if item.Data == nil {
			item.Data = map[string]string{}
		}
		items = append(items, item)
	}
	encoded, err := json.Marshal(items)
	if err != nil {
		return "", fmt.Errorf("encode notifications: %w", err)
	}
	return string(encoded), nil
}

// LatestNotificationID returns the highest delivery ID, or zero when the
// desktop has no deliveries.
func (c *Client) LatestNotificationID() (int64, error) {
	ctx, cancel := pushContext()
	defer cancel()
	// Start near the end of the history. The first page is ordered by
	// update time, so a batch of late completions can hide newer IDs.
	// Continue in ID order using the existing desktop pagination API.
	const pageSize = 50
	path := "/v1/notifications?limit=" + strconv.Itoa(pageSize)
	var latest int64
	for {
		var page []struct {
			ID int64 `json:"id"`
		}
		if err := c.get(ctx, path, &page); err != nil {
			return 0, err
		}
		before := latest
		for _, d := range page {
			latest = max(latest, d.ID)
		}
		if len(page) < pageSize {
			return latest, nil
		}
		if latest <= before {
			return 0, fmt.Errorf("notification cursor did not advance after %d", before)
		}
		path = "/v1/notifications?after_id=" + strconv.FormatInt(latest, 10) + "&limit=" + strconv.Itoa(pageSize)
	}
}

// FiresaleAction starts or stops the firesale for an announcement.
func (c *Client) FiresaleAction(announcementKey, action string) error {
	ctx, cancel := pushContext()
	defer cancel()
	return c.do(ctx, http.MethodPost, "/v1/reset-signals/firesale", map[string]string{
		"announcement_key": announcementKey, "action": action,
	}, nil)
}
