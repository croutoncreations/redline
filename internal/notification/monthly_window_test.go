package notification

import (
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
)

// Cursor's account window is a billing month, so a firesale notice must not
// call it weekly.
func TestFiresaleMessagesNameCursorsMonthlyWindow(t *testing.T) {
	reset := time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
	for name, test := range map[string]struct {
		kind string
		data map[string]string
		want string
	}{
		"overflow": {
			domain.EventFiresaleStarted,
			map[string]string{"overflow": "0.38", "effective_reset_at": reset, "effective_reset_source": "weekly"},
			"38% of monthly capacity would go unused",
		},
		"behind pace": {
			domain.EventFiresaleStarted,
			map[string]string{"pace_gap": "0.2", "overflow_available": "false", "effective_reset_at": reset, "effective_reset_source": "weekly"},
			"20% behind monthly pace",
		},
		"manual sale ended by the reset": {
			domain.EventFiresaleEnded,
			map[string]string{"trigger": "manual", "reason": "completed"},
			"the monthly window reset",
		},
	} {
		t.Run(name, func(t *testing.T) {
			event := WithMessage(domain.NotificationEvent{Type: test.kind, ProviderAccountID: "cursor-work", Data: test.data}, "cursor")
			if !strings.Contains(event.Message, test.want) || strings.Contains(event.Message, "weekly") {
				t.Errorf("message = %q, want it to say %q", event.Message, test.want)
			}
		})
	}
}
