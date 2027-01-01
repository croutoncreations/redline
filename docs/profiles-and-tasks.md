# Execution profiles and tasks

An **execution profile** describes *how* an agent runs: the provider account whose allowance it
spends, the harness (Codex CLI, Claude Code, Cursor CLI, Antigravity CLI, Pi, Hermes, Grok Bot, a custom
command, or the Muse or Claude Duet beta), the model, the
repository, and how the workspace is prepared and cleaned up. A **task** (shown as a *job* in the
dashboard) is a prompt plus a profile, a dispatch tier, a priority, and optional recurrence.

Both can be managed from the dashboard, the CLI, the HTTP API, or MCP. This guide covers the
CLI/YAML route and the details behind the dashboard's controls.

## Importing from YAML

```bash
redline profile add --file examples/codex-devx-profile.yaml --json
redline profile add --file examples/claude-worktree-profile.yaml --json
redline profile add --file examples/claude-fable-devx-profile.yaml --json
redline task add --file examples/add-tests-task.yaml --json
redline profile list
redline task list
redline task disable add-tests
redline task enable add-tests
redline candidates --provider codex-main
redline task dispatch add-tests
redline task delete add-tests
```

See the [`examples/`](../examples) directory for the full set of starter profiles and tasks.
`redline task delete <id>` permanently removes a task. Running tasks and tasks with run or
scheduler history cannot be deleted; disable tasks with history instead.

## Muse personal assistant

