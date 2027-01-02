# MCP and agent interface

Redline exposes a local stdio MCP server for agents that need usage guidance or queue access. The
MCP process is a thin authenticated client of the existing loopback HTTP service:

```text
agent host -> redline mcp -> http://127.0.0.1:7436 -> service -> SQLite
```

Only `redline serve` owns SQLite, usage collection, scheduling, and execution. Closing an MCP
session cannot stop the service or an admitted run.

## Setup

The Redline service (the menu-bar app or `redline serve`) must already be running.

### Claude Code plugin

This repository includes a Claude Code plugin that starts the same stdio server and adds skills
(`check-capacity`, `queue-job`, `setup`). Prefer it when you want packaged skills; otherwise use
`claude mcp add` below. The plugin is for local testing and is not submitted to Anthropic’s
directory from this tree. See [Claude Code plugin](claude-code-plugin.md).

```bash
claude plugin validate ./plugins/redline
claude --plugin-dir ./plugins/redline
```

### Manual MCP registration

Register the server with Claude Code for the current user:

```bash
claude mcp add --scope user redline -- redline mcp
```

Or with Codex CLI:

```bash
codex mcp add redline -- redline mcp
```

The current Pi CLI does not provide a built-in MCP registration command. Pi installations using an
MCP bridge extension can register the same stdio process with the bridge's generic server shape:

```json
{
  "redline": {
    "command": "redline",
    "args": ["mcp"]
  }
}
```

### Finding the `redline` executable

The commands above assume `redline` is on your `PATH`, which is the case after
`brew install croutoncreations/tap/redline` or `go install`. If you only installed the macOS app,
use the bundled executable's absolute path instead:

```text
/Applications/Redline.app/Contents/Resources/bin/redline
```

For a source checkout, build a stable command path with
`go build -o "$PWD/dist/redline" ./cmd/redline` and use that absolute path.

### Non-default service locations

`redline mcp` connects to `http://127.0.0.1:7436` and reads the protected `api-token` beside the
configuration in the standard location. If the service uses a different port or configuration
path, pass the same `--api` and `--config` values before `mcp`:

```bash
claude mcp add --scope user redline -- \
  redline --config /path/to/redline.yaml --api http://127.0.0.1:17436 mcp
```

`REDLINE_API_TOKEN` is available for supervised environments that inject the token without a
readable config path.

Restart an already-open agent host after registering the server.

## Tools

Read-only tools:

| Tool | Purpose |
|---|---|
| `redline_overview` | Compact health, provider, queue, scheduler, and recent-run state |
| `redline_provider_status` | Latest usage windows and model allowances |
| `redline_provider_capacity` | Learned token-capacity evidence and confidence |
| `redline_tasks_list` / `redline_task_get` | Bounded queue and task inspection, including any selected Hermes job |
| `redline_profiles_list` / `redline_profile_get` | Available harness/model/workspace profiles |
| `redline_runtime_connections_list` / `redline_runtime_connection_get` | Remote runtime endpoints and credential references; `callback_store` is omitted |
| `redline_agent_contexts_list` / `redline_agent_context_get` | Runtime profiles, projects, and working directories |
| `redline_runs_list` / `redline_run_get` | Bounded run history and one run |
| `redline_run_events` | Bounded lifecycle audit trail |
| `redline_run_logs` | At most 32 KiB from one supported log stream |

