# Suggested jobs and the existing inbox

The inbox is the review boundary for suggested work. A suggestion needs a finding with evidence,
an editable execution brief and source provenance; the follow-up implementation already stores all
three and supports review, drafts, queueing, snoozing, dismissal and restore. Reuse those controls
rather than add a second suggestion queue.

## Initial implementation

The `suggest-jobs` starter template defaults to a one-off discovery job on an explicitly selected
repository profile. It emits at most three version-1 proposals through `REDLINE_FOLLOWUPS_FILE`.
The existing executor validates that bounded regular file, resolves known repositories/profiles,
and records rejected items. Intake creates proposed inbox items, never executable tasks. Only an
owner's queue action creates a task, with existing review settings and budget admission intact.

The initial proposal template required no new collector, API route or model integration. Discovery
schedules now persist their mode and resolution policy on the task, with an additive migration.
The repository is selected through its configured local execution profile. Interval discovery uses
the existing recurring scheduler; after-resolved discovery adds an atomic admission check across
all suggestions sourced from that task. The policy can count queueing as handled or require the
queued job to complete successfully. Proposed and snoozed items block; dismissed and expired items
do not. Missing queued jobs fail closed. A positive interval limits repeated empty scans, while
continuation attempts bypass this new-cycle gate so their own proposals cannot deadlock them.

The discovery workflow supports repository-local backlog documents and existing read-only issue/PR access. A complete
proposed brief includes expected deliverables and verification. Personal notes and session histories
are outside the initial source scope. The template's requirements exclude writing/publishing hooks;
agent instructions are not an OS sandbox or a replacement for execution-profile policy.

## Connecting other sources

The separate `feat/issue-sources` branch currently polls GitHub issues into ordinary queued tasks.
It also owns issue snapshots, revalidation before dispatch, deduplication across sources and delivery
attempts. That is a different authorization model from review-first suggestions. Do not simply point
both importers at the same labels: they could create both a queued job and an inbox suggestion.

A future review-first issue source should have an explicit intake mode. Its stable identity should
be host plus immutable issue ID, with repository and URL as provenance; a note source should have a
source ID plus durable item key. Preserve source revisions and evidence snapshots. Reuse inbox
review/draft controls, and atomically connect the queued task to the existing issue-attempt record so
issue revalidation and delivery semantics are not lost. Keep the current automatic issue queue an
explicit alternative. Do not fabricate completed runs just to satisfy the current run-backed intake.

Discovery jobs use durable `task_id + proposal_key` suppression across review states. Re-seeing an
existing suggestion preserves its review state and expiry; queued, dismissed and expired keys do
not create another item. Explicit restore lets the owner reconsider an existing suggestion. Ordinary
follow-up producers retain their existing refresh behavior. Before enabling repeated multi-source
discovery, extend identity across source jobs and define how changed evidence warrants reconsidering
a terminal suggestion without overwriting the owner's edited prompt.

## Digest and execution integration

A digest should link a discovery run to its actual inbox proposals and show their current states.
Acknowledging the digest must not queue, dismiss or mark individual inbox proposals read implicitly.
The digest's completion boundary and the inbox's review state serve different purposes.

For multi-account execution, the Any setting now persists compatible subscription profile candidates
when queueing. Explicit profile/source/account choices stay pinned. Source
repository/profile fields in a proposal describe context; agent-authored evidence must not grant
permission to run on arbitrary accounts. Resolve among approved compatible profiles at dispatch,
apply each account's normal budget and concurrency checks, and claim the logical job atomically.
Record the selected profile on each run so the digest shows where the work actually happened.

An unfinished job should remain one logical job with linked attempts. Continuation must preserve
workspace ownership, source references, the owner's refined prompt and progress evidence. It must
not create a new inbox proposal merely because an account ran out of quota. Changing harnesses or
accounts requires compatibility checks for runtime, workspace access and lifecycle behavior, not
just matching repository names or comparing allowance percentages.

## Existing branch dependencies

Reviewed against `origin/jf-followups` at `7583519` and issue sources at `a817761`. Local `jf-followups`
contains two additional commits: `59a8874` prefers matching harness/model/arguments, and `d27cc47`
prefers an account that can run now and reports waiting reasons. They improve queue-time selection
but do not implement persistent multi-account eligibility. The routing change builds on both and extends queue-time selection into a durable candidate set.
