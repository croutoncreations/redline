package config_test

import (
	"slices"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/notification"
)

// Every event a user can subscribe to must have a sample, so
// `redline notification test` can check that alert end to end.
func TestEverySubscribableNotificationEventHasATestSample(t *testing.T) {
	for event := range config.KnownNotificationEvents {
		if !slices.Contains(notification.EventTypes(), event) {
			t.Errorf("%s is missing from `notification test --event all`", event)
		}
		sample, err := notification.Sample(event, "codex-main", "codex", time.Now())
		if err != nil {
			t.Errorf("notification test --event %s: %v", event, err)
			continue
		}
		if sample.Title == "" || sample.Message == "" {
			t.Errorf("%s sample has no title or message: %+v", event, sample)
		}
	}
}
