package execution

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/followups"
	"github.com/croutoncreations/redline/internal/harness"
	"github.com/croutoncreations/redline/internal/store"
)

// FollowupIntake turns the proposals file a finished run wrote into
// follow-ups. A zero value (no Store) does nothing.
type FollowupIntake struct {
	Store *store.DB
}

type intakeResult struct {
	created    int
	seenAgain  int
	review     bool
	ids        []string
	titles     []string
	bySeverity map[domain.FollowupSeverity]int
	reportURL  string
	summary    string
	push       bool
}

func (f FollowupIntake) take(ctx context.Context, outputDirectory string, run domain.Run, task domain.Task, now time.Time) (intakeResult, map[string]any, error) {
	result := intakeResult{bySeverity: map[domain.FollowupSeverity]int{}}
	if f.Store == nil || outputDirectory == "" {
		return result, nil, nil
	}
	profiles, err := f.Store.ListProfiles(ctx)
	if err != nil {
		return result, nil, err
	}
	sourceProfile := run.ExecutionProfileID
	if sourceProfile == "" {
		sourceProfile = task.ExecutionProfileID
	}
	file, err := followups.ReadProposals(harness.FollowupsFilePath(outputDirectory, run.ID), profiles, sourceProfile)
	if err != nil {
		return result, nil, err
	}
	if !file.Present {
		return result, nil, nil
	}
	if task.SuggestionSchedule != "" {
		source, err := f.Store.GetProfile(ctx, task.ExecutionProfileID)
		if err != nil {
			return result, nil, err
		}
		for _, proposal := range file.Accepted {
			if filepath.Clean(proposal.Repository) != filepath.Clean(source.Repository) {
				return result, nil, fmt.Errorf("suggestion discovery proposals must stay in the selected repository")
			}
			if proposal.ProfileID != "" {
				target, err := f.Store.GetProfile(ctx, proposal.ProfileID)
				if err != nil || filepath.Clean(target.Repository) != filepath.Clean(source.Repository) {
					return result, nil, fmt.Errorf("suggestion discovery profile must belong to the selected repository")
				}
			}
		}
		if len(file.Rejected) > 0 {
			return result, nil, fmt.Errorf("suggestion discovery artifact contains %d invalid proposals; review the artifact before trying again", len(file.Rejected))
		}
	}
	settings := followups.LoadSettings(ctx, f.Store)
	ttlDays, err := f.Store.TaskFollowupTTLDays(ctx, task.ID)
	if err != nil {
		return result, nil, err
	}
	before, err := f.Store.ListFollowups(ctx, store.FollowupFilter{RunID: run.ID})
	if err != nil {
		return result, nil, err
	}
	known := map[string]bool{}
	for _, item := range before {
		known[item.ID] = true
	}
	created, err := f.Store.ProposeFollowups(ctx, run.ID, file.Accepted, settings.Policy(ttlDays), now)
	if err != nil {
		return result, nil, err
	}
	after, err := f.Store.ListFollowups(ctx, store.FollowupFilter{RunID: run.ID})
	if err != nil {
		return result, nil, err
	}
	// Every open item now pointing at this run is new or freshly seen again.
	// Only new ones count towards the notification; a finding that keeps
	// turning up is refreshed in the inbox without pushing again.
	for _, item := range after {
		if known[item.ID] {
			continue
		}
		if item.SeenCount > 1 {
			result.seenAgain++
			continue
		}
		result.ids = append(result.ids, item.ID)
		result.titles = append(result.titles, item.Title)
		result.bySeverity[item.Severity]++
	}
	result.created = created
	result.reportURL, result.summary = file.ReportURL, file.Summary
	result.push = settings.ShouldPush(result.bySeverity)
	result.review = settings.RequireReview
	payload := map[string]any{
		"accepted": len(file.Accepted), "created": created, "rejected": file.Rejected,
	}
	return result, payload, nil
}

func (e Executor) takeFollowups(ctx context.Context, run domain.Run, task domain.Task) error {
	result, payload, err := e.Followups.take(ctx, e.OutputDirectory, run, task, e.now().UTC())
	if err != nil {
		e.recordEvent(ctx, run.ID, domain.RunEventFollowupsFailed, map[string]any{"error": err.Error()})
		return err
	}
	if payload == nil {
		return nil
	}
	e.recordEvent(ctx, run.ID, domain.RunEventFollowupsProposed, payload)
	if (len(result.ids) == 0 && result.seenAgain == 0) || e.Notifier == nil {
		return nil
	}
	count := len(result.ids)
	data := map[string]string{
		"count":     strconv.Itoa(count),
		"critical":  strconv.Itoa(result.bySeverity[domain.SeverityCritical]),
		"high":      strconv.Itoa(result.bySeverity[domain.SeverityHigh]),
		"medium":    strconv.Itoa(result.bySeverity[domain.SeverityMedium]),
		"low":       strconv.Itoa(result.bySeverity[domain.SeverityLow]),
		"titles":    strings.Join(firstN(result.titles, 3), "\n"),
		"push":      strconv.FormatBool(result.push),
		"task_name": task.Name,
	}
	if result.seenAgain > 0 {
		data["seen_again"] = strconv.Itoa(result.seenAgain)
	}
	if result.reportURL != "" {
		data["report_url"] = result.reportURL
	}
	// One-tap queueing from a notification is only offered when there is a
	// single important item, so the tap can't be ambiguous.
	important := result.bySeverity[domain.SeverityCritical] + result.bySeverity[domain.SeverityHigh]
	if count == 1 && important == 1 && !result.review {
		data["followup_id"] = result.ids[0]
	}
	event := domain.NotificationEvent{
		Version: 1, Type: domain.EventFollowupProposed, OccurredAt: e.now().UTC(),
		ProviderAccountID: run.ProviderAccountID, TaskID: task.ID, RunID: run.ID,
		Title:   followupTitle(count),
		Message: followupMessage(task.Name, important, result.titles),
		Data:    data,
	}
	if err := e.Notifier.Notify(ctx, event); err != nil {
		e.recordEvent(ctx, run.ID, domain.RunEventFollowupsFailed, map[string]any{"error": "notify: " + err.Error()})
	}
	return nil
}

func followupTitle(count int) string {
	if count == 0 {
		return "Follow-ups seen again"
	}
	if count == 1 {
		return "1 new follow-up"
	}
	return fmt.Sprintf("%d new follow-ups", count)
}

func followupMessage(taskName string, important int, titles []string) string {
	text := taskName
	if important > 0 {
		text += fmt.Sprintf(": %d important", important)
	}
	if len(titles) > 0 {
		text += ". " + titles[0]
	}
	return text
}

func firstN(values []string, n int) []string {
	if len(values) > n {
		return values[:n]
	}
	return values
}
