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
	MuseIdentity      string   `json:"-"`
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
	CodexHome            string    `json:"-"`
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
	// DuetIdentity binds this run to the account label seen at setup.
	DuetIdentity string `json:"-"`
	// AgyPath is not part of the stored profile. The service fills it in for
	// one run on an Antigravity account whose agy_path is set, so the run
	// uses the same CLI the account's usage is read from.
	AgyPath string `json:"-"`
}

type RuntimeConnection struct {
	ID                string `json:"id"`
	Runtime           string `json:"runtime"`
	Transport         string `json:"transport"`
	URL               string `json:"url,omitempty"`
	CredentialSource  string `json:"credential_source,omitempty"`
	CredentialRef     string `json:"credential_ref,omitempty"`
	DesktopConfigPath string `json:"desktop_config_path,omitempty"`
	// CallbackBaseURL is the internet-reachable origin Growth Bot should POST
	// completion callbacks to (for example a cloudflared quick tunnel URL).
	// Redline appends /v1/external/grok-bot/callback. A grok-bot connection
	// needs this origin or an http callback_store status_url so the remote
	// result can reach Redline.
	CallbackBaseURL string `json:"callback_base_url,omitempty"`
	// TimeoutSeconds bounds how long a grok-bot harness waits for a callback
	// (default 3600). Zero means use the package default.
	TimeoutSeconds int `json:"timeout_seconds,omitempty"`
	// CallbackStore is opaque JSON forwarded as callback_store on dispatch.
	// When it includes kind=http and status_url, Redline also polls that URL.
	CallbackStore     string    `json:"callback_store,omitempty"`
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

type Task struct {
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
	// RetryNotBefore is set when the task's last run stopped at the provider's
	// usage limit. The task stays queued but is not dispatched before then.
	RetryNotBefore *time.Time `json:"retry_not_before,omitempty"`
	// ResumeRunID is the usage-limited run whose workspace was kept for the
	// next run. That run continues it, or finalizes and cleans it up before
	// starting afresh. Empty when nothing was kept.
	ResumeRunID string `json:"resume_run_id,omitempty"`
	// ResumeFresh says why the next run starts afresh although a workspace
	// was kept: ResumeFreshPrompt or ResumeFreshProfile. Empty to continue.
	ResumeFresh string `json:"resume_fresh,omitempty"`
	// UsageLimitRetries counts consecutive runs that stopped at a usage limit.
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
	// RemoteTextPolicy records whether this run's Grok Bot remote text stays
	// with the owner. It is not part of the API.
	RemoteTextPolicy int `json:"-"`
}

const (
	// RemoteTextPolicyUnknown is a run whose Grok Bot sensitivity was not recorded.
	RemoteTextPolicyUnknown = 0
	// RemoteTextPolicyVisible is an earlier Grok Bot snapshot that treated an
	// empty callback_store as safe to show. New runs are owner-only because
	// every dispatch sends the webhook bearer.
	RemoteTextPolicyVisible = 1
	// RemoteTextPolicyOwnerOnly is a Grok Bot run whose remote text stays with the owner.
	RemoteTextPolicyOwnerOnly = 2
)

type RunArtifact struct {
	Type  string `json:"type"`
	Label string `json:"label"`
	URL   string `json:"url,omitempty"`
	Path  string `json:"path,omitempty"`
}

type RunCompletion struct {
	// ContinuedRunID identifies the workspace actually taken over by this run.
	ContinuedRunID string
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
	// ExternalSessionID is the agent's own session id when the harness
	// reported one. Empty leaves any recorded id unchanged.
	ExternalSessionID string
	// SourceRevision, when set, replaces the run's source revision: a run
	// that continued a kept workspace worked on that workspace's checkout,
	// not the revision resolved when it was admitted.
	SourceRevision string
	// Resume, on a failed run, queues the task again for after a usage limit
	// resets instead of failing it.
	Resume *ResumePlan
}

const (
	// ResumeFreshPrompt: the task's prompt changed while it waited. The kept
	// workspace is finalized and cleaned up as its profile still describes it.
	ResumeFreshPrompt = "prompt"
	// ResumeFreshProfile: the task's execution profile changed, so the kept
	// workspace's own lifecycle settings are no longer known; it is left in
	// place for manual recovery.
	ResumeFreshProfile = "profile"
)

// ResumePlan is how a task continues after its run stopped at a usage limit.
type ResumePlan struct {
	After time.Time
	// KeepWorkspace defers the run's finalize and cleanup so the next run
	// can continue its session in the same workspace.
	KeepWorkspace bool
}

// Finalize states specific to usage-limit resumes.
const (
	// FinalizeDeferred: workspace kept for the run that continues the task.
	FinalizeDeferred = "deferred"
	// FinalizeContinued: a later run took the kept workspace over.
	FinalizeContinued = "continued"
	// FinalizePreserved: workspace left in place for manual recovery.
	FinalizePreserved = "preserved"
)

// RunOutcomeUsageLimited marks a run that stopped because the provider
// account reached its usage limit.
const RunOutcomeUsageLimited = "usage_limit_waiting"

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
	RunEventResumeScheduled   = "run.resume_scheduled"
	RunEventResumeFallback    = "run.resume_fallback"
	RunEventCompleted         = "run.completed"
	RunEventFailed            = "run.failed"
)
