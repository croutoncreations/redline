package notification

import (
	"testing"

	"github.com/croutoncreations/redline/internal/domain"
)

func TestDefaultTitleNamesUntitledEvents(t *testing.T) {
	limited := map[string]string{"outcome": domain.RunOutcomeUsageLimited}
	for _, tt := range []struct {
		event domain.NotificationEvent
		want  string
	}{
		{domain.NotificationEvent{Type: domain.EventRunFailed, ProviderAccountID: "claude-main"}, "Redline job failed · claude-main"},
		{domain.NotificationEvent{Type: domain.EventRunFailed, Data: limited}, "Redline job paused at usage limit"},
		{domain.NotificationEvent{Type: domain.EventSchedulerError}, "Redline scheduler error"},
		{domain.NotificationEvent{Type: domain.EventPrimerFailed}, "Redline window primer failing"},
		{domain.NotificationEvent{Type: domain.EventResetExpiring}, ""},
	} {
		if got := defaultTitle(tt.event); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.event.Type, got, tt.want)
		}
	}
}
