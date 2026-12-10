package domain

import "time"

// A follow-up is a job a finished run proposes. It has two parts: the
// finding, written for the person deciding whether it is worth doing, and
// the prompt the follow-up job will run with, which that person may edit
// before queueing it. Nothing runs until someone queues it.

type FollowupState string

const (
	FollowupProposed  FollowupState = "proposed"
	FollowupQueued    FollowupState = "queued"
	FollowupDismissed FollowupState = "dismissed"
	FollowupSnoozed   FollowupState = "snoozed"
	FollowupExpired   FollowupState = "expired"
)

type FollowupSeverity string

const (
	SeverityCritical FollowupSeverity = "critical"
	SeverityHigh     FollowupSeverity = "high"
	SeverityMedium   FollowupSeverity = "medium"
	SeverityLow      FollowupSeverity = "low"
)

// Rank orders severities, most important first.
func (s FollowupSeverity) Rank() int {
	switch s {
	case SeverityCritical:
		return 0
	case SeverityHigh:
		return 1
	case SeverityMedium:
		return 2
	default:
		return 3
	}
}

func (s FollowupSeverity) Valid() bool {
	switch s {
	case SeverityCritical, SeverityHigh, SeverityMedium, SeverityLow:
		return true
	}
	return false
}

type FollowupFinding struct {
	Summary  string   `json:"summary"`
	Evidence []string `json:"evidence,omitempty"`
	Impact   string   `json:"impact,omitempty"`
}

// FollowupProposal is one item as a run proposes it.
type FollowupProposal struct {
	Key        string           `json:"id"`
	Title      string           `json:"title"`
	Finding    FollowupFinding  `json:"finding"`
	Severity   FollowupSeverity `json:"severity"`
	Kind       string           `json:"kind,omitempty"`
	Size       string           `json:"size,omitempty"`
	Repository string           `json:"repository,omitempty"`
	ProfileID  string           `json:"profile,omitempty"`
	Prompt     string           `json:"prompt"`
	ReportURL  string           `json:"-"`
	// TTL, when set, can only shorten the configured expiry.
	TTL time.Duration `json:"-"`
}

type Followup struct {
	ID             string           `json:"id"`
	RunID          string           `json:"run_id"`
	TaskID         string           `json:"task_id"`
	TaskName       string           `json:"task_name"`
	Key            string           `json:"key"`
	Title          string           `json:"title"`
	Finding        FollowupFinding  `json:"finding"`
	Severity       FollowupSeverity `json:"severity"`
	Kind           string           `json:"kind,omitempty"`
	Size           string           `json:"size,omitempty"`
	Repository     string           `json:"repository,omitempty"`
	ProfileID      string           `json:"profile_id,omitempty"`
	SourceProfile  string           `json:"source_profile_id,omitempty"`
	SourceAccount  string           `json:"source_account_id,omitempty"`
	ProposedPrompt string           `json:"proposed_prompt"`
	// Prompt is what the job will run with: the edited prompt if there is one.
	Prompt          string        `json:"prompt"`
	Edited          bool          `json:"edited"`
	ReportURL       string        `json:"report_url,omitempty"`
	State           FollowupState `json:"state"`
	Read            bool          `json:"read"`
	SeenCount       int           `json:"seen_count"`
	SnoozedUntil    *time.Time    `json:"snoozed_until,omitempty"`
	ExpiresAt       *time.Time    `json:"expires_at,omitempty"`
	QueuedTaskID    string        `json:"queued_task_id,omitempty"`
	QueuedProfileID string        `json:"queued_profile_id,omitempty"`
	DismissedReason string        `json:"dismissed_reason,omitempty"`
	CreatedAt       time.Time     `json:"created_at"`
	UpdatedAt       time.Time     `json:"updated_at"`
	ActedAt         *time.Time    `json:"acted_at,omitempty"`
}
