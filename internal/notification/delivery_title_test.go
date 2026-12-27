package notification_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/notification"
)

type titleRecorder struct{ stored, sent domain.NotificationEvent }

func (r *titleRecorder) CreateNotificationDelivery(_ context.Context, _ string, payload json.RawMessage, _ time.Time) (int64, error) {
	return 1, json.Unmarshal(payload, &r.stored)
}

func (r *titleRecorder) CompleteNotificationDelivery(context.Context, int64, string, string, time.Time) error {
	return nil
}

func (r *titleRecorder) Deliver(_ context.Context, event domain.NotificationEvent) error {
	r.sent = event
	return nil
}

func TestDeliveriesAreStoredAndSentWithATitle(t *testing.T) {
	for given, want := range map[string]string{"": "Redline job failed · codex-main", "Custom": "Custom"} {
		r := &titleRecorder{}
		s := notification.Service{Enabled: true, Events: map[string]bool{domain.EventRunFailed: true}, Store: r, Sink: r}
		if err := s.Notify(t.Context(), domain.NotificationEvent{Type: domain.EventRunFailed, Title: given, ProviderAccountID: "codex-main"}); err != nil {
			t.Fatal(err)
		}
		if r.stored.Title != want || r.sent.Title != want {
			t.Errorf("given %q: stored %q, sent %q, want %q", given, r.stored.Title, r.sent.Title, want)
		}
	}
}
