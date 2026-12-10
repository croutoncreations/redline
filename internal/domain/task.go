package domain

import (
	"encoding/json"
	"time"
)

type TaskType string
type TaskState string
type DispatchTier string

const (
	OneOff    TaskType = "one_off"
	Recurring TaskType = "recurring"

	Queued    TaskState = "queued"
	Running   TaskState = "running"
	Completed TaskState = "completed"
	Failed    TaskState = "failed"
	Disabled  TaskState = "disabled"

	DispatchBehind     DispatchTier = "behind"
	DispatchWellBehind DispatchTier = "well_behind"
	DispatchExpiring   DispatchTier = "expiring"
	DispatchFiresale   DispatchTier = "firesale"
)

// Rank orders tiers by how much allowance pressure they represent: firesale
// outranks expiring, which outranks well_behind, which outranks behind. An
// empty or unrecognized tier ranks 0, below every real tier.
func (t DispatchTier) Rank() int {
	switch t {
	case DispatchFiresale:
		return 4
	case DispatchExpiring:
		return 3
	case DispatchWellBehind:
		return 2
	case DispatchBehind:
		return 1
	default:
		return 0
	}
}

// Unlocks reports whether a provider whose unlocked tier is t may run a task
// that requires the given tier. A task with no required tier defaults to
// DispatchBehind, the lowest real tier.
func (t DispatchTier) Unlocks(required DispatchTier) bool {
	if required == "" {
		required = DispatchBehind
	}
	return t.Rank() >= required.Rank()
}

type ExecutionProfile struct {
	ID                string   `json:"id"`
	ProviderAccountID string   `json:"provider_account_id"`
	AgentContextID    string   `json:"agent_context_id,omitempty"`
	HarnessType       string   `json:"harness_type"`
	Model             string   `json:"model,omitempty"`
	BudgetModelGroup  string   `json:"budget_model_group,omitempty"`
	HarnessCommand    string   `json:"harness_command,omitempty"`
	HarnessArgs       []string `json:"harness_args,omitempty"`
	WorkspaceProvider string   `json:"workspace_provider"`
	WorkspaceArgs     []string `json:"workspace_args,omitempty"`
	Repository        string   `json:"repository,omitempty"`
	BaseBranch        string   `json:"base_branch,omitempty"`
	RequireClean      bool     `json:"require_clean"`
	CleanupPolicy     string   `json:"cleanup_policy,omitempty"`
	PrepareCommand    string   `json:"prepare_command,omitempty"`
	FinalizeCommand   string   `json:"finalize_command,omitempty"`
	// OnUsageLimitCommand runs in the run's workspace when the harness
	// stops because its subscription usage limit was reached, before
	// finalize and cleanup. It can finish the job with another harness,
	// model, or account. Exit 0 means it finished the job, and the run
	// then completes as if the harness had succeeded.
	OnUsageLimitCommand string `json:"on_usage_limit_command,omitempty"`
	// RetryAfterUsageLimit puts a job that stopped at the usage limit back
	// in the queue, held until the limit resets, unless the usage limit
	// command already finished it. Retries in a row are capped at
	// MaxUsageLimitRetries.
	RetryAfterUsageLimit bool      `json:"retry_after_usage_limit,omitempty"`
	CreatedAt            time.Time `json:"created_at"`
	// ClaudeConfigDir is not part of the stored profile. The service fills
	// it in for one run from the run's account, so a claude-code run on an
	// account bound to a Claude Code profile directory uses that login.
	ClaudeConfigDir string `json:"-"`
	// APICreditsVendor, APICreditsKey and APICreditsOrganization are not
	// part of the stored profile either. The service fills them in for one
	// run on an API credits account ("openai" or "anthropic", as
	// config.APICreditsVendor names it), so the run bills exactly the
	// organization whose credit it was scheduled against.
	APICreditsVendor       string `json:"-"`
	APICreditsKey          string `json:"-"`
	APICreditsOrganization string `json:"-"`
}