There is no banked-reset redemption tool. Spending a one-time reset from an agent is out of
scope; use the [manual CLI/API workflow](scheduling.md#redeeming-banked-resets).

State-changing tools:

| Tool | Effect |
|---|---|
| `redline_task_create` | Queue a one-off or recurring task; `runtime_job_id` selects an existing Hermes job |
| `redline_task_update` | Change task instructions, eligibility, or the selected Hermes job |
| `redline_task_control` | Enable, disable, or retry a task |
| `redline_task_delete` | Permanently delete a task that has never run; tasks with run history must be disabled instead |
| `redline_profile_create` | Create a harness/model/workspace execution profile |
| `redline_profile_update` | Change profile routing, commands, or lifecycle hooks |
| `redline_profile_delete` | Delete an unreferenced execution profile |
| `redline_runtime_connection_create` / `redline_runtime_connection_update` | Configure a Hermes or Grok Bot endpoint using a credential reference |
| `redline_runtime_connection_delete` | Delete a runtime connection with no agent contexts |
| `redline_runtime_connection_discover` | Discover remote profiles, projects, and providers; optionally filter and page models |
| `redline_agent_context_create` / `redline_agent_context_update` | Configure a selected remote execution context |
| `redline_agent_context_delete` | Delete a context with no execution profiles |
| `redline_provider_control` | Pause or resume provider dispatch |
| `redline_provider_concurrency` | Set a provider parallel-run override or restore its configured default |
| `redline_scheduler_evaluate` | Record a fresh decision without launching work |
| `redline_scheduler_control` | Persistently enable or disable automatic scheduling across all providers with explicit user permission |
| `redline_scheduler_dispatch` | Evaluate and potentially launch one eligible task |

`redline_scheduler_dispatch` is intentionally separate and annotated as potentially destructive:
once a task is admitted, its harness is trusted to run to completion. Tool annotations are hints,
not an authorization boundary; use the approval controls of the MCP host.

`redline_task_create` and `redline_task_update` accept `dispatch_tier: firesale` and optional
`firesale_min_interval` (a positive duration string, e.g. `10m`). An empty update string clears
the override; omission preserves it. The interval applies only during provider-level firesale.
The task tools report `min_interval` and `firesale_min_interval` as duration strings, or `""` when
unset, so both can be passed back to `redline_task_create` or `redline_task_update`.

`redline_task_create` accepts `enabled: false` to save a task as a disabled draft that the
scheduler ignores until it is enabled. `redline_task_delete` is annotated destructive; the service
rejects deleting a running task or one with run or scheduler history, so audit trails stay intact.

Profile updates and deletion are also annotated as potentially destructive. Deletion is rejected
while any task references the profile. Profile commands and lifecycle hooks are trusted local code
that can execute when a task is later admitted, so agents should change them only at the user's
request.

Runtime credentials are references, not inline secrets. `credential_source` may be
`hermes_desktop`, `environment`, or `file`; `credential_ref` is the environment-variable name or
protected JSON file path. Never pass a password or session token directly in an MCP tool argument.
List, get, create, and update results omit `callback_store`, because that object may contain a
status URL or another completion secret. The owner API still returns the stored value.

When a Grok Bot run was dispatched with a `callback_store` secret, MCP run, event, log, and
overview tools omit that run's remote identifier, summary, failure text, logs, and event
payloads. The owner API and CLI still return the stored values.

Runtime discovery is compact by default: it returns profiles, projects, providers, and each
provider's `model_count` without returning model identifiers or capability maps. Set
`include_models` and optionally `profile` or `provider` to request a model page. `model_limit`
defaults to 50 and is capped at 200; use `model_offset` for subsequent pages. The response marks
omitted model data with `truncated` and `models_truncated`.

For an existing Hermes scheduled job, discover the connection's jobs through the dashboard or
`GET /v1/runtime-connections/{connection}/jobs`, then pass that job ID as `runtime_job_id` when
creating or updating the Redline task. Keep the Hermes-native job paused so only Redline owns
admission. When Redline releases it, the run remains active until the resulting remote session
finishes; its final output, provider/model routing, and reported token classes are available through
the normal run, event, and log tools.

List results default to 20 items and cap at 100. Task prompts are omitted from lists and capped at
8 KiB on detailed responses. Event and log tools also enforce server-side response bounds.

## Suggested agent instruction

Add a project instruction like:

```markdown
Before beginning substantial optional work, call `redline_overview` and the relevant
`redline_provider_status` tool. When availability is constrained or Redline is waiting, defer
nonessential work. When Redline reports surplus capacity, useful deferred work is encouraged.

Use Redline queue and execution-profile mutation tools only when the user has asked to schedule or
manage background work. Do not call `redline_scheduler_dispatch` merely to inspect eligibility;
use `redline_scheduler_evaluate` instead.
```

This is guidance for interactive agents, not adaptive task depth. Redline still decides only
whether queued work may start; task instructions define what the admitted agent does.

## Security

The HTTP service accepts loopback hosts only and requires the random `api-token` stored beside the
active configuration. The stdio MCP process reads that protected credential and authenticates each
request; it does not expose a network listener of its own. Use an absolute trusted executable path
and do not forward the loopback API or stdio server through a remote transport without adding a
separate authorization boundary.
