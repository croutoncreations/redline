---
name: queue-job
description: Queue or manage a Redline background job (task) that should wait for spare Claude/Codex subscription capacity. Use when the user wants to defer work to the Redline queue, add a recurring job, adjust priority or dispatch tier, or pause/resume a task — not for spending banked resets.
disable-model-invocation: true
---

# Queue a Redline job

Use this skill only when the **user** asked to schedule or manage background
work through Redline. Jobs are called *tasks* in the API/MCP and *jobs* in the
dashboard.

## Safety contract

- Ask before creating, updating, enabling, disabling, deleting, or dispatching.
- Leave automatic provider dispatch as the user left it; do not enable it unless
  they explicitly ask.
- Prefer `redline_scheduler_evaluate` to inspect eligibility. Call
  `redline_scheduler_dispatch` only when the user clearly wants to launch now;
  once admitted, the harness runs to completion.
- Prefer isolated workspaces (`git-worktree` or `devx`) for code-changing jobs.
  Use `existing-directory` only when the user accepts direct edits.
- Never pass passwords, session cookies, or API keys into MCP arguments.
  Runtime credentials are references (`credential_source` + `credential_ref`),
  never inline secrets.
- Do not make publishing, deployment, merge, or destructive cleanup part of a
  starter job without explicit approval.
- There is no banked-reset redemption MCP tool.

## Workflow

1. Call `redline_overview` and `redline_profiles_list` (and `redline_profile_get`
   for the chosen profile). Confirm a suitable execution profile exists; create
   or update one with `redline_profile_create` / `redline_profile_update` (or
   `redline_profile_delete` when unreferenced) only after showing the user the
   harness, model, repository, workspace provider, and any prepare/finalize
   commands.
2. Draft the job and show, before saving:
   - editable prompt (or `prompt_file`)
   - `execution_profile_id`
   - `type`: `one_off` or `recurring`
   - `dispatch_tier`: `behind`, `well_behind`, `expiring`, or `firesale`
   - `priority` (higher runs first within the unlocked tier)
   - optional `min_interval` / `firesale_min_interval` (duration strings such as
     `6h` or `10m`)
   - optional `enabled: false` to save a disabled draft
   - optional `runtime_job_id` only for an existing Hermes job the user selected
3. On approval, call `redline_task_create` (or `redline_task_update` /
   `redline_task_control` for enable/disable/retry).
4. Summarize queue state with `redline_tasks_list` / `redline_task_get`. Remind
   the user that Redline spends spare allowance; it does not bypass limits, and
   a configured reserve stays held for interactive work until shortly before a
   reset (an hour by default).

## Tier reminder (from Redline scheduling)

Jobs unlock by tier as spare capacity grows: **behind pace** → **well behind** →
**capacity likely to expire**, plus the **firesale** tier during provider-level
firesale. Firesale accelerates queued work near a reset; it does not override
safety gates.

## After a run

Use `redline_runs_list`, `redline_run_get`, `redline_run_events`, and
`redline_run_logs` (≤32 KiB tail) to review results. Completed runs keep a
result, artifacts, and lifecycle events in the local service.