type RuntimeConnection struct {
	ID                string    `json:"id"`
	Runtime           string    `json:"runtime"`
	Transport         string    `json:"transport"`
	URL               string    `json:"url,omitempty"`
	CredentialSource  string    `json:"credential_source,omitempty"`
	CredentialRef     string    `json:"credential_ref,omitempty"`
	DesktopConfigPath string    `json:"desktop_config_path,omitempty"`
	MaxConcurrentRuns int       `json:"max_concurrent_runs"`
	CreatedAt         time.Time `json:"created_at"`
}

type AgentContext struct {
	ID                  string    `json:"id"`
	RuntimeConnectionID string    `json:"runtime_connection_id"`
	Profile             string    `json:"profile,omitempty"`
	Agent               string    `json:"agent,omitempty"`
	Project             string    `json:"project,omitempty"`
	WorkingDirectory    string    `json:"working_directory,omitempty"`
	SessionMode         string    `json:"session_mode"`
	MaxConcurrentRuns   int       `json:"max_concurrent_runs"`
	CreatedAt           time.Time `json:"created_at"`
}

type ExternalRun struct {
	RuntimeConnectionID string `json:"runtime_connection_id,omitempty"`
	RunID               string `json:"run_id,omitempty"`
	SessionID           string `json:"session_id,omitempty"`
}

type Workspace struct {
	Directory string            `json:"directory"`
	Branch    string            `json:"branch,omitempty"`
	SessionID string            `json:"session_id,omitempty"`
	Metadata  map[string]string `json:"metadata,omitempty"`
}

// Continuation preserves workspace ownership across quota-limited attempts. It is
// service-owned state, never accepted from task creation/update input.
type Continuation struct {
	SourceRevision string           `json:"source_revision,omitempty"`
	Prompt         string           `json:"prompt,omitempty"`
	ProgressFile   string           `json:"progress_file"`
	OriginRunID    string           `json:"origin_run_id"`
	RunID          string           `json:"run_id"`
	Workspace      Workspace        `json:"workspace"`
	Profile        ExecutionProfile `json:"profile"`
	StoppedAt      time.Time        `json:"stopped_at"`
}

