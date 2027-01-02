---
name: check-capacity
description: Check Redline allowance, pace gap, and why the scheduler is waiting or ready to run. Use before substantial optional work, when the user asks about quota, capacity, WAIT/RUN/UNKNOWN, firesale, or spare Claude/Codex subscription allowance.
---

# Check Redline capacity

Redline is a **local, budget-aware job dispatcher**. It watches Codex and Claude
5-hour and weekly subscription **allowance** windows and decides when queued jobs
may spend **spare** capacity — without burning the reserve kept for interactive
work, which is released only shortly before a reset.

## Preconditions

1. The Redline service must already be running (macOS menu-bar app or
   `redline serve`). Closing MCP cannot stop the service or an admitted run.
2. Prefer the plugin MCP server (`redline mcp` over stdio). If tools are missing,
   tell the user to confirm `/mcp` shows the Redline server connected, and that
   `redline` is on `PATH` (or use
   `/Applications/Redline.app/Contents/Resources/bin/redline`).

## What to do

1. Call `redline_overview` for compact health, provider usage, scheduler state,
   queued tasks, and recent runs.
2. For the provider the user cares about (often `claude-main` or `codex-main`),
   call `redline_provider_status`. Optionally call `redline_provider_capacity`
   when they ask about learned token-capacity or calibration evidence.
3. To refresh the eligibility decision **without launching work**, call
   `redline_scheduler_evaluate` for that provider. **Never** call
   `redline_scheduler_dispatch` from this skill — dispatch admits a harness that
   runs to completion.
4. Explain the result in plain language:
   - **RUN** — the account has spare capacity. Check `selected_task` before
     reporting a job as eligible. If it is absent, explain
     `result.task_selection_reason` and the relevant `result.candidate_rejections`.
     A model’s weekly allowance may be exhausted even with account capacity left.
   - **WAIT** — not eligible yet (pace, reserve, pause, empty queue, etc.); quote
     the recorded reason.
   - **UNKNOWN** — fail-closed: missing or stale telemetry means wait, never run.

## Guidance for the interactive session

- When availability is constrained or Redline is waiting, defer nonessential
  optional work.
- When Redline reports surplus capacity, deferred backlog work is encouraged —
  queue it with `/redline:queue-job` rather than spending the interactive window
  on low-urgency chores.
- There is **no** MCP tool to redeem banked resets; that stays a manual
  CLI/API workflow.

## Do not invent

Only describe tools, flags, tiers, and behaviors that exist in Redline. Do not
claim cloud sync, marketplace submission, or features outside the installed
service.
