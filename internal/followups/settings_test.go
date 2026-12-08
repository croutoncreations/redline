package followups_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/followups"
	"github.com/croutoncreations/redline/internal/store"
)

func TestDefaultSettingsKeepImportantItemsAndPushOnlyForThem(t *testing.T) {
	s := followups.DefaultSettings()
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	policy := s.Policy(nil)
	if policy.TTL != 30*24*time.Hour {
		t.Fatalf("default ttl = %v", policy.TTL)
	}
	if ttl, ok := policy.TTLBySeverity[domain.SeverityHigh]; !ok || ttl != 0 {
		t.Fatalf("high should never expire by default: %v %v", ttl, ok)
	}
	if s.ShouldPush(map[domain.FollowupSeverity]int{domain.SeverityMedium: 3}) {
		t.Fatal("medium-only runs should not push by default")
	}
	if !s.ShouldPush(map[domain.FollowupSeverity]int{domain.SeverityHigh: 1, domain.SeverityLow: 2}) {
		t.Fatal("a high item should push")
	}
	s.Push = followups.PushAll
	if !s.ShouldPush(map[domain.FollowupSeverity]int{domain.SeverityLow: 1}) {
		t.Fatal("push all should push low items")
	}
}

func TestPerJobTTLReplacesTheDefault(t *testing.T) {
	seven := 7
	policy := followups.DefaultSettings().Policy(&seven)
	if policy.TTL != 7*24*time.Hour {
		t.Fatalf("job ttl = %v", policy.TTL)
	}
}

func TestSettingsValidation(t *testing.T) {
	bad := followups.DefaultSettings()
	bad.TTLDays = 5
	if bad.Validate() == nil {
		t.Fatal("5 days is not an offered choice")
	}
	bad = followups.DefaultSettings()
	bad.Push = "sometimes"
	if bad.Validate() == nil {
		t.Fatal("unknown push level accepted")
	}
}

func TestSeverityOverridesCanBeClearedAndReplaced(t *testing.T) {
	db := openSettingsDB(t)
	settings := followups.DefaultSettings()
	settings.TTLDaysBySeverity = map[domain.FollowupSeverity]int{}
	if err := followups.SaveSettings(t.Context(), db, settings, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := followups.LoadSettings(t.Context(), db).TTLDaysBySeverity; len(got) != 0 {
		t.Fatalf("cleared overrides came back: %v", got)
	}
	settings.TTLDaysBySeverity = map[domain.FollowupSeverity]int{domain.SeverityMedium: 7}
	if err := followups.SaveSettings(t.Context(), db, settings, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := followups.LoadSettings(t.Context(), db).TTLDaysBySeverity; len(got) != 1 || got[domain.SeverityMedium] != 7 {
		t.Fatalf("overrides = %v", got)
	}
}

func openSettingsDB(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}