type Task struct {
	SuggestionSchedule   string `json:"suggestion_schedule,omitempty"`
	SuggestionResolution string `json:"suggestion_resolution,omitempty"`

	FallbackExecutionProfileIDs []string      `json:"fallback_execution_profile_ids,omitempty"`
	ContinuationRunID           string        `json:"continuation_run_id,omitempty"`
	Continuation                *Continuation `json:"-"`

	ID                           string        `json:"id"`
	Name                         string        `json:"name"`
	Prompt                       string        `json:"prompt,omitempty"`
	PromptFile                   string        `json:"prompt_file,omitempty"`
	Priority                     int           `json:"priority"`
	QueueSequence                int64         `json:"queue_sequence"`
	ExecutionProfileID           string        `json:"execution_profile_id"`
	RuntimeJobID                 string        `json:"runtime_job_id,omitempty"`
	Type                         TaskType      `json:"type"`
	DispatchTier                 DispatchTier  `json:"dispatch_tier"`
	MinInterval                  time.Duration `json:"min_interval"`
	FiresaleMinInterval          time.Duration `json:"firesale_min_interval"`
	RequireRepoChange            bool          `json:"require_repo_change"`
	Enabled                      bool          `json:"enabled"`
	State                        TaskState     `json:"state"`
	LastStartedAt                *time.Time    `json:"last_started_at,omitempty"`
	LastCompletedAt              *time.Time    `json:"last_completed_at,omitempty"`
	LastSuccessfulSourceRevision string        `json:"last_successful_source_revision,omitempty"`
	// RetryNotBefore holds a job re-queued after a usage-limit stop until
	// the limit resets.
	RetryNotBefore *time.Time `json:"retry_not_before,omitempty"`
	// UsageLimitRetries counts usage-limit retries in a row. A completed
	// run or a manual retry resets it.
	UsageLimitRetries int       `json:"usage_limit_retries,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// MaxUsageLimitRetries caps automatic retries in a row after usage-limit
// stops, so a job that hits the limit every time it runs stops retrying.
const MaxUsageLimitRetries = 3

type SchedulerDecision struct {
	ID                int64           `json:"id"`
	ProviderAccountID string          `json:"provider_account_id"`
	DecisionJSON      json.RawMessage `json:"decision_json"`
	SelectedTaskID    string          `json:"selected_task_id,omitempty"`
	CreatedAt         time.Time       `json:"created_at"`
}

type DispatchOutcome string

const (
	DispatchAdmitted DispatchOutcome = "admitted"
	DispatchWait     DispatchOutcome = "wait"
	DispatchNoTask   DispatchOutcome = "no_task"
	DispatchError    DispatchOutcome = "error"
)

type DispatchAttempt struct {
	ID                int64           `json:"id"`
	ProviderAccountID string          `json:"provider_account_id"`
	Trigger           string          `json:"trigger"`
	Outcome           DispatchOutcome `json:"outcome"`
	Decision          string          `json:"decision,omitempty"`
	Mode              string          `json:"mode,omitempty"`
	Reason            string          `json:"reason,omitempty"`
	RequestedTaskID   string          `json:"requested_task_id,omitempty"`
	SelectedTaskID    string          `json:"selected_task_id,omitempty"`
	RunID             string          `json:"run_id,omitempty"`
	Error             string          `json:"error,omitempty"`
	StartedAt         time.Time       `json:"started_at"`
	CompletedAt       time.Time       `json:"completed_at"`
}

const (
	EventRunStarted        = "run.started"
	EventRunCompleted      = "run.completed"
	EventRunFailed         = "run.failed"
	EventSchedulerError    = "scheduler.error"
	EventResetAnnounced    = "reset.announced"
	EventResetExpiring     = "reset.expiring"
	EventResetRedeemed     = "reset.redeemed"
	EventResetRedeemFailed = "reset.redeem_failed"
	EventFiresaleStarted   = "firesale.started"
	EventFiresaleEnded     = "firesale.ended"
	// EventAccountNeedsLogin: a Claude Code profile's login can no longer
	// be renewed in the background; someone has to sign in again.
	EventAccountNeedsLogin = "account.needs_login"
	// EventAccountSessionKeyNeeded: an OpenAI API credits account's platform
	// session key is missing or was rejected; its work holds until a fresh
	// one is pasted on the machine running Redline.
	EventAccountSessionKeyNeeded = "account.session_key_needed"
	// EventFollowupProposed: a finished run proposed follow-ups. One event
	// per run, never per item.
	EventFollowupProposed = "followup.proposed"
)

type NotificationEvent struct {
	Version           int               `json:"version"`
	Type              string            `json:"type"`
	OccurredAt        time.Time         `json:"occurred_at"`
	ProviderAccountID string            `json:"provider_account_id,omitempty"`
	TaskID            string            `json:"task_id,omitempty"`
	RunID             string            `json:"run_id,omitempty"`
	Title             string            `json:"title,omitempty"`
	Message           string            `json:"message"`
	Data              map[string]string `json:"data,omitempty"`
}

type PushResult struct {
	Configured bool `json:"configured"`
	Woken      int  `json:"woken"`
}

type NotificationDelivery struct {
	Push      *PushResult     `json:"push,omitempty"`
	ID        int64           `json:"id"`
	EventType string          `json:"event_type"`
	Status    string          `json:"status"`
	Payload   json.RawMessage `json:"payload"`
	Attempts  int             `json:"attempts"`
	LastError string          `json:"last_error,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
}

type OperationalHealth struct {
	Status               string    `json:"status"`
	Window               string    `json:"window"`
	Since                time.Time `json:"since"`
	ActiveRuns           int       `json:"active_runs"`
	CompletedRuns        int       `json:"completed_runs"`
	FailedRuns           int       `json:"failed_runs"`
	DispatchAttempts     int       `json:"dispatch_attempts"`
	DispatchErrors       int       `json:"dispatch_errors"`
	NotificationFailures int       `json:"notification_failures"`
}

type RunState string

const (
	RunPreparing RunState = "preparing"
	RunRunning   RunState = "running"
	RunCompleted RunState = "completed"
	RunFailed    RunState = "failed"
)