**Requires [`muse-cli`](https://github.com/nikships/muse-cli)** for the personal
assistant at muse.ai. Install it separately on the computer running Redline.
The `muse` coding agent is a different program. Redline looks for `muse-cli`
on its `PATH` and in `~/.local/bin`.

For a new setup with [uv](https://docs.astral.sh/uv/), sign in to muse.ai
in your browser, then run these commands on that computer.

```bash
uv tool install muse-cli
muse-cli auth export
```

If you already use `muse-cli`, start here. Verify the signed-in assistant
and link it to Redline once.

```bash
muse-cli status
redline account add personal --provider muse --muse-beta
```

Run `redline usage refresh --provider personal`. The
dashboard shows the weekly percentage left and the reset time. Redline reads
the default `~/.config/muse-cli/cookies.txt` session in place. It stores a
fingerprint of the assistant ID in the managed accounts file. If the login
expires, run `muse-cli auth export` and check `muse-cli status` again.
A changed assistant, missing allowance or invalid reset holds dispatch.

For jobs, create a profile in the dashboard using the `personal` account,
the **Muse personal assistant** harness, the default model and an existing
directory. The directory is local to Redline. Muse receives the prompt,
including the contents of a prompt file if you choose one. It gets no
checkout from Redline. For a profile named `muse-drafts`, try a one-off job.

```bash
redline task add --name "Draft a checklist" --profile muse-drafts \
  --prompt "Draft a three-item packing list for a day hike. Use no tools."
redline scheduler evaluate --provider personal
```

Evaluation previews the scheduling decision. Automatic dispatch follows your
existing Redline settings. Queue recurring jobs in Redline as usual. Each run
creates a separate side chat. Only one job runs at a time. Redline waits up
to five minutes for a reply with the run's completion marker. If the send is
uncertain or Redline restarts during a run, check the side chat before
resuming the paused account or retrying the job.

**Privacy and spending.** Muse can act through your connected services.
Choose prompts suitable for unattended execution. Keep secrets out of
prompts, which the CLI takes as a command-line argument. Redline excludes
top-ups from scheduling capacity, but a running job can still consume them.
This beta relies on Muse's web subscription page. Changes to the page can
interrupt tracking.

## Task prompts

A task needs either an inline `prompt` or a `prompt_file` naming a file the harness reads from the
prepared workspace at run time:

```yaml
prompt: Add table-driven tests for the parser package.
# ...or, instead:
prompt_file: prompts/add-tests.md
```

`prompt_file` is resolved relative to the workspace directory and is confined to it. Redline
rejects an absolute path, one that traverses upward out of the workspace, and one that resolves
outside it through a symlink.

A fresh run reads the file when it starts. A resumed Claude Code session continues with its
existing instructions. Editing the file alone does not restart the task. Change the task’s
prompt or prompt-file path to force a fresh run. A handoff to another harness reads the
configured prompt file from the workspace and skips the handoff if it is unavailable.

## Dispatch tier and priority

```yaml
dispatch_tier: behind # behind, well_behind, expiring, or firesale
priority: 60
```

The tier controls *when* a task becomes eligible; priority only orders tasks whose tiers are
already unlocked. See [Scheduling](scheduling.md#dispatch-tiers-and-priority) for how tiers are
derived from allowance pace.

## Firesale recurrence

A recurring task may set a separate positive interval for provider-level firesales:

```yaml
min_interval: 7d
firesale_min_interval: 10m # optional; unset uses min_interval
```

There is no ordering constraint between the intervals. Repository-change checks still apply.
Both intervals apply only to recurring tasks: a one-off task never runs again after it succeeds,
so the API accepts but ignores intervals on one-off tasks and the dashboard hides both fields.
Use `--firesale-interval 10m` with `task add` or `later`, or edit the field in the dashboard,
HTTP API, or MCP. The `firesale` tier waits for a policy's firesale trigger; see
[effective horizon and firesale](scheduling.md#effective-horizon-and-firesale).

## Harness and model discovery

The dashboard discovers installed Codex CLI, Claude Code, Cursor CLI, Antigravity CLI, Pi, and
Hermes harnesses, shows each CLI version, and builds model choices from local, refreshable catalogs
rather than hardcoded presets. The Cursor CLI's choices come from `agent models`, the signed-in
account's own list, so they follow what Cursor offers without a Redline update; the catalog is
refreshed every five minutes and on demand with the refresh button. A signed-out Cursor CLI is shown
as such and is not asked for models. Antigravity CLI choices likewise come from `agy models` when it
is signed in, limited to the account's model group.
Codex uses its own model cache. Pi uses its offline model listing; those subscription-backed Pi
models also supply Claude Code's versioned choices because Claude Code accepts full model names but
does not provide a model-list command. Pi profiles retain provider-qualified model IDs such as
`openai-codex/gpt-5.6-sol` and `anthropic-cli/claude-opus-4-8`, keeping the model tied to the usage
pool Redline monitors. **Other model** and **Custom command** remain available when discovery is
incomplete or a local integration is not built in.

Repository paths previously used by profiles are remembered as suggestions and can always be typed
directly.

## Model pools and allowance routing

Some providers expose separate model-specific allowance pools. Claude's Fable pool is the current
example: Fable tasks require both shared Claude capacity and the Fable weekly pool, while Haiku,
Sonnet, and Opus use shared pools only.

Fable profiles may set `budget_model_group: fable`; Redline also recognizes the `fable` alias and
any model ID starting `claude-fable-`, such as `claude-fable-5-2` or `claude-fable-latest`.
Provider-qualified Pi Fable IDs are inferred automatically.

### Cursor

A `provider: cursor` account is scheduled from Cursor's two monthly subscription pools, which
OpenUsage (or Redline's read-only native collector) reports. Every Cursor model draws from one:

| Model | Pool |
| --- | --- |
| `auto`, `default`, `composer-*` | Cursor Models (`cursor_models`) |
| anything else (Claude, GPT, Gemini, Grok, …) | Other Models (`other_models`) |

A job runs only when the pool its model uses is itself on pace against the month (not a week),
and still holds more than a reserve: the larger of the policy's `rolling_reserve` and the
account's `window_weekly_cost`. The account's overall monthly figure admitting work does not
override a pool that says wait. On-demand spend, credits and Grok Bot's weekly allowance are never
counted toward automatic scheduling: when both monthly pools are used up, Cursor jobs wait for the
monthly reset rather than spend money. Dispatch Grok Bot jobs manually when you want to spend
surplus weekly Grok Bot quota ([Grok Bot](grok-bot.md)). Redline decides before a run starts and
cannot stop one partway, so a long run started near a pool's reserve can still go past it. Set
Cursor's on-demand limit to $0 if you need that to be impossible.

Jobs run through the Cursor CLI's headless mode, sandboxed:

```text
cursor-agent --print --output-format stream-json --trust --sandbox enabled \
  --workspace <dir> --model <id>
```

The prompt goes in on standard input. In the sandbox the agent edits files and runs commands in
its workspace, while writes elsewhere and network access are refused. `--force` is not passed: it
overrides the sandbox and approves every command, so add it to `harness_args` only if a job needs
that. `harness_args` may not set `--workspace`, `--add-dir`, `--api-key` or `--endpoint`. A
`default` model runs as `auto`, so the run draws on the pool it was scheduled against.

The CLI uses its own login (`agent login`). Redline stores no Cursor key, and removes
`CURSOR_API_KEY`, `CURSOR_AUTH_TOKEN` and `CURSOR_API_ENDPOINT` from the CLI's environment, so a
key elsewhere on the machine cannot bill runs to another account.

Usage is read from the Cursor app's session (directly, or through OpenUsage, which reads the same
session), while jobs run as the CLI's login. Before each usage read Redline confirms the two are
the same account: it compares the Cursor app's signed-in email with the one `cursor-agent status`
reports, as SHA-256 digests, and never logs or stores either address. If they differ, or either
cannot be confirmed, no usage is read, the account shows **Accounts differ**, and nothing is
scheduled on it until both are signed in to the same account. A confirmed match is reused for five
minutes; a mismatch is checked again on every read, so signing in again takes effect at the next
usage poll.

When the CLI is signed out the run fails with "Cursor CLI is signed out. Run `agent login`", and
the account is paused until you sign in and resume it.

```yaml
providers:
  cursor-main:
    provider: cursor
    usage_source: openusage
    openusage_url: http://127.0.0.1:6736
    window_weekly_cost: 0.10   # one run's share of a pool; also the pool reserve if larger
```

### Claude Duet on macOS

**Opt-in beta. macOS only.** The native Claude Duet Mac app must stay running with
**Tasks** and **Settings → Usage → Claude Duet usage** open. Closing either window
blocks fresh readings and new launches. No browser extension is involved. UI changes
can interrupt monitoring. Jobs can spill into your normal plan or paid usage credits.

1. Install Claude Duet. Standalone CLI builds also require Xcode Command Line Tools (`xcode-select --install`). Sign in to
   Duet in the same desktop session as the Redline service. Grant the service host access
   under System Settings → Privacy & Security → Accessibility.
2. Leave the main window on **Tasks** and open **Settings → Usage → Claude Duet usage**.
   Keep both open. You can hide the app with ⌘H. The bridge uses English UI labels and
   interprets the weekly reset in the Mac's local time.
3. Run `redline account add duet-mac --provider duet --duet-beta`. Setup verifies the running app,
   permissions, Tasks and a live credit refresh before saving.
4. Create a profile for `duet-mac` with harness `duet` and model `default`. Start with a
   self-contained prompt. Duet chooses its model and tools. Only the prompt goes to Duet.
   Redline's local workspace and files aren't attached.

The default Duet card shows dollars left alongside the weekly percentage. After January 8,
2027 Pacific time, Redline hides the card and stops polling and launching Duet tasks.
The account, profile and history remain available. A weekly zero balance does not hide the card.

One Duet account and one run at a time are supported. Setup records a hash of the visible
account label. Two logins with identical labels cannot be distinguished. Pause dispatch
before switching accounts and verify the login before resuming. The bridge checks the
promotional balance again before sending. A job can use more than the remaining credit
and spill into regular usage. Redline cannot impose a spending cap in the app.

Each task gets an `RLN-` marker. The run log records progress and the row summary when
Duet reports **Ready for review** or **Done**. Read the full answer in Duet. A task needing
input, paused or failed requires review. If monitoring stops or a title loses the marker,
Redline pauses the account after an unconfirmed send. Check Duet before resuming or retrying. Stopping Redline's monitor does not cancel a submitted task.

### Google Antigravity

A `provider: antigravity` account watches the quota of a Google AI Ultra (or Pro) plan in Google
Antigravity. Redline reads it with Google's own CLI on the Mac where it is signed in: it runs
`agy login --status` and `agy usage --json`, never handles a Google token, and never calls
Antigravity's endpoints itself.

Antigravity meters each model group separately, with its own weekly and 5-hour windows, so each
Redline account tracks one group:

| `antigravity_pool` | Antigravity group | Models |
| --- | --- | --- |
| `gemini` | Gemini Models | Gemini 4 Neon, Carbon, Hydrogen; Orchestrator |
| `partner` | Claude and GPT models | Claude Opus 5.5, Claude Sonnet 5.5 |

On the Mac running Redline, `redline account add-antigravity` checks that `agy` is signed in with a
Google account and can read both groups. It then adds one account per group
(`antigravity-gemini`, `antigravity-partner`) with the path of the `agy` it checked, so the
service runs the same CLI. `--pools`, `--prefix`, `--label`, `--agy-path` and `--dry-run` adjust
it, and a running service uses them immediately. Or write the accounts in the config file, and Redline
[moves them](getting-started.md#where-accounts-live) to its accounts file when it starts:

```yaml
providers:
  antigravity-gemini:
    provider: antigravity
    antigravity_pool: gemini
    window_weekly_cost: 0.10
  antigravity-partner:
    provider: antigravity
    antigravity_pool: partner
    agy_path: ~/.local/bin/agy   # optional; default: agy on PATH
    window_weekly_cost: 0.10
```

Usage always comes from the CLI (`usage_source` is `native`; OpenUsage has no Antigravity card).
Both accounts share one `agy usage` call per poll, and `agy login --status` is checked before and
after it. Anything Redline has not seen working is treated as unknown and holds the account rather
than guessing:

- a missing group or fraction;
- a bucket that reports a count instead of a fraction;
- a partly used weekly window without a reset time;
- a window other than `weekly` and `5h`;
- a non-zero exit, or a status other than `SUCCESS`.

A 5-hour window with no reset time counts as not started only when it is full; otherwise it is
shown as unavailable.

Antigravity starts a group's weekly clock on first use, so right after a reset an untouched group
reports a full weekly window with no reset time. Redline reads that instead of marking the account
stale, but with no reset there is no pace to schedule against: the account shows **weekly not
reported** and holds until a model in that group has been used once.

`agy` holds one Google login at a time. For each `agy` binary, Redline remembers the first account
it sees (as a SHA-256 digest of the address, never the address). If `agy` is later signed in to a
different account, the account shows **Accounts differ** and holds until `agy` is signed back in
or Redline is restarted. A signed-out CLI shows **Signed out · run agy login**. Only Google OAuth
sign-ins count. `GEMINI_API_KEY`, `GOOGLE_API_KEY` and the Vertex variables are removed from the
CLI's environment, so a key elsewhere on the machine cannot change which bill is read. Each stored
snapshot records the `agy --version` that produced it.

#### Running jobs on Antigravity

A profile on an Antigravity account uses the `antigravity` harness, and only that harness may use
the account. The profile must name an `agy` model from the account's group (`agy models` lists
them), for example `gemini-4-neon-medium` on the Gemini account or `claude-sonnet-5-5-medium` on the
Claude and GPT account. The model is always passed, so a run never uses the CLI's own default,
which may be in the other group.

A run starts `agy` headless in the job's workspace with the account's `agy_path`. The prompt goes
in on standard input, not on the command line. The run uses your own
`~/.gemini/antigravity-cli/settings.json`, plus one rule for that run only: the agent may create
and edit files in the workspace. Your settings file is never changed. Commands, network access and
everything else follow your settings, as when you run `agy` yourself. In testing (agy 1.5.30), a
symlink in the repository pointing outside the workspace, and agy settings files committed in the
repository, did not extend that rule beyond the workspace.

To give a profile more, add flags under **Harness args**. A profile may use only these:
`--dangerously-skip-permissions` (no prompts and no restrictions; only for repositories you trust),
`--sandbox`, `--mode`, `--effort`, `--print-timeout` (there is no limit otherwise),
`--json-schema`, `--log-file` and `--disable-slash-commands`. Anything else, including a bare word,
`--agent` (an agent can choose its own model), or a flag Redline sets, is refused when the profile
is saved. Redline's own flags come after the profile's.

The model must be a `gemini-…` model on the Gemini account or a `claude-…` or `gpt-…` model on the
Claude and GPT account. `agy` refuses a model id it does not know rather than using its default,
and Redline fails a run if `agy` reports starting with a different model than the profile's.

`agy` reports success even when headless mode refused an action the job needed. Redline reads the
run's result and marks such a run **failed**, naming what was refused and how to allow it. A
signed-out CLI fails the run with "Antigravity CLI is signed out" and pauses the account until you
run `agy login` and resume it. The run's token usage is recorded, and its conversation can be
resumed with `agy --conversation <id>` (the id is in the run's events).

The advanced **Allowance routing override** in the dashboard corresponds to `budget_model_group`;
leave it automatic unless a provider exposes a separate model-specific pool that model-name
inference cannot identify.

Claude status output includes supplemental model pools when the usage source reports them:

```text
claude: 5-hour 100.0% remaining, 73.0% weekly remaining (...)
  Fable: 48.0% remaining (...)
```

### API credits accounts

An `openai-api-credits` or `anthropic-api-credits` account runs only the harnesses that bill its
API key:

| Account | Harnesses | Model |
|---|---|---|
| OpenAI API credits | `pi`, `command` | pi needs an `openai/…` model |
| Claude API credits | `claude-code`, `pi`, `command` | pi needs an `anthropic/…` model |

Other harnesses are refused when the profile is saved, and so are `harness_args` that would
move a run off the key (such as pi's `--api-key`, `--model` or `--provider`). See
[OpenAI API credits](scheduling.md#openai-api-credits) and
[Claude API credits](scheduling.md#claude-anthropic-api-credits).

## Workspaces

Redline supports these workspace providers:

- **Git worktree** - an isolated checkout per run under `.redline/worktrees` in the profile's
  repository. The recommended default for code-changing jobs. Redline creates
  `.redline/.gitignore` containing `*` if that file is absent, keeping the directory and run
  worktrees out of `git status`, including in linked worktrees and repository subdirectories.
  Existing ignore files are preserved; your checkout's tracked `.gitignore` is never changed.
- **DevX** - an isolated [DevX](https://github.com/jfox85/devx) session. Creation
  arguments are configurable, e.g. `workspace_args: [--target, host]`.
- **Existing directory** - runs directly in a checkout. Only use this when you explicitly accept
  direct edits to that directory.
- **Generic command** - a custom command that prepares the workspace.

Optional prepare/finalize hooks run before and after the harness. Cleanup defaults to `never`;
`on_success` and `always` are also supported. Execution-profile fields, including lifecycle
commands, are retained with each run for reproducibility, so pass secrets via the environment
rather than embedding them in profile command strings.

Hook commands run through the shell and receive these environment variables (in addition to the
service environment):

| Command | Variables |
| --- | --- |
| Generic-command workspace `prepare_command` (runs in the repository) | `REDLINE_RUN_ID`, `REDLINE_TASK_NAME`, `REDLINE_REPO`, `REDLINE_BASE_BRANCH` |
| Prepare hook (runs in the prepared workspace) | the four above, plus `REDLINE_WORKSPACE_DIR`, `REDLINE_SESSION_ID` |
| Finalize hook (runs in the workspace) | `REDLINE_RUN_ID`, `REDLINE_TASK_ID`, `REDLINE_RUN_STATUS`, `REDLINE_EXIT_CODE`, `REDLINE_WORKSPACE_DIR`, `REDLINE_SESSION_ID`, `REDLINE_OUTPUT_FILE`, `REDLINE_RESULT_FILE` |

The harness itself also gets `REDLINE_RUN_ID`, `REDLINE_TASK_ID`, `REDLINE_TASK_NAME`,
`REDLINE_WORKSPACE_DIR`, `REDLINE_SESSION_ID` and `REDLINE_RESULT_FILE`.

## When a job hits the usage limit

Claude Code, Codex CLI, and pi runs are checked for a usage-limit stop. The check reads the
CLI's own error events (Claude's rejected `rate_limit_event` or an `is_error` result saying the
limit was hit, Codex's `error`/`turn.failed` events, pi's `stopReason: "error"`). Tool output in
the transcript is not checked, so a task that only mentions a limit is not flagged. Claude Code
can exit 0 when it stops at the limit; that still counts as a stop.

On a usage-limit stop, Redline:

- records a `usage_limit.reached` run event with the harness session ID, the window that ran
  out, and its reset time when the CLI reported them;
- marks the run failed with outcome `usage_limited`, or `usage_limit_waiting` when a
  [retry](#retrying-after-the-reset) is queued. It does not pause the provider the way a
  sign-out does, because the scheduler already reads the limit from usage polling;
- keeps the workspace, whatever the cleanup policy, so the job can be resumed.

Set `on_usage_limit_command` to hand the job to something else at that point. It runs in the
kept workspace before finalize and cleanup. The task prompt arrives on stdin, along with this
environment:

| Variable | Meaning |
| --- | --- |
| `REDLINE_HARNESS`, `REDLINE_MODEL` | The harness and model that stopped |
| `REDLINE_HARNESS_SESSION_ID` | Its session, for `claude --resume`, `codex exec resume`, or `pi --session` |
| `REDLINE_CLAUDE_CONFIG_DIR` | The Claude Code profile directory a profile-bound account ran with; resume its sessions with `CLAUDE_CONFIG_DIR=$REDLINE_CLAUDE_CONFIG_DIR claude --resume ...`. Empty for the default login. `CLAUDE_CONFIG_DIR` itself is not set, so the hook does not spend the account that ran out. |
| `REDLINE_USAGE_LIMIT_TYPE`, `REDLINE_USAGE_LIMIT_RESETS_AT`, `REDLINE_USAGE_LIMIT_MESSAGE` | What ran out and when it resets (RFC 3339), when known |
| `REDLINE_WORKSPACE_DIR`, `REDLINE_WORKSPACE_BRANCH` | The kept workspace |
| `REDLINE_OUTPUT_FILE`, `REDLINE_ERROR_FILE` | The stopped harness's transcript and stderr |
| `REDLINE_RUN_ID`, `REDLINE_TASK_ID`, `REDLINE_TASK_NAME`, `REDLINE_PROVIDER_ACCOUNT_ID`, `REDLINE_REPO`, `REDLINE_BASE_BRANCH`, `REDLINE_RESULT_FILE` | Run context |

Exit 0 means the command finished the job. The run then completes with outcome `handed_off`,
and finalize and cleanup run as for a success. Any other exit leaves the run failed and the
workspace kept. Output goes to the `usage_limit_stdout` and `usage_limit_stderr` log streams
(`redline run logs <run-id> --stream usage_limit_stdout`). Finalize hooks also get
`REDLINE_RUN_OUTCOME` (`completed`, `failed`, `usage_limited`, or `handed_off`).

`examples/on-usage-limit-overflow.sh` continues the job in pi on another model, for example an
OpenAI-compatible endpoint:

```yaml
# Copy the example somewhere stable first; the command runs in the job's workspace.
on_usage_limit_command: OVERFLOW_MODEL=openrouter/qwen/qwen3-coder /path/to/on-usage-limit-overflow.sh
```

The run stays active until the command exits, and Redline sets no timeout on it. Until then it
keeps its account's concurrency slot, so give a long-running hook its own timeout (for example
`timeout 2h ...`). Whatever the other harness or endpoint costs is not counted against any
Redline account.

### Retrying after the reset

Set `retry_after_usage_limit: true` on the profile (in the dashboard: **Retry after the usage
limit resets**) to put a usage-limited job back in the queue. It is held until the reset time the
CLI reported plus two minutes, or for one hour when no reset time was reported. After that it
goes through the scheduler like any other queued job, so it also waits for usage polling to show
the allowance is back. While held, the scheduler lists it with "waiting for the usage limit to
reset at ...".

Claude Code can continue the original session as described below. Other harnesses start a fresh run.

There is no retry when the usage limit command finished the job. After three retries in a row
that stop at the limit again, the task is marked failed instead. A completed run, or a manual
`redline task retry`, resets the count. A manual retry of a held job also starts it now instead
of waiting for the reset.

### Runs cut off by a usage limit

Only Claude Code sessions are continued.

- With a Git worktree or DevX workspace, the next run reuses the earlier run's workspace and branch
  and continues the same session with `claude --resume <session>`. It sends a short continuation
  prompt in place of the task prompt. Finalize and cleanup are deferred to the run that finishes
  the task, so partial work isn't committed, pushed, or removed in between (the earlier run shows
  finalize state `deferred`, then `continued`).

The task starts afresh instead (still after the reset) when:

- the workspace is shared (existing directory, runtime-owned, or generic command); that run's
  finalize and cleanup run as usual
- the profile passes `--no-session-persistence`
- the earlier workspace no longer exists
- you edit the task's prompt, switch its profile, or edit that profile while it waits
- Claude Code can't reopen the session

Before the fresh run prepares a new workspace, the kept one is finalized (with
`REDLINE_RUN_STATUS=failed`) and cleaned up under the id of the run that kept it. The exception is
when Claude Code rejects the resume: the resuming run has already taken the workspace over, so it
is finalized and cleaned up under that run's id, like any failed run. If the profile changed, the
kept workspace's own settings (repository, branch, hooks) no longer apply, so Redline leaves it in
place for manual recovery instead (finalize state `preserved`). It does the same when you disable
a waiting task or the service restarts mid-run.

A run that continues a kept workspace records the earlier run's source revision, not the
revision when it was dispatched. A `require_repo_change` task therefore still runs again for
commits that landed while it waited.

A task is queued again at most three times in a row; a fourth usage-limited run fails it as before.
Dispatching the task by id skips the wait. **Retry** on a failed task starts afresh.

A `codex-cli` or `pi` run that stops at the limit is handled as described above, including the
hook and the retry, but its retry is always a fresh run. An `antigravity` run that stops on a used-up
quota fails with an error that names the quota (or the 5-hour limit), but it gets no
`usage_limit.reached` event, hook or automatic retry. The other harnesses (`cursor-agent`,
`hermes`, `muse`, `duet`, and `command`) are not checked for a usage-limit stop: such a run fails
like any other.

For report-only tasks such as release readiness, choose a profile whose prepare/finalize hooks
and custom harness commands do not change repository files, commit, push, open pull requests,
publish, deploy, or release. A task prompt does not disable these commands; prepare hooks run
before the agent receives the prompt.

## Minimal profiles

For small, self-contained tasks, the minimal example profiles suppress personal hooks, plugin
activation, MCP servers, rules, and session persistence. This reduces startup variability and
prevents a background one-word task from inheriting a large interactive environment:

```bash
redline profile add --file examples/codex-minimal-devx-profile.yaml
redline profile add --file examples/claude-minimal-devx-profile.yaml
```

Minimal profiles deliberately omit repository instructions and disable tools. Do not use them for
code changes, tests, reviews, or any task that needs `AGENTS.md`, `CLAUDE.md`, skills, MCP servers,
or filesystem tools. Use a normal profile with only the customizations that task requires.

## Hermes

Redline can dispatch work to a remote [Hermes](https://github.com/nousresearch/hermes-agent)
Gateway. See [Hermes integration](hermes.md).

## Grok Bot

Redline can dispatch async research or small tasks to Growth Bot / Grok Bot over a webhook and
wait for an authenticated completion callback. See [Grok Bot integration](grok-bot.md) and
`examples/grok-bot-profile.yaml`.

## Related

- [Scheduling](scheduling.md)
- [Runs, logs, and notifications](runs-and-notifications.md)
- [CLI reference](cli.md)
