# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/).

## [Unreleased]

### Upgrade notes

- **Update your computer before your phone.** The new iPhone and iPad app and the updated Android
  pairing need this version of Redline on the computer.
- **Your accounts move to `accounts.yaml`.** On first start, Redline backs up `redline.yaml` and
  `accounts.yaml` and moves accounts out of `providers:`. Config files that share a folder now need
  their own `accounts_file:`. See [Where accounts live](docs/getting-started.md#where-accounts-live).
- **Automatic banked reset redemption now works, so upgrading can spend resets.** If an account
  has `banked_resets.on_expiry: redeem`, Redline will now use its expiring resets. It did not
  before because of a bug. Choose **Remind me** in dashboard Settings, or set `on_expiry: notify`,
  if you would rather decide each time.
- **Usage-limit stops are handled differently.** A Claude Code, Codex CLI or pi run that stops at
  the limit is recorded as a usage-limit stop, even if Claude exits 0, and its workspace is not
  removed by your cleanup policy. Automatic retries and the hand-off command are off until you
  set them on a profile.
- **The desktop dashboard has a new layout.** Switch to **Classic** to keep the previous one in this
  browser.
- **New Android notification channels start on**, even if you had turned **Jobs** or **Resets**
  off. Check **Settings → Notifications** in the app after upgrading.
- **An untouched five-hour window no longer counts as no five-hour limit.** The bundled `late`
  policy's `weekly_only_pace_thresholds` no longer apply to such Claude or Antigravity accounts, so
  jobs that started days before the weekly reset may now wait.
- **Check your scripts.** Many `redline` commands that used to ignore extra arguments now reject
  them, and `redline account discover --json` exits 1 when OpenUsage cannot be read.
  `redline reset redeem` exits 1 instead of 5 when another Claude grant has to be used first.
- **Source builds require Go 1.26.12 or later**, and self-hosting the relay needs Node.js 22.19 or
  later on the 22.x line, or 24 or later.
- **Before downgrading to 0.1.14**,
  [restore the configuration backups](docs/getting-started.md#where-accounts-live) and remove
  settings that 0.1.14 does not know, such as `reset_signals.antigravity` and `primer.failed` in
  `notifications.events`. The database is also migrated to add data for the new features.

### Highlights

- **A new dashboard built around the job queue**, with editable templates, profile search and grouped
  usage rings.
- **Pick up jobs cut off by a usage limit.** Redline can queue them again after the limit resets,
  continuing the same Claude Code session, or hand them to a command you choose.
- **Choose when your five-hour windows start** with the optional window primer.
- **Manage accounts from the apps.** Add, rename, switch off and remove them without a restart.
- **Decide what happens to expiring banked resets.** Automatic redemption, which was not running,
  now does.
- **Use Redline from more places**: a native iPhone and iPad app, a Raycast extension, a Claude Code
  plugin, and relay support on Windows and Linux.

### Added

- Manage accounts in dashboard **Settings > Accounts**: add, rename, switch off, switch on and remove them. Account changes from the dashboard, Android and CLI now apply immediately, without a restart. Running jobs finish, and a reset already being used completes.
- Start five-hour windows on a schedule or after each reset from the dashboard or with
  `redline primer`. The optional window primer supports Claude Code and Antigravity’s shared Claude
  and GPT pool. It is off until you enable it for an account, and uses a little allowance even when
  automatic job scheduling is off. See [Window primer](docs/scheduling.md#window-primer).
- Redline now recognizes a run that stopped because the account hit its usage limit, for Claude
  Code, Codex CLI and pi, including Claude runs that exit 0 at the limit. The run records the
  session ID and reset time when the CLI reports them, and its workspace is kept whatever the
  cleanup policy. Two new profile settings, available in the dashboard and MCP, decide what happens
  next. See [When a job hits the usage limit](docs/profiles-and-tasks.md#when-a-job-hits-the-usage-limit).
  - **Retry after the usage limit resets** (`retry_after_usage_limit`) puts the job back in the
    queue, held until the limit resets, at most three times in a row. With Git worktree and DevX
    workspaces, Claude Code continues the same session (`--resume`) in the same worktree, so partial
    work is neither lost nor redone. These waiting runs show as `usage_limit_waiting` and don't
    raise "Job needs attention", send a failure notification with a sound, or pause the account.
    Other harnesses start a fresh run.
  - `on_usage_limit_command` hands the job to something else, for example another harness or an
    OpenAI-compatible endpoint. If it exits 0, the run completes as `handed_off`.
- Claude Code runs record Claude Code's session ID on the run (`external.session_id`), so you can
  open a run's session yourself with `claude --resume`.
- Choose what happens when a banked reset is about to expire, per account, in dashboard Settings: use it automatically, get a reminder, or do nothing. Changes apply without a restart and take priority over `banked_resets` in the config file. If Settings shows them as view only on your own computer, reopen the dashboard from the Mac app or with `redline dashboard`.
- Choose which notifications you get. **Notifications…** in the macOS menu bar now has a switch for
  each kind: banked resets, reset announcements, accounts needing attention, job failures, scheduler
  and primer errors (new on the Mac, off by default), firesales, jobs starting and jobs completing.
  On Android, failed jobs and scheduler and primer errors move from the **Jobs** channel to a new
  **Errors** channel, account sign-in alerts to **Accounts**, and Codex reset announcements from
  **Resets** (now **Banked resets**) to **Reset announcements**, so each can be turned off without
  missing the others. The new channels start on, even if you had turned **Jobs** or **Resets** off.
  Job, scheduler and primer alerts now have a `title`, on phones and in hook payloads.
- Google Antigravity quota resets can be monitored like Codex ones. `reset_signals.antigravity`
  (`enabled`, `notify`, `firesale: off|notify|auto`) reads geminireset.com, antigravityreset.app
  and costgoat.com,
  sends `reset.announced`, and can run a firesale on the Antigravity pools the reset covers. These
  resets are posted as they roll out, so the firesale runs only on accounts whose own usage shows the
  reset has not reached them yet. It stops when the reset lands, or two hours after the post. It is
  off by default, and the existing `reset_signals` keys still mean Codex. `redline reset preview` and
  `redline reset firesale start|stop` accept `--provider antigravity`.
- The native iPhone and iPad app shows usage rings, efficiency, account settings, queue controls,
  scheduling, firesales, run timelines and logs. It supports per-device notification preferences and
  a follow-up Inbox in Explore demo or with a compatible desktop. Try the built-in demo or connect to
  a temporary synthetic computer through the optional hosted demo. Announced reset cards link to the
  contributing trackers, and the relay supports generic iOS notifications: devices fetch details from
  the paired computer, and revoking a device removes its push registration. Redline may ask for an
  App Store rating once you have viewed at least three finished jobs and come back to new results.
- Explore Android offline or pair with a temporary hosted demo. Try sample jobs, notification settings, reset actions and unpairing without spending quota.
- Connect Android through the hosted or self-hosted relay from Windows and Linux, using Windows Credential Manager or Linux Secret Service for hosted credentials.
- Codex accounts can opt into local App Server usage and banked reset reads and redemption. Existing collectors stay unchanged by default. An optional Claude Code status line helper shows initial usage while Redline waits for a full sample.
- New native Codex accounts added through the API use App Server. Jobs tied to a Codex login use its CLI home without inherited API key or access token overrides. Existing accounts keep their collector.
- The opt-in Muse personal assistant beta tracks weekly allowance and reset time, then runs
  scheduled jobs in separate side chats. Requires a separate `muse-cli` installation.
  The web dashboard, Mac menu bar
  and Android app show a weekly usage card with the next reset. Link it with
  `redline account add personal --provider muse --muse-beta`.
- Optional Raycast extension with Queue Redline Job, Search Redline Jobs, and Redline Status:
  capture one-off jobs with explicit profiles and disabled drafts, inspect recent results and
  delivery links, and view allowance and scheduler explanations with per-provider pause/resume.
  Every disconnected command includes Redline download and setup instructions. The extension
  connects to the existing local API and leaves dispatch decisions with the service.
  The extension requires an updated service with a private launcher socket for API requests.
  Search opens exact jobs and runs using short-lived, single-use browser codes. Run links
  preserve unread activity until you select Mark as Read. Opening a run in Activity still
  marks it read. The dashboard closes background streams and limits simultaneous live
  connections in browsers that support Web Locks. A run paused at the account's usage limit shows
  as "usage limit" in the extension and its AI search, not as failed.
- Raycast AI can now check allowance and scheduling status, find jobs and recent runs, and look up execution profiles for a disabled draft. The three tools are read-only and off by default. Redline Status and Raycast AI show when a scheduling decision was recorded and flag a missing dispatch policy.
- A local Claude Code plugin packages Redline MCP with setup, capacity checks and job queueing skills. See [the plugin guide](docs/claude-code-plugin.md).
- Open a failed job to retry it with its saved settings. The Queue shows job IDs, searches by status, and supports `[` and `]` for paging. Compact navigation marks unread Activity.
- Review opens while Hermes jobs load and explains when an existing Hermes job takes precedence over the draft prompt.
- Dashboard Settings separates accounts, Mac notifications, five-hour window schedules and banked resets. Local Mac dashboards can change the same eight alert preferences as the menu app. Browser tabs now show a transparent speedometer matching the dashboard logo.
- Queue and Activity now show job status with icons and labels. A blue New marker identifies unread runs.
- Open account settings from Usage or an individual usage card in the new queue. Search larger account lists by name, ID or provider.

### Changed

- The desktop dashboard now opens on a searchable job queue with editable templates,
  profile search and grouped usage rings. The queue shows when a job can resume or
  restart after a usage limit. Settings includes scheduling, window primers and banked
  resets. Switch to Classic to keep the previous layout in this browser.
- All accounts now live in `accounts.yaml`, so every account can be renamed, switched off or removed
  from the apps and CLI, including ones first written in `redline.yaml`. When the service starts, it
  backs up both files and moves accounts from `providers:` in `redline.yaml` with all their settings;
  other settings and comments stay. Accounts you add there later move at the next start. If anything
  is wrong, nothing changes and the service log says why. Paired devices can now edit these accounts
  too. To downgrade, [restore the backups](docs/getting-started.md#where-accounts-live) first. Config
  files that share a folder now need their own `accounts_file:`.
- iPhone and iPad now require an updated Redline desktop. They show Claude usage only from an optional local Claude Code status line, in view-only mode. Claude jobs, banked resets, Duet and Anthropic Console balances stay off the phone. Codex banked and announced resets remain available. Jobs with an external runtime or an ambiguous agent route stay on the Mac. Manage global scheduling on the Mac when any accounts or jobs are hidden.
- Update Redline on your computer before pairing Android. Scan a QR code or paste a pairing URL, open privacy and support links, opt into alerts and confirm manual job runs.
- Mobile alerts exclude private collector errors and account login prompts. Review those on the computer. Turn on Android notifications in Settings after pairing.
- Use separate Codex App Servers with `codex_home` per login. Mobile quota and reset alerts use supported sources, exclude older native Codex samples of unknown origin and keep job controls available without a shareable quota reading.
- Mobile clients switch to the relay sooner when a direct connection drops, avoid replaying commands and reconnect after stale usage streams.
- `redline reset redeem` now exits 1 instead of 5 when Claude says another grant has to be used
  first, and Redline keeps that reset available for retries and reminders.
- `redline demo serve` errors now start with the command and name the failing value: the address that is already in use (with a hint to pick another), the state directory that is not empty, or the scenario that does not exist.
- `redline reset` with no or an unknown subcommand now lists `signals`, `firesale` and `redeem`
  alongside `preview` in its usage message.
- Reset and firesale notifications on the Mac and Android now show times in the device's own time
  zone. The Mac also shows UTC after it, unless it matches local time.
- Workspace errors identify the affected directory, run and private hook logs.
- Push wake-up failures now identify the delivery and suggest what to check without logging credentials.
- The dashboard and menu bar now reuse display data briefly to reduce database reads. Scheduling still uses fresh data.
- Release builds now report the source commit date as the build date, and CLI binaries no longer
  contain local checkout paths.

### Fixed

- Antigravity usage no longer stops updating while a quota reset lands. A remaining fraction slightly above 1 now reads as full instead of failing the whole reading, and a rejected value is named in the error.
- `redline status`, `redline decision` and the MCP provider status tool now call Cursor's account window monthly, as the dashboard and apps do, instead of weekly.
- `redline run list`, `run show`, `task list`, `profile list`, `scheduler status`, `account list` and `account discover` now reject extra arguments. Before, they were silently ignored, so `redline run list --limit 200` printed the default 50 runs and reported success. `--json` is still accepted.
- The API now answers 400, not 500, when it refuses a gateway runtime connection with no URL, a negative `max_concurrent_runs` on a runtime connection or agent context, unsupported settings on a Muse or Duet execution profile, or a non-Claude Code harness on an account that reads a Claude Code profile.
- The MCP `redline_provider_status` summary now gives an API credits account's promotional and paid dollar balance. It described the grant as a weekly window with no short-window limit.
- The Android app no longer labels an account "Signed out" when its source only reports out-of-date numbers, and shows "Accounts differ" when Antigravity is signed in to a different Google account.
- The firesale notification for an API credits account says when the promotional credit expires. It described the balance in weekly subscription terms, sometimes with a negative figure ("-2% behind weekly pace before the credit expiry").
- A run's link to another site is no longer shown as a pull request or issue just because its address contains a `github.com/…/pull/…` or `…/issues/…` path.
- Windows: notification commands, workspace hooks and Custom command harnesses keep their quotes. A quoted path or argument, including `bash -lc "..."`, reached `cmd.exe` with stray backslashes, so the command failed or received the wrong text.
- The reason an API credits account gives for holding work now states the configured `firesale_window` exactly. A 60 hour window read "within 2 days", though grants up to 60 hours from expiry were already being spent.
- The Mac menu bar's Cursor usage times now read "1h" and "1d" instead of "60m" and "24h" just before the hour or day boundary.
- `redline decision` and `POST /v1/providers/{account}/decision` now report `WAIT` with mode `paused` for a paused account. Before, they could report `RUN` although Redline would not dispatch anything.
- `redline profile add` now rejects extra arguments. Before, `--file *.yaml` created only the first profile, silently ignored the other files and any flags after them, and reported success.
- The phone web app no longer shows a pace surplus one point higher than the desktop dashboard: a 14% surplus read as "15% surplus".
- The Android app now states a configured API credits firesale window exactly. A 36h window read as "runs within 1 day of expiry"; it now reads "36 hours", matching the web dashboard.
- The Mac app's API credits card no longer words a sample just under an hour or a day old as "60 mins ago" or "24 hrs ago"; it reads "1 hr ago" or "1 day ago".
- The formatted log view in the web dashboard now shows Antigravity runs. Before, every line read
  only `event`, hiding the reply, tool calls and errors; you had to switch to the raw view.
- A timed manual firesale no longer ends early, reporting that the weekly window reset, when that reset happened before the firesale started and Redline had not read the new window yet.
- When Redline can measure only one of your accounts, the Efficiency page now says "the one
  account it can measure" instead of "the 1 accounts".
- Run results no longer list GitHub's `/pull/new/<branch>` or `/issues/new`
  links as a pull request or issue that was never created.
- `redline account disable`, `enable` and `remove` now stop when given anything besides one account
  ID. Before, they acted on the first ID and ignored the rest while reporting success, so a second
  account stayed enabled and `remove <id> --dry-run` removed the account.
- **Retry job** on the dashboard's failed-job banner now follows the job's current account. After a failed job moved to another account, it could resume scheduling on the old, paused account, or leave the new one paused.
- Claude Duet accounts now stay at one job at a time. A concurrency override (from the API, CLI or MCP) or `firesale_max_concurrent_runs` above 1 could start a second job, which Duet refuses. Such overrides are now rejected, stored ones are ignored, and a config that sets the firesale limit above 1 for Duet no longer loads.
- `redline later - --tier expiring` (or anything else after `-`) now reports the extra argument.
  Before, it never read stdin and queued `- --tier expiring` as the task, losing the piped text.
- Commands that take only flags now reject a stray argument. Before, every flag after it was
  silently dropped: `redline scheduler execute` could run without `--revision`, `redline health
  7d` showed the last 24 hours, and `redline serve` could ignore `--listen`.
- A job can report its result when `run_artifacts_dir` is relative, as in the example config. The
  agent and hooks now get `REDLINE_RESULT_FILE` as an absolute path; before, they resolved it
  inside the workspace, so writing it failed or the report was never read.
- Creating a job, execution profile, Hermes connection or agent context with an ID that is already taken now returns 409 and says the ID exists, instead of 500 with a database error.
- Editing a Hermes job keeps changes made while available jobs load. Retrying a failed job now confirms when scheduling will resume for the whole account and reports partial failures.
- Editing a job while its Hermes host is unavailable now keeps the saved Hermes job selection.
- `redline account add`, `edit`, `add-profile`, `add-openai-credits` and `add-claude-credits` now
  stop at a stray argument, such as the second word of an unquoted `--label`. Before, they reported
  success but ignored every flag after it, including `--card` and `--dry-run`.
- The MCP `redline_task_create` tool no longer says it created a queued task when it saved a disabled draft. It now says the task is disabled and will not run until enabled.
- The MCP `redline_scheduler_dispatch` tool no longer says "Dispatched" when nothing was launched. Its summary now names the new run, or says no job was launched and why.
- `redline account discover --json` now exits with status 1 when OpenUsage cannot be read, as it
  already did without `--json`, so scripts no longer take a failed discovery for an empty one.
- `redline later` and `redline task add --profile auto` run with `GIT_DIR` or `GIT_WORK_TREE` set (for
  example from a Git hook) no longer match the profile against the wrong directory, which could queue
  the job for another repository.
- The `command` workspace provider now resolves a relative `working_directory` from
  `prepare_command` against the repository, where the command runs. It was resolved against the
  service's own directory, so `"."` started the agent there and other relative paths failed.
- A service started with `GIT_DIR`, `GIT_WORK_TREE` or similar set (for example from a Git hook) no longer passes them to agent runs, workspace hooks or DevX. An agent's commits could land in that other repository instead of its workspace.
- Disabling a running job, or retrying a job that isn't waiting for a retry, now answers 409
  conflict and names the job's state, instead of saying the job was not found.
- Using a banked reset after restarting Redline no longer asks the provider for the reset list again
  while an earlier failed request (such as a rate limit) is still being waited out.
- The dashboard job dialog no longer lets a slow Hermes host, asked about a previously selected profile, replace or clear the existing-job list of the profile now selected.
- The mobile dashboard's Queue tab no longer shows another account's jobs when you switch accounts before the previous queue has loaded.
- Dashboard Profiles: opening a second profile while a Hermes profile was still connecting could fill the form with the Hermes profile's repository and settings, so **Save profile** wrote them to the second profile.
- Importing a Hermes Desktop session no longer fails or reads the wrong file when the Hermes Cookies path contains `#` or `%`.
- A run summary that links a pull request as `[https://…](https://…)` now saves
  that link correctly instead of joining both copies into one broken address.
- On Windows, Redline can read the Cursor app's sign-in again. It could not open Cursor's state database, so built-in Cursor usage tracking reported Cursor as signed out and `provider: cursor` accounts were never scheduled.
- Token-log import no longer reads an empty database when the Gatepost database path contains a `?`; it now opens that file read-only.
- An OpenUsage 5-hour line with no `limit` now holds dispatch as unreadable, instead of being read
  as a plan with no 5-hour limit and leaving the weekly window to decide alone.
- The phone app's run log now shows why a Claude Code run ended with an error, such as reaching
  its turn or budget limit. That final line was left out.
- Turning scheduling on or off no longer fails with "Cannot safely update scheduler.enabled" when the config file has a `scheduler:` section with no settings in it, for example with every setting commented out.
- The dashboard no longer fails to load when an account's saved dispatch policy was
  renamed or removed from `redline.yaml`. That account is held, says why, and its
  policy selector can replace the override.
- Claude and Codex token-refresh and credential-file errors now name the endpoint, HTTP status and OAuth error code, the credential file path, and the fix, without quoting response bodies or credential contents.
- Jobs on a Claude Code profile account no longer inherit `CLAUDE_CODE_USE_FOUNDRY` and other cloud
  switches, or `ANTHROPIC_CUSTOM_HEADERS`, from the Redline service. Only the Bedrock and Vertex
  switches were removed, so a job could be billed to a cloud account instead of the profile's
  subscription.
- `redline serve` now starts from a group-writable folder, such as a fresh clone on Ubuntu, when the relay is off and has never been set up. Turning the relay on still requires removing group write access, and the error now shows the `chmod` command.
- The notification command no longer inherits Redline's service-only variables (`REDLINE_OPENAI_SESSION_KEY` and the API-credit run markers), matching the hooks Redline starts.
- A failed workspace preparation now saves command diagnostics in `prepare_stdout` when the command fails or returns invalid JSON. Successful workspace metadata stays out of the log.
- `redline status` and `redline decision` now show an API credits account's dollar balance (promotional credit, next expiry and paid credit) instead of 5-hour and weekly windows it does not have.
- The MCP `redline_provider_status` summary no longer says an account has no short-window limit when its five-hour window has not started yet or cannot be read.
- The MCP run list no longer reports one more than the requested limit as the total number of runs (for example, "20 of 21"); it now says that more are available.
- Android no longer repeats old notifications after push is set up when an earlier notification finished, or was recovered after a restart, later than newer ones.
- The service log now says when the scheduler or usage monitor fails for an account, what failed, and
  when it recovers. An unchanged failure is repeated every 6 hours rather than on every check.
  Stale-usage errors give the time the data was observed and the `max_snapshot_age` limit, and when
  both usage sources fail the error names both causes.
- The Android app no longer shows a made-up start time ("jobs from 6:09 PM if usage stays flat") for a waiting account when the desktop projects no start. It shows the weekly floor or the reason for waiting instead.
- Upgrading an older database no longer fails at startup when the same usage snapshot was stored under two spellings of one instant (for example `Z` and `+05:00`); the newest is kept.
- Antigravity usage checks now enforce their 256 KiB limit on `agy` output instead of reading all of it into memory.
- Antigravity window primer pings no longer fail with "did not confirm a successful ping" when `agy` prints a long event stream.
- Screen readers now announce which window each meter in an expanded dashboard usage card belongs to (for example "5-hour window: 45% remaining") instead of an unnamed "45% remaining".
- The macOS run log window only makes `http` and `https` links clickable in a run's
  result and artifacts, as the web dashboard does. An agent could previously put a
  link there that opened a local file or another app.
- A recurring job whose minimum interval is under a minute (for example `30s`, set through the CLI or API) now shows that interval in the dashboard job list instead of rounding it to "1m" or "0m".
- On Windows, a Hermes connection can use a credential file again. Every file was rejected as
  accessible to group or other users, because Windows does not report Unix permissions.
- Banked reset reminders are no longer thrown off by a paused or not-yet-started reset. Holding one
  made reminders report every reset as expiring at the soonest deadline, and in automatic redemption
  mode asked you to redeem a reset that Redline was already going to use.
- Redeeming a banked reset no longer shows a paused or not-yet-started reset's deadline as the next
  expiry of the resets you can still use.
- Automatic redemption of expiring banked resets now runs. A timing bug meant it never attempted
  one, so resets set to be used automatically expired unused without a warning. If a reset is still
  unredeemed 30 minutes before it expires (or half of `redeem_lead`, if shorter), you now also get
  a "redeem it now" alert. When several are due,
  the one that expires first is used first.
- OpenUsage allowances no longer read as full when a usage line arrives without its used amount; Redline now treats that response as incomplete and waits.
- Cursor on-demand spend no longer shows as fully used when Cursor reports a limit and zero spend but no remaining amount.
- `GET /v1/dashboard?fields=` can now select `reset_signal`, `host_os`, `listen_address` and `config_path`, so a trimmed client can read every dashboard member; the `fields` parameter is now documented in the API reference.
- Jobs using a newer or dated Fable model ID, such as `claude-fable-5-2`, now wait for the Fable weekly
  allowance. Before, they could start on shared allowance with the Fable allowance used up.
- A Claude usage reply whose Fable limit has no percentage is now rejected instead of being read as unused, so Redline waits rather than treating that allowance as full.
- A Hermes job whose turn ends in an error or is interrupted is now marked failed, with the reason, instead of completed.
- Run summaries no longer skip the first line of an output log that is exactly one byte larger than the 512 KiB summary window.
- `redline demo serve` now refuses Redline's production port when it is written with leading zeros, such as `127.0.0.1:07436`.
- Usage history now keeps both accounts’ token counts when two accounts share a source ID.
- Codex usage no longer reads as a full allowance when a usage window arrives without its used percentage; Redline now treats that response as incomplete and waits.
- Codex jobs no longer pause an account when a failed run's command output or agent message says
  “not logged in” or “login required”. Redline checks Codex’s stderr and its own error events.
- Creating an agent context without a session mode now answers with the saved `isolated` mode instead of an empty one.
- Android alerts now recover when the desktop loses a push registration. Redline also gives new Firebase registrations a moment to become active before sending the first alert.
- Keep an OpenAI API credits balance that is exactly at your `min_promo_balance` floor from starting jobs because of floating-point rounding.
- Cursor accounts no longer stall the scheduler when `cursor-agent status` leaves
  a background process holding its output; the account check now stops waiting
  shortly after the command exits or times out.
- Cursor usage errors from OpenUsage no longer include the account's email address on the dashboard, on the phone, or in newly stored usage snapshots.
- Redline's built-in Cursor tracking no longer mixes your own on-demand cap with the team pool's
  spend, which could show a member who had spent nothing as over their limit.
- The web dashboard no longer drops keyboard focus when a live update redraws the control you are on, including runs, jobs, and the run you return to after closing its logs.
- `redline task add --file` and `redline profile add --file` now refuse a file
  holding more than one YAML document, instead of creating the first, silently
  ignoring the rest and reporting success.
- Disabling and then enabling a one-off job that had already succeeded no longer queues it to run again.
- Looking up installed agent CLIs (for job profile options) no longer hangs when a CLI leaves a background process running.
- Enabling a finished one-off job that was made recurring while disabled now queues it, instead of leaving it completed and never running again.
- `redline scheduler evaluate` and `execute` no longer print 0% remaining, year-1 reset
  times, or an unrestricted 5-hour window when an account is held before its usage is read
  (for example while paused). They say the usage was not read.
- Hermes runs and discovery no longer hang when the Gateway streams many
  events before answering a request.
- `redline later` no longer warns that no repository profile matched when your default profile is one
  of several that use the current repository; `--json` now reports `profile_resolution` as `repository`.
- `redline later "text" --tier …` (or any other `later` flag after quoted text) is now refused instead of queueing the flag as part of the task with the default settings.
- `redline later` and `task add --profile auto` now find a profile whose repository
  path was typed in a different case on a case-insensitive filesystem, such as the
  macOS default, instead of saying no profile uses the repository.
- The phone apps and menu-bar app no longer show an account bound to a non-default OpenUsage card as ready to run. The dashboard API now reports its latest decision as held (`WAIT`, `login_unknown`) instead of the last one recorded.
- The Mac app now resumes a paused account and retries its failed job in one step, or changes nothing. It follows a job that moved to another account, and the button says **Resume & retry** when it will resume scheduling.
- MCP task tools report an unset `min_interval` or `firesale_min_interval` as `""` instead of `"0s"`, so task values can be passed back to create or update a task.
- Phone apps: a refusal without a stated reason now reads "404 Not Found" once, instead of repeating the code, or showing only the code over the relay.
- Mobile dashboard: keyboard and screen reader focus now follows a run into its details and back, and stays on a run when live updates redraw the list.
- Android: the Usage header's "sampled … ago" no longer counts accounts already marked out of date, unless no account is current.
- The error for an unknown `notifications.events` entry now lists every accepted event, including `account.needs_login` and `account.session_key_needed`.
- `redline pause` and `redline resume` now print JSON when given `--json`, instead of the plain confirmation line.
- The phone's Accounts screen no longer says a Claude Code profile account reads the computer's default Claude login.
- A Pi job whose model request failed (for example a rejected API key or a provider outage) is now recorded as failed instead of completed.
- Creating or updating an execution profile now refuses a misspelled `cleanup_policy` (such as
  `on-success`). It used to be saved, and every run of the profile then ended with a failed
  finalize step and left its workspace behind.
- The sign-in commands in a Claude Code profile account's setup text and in its
  signed-out and expired-login errors now quote the profile directory, so they
  work when the path has spaces or other characters the shell would read.
- `redline account add-profile` now quotes the profile directory in the sign-in
  command it prints, so the command works when the path has spaces or other
  characters the shell would read.
- The relay URL check now rejects addresses written in shortened, combined or
  hexadecimal form (such as `127.1`) and `localhost.`, which it accepted as host
  names in pairing codes and desktop configuration.
- Phones reaching Redline through the relay are no longer refused with "Redline does not trust this host" when the service listens on a wildcard address such as `--listen 0.0.0.0:7436`.
- **Resume & retry** on the dashboard now resumes the account and retries the job in one step, or changes nothing. If the job moved to another account in the meantime, the dashboard refreshes so you can confirm the right one.
- A run that stopped before its final answer, for example on a timeout or a turn limit, is no longer summarized with raw tool output or its own prompt.
- One very long line (over 64 MiB) in a run's output no longer loses that run's token usage or stops usage import for the account.
- Turning automatic scheduling on or off now works when the configuration file
  starts with a byte order mark, as files saved by some Windows tools do.
- A Claude or Antigravity account whose five-hour window has not started yet is no longer treated as
  having none. The bundled `late` policy's `weekly_only_pace_thresholds`, meant for accounts without
  a five-hour limit, could start jobs on such an account days before its weekly reset.

### Security

- Build with Go 1.26.12, which fixes security flaws in the Go HTTP and MIME libraries that Redline uses.
- Updated the relay's Wrangler and Cloudflare test tooling to clear high-severity `ws` and `zod`
  advisories. Self-hosting the relay now needs Node.js 22.19 or later on the 22.x line, or 24 or
  later.

### Pricing

- Usage from Claude Opus 5.6 and Sonnet 5.6 is now priced at their own
  API rates instead of the higher Opus 5 and Sonnet 5 ones, which overstated
  their cost in allowance and capacity estimates.

### Documentation

- The README and guides list Cursor and Antigravity among the supported harnesses. The CLI and API
  references say how to add Muse and Claude Duet accounts, the API reference lists the accounts,
  pairing status and relay endpoints, and the relay setup instructions are corrected.

## [0.1.14] - 2026-12-21

### Highlights

- **Schedule your first job in one step.** Choose **Create job & enable scheduling** to let
  Redline start work when capacity allows. **Queue only** leaves scheduling off. If another
  client switches it on during setup, you can review the change without losing your draft.
- **See where your allowance went.** The Efficiency view on the dashboard and Android shows
  how much you used, how much expired unused and how much went to Redline jobs.
- **See which banked resets you can use.** Android shows reset types, deadlines and reasons
  a reset is unavailable. Redline lists deadlines per reset and skips
  paused or future resets when showing which one expires next.
- **Use more sources of capacity.** Redline supports eligible OpenAI and Claude subscription
  API credits, Google Antigravity and an opt-in Claude Duet beta on macOS.

### Upgrade notes

- Upgrading preserves your scheduling setting. On a fresh install, automatic scheduling
  starts off. Enabling it applies to all enabled jobs, including future ones.
- **Claude Code profile renewal is on by default outside Windows.** For separate Claude Code
  profiles, Redline first tries `claude auth status`. If needed, it can send up to six
  one-word Haiku requests per seat per day. These use tokens and can start a five-hour window
  on an idle seat. Set `usage_monitor.keep_profile_logins_fresh: false` to opt out.
  This does not affect the default Claude login or Codex.
- **Source builds require Go 1.26.11 or later.**
- **Before downgrading to 0.1.13**, restore compatible configuration and account files.
  Remove new API credits, Antigravity and Duet accounts and any new settings, including
  `api_credits`, `antigravity_pool`, `agy_path`, `duet_identity` and `keep_profile_logins_fresh`.
  For a managed API credits account, run `redline account clear-keys <id>` before
  `redline account remove <id>`. Reassign or remove its profiles first. The database changes
  add a credits column, rollover summaries and indexes.

### Added

- Manage scheduling from the dashboard, Mac menu, mobile web, Android, CLI or MCP.
  Changes take effect immediately and persist across restarts. On mobile, a warning
  explains why queued jobs are waiting and offers **Enable automatic scheduling**.
  To stop new automatic starts, open **Settings** or run `redline scheduler disable`.
  Active runs continue.
- [Claude Duet](docs/profiles-and-tasks.md#claude-duet-on-macos) is an opt-in macOS beta for weekly promotional balances and task dispatch. Keep the native Duet app running with Tasks and usage details open.

- The Mac menu now adapts usage gauges to the account count, with reset countdowns and numeric pace for each window, banked reset expiries and per-account details.
- The Mac usage grid includes promotional API balances, grant expiry and pace, plus rings for Grok model pools and Grok Bot. Open an account to pause or resume scheduling. Open Grok details for on-demand spend and credit balances.
- **Crouton HQ hosted relay** (`redline-relay.croutonhq.com`): the hosted end-to-end encrypted relay is now available in macOS **Pair a Device** and via `redline relay signin`, signing your Mac into your Crouton HQ account (`account.croutonhq.com/redline`) with a browser confirmation code instead of pasting a separate license key.
- Launch metrics report how often each account's 5-hour window held work back:
  `short_window_blocks` and `short_window_block_rate` (automatic checks that waited on the 5-hour
  reserve), `short_windows` (windows read, how many ran out, minutes spent at the limit, and allowance
  that came back mid-window by more than 5 points), and
  `jobs.short_limit_failures` (Antigravity runs cut off by the 5-hour limit). Antigravity's Gemini
  and partner pools are reported separately.
- Google Antigravity accounts (`provider: antigravity`) are monitored through Google's `agy` CLI:
  one account per model group (`antigravity_pool: gemini` or `partner`), each with its own weekly
  and 5-hour windows on the web dashboard and `/m`. Usage is read with `agy usage --json` and held
  as unknown whenever the output is incomplete or the CLI is signed out or switched to another
  Google account. `redline account add-antigravity` adds both accounts after checking the CLI.
  Jobs run on them with the new `antigravity` harness, which starts `agy` headless in the job's
  workspace with a model from the account's group. Runs follow your own `agy` settings and may
  always edit files in their workspace; a profile can add `--dangerously-skip-permissions` and a few
  other agy flags in its harness args. A run that `agy` reports as successful but that was refused an
  action it needed is marked failed, with the fix in its error.
- An **Efficiency** page on the web dashboard and an **Efficiency** tab in the Android app show how
  much of each account's allowance was used, how much expired unused at reset, and how much Redline
  jobs put to work, for the last window, the last 4 or 12 weeks (months for monthly quotas), or all time. Accounts are ranked from most
  to least efficient; monthly quotas (Cursor) have their own section. Allowance left when a reset
  came early counts as lost, with a toggle to leave those windows out. The data comes from
  `GET /v1/metrics/efficiency`.
- `redline metrics rollovers [--days 56] [--provider ID]` (`GET /v1/metrics/rollovers`) reports how
  much weekly allowance each account still had when its window rolled over: the last reading before
  each rollover, how long before the reset it was taken, and per-account average, min, max and total
  leftover. It is computed from the usage history Redline already stores, so it covers past weeks
  too. Allowance left when a reset came early (redeemed or provider-issued) counts as lost too,
  since it was paid for and unused; `--exclude-early` (`exclude_early=true`) leaves those out.
- The Android Usage tab has a ring layout, on by default and switchable back to the classic
  cards in **Settings › Display**. Each account is a tile with concentric rings (outer weekly,
  inner 5-hour; weekly percent left is the big number), a pace notch on every ring and bar, a
  red hatch when 5+ points behind pace and a teal one at 15+ points to spare, a banked-reset
  count that turns amber when one expires within a day, and the provider's official mark.
  "Needs attention" lists only accounts with a broken session. API credits show dollars paced
  over the grant's life; Cursor's card splits into **Grok models** and **Grok Bot** tiles and
  Cursor is named Grok on this layout. Tapping a tile opens every meter as bars on one scale,
  the scheduling line, banked resets by kind and the account's actions. See
  [the ring layout](docs/mobile.md#the-ring-layout-android).
- Codex account cards note an announced reset that is still pending: "Announced reset by 4:00 PM
  (in 3 hrs)" on the web dashboard, the `/m` mobile dashboard, the Android app and the macOS menu
  bar, with the announcer, a link to the post, "not confirmed for this account", and "firesale
  running" when one is. It appears only
  for a promised or scheduled reset with a deadline (with `reset_signals.enabled`), disappears
  when the deadline passes, and never replaces the account's own reset times. The dashboard API
  adds `providers[].pending_reset`.
- `pbpaste | redline account add-claude-credits <id> --session-key-stdin` adds a Claude API
  credits account in one command, even beside an existing one: Redline finds the login's one
  Console organization with API access from the session key, saves it as `organization_id`,
  and prints its UUID and name. A rejected session key, a login with no API organization, or
  one with several (listed by UUID and name, to rerun with `--organization-id`) is refused with
  what to do, and neither the account nor the key is saved. `--organization-id` still skips
  the lookup.
- OpenAI API credits accounts. Redline reads the monthly API credits an eligible ChatGPT Pro or
  Business subscription grants to a linked API organization, shows the promotional balance and
  its expiry in dollars on the desktop dashboard, the menu bar, the Android app and the mobile
  web page, and spends it on queued `pi` and `command` jobs before it lapses (firesale near
  expiry by default, or even pacing). A job starts only while the balance, less a reservation
  for each run already in flight, is above a dollar floor you set; the floor gates job starts
  and is not a hard spending cap, since a running job is not stopped. Purchased credit is never
  scheduling capacity. Runs get the account's own API key. Keys are entered with
  `redline account add-openai-credits`, `set-session-key` and `set-api-key` on the machine
  running Redline and stored in the Keychain (or owner-only files elsewhere). An expired or
  missing session key sends an opt-in `account.session_key_needed` notification once.
- Claude API credits accounts (`anthropic-api-credits`). Redline reads the API credit a Claude
  subscription grants to a linked Claude Console organization, and shows and spends it the same
  way as OpenAI API credits, labelled "Claude API credits" on every dashboard. Only in-effect
  subscription credit is capacity. Purchased credit and other promotions are shown but never
  scheduled, and an unrecognised response holds work. Queued `claude-code`, `pi` (`anthropic/…`
  models) and `command` jobs can spend it. Claude Code runs with the account's API key in a fresh,
  empty, run-scoped `CLAUDE_CONFIG_DIR`, so a stored subscription login is never used. pi runs load a
  Redline extension that sends Anthropic models through `$ANTHROPIC_API_KEY`. Keys are entered with
  `redline account add-claude-credits`, `set-session-key` (the platform.claude.com `sessionKey`
  cookie) and `set-api-key` (`sk-ant-api…`), and are never put in a command line. For a hard
  spending cap, use a key from a dedicated Console workspace with a spend limit.
- The Android app shows banked resets by kind ("Full 1 · Fable 3"), tappable to list each
  kind's deadlines and why any can't be spent now (paused, not active yet), matching the
  desktop and the mobile web page. A phone talking to an older desktop shows the plain count
  as before.
- The Android app draws the pace mark on Cursor's usage card too: Grok Bot's weekly allowance
  and the monthly model pools get the same white tick, and the same "ahead / on / behind pace"
  TalkBack sentence, as the Claude and Codex meters. No mark is drawn when Cursor reported no
  reset, or while the card is out of date.

### Changed

- DevX sessions for this repo (contributors) start the agent picked at session creation
  (`devx session create --agent`; Pi by default) in a first window named after it. The old agent
  window is now a `shell` window with the session's ports, and the separate Codex window is
  skipped when Codex is the session agent. Needs a DevX build with jfox85/devx#137.
- `redline status` without `--provider` now lists the configured account IDs (read through the
  local API) and points at `redline account list`; if the service is unreachable it prints a short
  hint to run `redline account list` instead.
- `redline serve` startup failures now say what was being attempted and with which values: the
  listen address (with a hint when the port is already in use), the config and database paths, and
  the recovery step that failed.
- Accounts are listed in the order to look at them, not by account ID:
  - first, accounts whose usage cannot be read (signed out, failing, out of date);
  - then, soonest first, accounts about to lose allowance: their window resets with at least 10%
    left, or a banked reset they can spend expires (however little of the window is left);
  - last, accounts with neither.

  Paused accounts are ranked the same way, since their allowance can still be used by hand. The
  order comes from `/v1/dashboard`, so the web and `/m` dashboards, the Android app and the macOS
  menu bar agree. A card holding several accounts of one provider sits where its first account
  ranks.
- A multi-account card in the Android app is as tall as the page showing, so the Overview no
  longer leaves blank space under its rows.
- Adding a second API credits account without an organization now says how to give it one:
  for Claude, the one-command form above; for OpenAI, `--org org-…` (Settings › Organization ›
  General on platform.openai.com).
- A Claude API credits account's run key can now be a personal (`sk-ant-usr…`) or service
  account (`sk-ant-svc…`) key, as well as a legacy `sk-ant-api…` workspace key. It must be
  scoped to one workspace, because Redline can't send `anthropic-workspace-id` for an unscoped
  key. `set-api-key` names a Console session key, a subscription (OAuth) token or an Admin key
  when given one, and `set-session-key` refuses all three kinds of API key.
- Config validation errors now include the offending value and a fix hint: a missing or unknown
  `active_policy`, `database`, or `providers` entry, `weekly_policy`, `session_reserve`,
  `banked_resets` `on_expiry`, and `reset_signals` `poll_interval`/`firesale` settings.

### Fixed

- The dashboard checks scheduling status after a lost activation response. It keeps the
  first-job draft open if another client enabled scheduling before a queue-only save.
- Android keeps the latest scheduling status when refreshes and live updates arrive out of
  order. It reports an unconfirmed change separately from a connection failure.
- The Mac menu shows the scheduling confirmation even from account details. Mac and Android
  label accounts with spare capacity **Eligible** to distinguish them from active runs.
- An unused, signed-out starter account no longer causes a dispatch error. The account still
  shows its sign-in status, and Redline still reports errors for accounts with queued work.
- First-run setup now checks for a supported agent before workspace setup. An unavailable
  account no longer interrupts setup for another provider.
- The CLI explains how to restore a refused OpenUsage connection. Task action help flags
  now show usage without sending a request to the service.
- Dashboard: setup, job, profile and runtime form errors and the error banner are now announced
  by screen readers when they appear (`role="alert"`), instead of appearing silently. A failed
  **Refresh detection** reload is reported inside the setup guide, and a Hermes discovery failure
  after saving a connection is reported in the profile form instead of the closed connection dialog,
  and cleared once a retry, including **Refresh Hermes**, succeeds.
- The provider status API now explains when a configured account has no usage snapshot and how to refresh it.
- The profile editor's repository picker and repository path fields now have
  accessible names, so screen readers no longer announce them as unlabeled.
- The headless quickstart now downloads the example configuration for the latest release. The MCP and launchd instructions explain how to use a custom configuration path.
- A paired device name containing a tab or newline keeps the word break ("Pixel 8 Pro") instead of
  running the words together ("Pixel8 Pro").
- Only the owner can redirect runtime credentials. Paired devices can still import the local Hermes Desktop connection.
- Antigravity usage errors and log lines longer than 160 bytes no longer cut a multi-byte character
  in half, which left invalid UTF-8 in the message.
- An Antigravity account whose model group is untouched after its weekly reset no longer shows as
  stale with last week's numbers. `agy` reports a full weekly window with no reset time until the
  group is first used; Redline now reads that, shows the weekly window as not reported, and holds
  dispatch until there is a reset to pace against.
- The MCP `redline_provider_capacity` summary says "1 snapshot" and "1 token observation", not
  "1 snapshots" and "1 token observations".
- The MCP `redline_overview` summary reports how many providers and tasks there are, instead of
  stopping at the 20 it lists.
- Antigravity: a long `agy --version` string is no longer cut mid-character in the stored snapshot payload.
- A Pi session line larger than 64 MiB is skipped so token usage from other records and sessions remains available.
- CLI errors for a non-JSON error response no longer repeat the status code (`404 404 Not Found`).
- `POST /v1/tasks/{id}/{control}` with an unsupported control now answers **404** like the
  provider controls, not **500**. The supported controls are `enable`, `disable` and `retry`;
  `POST /v1/tasks/{id}/dispatch` is a separate endpoint and is unchanged.
- A paired device name cut at the 100-character limit no longer ends in a stray space.
- Concurrent first launches now share a complete API token, avoiding intermittent startup errors.
- The scratch cleanup log now uses “1 directory” when it removes a single directory.
- The Mac tray keeps keyboard navigation in view, hides live readings while offline, and marks expired reset balances as last known. Pace and Grok reset times now respect window boundaries and stale reports.
- The Android health line says "1 dispatch error" and "1 notification failure" instead of
  "1 dispatch errors" and "1 notification failures".
- The Android app showed a successful run as "Failed", and counted it among the failures, when the
  run's result manifest (`REDLINE_RESULT_FILE`) named its own outcome, such as `changes_proposed`.
- The mobile dashboard's "Run now" confirmation and job action sheet now move keyboard focus
  into the dialog, keep Tab inside it, close on Escape, and return focus to the control that
  opened them (or to the Runs tab after a run is admitted).
- The mobile dashboard Runs tab badge is announced as "1 unread run", not "1 unread runs".
- `redline account profiles` no longer corrupts the suggested label for a Claude Code profile
  directory whose name (or a word in it) begins with a non-ASCII character, such as `élan`.
- A Codex or Cursor access token whose `exp` claim is fractional or in exponent notation is now refreshed before it expires, instead of being treated as having no expiry.
- An Antigravity run error built from agy's CRLF-terminated output no longer ends in a stray
  carriage return.
- Claude Code jobs no longer pause an account when a tool reports “not logged in”. Redline checks Claude’s stderr and structured authentication errors.
- The Android queue no longer says "cooldown for 0s" for a task with under a second of cooldown left.
- Android run logs no longer show a raw JSON line for a transcript entry whose message content is a plain string (such as the prompt echo).
- The run-log dialog tells screen readers which stream (stdout/stderr) and view (Formatted/Raw)
  is selected, instead of showing it only through colour. A slow response for the stream you
  switched away from no longer replaces the selected stream's log.
- The run-log dialog no longer fails to render when a Claude Code log has a message whose content is a plain string rather than a list of blocks.
- `redline run watch` no longer leaves a space before the "..." when it shortens a long run summary.
- The API rejects a day duration too small to represent, such as `"1e-15d"`, with HTTP 400
  instead of silently treating it as unset, matching how `"0d"` is already rejected.
- Dashboard: the provider usage tiles tell screen readers whether their details panel is expanded or collapsed.
- Dashboard: each row's **Manage** button in the Scheduled jobs table is named for its job ("Manage Audit authentication"), so screen-reader users can tell the buttons apart.
- Dashboard: screen readers now announce the help text of every **?** help icon, including those on provider cards and the dispatch policy control, which previously showed it only as a hover tooltip.
- On Windows, a mixed-case `Cursor_Api_Key` or `Gemini_Api_Key` in the environment is no longer
  passed to the Cursor and Antigravity CLIs; their credential scrubbing now ignores case there, as
  it already did for the other variables Redline strips.
- A long Claude Console organization name cut at its length limit no longer shows a space before
  the ellipsis.
- The API credits rules line shows a sub-day `firesale_window` in hours (for example
  "within 12 hours of expiry") instead of rounding it to whole days.
- A long Cursor usage error that contains non-ASCII text is shortened on a character boundary, so
  it no longer ends in a broken character before the `...`.
- Cursor model discovery drops the `(current)` and `(default)` markers from model labels, not
  just `(current, default)`.
- The Efficiency page says "1 window", not "1 windows", for an account with one completed window.
- The Efficiency page's 4- and 12-month ranges for monthly quotas no longer start a day late when
  today's date does not exist in the target month (for example, Aug 31 counting back four months).
- Capacity and cost estimates now group reset times less than an hour apart to avoid splitting a window when reported times vary by a few seconds.
- A banked-reset expiry notification with just under an hour left now says "1h" instead of "60m".
- A reset announcement quote cut at its length limit no longer ends in a stray space.
- Redline limits Hermes Gateway HTTP responses to 16 MiB. If a successful job trigger exceeds
  the limit, Redline continues monitoring the requested job without repeating the trigger.
- A promotional credit about to lapse is described as expiring in "1 minute", not "1 minutes".
- `redline notification test --push` says "1 device woken" instead of "1 devices woken".
- Launch metrics' `short_windows.lowest_remaining` no longer comes from a 5-hour reading taken
  after that window reset, and is left out when no reading falls inside a window.
- A Codex usage response whose 5-hour or weekly window has no reset time is now rejected as
  incomplete. It was read as resetting at 1970-01-01, which fed the scheduler a window that looked
  already over.
- The Android credits card no longer words a sample just under an hour or a day old as "60 mins ago" or "24 hrs ago"; it rolls over to "1 hr ago" or "1 day ago".
- Paging completed runs no longer crashes the service when a run finishes while a page is being read.
- Editing a recurring job in the web dashboard no longer nudges an interval that isn't a whole
  number of hours (for example 61 minutes) by a nanosecond when the form is saved: the interval
  field now shows it in minutes instead of a long decimal number of hours.
- The web dashboard shows a recurring job interval that is not a whole number of hours in minutes
  (for example "90m") instead of rounding it to "2h". Intervals are shown rounded to the nearest
  minute, so "90m30s" reads as "91m".
- `redline status --provider <id>` for an account that is configured but has no usage snapshot yet (for example before the provider login) now says so, with the account state and sign-in hint from `redline account list`, and exits 2, instead of failing with a 404 `record not found`.
- OpenAI API credit accounts now count every promo grant that expires at the same soonest moment
  toward the amount about to lapse, not just the first one, so it is no longer understated.
- An API-credit grant that already expired no longer triggers a firesale or even-pacing run on the grants that are still live.
- A Claude reset grant holding several resets now lists a deadline for each of them in the banked
  reset expiries, instead of one per grant, so the phone and menu bar no longer show fewer
  deadlines than resets.
- Banked reset expiry dates no longer come from resets you cannot use. A paused or not-yet-active
  Claude reset could replace the spendable reset's deadline in the menu bar, the mobile web
  dashboard and the Android app (for example "1 available" with the paused reset's date).
- A run whose output log is longer than 512 KB no longer shows the half-line cut off at the start of
  the tail window as its summary.
- Links in a run summary no longer keep a trailing curly quote or ellipsis, so a pull request link
  quoted as “https://…/pull/54” opens the right page.
- Creating, cleaning up and resolving a job's Git worktree now ignore `GIT_DIR`, `GIT_WORK_TREE` and
  other `GIT_*` variables inherited by the service, so a service started from a Git hook no longer
  creates the job branch in an unrelated repository.
- Token-usage sync from Gatepost no longer fails outright when one indexed Pi session file has
  since been deleted; the missing file is skipped and the other sessions are still counted.
- The Android app no longer crashes when a usage snapshot reports a negative banked-reset count
  alongside a dated expiry; the count is treated as zero.
- The Android app no longer garbles a decision reason or reset note that starts with a non-ASCII letter when it capitalises the first letter.
- A profile whose base branch is an annotated tag now shows the tagged commit as its source revision, and a base branch shaped like a git option is rejected instead of being passed to `git rev-parse`.
- A Cursor account is no longer held as "cannot confirm which account the CLI is signed in to"
  when `cursor-agent status` prints text containing braces before or after its JSON.
- Cursor plan names that begin with a non-ASCII character are no longer corrupted when Redline
  title-cases them for display.
- **Run now** and healthy allowance bars read green instead of the red used for failures, errors and
  the offline pill. On the desktop dashboard the meter and chip bars fill green while healthy
  (amber, then red, as they run low), matching the `/m` dashboard, the phone and the credits bars.
- A notification command, hook or job command that leaves a background process holding its output
  no longer keeps Redline waiting on it past the timeout; Redline stops waiting five seconds after
  the command exits or is cancelled. A command that exited successfully still counts as succeeded.
- Pairing codes for an IPv6 trusted host on the default port 443 bracket the address
  (`https://[fd7a::1]/pair`); they were unparseable without the brackets.
- A reset-signal feed's malformed `Retry-After` header that starts with an overflowing run of
  digits (such as `99999999999999999999x`) is now ignored instead of being read as an indefinite wait.
- Pairing with an explicit host written as a fully qualified name with a root dot and a port
  (`name.ts.net.:8443`) is no longer rejected as not listed in `api.trusted_hosts`.
- Android rejects pairing codes that include a fragment in the relay URL during scanning.
- The mobile web account carousel keeps a stable height at large text sizes. Its overview cue no
  longer wraps onto an extra line while individual account pages remain on one line.
- API credits cards on every surface (desktop and mobile web dashboards, menu bar, Android): the
  summary row for credit that is shown but never scheduled is now "Other credit" instead of
  "Paid credit", since for Claude it is mostly another promotional program. Credit expiry dates
  are shown in UTC, because grants end at 00:00 UTC and local time showed the previous day
  in the Americas. On Android a normal hold ("Holding credit", "Held · at the floor", …) now has
  a grey dot instead of a red one; amber is kept for an unknown decision or an out-of-date or
  signed-out balance.
- "Send test notification" could report fewer phones woken than were, when an earlier wake to
  a phone was still being sent. The test now waits for the follow-up wake that carries it and
  counts every phone it wakes (#276).
- A failed Hermes Gateway WebSocket connection could put the session token or WebSocket ticket,
  percent-encoded, into the error shown for runs and runtime discovery. This affected
  credentials containing characters that URL queries encode, such as `+`, `/` or `=`. The error
  now names only the Gateway host and the cause. Upgrading does not rewrite run history or
  notifications already sent: if one shows `token=` followed by anything but `[REDACTED]`, rotate
  that Hermes session token.
- `redline pair --host name:8443` now puts the port in the QR endpoint instead of silently using
  443. A port set on the matching `api.trusted_hosts` entry still wins, and a zero, non-numeric
  or out-of-range port is refused.
- An oversized `Retry-After` from a provider (larger than a duration can hold) no longer wraps
  to a negative delay that made usage polling resume early; it is capped at the longest delay.
- The relay no longer reports an ordinary upstream 404 from Firebase as an unregistered phone, so
  a still-valid device registration isn't deleted. Only an `UNREGISTERED` or invalid-token reply
  removes it.
- A run artifact with a negative token counter no longer stops usage recovery for the run's
  other artifacts; the malformed record is skipped.
- Links in run summaries that end in a balanced closing parenthesis, such as a Wikipedia-style
  URL, keep it instead of being cut short.
- When `cursor-agent models` fails, the shortened error in the model catalog no longer ends in a
  half-cut multi-byte character.
- Dashboard accessibility: the mobile dashboard's tabs work with the arrow, Home and End keys, the
  selected tab is the only tab stop, the priority help marker and the "Run when" select have proper accessible names, and the firesale
  warning is read with the select.
- On Unix, relay startup now refuses an existing desktop identity file that is not an owner-only
  regular file, instead of using a Noise private key readable by another local account.
- MCP runtime-connection and agent-context list tools now honor the documented 20-item default
  and 100-item maximum, report truncation, and accept the same optional `limit` as other list
  tools instead of returning an unbounded inventory.
- Claude Code profile accounts can now renew their logins before expiry. Enable the
  `account.needs_login` notification to hear when a profile needs a new sign-in.
- Check for Updates no longer opens Sparkle's update prompt behind the Redline dashboard
  window, where it looked as though nothing happened. The app comes forward and the update
  window is raised above the dashboard.
- A notification arriving while a wake to a phone was still being sent could start a second,
  overlapping wake to the same phone. Redline now sends one wake per phone at a time and merges
  whatever arrives meanwhile into a single follow-up.
- Links picked up from a run's summary as delivery artifacts keep a closing bracket that belongs
  to the URL, such as `https://en.wikipedia.org/wiki/Function_(mathematics)`. It was trimmed as
  punctuation, which broke the link.
- On the desktop job form, assistive technology now names the **Priority** help along with its
  explanation, and calls the number field just "Priority".
- `GET /v1/notifications` refuses a negative `after_id` with HTTP 400 instead of accepting it
  and replaying deliveries from the beginning.

### Security

- Updated the relay development and test tools, including Vite 8.4.5 for
  [GHSA-p4f5-76q4-ffq7](https://github.com/advisories/GHSA-p4f5-76q4-ffq7).
  The Worker bundle and Redline apps do not include the Vite development server.
- Builds now use Go 1.26.11, which fixes GO-2026-6859 (a `net/http` HTTP/1 server crash from a
  `MaxBytesReader` header race); `govulncheck` reported it reachable. Building from source
  requires Go 1.26.11 or later.
- Updated the MCP Go SDK to 1.9.0. `redline mcp` now refuses a request sent before `initialize`
  with the JSON-RPC "Invalid Request" error code (`-32600`) instead of `0`.

### Pricing

- Allowance accounting now prices Antigravity runs in API-dollar equivalents. Gemini 4 Carbon, Neon
  and Hydrogen use Gemini Developer API standard rates; partner Claude models use Anthropic API rates.
  Google publishes no per-token rate for plan quota, so this is a proxy. Orchestrator runs show as a
  range between Hydrogen and the planner model, because agy does not split their tokens. Efficiency
  now shows a Redline share for Antigravity accounts. Its calibration sees only Redline runs (there
  is no log of interactive agy use), so interactive use in the same window inflates that share.
- Allowance accounting now prices OpenAI's GPT-6 Codex models, including GPT-6.3 Astra, at their
  published credit rates: GPT-6.3 and 6.2 Astra, GPT-6 Astra, GPT-6.2, 6.1 and 6 Sol, GPT-6.1
  Terra, and GPT-6 Luna. It also prices Claude Fable 5.2, Mythos 5.2, Opus 5.5, Sonnet 5.5,
  Haiku 5.5 and Opus 5 at Anthropic API rates. Usage of these models was previously unpriced.
  Haiku 5.5 charges more for prompts over 100,000 tokens, so its usage shows as a range from the
  standard to the long-prompt price.

### Documentation

- The notification example now records deliveries without requiring a custom script. The CLI help lists the `--push` option for test notifications.
- Profiles and tasks now lists the `REDLINE_*` environment variables that prepare and finalize
  hooks and the harness receive.
- The CLI reference covers `redline account discover` and the `--card`, `--openusage-url` and
  `--source` flags on `account add` and `account edit`.

## [0.1.13] - 2026-11-11

### Upgrade notes

- Downgrading: older versions reject `provider: cursor` and the per-account settings below
  (`claude_config_dir`, `openusage_card`, `label`, `weekly_policy`, `session_reserve`). Remove
  them before running an older binary; the migrated database needs no change. Older versions
  do not read `accounts.yaml`, so accounts added with `redline account` are not shown or
  scheduled until you upgrade again.
- Managed accounts live in `accounts.yaml` beside `redline.yaml`. Accounts in the main config keep
  working unchanged and are listed as read-only.

### Added

- More than one Claude account. Each account reads only its own usage and is scheduled only by
  tasks whose profile names it; Redline never moves work between accounts. The recommended way
  to add one is a Claude Code profile: `redline account add-profile <id> --dir ~/.claude-cc-NAME`
  watches that profile's own login (read-only, never refreshed), runs its jobs with
  `CLAUDE_CONFIG_DIR` set to it, and redeems its banked resets from it. `redline account
  list|discover|profiles|add|edit|disable|enable|remove` and `/v1/accounts` manage accounts; changes apply on restart. Accounts may carry a display `label` (never an email).
  The dashboard, menu bar, mobile page and Android app show every account.
  An account bound to another OpenUsage card (`openusage_card`) shows that card's usage but never
  dispatches or redeems, because its runs would start as the default login; it reads
  "Dispatch held · login unknown". Bind such seats to their Claude Code profile instead.
- Claude Team seats whose weekly limit is not reported can opt in to scheduling on the 5-hour
  window alone (`weekly_policy: session_only`, with `session_reserve`, default 0.50, kept
  unspent in every window). Without the opt-in they show weekly as **Not reported** and hold.
- Source for a native Android app: usage per account, queue, runs, firesales, pairing by QR code,
  and content-free push wakes through Firebase. It will be distributed through Google Play only
  and is not published yet (`docs/android-release.md`).
- The Redline relay: phones reach the Mac from any network over an end-to-end encrypted session
  the relay cannot read. `redline relay status|activate|devices|setup|off|deactivate`; a
  self-hosted relay is supported (`docs/self-hosted-relay.md`). Pair a Device offers direct
  tailnet and self-hosted routes; the hosted relay is not offered until it is live.
- Display-only Cursor usage on the mobile dashboard: monthly Cursor Models and Other Models
  pools, the weekly Grok Bot allowance, on-demand spend and credits, with reset dates in the
  viewer's time zone and fresh, out-of-date, partial and not-reported states. Enable it with
  `cursor_usage.source`: `openusage` reads OpenUsage's `openusage.limits.v1` Cursor card, `native`
  is a built-in collector that reads the signed-in Cursor app's token without refreshing or
  rewriting it, and `auto` prefers fresh OpenUsage data. Also available at `GET /v1/cursor-usage`.
  The same card on the desktop dashboard (labelled usage only) and in the menu-bar dropdown, and in
  the Android app's Usage tab. Once a `provider: cursor` account exists the card is labelled usage
  detail and says the monthly pools schedule Cursor jobs, rather than claiming nothing does. The
  `/v1/dashboard` `fields` selector accepts `cursor_usage`.
- Cursor as a scheduled provider. A `provider: cursor` account runs jobs through the Cursor CLI's
  headless mode (`cursor-agent` harness) using the CLI's own login, and is scheduled only from
  Cursor's monthly subscription pools: Auto and Composer from Cursor Models, every other model from
  Other Models. Pace is measured against the month. On-demand spend, credits and Grok Bot never
  count as headroom. Models come from `cursor-agent models`, so the list follows the account. A
  signed-out CLI fails the run with `agent login` guidance and pauses the account. Runs use the
  CLI's sandbox (workspace writes only, no network) and never `--force` unless a profile adds it;
  Cursor credential variables are removed from the CLI's environment. Before reading a Cursor
  account's usage, Redline confirms the Cursor CLI and the Cursor app are signed in to the same
  account (comparing digests, never storing either address); if not, the account shows "Accounts
  differ" and is not scheduled.
- `redline task delete <id>` permanently removes a task, with a confirmation on success and
  a clear API conflict error if the task is running.
- Banked resets are shown by kind (full, 5-hour, weekly, Fable) with each expiry on its own
  line, capped at three per kind plus a "+N more" line. The mobile list is collapsible, and
  the macOS popover lists counts by kind.
- Relative times past two weeks read in weeks, months, or years instead of a day count.
- `redline reset redeem --kind auto|full|fable|…` (and `"kind"` in the redeem API) chooses which
  Claude reset to spend, as Claude Code's `/limit-reset` does: a Fable reset when only the Fable
  allowance is used up, a full reset when the week is. `GET …/banked-resets/choice` previews it.
- Banked resets that cannot be spent now say why (paused, not active yet, cooldown, blocked by
  a limit, or one it does not refill), on the dashboard, mobile page, and in redemption errors.
  Resets scoped to the Opus or Sonnet weekly limit are labelled as such.
- Claude Code profile accounts (`claude_config_dir`) can redeem their own banked resets and
  choose a reset kind; each profile spends from, and is rate limited as, its own login.

### Changed

- Allowance windows may now be monthly (schema migration 29 rebuilds `usage_allowance_windows` to
  allow the role; existing rows are copied unchanged, and allowance rows left without a snapshot by
  a hand-run prune are dropped rather than stopping Redline from opening the database), and a window
  can carry its own period so pace is no longer hard-coded to seven days. A Cursor pool keeps a
  reserve and must itself be on pace before a run starts. This is an admission check, not a
  spending cap: a long run started near the reserve can still use the reserve and then
  on-demand spend. Setting Cursor's on-demand limit to $0 prevents the paid spend, not the
  reserve being used.

### Fixed

- Claude's Fable resets are recognized. They refill the 5-hour limit and the Fable allowance
  and give back only what Fable used of the week, so they are no longer treated as clearing
  the weekly limit when scheduling or verifying a redemption.
- Paused Claude resets and resets that have not started yet are no longer counted as available
  or chosen for redemption.
- A redeemed Fable reset is verified by its Fable allowance or weekly give-back, not only the
  5-hour window.
- Git-worktree runs keep `.redline/` out of the user's `git status` by creating a self-ignoring
  `.redline/.gitignore`, including in linked worktrees and repository subdirectories, without
  changing existing ignore files or the checkout's tracked `.gitignore`.

## [0.1.12] - 2026-11-10

### Upgrade notes

- Paired phones and browsers now get their own revocable device sessions instead of the master API
  token. Existing dashboard cookies upgrade on their own. A phone paired before this release still
  holds the master token, is not shown in `redline devices list`, and cannot be revoked by ID.
  Re-pairing gives it a device session, but the master token it held stays a valid owner
  credential. To invalidate every copy, run `redline token rotate --yes` and restart Redline, then
  re-pair your devices.
- Paired devices can no longer redeem banked resets by default. To allow it again, set:

  ```yaml
  api:
    paired_devices:
      allow_reset_redemption: true
  ```

- The bundled `late` policy now adds `weekly_only_pace_thresholds`, so a Claude account with no
  five-hour limit (verified Ultra) can run work earlier in the week to use up leftover weekly
  quota. Without them, such an account under `late` only runs once at least 50% of its weekly
  quota remains within 24 hours of the reset. Existing configs do not get the new rows
  automatically: copy the `weekly_only_pace_thresholds` block from the `late` policy in
  `config.example.yaml` into yours. `standard` and `early` need no change. The new startup warning
  only flags a policy that has none of `pace_gap_trigger`, `pace_thresholds` or
  `weekly_only_pace_thresholds`, so an existing `late` policy does not trigger it.
- Building from source requires Go 1.26.10 or later.

### Security

- Git-worktree runs now keep `.redline` and `.redline/worktrees` owner-only (0700), including
  directories created as 0755 by earlier versions, so other local accounts cannot read run
  checkouts or files written there by agents and hooks.
- Builds now use Go 1.26.10, which fixes GO-2026-6809 (`crypto/x509` now distrusts compromised
  intermediate certificates); `govulncheck` reported it reachable through `x509.Certificate.Verify`.
  `go.mod` requires Go 1.26.10.
- API JSON requests now enforce the 1 MiB body limit before decoding, preventing oversized
  requests from hiding additional JSON content beyond the decoder's previous read boundary.
- Paired devices no longer receive the master API token. New pairings and local dashboard
  sign-ins use individually revocable, SHA-256-hashed device sessions. Existing browser cookies
  upgrade transparently; legacy master-token bearers remain compatible until re-paired or rotated.
  Device reset redemption defaults off (`api.paired_devices.allow_reset_redemption`); ordinary
  job/run/provider and firesale control remains available. Pairing creation, device management,
  and notification tests require the owner. Device sessions are bound to the issuing master
  token, so rotating it and restarting signs out every device and legacy pairing.
- Owner device management: `GET /v1/devices`, `DELETE /v1/devices/{id}`, and
  `redline devices list|revoke ID`; lists never expose token hashes.
- `POST /v1/devices/session` lets a phone paired before device sessions trade its owner token
  for its own scoped device session in place, without re-pairing.

### Added

- Six editable task starters for one API contract mismatch, flaky test, incident
  runbook gap, source of build variation, supported migration defect, or measured
  performance regression. Each requires evidence and keeps verification free of
  unintended publishing, deployment, or release actions.

- Four editable task starters for one documentation mismatch, recurring CI warning,
  release-readiness blocker report, or accessibility barrier. Release readiness is
  report-only and does not require repository changes.

- On-demand manual firesales for any configured provider account: owner/device
  `GET|POST /v1/firesales`, `DELETE /v1/firesales/{account}`, and
  `redline firesale start|stop|status`. Persistent sales unlock the firesale tier without
  bypassing reserves, missing telemetry, pauses, or budgets; expiry and weekly rollover end
  them with claimed notifications. `notification test --event reset.announced --provider ACCOUNT`
  adds manual Start-action data to a synthetic promise.
- Provider-neutral paired-device push registrations and content-free wake-ups for recorded
  notification deliveries. Optional `push.relay_url`/`push.auth_token_file` transport, disabled
  by default; no built-in push provider. Owner lists expose token suffixes and queue counters.
  `redline notification test --push` reports wake counts or unconfigured status.
- Announcement firesales end when their own provider's fresh usage shows a weekly refill or
  weekly rollover, using a persisted low-water mark and `completion_source: usage_refill`.
- Announcement-triggered Codex firesales: `reset_signals.firesale: off|notify|auto` (default
  `notify` when monitoring is enabled), owner/device `POST /v1/reset-signals/firesale`, and
  `redline reset firesale start|stop`. Only viable promises/schedules with a future announced
  deadline qualify; predictions and completed resets never start one. Persistent opt-ins and
  lifecycle claims survive restarts, force the firesale/pacing gate without bypassing safety
  limits, and expose state in cached API/CLI/dashboard JSON.
- Reset monitoring retains each feed's last successful snapshot through failed/deferred polls,
  while still applying TTL, source age, and deadline expiry checks.
- Off-by-default public Codex reset-signal monitoring (`reset_signals`) and opt-in
  `reset.announced` alerts for fresh linked promises, schedules, and completions only, never
  odds-only predictions. Persistent deduplication allows escalation and one matching retraction
  follow-up. Cached state is available through `redline reset signals`, `GET /v1/reset-signals`,
  and additive dashboard JSON.
- Readable reset/firesale notification titles and messages, UTC deadlines, and verified weekly
  refill percentages. Event payloads add optional `title` without changing existing data keys.
- `redline notification test [--event TYPE|all] [--provider ID] [--json]` and bearer-only
  `POST /v1/notifications/test` send synthetic samples, bypassing subscriptions but respecting
  the global enabled flag. No provider requests or real redemptions are made.
- Record-only notifications (`enabled: true`, empty `command`) and native Mac reset/firesale
  alerts from recorded deliveries, with persistent deduplication and no history replay on first
  use. Clicking opens the dashboard; redeem-now reminders and failed redemptions have sound.
- Policies accept `weekly_only_pace_thresholds`, which apply only while an account reports no
  five-hour window. The bundled `late` policy uses them (72h/60%, 48h/40%, 24h/20%, 6h/5%) so a
  verified Claude Ultra account fills leftover weekly quota before its reset. Accounts that report
  a five-hour window are unaffected. Existing configs need the block copied from
  `config.example.yaml`.
- Startup warns about any policy with no `pace_gap_trigger`, `pace_thresholds` or
  `weekly_only_pace_thresholds`, since it cannot run work for a weekly-only account outside an
  announcement firesale.

### Fixed

- Claude accounts with no five-hour limit (verified Ultra, formerly Max 20x, from 2026-10-30)
  are budgeted on the weekly window alone. Native usage accepts a null session window
  (`utilization: null`) and OpenUsage accepts a session line with no limit, instead of failing
  the snapshot. Limits still come only from the windows the provider reports, never from plan
  names, so Max (formerly Max 5x), unverified Ultra, and unrecognized plans keep working.
- Claude credential reads no longer decode `subscriptionType`/`rateLimitTier`, so a plan field
  changing shape cannot block usage access; token refreshes still preserve it unchanged.
- The first-run guide's **Refresh detection** button works more than once. It used to stay
  disabled after its first use, so a newly installed or signed-in Claude Code or Codex CLI did
  not appear until the dashboard was reloaded.
- API authentication accepts the `Bearer` scheme in any letter case, as HTTP requires, so clients
  that send `Authorization: bearer TOKEN` no longer get a false `401 Unauthorized`.
- `redline notification test --event reset.announced --provider ACCOUNT` now words the alert about
  that account ("Test: Start a claude-main firesale?") and explains what tapping Start does.
  Before, it showed a "Codex reset promised" alert quoting the tracker while the Start action
  targeted the account you named. The plain sample is unchanged.
- The green-lane pilot's live-merge check now blocks on any non-empty current-head review body from
  someone other than the PR author, including bot `COMMENTED` reviews and approvals; a positive
  completion summary can't bypass it. Earlier review-body feedback only clears after the same
  provider posts a full completion for the new head, and dismissing a review doesn't resolve it.
  This deliberately defers benign review prose too.
- The CLI reference now matches the real commands: `pair --qr` is required, and `task retry`,
  `token rotate --yes`, and `run events --limit` are documented.

## [0.1.11] - 2026-10-23

### Upgrade notes

- The default `notifications.events` list is unchanged (`run.started`, `run.completed`,
  `run.failed`, `scheduler.error`). To receive the new `reset.expiring`, `reset.redeemed`,
  `reset.redeem_failed`, `firesale.started`, and `firesale.ended` events, list them explicitly.
  Hooks should ignore event types they do not recognize.
- Native Codex usage now also reads per-credit reset details from a separate endpoint while banked
  resets are available (at most every 30 minutes). A rate limit on that endpoint only backs off
  the detail lookup; usage collection continues.
- Earlier versions ignored unknown config keys with a warning. `banked_resets`,
  `firesale_trigger`, `firesale_max_concurrent_runs`, and related settings are now recognized, so
  any already present take effect, and invalid values (or `on_expiry: redeem` without
  `usage_monitor.enabled`, or with `usage_source: openusage`) stop the service from starting.
  Before upgrading, check your current version's startup log for `ignoring unknown key` warnings.
- After rolling back to an older daemon, reload any open dashboard tab before editing jobs.

### Added

- Banked resets are tracked per grant or credit (expiry, which windows they clear, usability), and
  a `reset.expiring` notification reminds before one lapses (`banked_resets.remind_before`,
  default 24h) and again at `redeem_lead` with `on_expiry: notify`, deduplicated per deadline.
- Opt-in `banked_resets.on_expiry: redeem` automatically uses expiring resets from the usage
  monitor, independently of dispatch enablement or pause. Redeemable weekly resets shorten the
  scheduling horizon and can trigger firesale. Persisted retries respect five-minute provider
  throttling, cooldowns, 429 lockouts, and a 30-minute `nothing_to_reset` delay; expired failed
  resets notify once. Requires the usage monitor and native reset telemetry. Roll out with dry
  runs, then a manual first redemption, then enable redeem.
- Manual banked-reset redemption for Claude grants and Codex credits through authenticated API
  routes and `redline reset redeem`, with safe dry runs, confirmation, persisted retry keys,
  shared rate-limit lockouts, refill verification, attempt history, and redemption notifications.
  Automatic spending is opt-in; MCP exposes no spending tool.
- Firesale scheduling unlocks a fourth task tier under large allowance surplus, with optional
  per-task faster intervals, higher provider concurrency, prompt re-dispatch after completion,
  and `firesale.started` / `firesale.ended` notifications. Decisions report the effective reset
  horizon, including opted-in banked resets. CLI, API, MCP, and dashboard support
  the new task settings, and existing tasks migrate without changing their cooldowns.
- `redline reset preview` performs a bounded, read-only comparison of three public Codex reset
  trackers. It preserves source attribution and freshness, distinguishes predictions, promises,
  scheduled reports, completions, and banked resets, and deduplicates mirrors of one announcement.
  The preview cannot notify, select jobs, alter scheduling, or start work.
- `redline metrics launch` and `GET /v1/metrics/launch` now include `profile_usage`: Redline-managed token totals per
  execution profile and provider account for the report window. Each total has an input/output/cache-read/cache-creation
  breakdown and is split by automatic, manual, and unknown trigger, with evidence coverage. Profiles without usage
  evidence report `tokens: null` rather than zero, and interactive usage is excluded.

### Changed

- Tagged releases now wait for green CI on `main` and lint the generated Homebrew formula with
  `brew style` and `brew audit --strict` before publishing. A daily workflow flags a Homebrew cask
  that lags the latest release. The formula description was shortened to pass `brew audit`.
- Maintenance: Go dependency updates (`modernc.org/sqlite` 1.60.1, `golang.org/x/sys` 0.49.0) and
  new repository CI checks. Running the dashboard browser tests (`npm run test:dashboard`) now needs Node 20 or
  newer, up from Node 18; see `CONTRIBUTING.md`.

### Fixed

- Document dashboard sign-in for source and headless installs, including cross-platform browser
  commands and matching the browser URL to an alternate service port.
- Native Claude usage accepts an explicitly unused five-hour window (`utilization: 0`,
  `resets_at: null`) without inventing a reset time; malformed or active windows still fail closed.
- The CLI quickstart now offers `redline dashboard` to open an authenticated local browser
  session without printing its credential. Unauthenticated dashboard visitors receive sign-in
  instructions; API authentication remains required.
- Local Git-worktree execution profiles reject missing/non-Git directories and invalid base
  branches before saving, so setup can show a correction instead of an unattended run failure.
- The scheduler-off banner now opens instructions with the running service’s configuration path,
  host-appropriate restart command, and the allowance implications of enabling dispatch.
- Task creation and updates now reject jobs with no `prompt` or `prompt_file` instead of queuing
  work that can only fail when the harness starts. Hermes tasks that select an existing runtime
  job remain valid without a separate prompt.

### Security

- Builds now use Go 1.26.9, which fixes 13 standard-library vulnerabilities. Nine are reachable
  from Redline: `net/http` HTTP/1 and HTTP/2 client/server issues (request desync, memory and CPU
  exhaustion, an HPACK race crash), `net/textproto`/`mime/multipart` header limits, and
  `crypto/tls` ECH parsing. `go.mod` now requires Go 1.26.9 (previously 1.26.0 with a 1.26.6
  toolchain pin), so `go install github.com/croutoncreations/redline/cmd/redline@latest` also
  builds with the patched standard library. With the default `GOTOOLCHAIN=auto`, older local Go
  versions download 1.26.9 automatically.

## [0.1.10] - 2026-10-01

### Added

- `redline demo serve --run-duration` keeps an admitted demo job in the running state for a set
  time, and finished demo runs now carry a realistic transcript instead of a placeholder.
- `SECURITY.md` with the supported reporting channels and scope, and a bug report issue form that
  collects version, install method, OS, harness, and area.
- `llms.txt` agent index linking the docs and launch post.

### Fixed

- The macOS app's dashboard window now shows JavaScript `confirm()` and `alert()` dialogs as
  native sheets. Previously `WKWebView` suppressed them, so the Delete buttons for jobs, execution
  profiles, and Hermes connections silently did nothing in the app. The web dashboard in a browser
  was unaffected.
- Dashboard dropdowns are now the same height as text fields; native `<select>` chrome made the
  job and profile forms look misaligned, especially in WebKit.
- `redline demo serve` no longer panics on startup comparing uncomparable usage sources.
- Sparkle `appcast.xml` points each older DMG at its own release tag, so delta updates from
  earlier versions download from the right place.
- Relay state and usage lockout files written beside the database are ignored by git in a
  checked-out working copy.

## [0.1.9] - 2026-09-25

### Added

- `redline later "<text>"` queues free text as a one-off task for the repository in the current
  directory. It matches the git top level against Claude Code execution profiles; a fallback to
  `--default-profile` requires `--allow-default-profile`. It never dispatches: the task runs only
  when usage is behind pace and above the reserve.
- `redline task add` accepts flags (`--name`, `--prompt`/`--prompt -`, `--prompt-file`,
  `--profile ID|auto`, `--type`, `--tier`, `--priority`, `--min-interval`, `--disabled`) so scripts
  and hooks can queue work without writing YAML. `--file` keeps working as before.
- `redline run watch --jsonl` pages through newly finished runs using the loopback service's
  transactional completion sequence, including runs that started earlier, with the task name,
  status, summary, and pull request URL when one was opened.
- `redline_task_delete` MCP tool, annotated destructive, for cancelling a task that has never run.
  Tasks with run history still have to be disabled.
- `redline_task_create` accepts `enabled: false` to save a task as a disabled draft.

### Changed

- The bug-hunt starter template now checks open pull requests, including drafts, before choosing a
  bug and again before pushing, so unattended runs skip root causes already in flight instead of
  opening duplicate pull requests.

### Fixed

- Upgrading a large database no longer hangs on first start. The 0.1.8 timestamp normalization
  migration rewrote one distinct value at a time with a full table scan each, which ran for many
  minutes on databases with tens of thousands of snapshots; it now updates by row id and skips
  values already normalized (a 446 MB database migrates in about two seconds).

## [0.1.8] - 2026-09-25

### Added

- **Banked quota resets.** Claude and Codex both now grant one-time resets that refill an
  exhausted usage limit. The dashboard, mobile page, and macOS menu bar show how many an account
  holds and when the soonest one expires. A provider that does not report resets shows nothing,
  and zero is shown as "none available", so the two are never confused. Codex resets come from
  OpenUsage or the native usage endpoint. Claude resets are read from Anthropic's usage endpoint
  at most every 30 minutes, without ever refreshing Claude Code's shared login. They are not read
  when several Claude accounts are configured, because the one local login cannot be attributed
  to any of them.

### Changed

- **Breaking for source builds:** Redline now requires Go 1.26 or later. Upgrade the local Go
  toolchain before building or contributing; prebuilt CLI archives, the macOS app, and Homebrew
  installs need no migration.
- Hermes Gateway failures now include the HTTP or RPC method, endpoint, response status, and the
  Gateway's response body where available. Invalid Gateway URLs also report the rejected value and
  reason, making remote-runtime failures actionable without debug logging.
- Task documentation now explains inline `prompt` precedence, runtime `prompt_file` reads, and
  workspace containment, and the API reference includes the pairing redemption endpoint.
- `task add` and `profile add` errors now identify the operation and source definition file for
  read failures, malformed YAML, and API validation rejections.
- Native usage requests now back off after the provider rate-limits them. Anthropic tightened its
  usage endpoint in late September and lengthens the penalty when asked again during it, so
  Redline waits for `Retry-After` (at least 15 minutes, since the endpoint has answered
  `retry-after: 0` while still limiting) and remembers the lockout across restarts in
  `usage-lockouts.json` beside the database.

### Security

- The SQLite database is now restricted to its owner. It was created under the process umask,
  commonly `0644`, leaving it world-readable along with its `-wal` and `-shm` sidecars — so any
  other local account could read task prompts, operator-authored prepare/finalize shell commands,
  and runtime credential references straight off disk, bypassing the HTTP bearer-token boundary.
  Existing databases are tightened on the next start. On Windows an owner-only DACL is applied,
  since the POSIX mode bits are ignored there, matching how the `api-token` file is protected.
- `prompt_file` is now confined to the workspace even when it is a symlink. The containment check
  was purely lexical, so a symlink inside the workspace pointing outside it passed validation and
  the harness read the link target — credentials, keys, any readable file — directly into the
  model prompt. Both the workspace root and the resolved file are now checked. Symlinks that stay
  inside the workspace keep working.
- Root-level `redline.yaml` and `api-token` files created by the quickstart are now ignored by Git,
  reducing the risk of committing the local API bearer token from a Redline checkout.

### Fixed

- `redline_run_events` no longer drops the newest events when a response is truncated. Run events
  arrive oldest-first, so trimming the tail removed exactly the terminal `run.completed` or
  `run.failed` event an agent polling for completion is waiting on.
- `redline_runs_list` now forwards the requested limit to the API. `/v1/runs` defaults to 50 rows
  when no limit is sent, so asking for more silently returned 50 and reported them as untruncated.
- The terminal pairing QR code is no longer rendered with inverted module polarity. `go-qrcode`
  sets a bitmap cell to true for a *dark* module, but the renderer negated it, so dark and light
  were swapped and the four-module quiet zone was drawn as solid ink. The resulting code could not
  be scanned, blocking mobile pairing from the CLI.
- Stored timestamps now use a fixed-width nanosecond field so that the byte-wise ordering SQLite
  applies to TEXT columns matches real chronological order. Previously `time.RFC3339Nano` trimmed
  trailing zeros and dropped the fraction entirely on a whole second, so `…T18:00:00Z` sorted after
  `…T18:00:00.5Z` and `…:00.1Z` after `…:00.12Z`. That corrupted `LatestSnapshot` (the scheduler
  could dispatch against a stale usage reading), run listings, dispatch-attempt ordering, and the
  `completed_at >= ?` range filter behind launch metrics. A new migration rewrites timestamps in
  existing databases, including legacy values stored with a numeric UTC offset; columns holding
  SQLite `CURRENT_TIMESTAMP` values are left untouched.
- Pi cache tokens are no longer double-counted when a session record carries more than one
  spelling of the same counter. Pi's JSONL schema expresses cache reads and writes as flat
  `cacheRead`/`cacheWrite`, a `cacheCreation` alias, and a nested `cache:{read,write}` object;
  these were being summed as if independent, so a record written across a schema migration could
  report two to three times its real cache usage. Redline now takes the largest alias, matching
  how Hermes records are already reconciled. Inflated usage made the scheduler under-dispatch,
  leaving paid subscription capacity unused.
- Opening an already-read run on the mobile dashboard no longer decrements the badge for a
  different unread run. Only unread completed or failed runs are now marked read when opened.
- Relative times near unit boundaries now roll over to the next unit in both dashboards: values
  just under an hour or day display as `1 hr` or `1 day` instead of `60 mins` or `24 hrs`.
- Activity summaries now fall back to "Run completed successfully." when a run's output path
  cannot be read, instead of treating a failed read as a buffer of NUL bytes.
- `redline task retry` now confirms that it "retried" a task instead of printing "retryd."
- Custom day durations such as `min_interval: "1e100d"` are now rejected with HTTP 400. They
  previously overflowed and were stored as roughly 292 years.
- Unknown Codex models are no longer priced by partial name match. A model such as
  `gpt-5.6-solarium` used to receive the `gpt-5.6-sol` rate, overstating its cost; exact names,
  versioned variants, and provider-qualified IDs are still priced.
- Updated `modernc.org/libc` to v1.77.1. v1.77.0 was retracted upstream because parsing `"nan"`
  crashed with a stack overflow on Linux, a path reachable through the SQLite driver.
- The README and CLI reference now put the global `--config` flag before `serve`; the documented
  order was rejected with `flag provided but not defined: -config`.
- The macOS guide now describes the menu bar status accurately: `WAIT`, `RUN`, and `ATTN`, with
  offline and startup failures reported separately.
- Databases upgraded by pre-release mobile builds now get the timestamp-ordering repair above,
  which they had skipped because of a schema version collision.
- The onboarding wizard's **Back** button is disabled while an execution profile is saving, so a
  late save can no longer push the wizard forward again and leave a saved profile name editable.

## [0.1.7] - 2026-09-18

First public release. Redline is now open source under the Apache 2.0 license at
`github.com/croutoncreations/redline`, with a rewritten README, reorganized documentation, and
Homebrew distribution.

### Added

- Homebrew distribution through `croutoncreations/homebrew-tap`: `brew install --cask
  croutoncreations/tap/redline` installs the signed macOS app and
  `brew install croutoncreations/tap/redline` installs the standalone CLI on macOS or Linux.
  Tagged releases now publish CLI archives for darwin/linux/windows on amd64/arm64 with
  `checksums.txt` via GoReleaser. See `docs/releasing.md`.
- `redline version` and `redline --version` report the release version, commit, and build date,
  both in the standalone CLI and inside the macOS app bundle.
- Redline now builds and runs on Linux and Windows in addition to macOS: the CLI resolves a
  platform-appropriate default data directory (`~/.config/redline` on Linux,
  `%AppData%\redline` on Windows, unchanged `~/Library/Application Support/Redline` on macOS),
  workspace/notification hooks and the `command` harness type run through `cmd.exe` on Windows
  instead of assuming `/bin/sh`, and CI now cross-compiles for linux/windows on amd64/arm64 and
  runs a Linux and Windows smoke test of `serve`, `health`, `scheduler status`, and `task list`.
  On Windows the `api-token` file is created with an explicit owner-only ACL (current user and
  SYSTEM) passed to `CreateFile`, since the POSIX `0600` mode is ignored there and the file
  would otherwise inherit its directory's permissions; the Windows smoke test asserts this.
- Added a `redline demo` staging mode that seeds fully isolated, synthetic usage, discovery,
  revision, Hermes, and execution state for screenshots, recordings, and release rehearsals, with
  synthetic data clearly labeled in both the web dashboard and native menu-bar UI.
- Added a mobile dashboard: a tailnet-only HTTPS `/m` PWA reachable over Tailscale, with strict
  `.ts.net` host and proxy/origin checks, secure cookies, and one-time QR pairing. It offers
  Usage, a provider-specific Queue, and Runs/detail views with an offline-capable service worker
  and a Pixel 9 layout, plus new CLI commands for candidate preview and task-specific dispatch.
- `redline pair` now accepts `--port` for Tailscale Serve setups where the dashboard can't run on
  443; the pairing QR and endpoint label include the non-default port.
- Added launch screenshots and a README gallery covering the CLI, dashboard, and native app,
  captured entirely from the new demo staging mode so no personal repositories, paths, or live
  data appear in the images.
- Added a guided four-step first-run setup on the dashboard: it confirms each provider's CLI
  installation, agent sign-in, and subscription-usage access; helps create a workspace and
  execution profile with the account, harness, and model preselected where possible; and finishes
  by creating a first job that's saved enabled (the global scheduler stays off until you turn it
  on deliberately). It's safe to skip or interrupt — a resumable "Getting started" checklist stays
  on the dashboard and picks up at the first incomplete step. New jobs created from the dashboard
  now default to "Enabled after creation," with an explicit opt-out for saving a disabled draft.
  Stock-Mac provider discovery and native app handoff around first launch are also more reliable.

### Changed

- The README is rewritten for first-time visitors (install, how it works, MCP setup); reference
  material moved to `docs/` (`architecture`, `scheduling`, `profiles-and-tasks`, `hermes`,
  `api`, `cli`, `runs-and-notifications`, `releasing`) and contributor instructions to
  `CONTRIBUTING.md`.
- Unknown keys in `redline.yaml` are now reported as warnings on startup instead of preventing
  the service from starting, so a configuration written for another Redline build still loads.
  Type errors, malformed YAML, and invalid values remain fatal.
- When the menu-bar app's embedded service fails to start, the popover now shows the service's
  own diagnostic (typically the configuration error) with a **Show log** button, and the menu-bar
  tooltip reads "Redline could not start" rather than a generic offline state.
- `usage_monitor.gatepost_database` is now optional. Gatepost is an unreleased, private tool; the
  bundled `config.example.yaml` no longer requires it, and enabling `usage_monitor` without it
  simply skips the Gatepost/Pi import (still recording Redline's own run token counts) instead of
  producing a recurring error on every monitor cycle. A path that is explicitly configured but
  points at a missing file is skipped the same way; a configured path that exists but fails to
  open or query still surfaces an error.
- Renamed the LaunchAgent label from `com.jfox.redline` to `com.croutoncreations.redline` ahead of
  public release under the `croutoncreations` GitHub org. Existing installs with the old
  `com.jfox.redline` LaunchAgent are still detected and offered the same in-app migration (stop,
  back up, and hand ownership to the app) so upgrading users are not left with two competing
  agents. The app's bundle identifier (`ai.redline.mac`) is unchanged.
- The Go module path is now `github.com/croutoncreations/redline`, so
  `go install github.com/croutoncreations/redline/cmd/redline@latest` works.
- User-facing strings use hyphens rather than em dashes.

### Fixed

- Corrected the app icon's redline arc, which was drawn from a different circle than the white
  track and only met it at one end; the icon now shares one center, radius, and stroke width with
  the live menu-bar gauge, and the needle pivots from the dial's actual center.
- Replaced inverted "behind pace" wording with surplus-first copy in the dashboard's scheduling
  labels and the native menu-bar queue, and top-aligned the Harness and Model controls in the
  execution-profile editor.

## [0.1.6] - 2026-08-26

### Added

- Added auditable launch metrics for completed-job allowance, capacity reclaimed before expiry,
  scheduler WAIT frequency, and reserve behavior through the API and CLI.
- The macOS app now explains agent-driven folder permission prompts and detects a stale legacy
  LaunchAgent before it can compete with the app-owned service.
- Local macOS builds automatically use an available Developer ID Application identity, and ARM64
  packaging validates every bundled executable and library slice.
- Added a concise end-user getting-started guide, troubleshooting guide, agent-assisted install
  path, release-note template, and attributed links to Crouton Creations tools and builder updates
  from the README and embedded dashboard.
- After the first successful run, the menu-bar app now shows one small dismissible builder-updates
  prompt. The action menu also provides persistent, attributed links to updates and related tools.
- `redline --help` now returns a concise successful help page with project and update links.
- Native macOS alerts now fire when a run starts, in addition to completing or failing. The
  `notifications` command hook gained a matching `run.started` event, so custom notification
  scripts can subscribe to it via `events: [run.started, run.completed, run.failed,
  scheduler.error]`.
- The dashboard and menu bar app now surface failed runs as an actionable alert instead of a
  silent state change: a "Job needs attention" banner shows the failure reason, and a one-click
  "Retry job" (or "Resume & retry" if the provider account is paused) button retries it directly.
  Redline also recognizes when a harness failed because the CLI was signed out and shows the
  specific `claude auth login` / `codex login` remediation instead of a generic error.
- Policies can now set `pace_gap_trigger` to admit work as soon as weekly usage falls a configured
  number of percentage points behind an even burn pace, without waiting on a fixed time threshold.
  The bundled `standard` policy uses `0.30` and `early` uses `0.15`.
- Added a `prepare-upgrade-from-dmg` mode to the macOS release rehearsal script so a signed
  baseline DMG can be rehearsed as a prerelease upgrade, working around GitHub's
  `releases/latest` endpoint excluding prereleases.
- Completed runs now have a durable Activity inbox with unread state, human-readable summaries,
  bounded formatted logs, and clickable PR and web artifacts in both the dashboard and menu-bar
  app.
- Release packaging now produces a Universal DMG containing native Apple Silicon and Intel slices
  for both the menu-bar app and bundled service. CI exercises the Intel build on native
  `macos-15-intel` hardware.

### Fixed

- Prevent Redline from refreshing or writing Claude Code's shared macOS keychain credential; native
  monitoring now fails closed and asks the user to authenticate with Claude Code when refresh is
  required.
- Mark expired usage snapshots as unavailable in the dashboard and menu bar instead of presenting
  their last-known percentages as current scheduling data.
- Usage progress bars now render their actual remaining percentage under the dashboard's strict
  content-security policy instead of appearing completely full.
- Fixed Hermes desktop job triggers not falling back correctly when Hermes responded with
  `405 Method Not Allowed` (previously only `404` triggered the desktop fallback).
- The "Enable Notifications" flow now checks existing macOS notification permission before
  prompting, so already-authorized users get a confirmation instead of a re-prompt, and denied
  users get a warning with a direct link to System Settings.
- Confirmed Claude Code or Codex CLI sign-outs now pause scheduling for the affected provider,
  preventing a queue of jobs from failing with the same expired session. The failure card opens
  the supported login command and resumes scheduling when the user retries.
- API client errors now include the HTTP method, path, and response status, making failed
  operations actionable without enabling debug logging.
- Subprocesses configured with an explicitly empty environment no longer inherit Redline's parent
  environment and its credentials.
- A second service process now claims the API listener before opening SQLite, recovering runs, or
  starting scheduler loops. Duplicate launches therefore fail immediately instead of leaving
  orphan schedulers sharing the live database.