type Run struct {
	ExecutionProfileID string `json:"execution_profile_id,omitempty"`
	ResumedFromRunID   string `json:"resumed_from_run_id,omitempty"`

	ID                  string        `json:"id"`
	TaskID              string        `json:"task_id"`
	ProviderAccountID   string        `json:"provider_account_id"`
	RuntimeConnectionID string        `json:"runtime_connection_id,omitempty"`
	AgentContextID      string        `json:"agent_context_id,omitempty"`
	State               RunState      `json:"state"`
	Workspace           Workspace     `json:"workspace"`
	SourceRevision      string        `json:"source_revision,omitempty"`
	StartedAt           time.Time     `json:"started_at"`
	CompletedAt         *time.Time    `json:"completed_at,omitempty"`
	ExitCode            *int          `json:"exit_code,omitempty"`
	OutputFile          string        `json:"output_file,omitempty"`
	ErrorFile           string        `json:"error_file,omitempty"`
	Error               string        `json:"error,omitempty"`
	FinalizeState       string        `json:"finalize_state,omitempty"`
	FinalizeError       string        `json:"finalize_error,omitempty"`
	External            ExternalRun   `json:"external,omitempty"`
	Summary             string        `json:"summary,omitempty"`
	Outcome             string        `json:"outcome,omitempty"`
	Artifacts           []RunArtifact `json:"artifacts,omitempty"`
	Warnings            []string      `json:"warnings,omitempty"`
	ActualProvider      string        `json:"actual_provider,omitempty"`
	ActualModel         string        `json:"actual_model,omitempty"`
	ActivityReadAt      *time.Time    `json:"activity_read_at,omitempty"`
}

type RunArtifact struct {
	Type  string `json:"type"`
	Label string `json:"label"`
	URL   string `json:"url,omitempty"`
	Path  string `json:"path,omitempty"`
}

type RunCompletion struct {
	// ClearContinuation is service-owned recovery state. Only a failed workspace
	// ownership check sets it; harness output cannot request a fresh start.
	ClearContinuation bool

	State          RunState
	ExitCode       int
	OutputFile     string
	ErrorFile      string
	Error          string
	FinalizeState  string
	FinalizeError  string
	Summary        string
	Outcome        string
	Artifacts      []RunArtifact
	Warnings       []string
	ActualProvider string
	ActualModel    string
	// RetryAt re-queues a failed run's task, held until this time, and
	// counts a usage-limit retry instead of marking the task failed.
	RetryAt      *time.Time
	Continuation *Continuation
}

type RunEvent struct {
	ID         int64           `json:"id"`
	RunID      string          `json:"run_id"`
	Type       string          `json:"type"`
	OccurredAt time.Time       `json:"occurred_at"`
	Payload    json.RawMessage `json:"payload"`
}

const (
	RunEventStarted           = "run.started"
	RunEventWorkspacePrepare  = "workspace.prepare_started"
	RunEventWorkspacePrepared = "workspace.prepared"
	RunEventWorkspaceFailed   = "workspace.prepare_failed"
	RunEventHarnessStarted    = "harness.started"
	RunEventExternalStarted   = "runtime.external_started"
	RunEventHarnessCompleted  = "harness.completed"
	RunEventHarnessFailed     = "harness.failed"
	RunEventProviderPaused    = "provider.paused"
	RunEventUsageRecorded     = "usage.recorded"
	RunEventUsageFailed       = "usage.failed"
	RunEventUsageLimitReached = "usage_limit.reached"
	RunEventUsageLimitHook    = "usage_limit.hook_started"
	RunEventUsageLimitHanded  = "usage_limit.handed_off"
	RunEventUsageLimitFailed  = "usage_limit.hook_failed"
	RunEventUsageLimitRetry   = "usage_limit.retry"
	RunEventFinalizeStarted   = "finalize.started"
	RunEventFinalizeCompleted = "finalize.completed"
	RunEventFinalizeFailed    = "finalize.failed"
	RunEventCleanupStarted    = "cleanup.started"
	RunEventCleanupCompleted  = "cleanup.completed"
	RunEventCleanupFailed     = "cleanup.failed"
	RunEventCompleted         = "run.completed"
	RunEventFailed            = "run.failed"
	RunEventFollowupsProposed = "followups.proposed"
	RunEventFollowupsFailed   = "followups.failed"
)
