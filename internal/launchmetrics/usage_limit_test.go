package launchmetrics

import (
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
)

// A run paused at a usage limit is stored as failed while its job waits to
// resume, so it must not count against the completion rate. A terminal
// usage_limited stop is still a failure.
func TestBuildDoesNotCountRunsWaitingForAUsageLimitAsFailedJobs(t *testing.T) {
	now := time.Date(2026, 8, 26, 12, 0, 0, 0, time.UTC)
	pausedAt, resumedAt := now.Add(-6*time.Hour), now.Add(-time.Hour)
	admitted := func(runID string) domain.DispatchAttempt {
		return domain.DispatchAttempt{Trigger: "automatic", ProviderAccountID: "claude",
			Outcome: domain.DispatchAdmitted, Decision: "RUN", RunID: runID}
	}
	report := Build(Input{
		Since: now.Add(-7 * 24 * time.Hour), Until: now,
		Attempts: []domain.DispatchAttempt{admitted("paused"), admitted("resumed"), admitted("stopped")},
		Runs: map[string]domain.Run{
			"paused":  {ID: "paused", State: domain.RunFailed, Outcome: domain.RunOutcomeUsageLimited, CompletedAt: &pausedAt},
			"resumed": {ID: "resumed", State: domain.RunCompleted, Outcome: "completed", CompletedAt: &resumedAt},
			"stopped": {ID: "stopped", State: domain.RunFailed, Outcome: "usage_limited", CompletedAt: &resumedAt},
		},
	})
	for name, jobs := range map[string]JobMetrics{"total": report.Jobs, "provider": report.Providers[0].Jobs} {
		if jobs.Admitted != 3 || jobs.Completed != 1 || jobs.Failed != 1 || jobs.Active != 0 || jobs.CompletionRate != .5 {
			t.Errorf("%s job counts = %#v, want 3 admitted, 1 completed, 1 failed, 0 active, rate 0.5", name, jobs)
		}
	}
}
