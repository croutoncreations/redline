# CLI reference

Most commands use the local HTTP API. `version`, `serve`, `demo`, `token rotate` and
`reset preview` run locally. Run these account commands on the machine running Redline
because they read profiles or manage accounts and credentials directly:

- `account profiles`, `account add-profile` and `account add-antigravity`
- `account add-openai-credits` and `account add-claude-credits`
- `account set-session-key`, `account set-api-key` and `account clear-keys`

The default API is `http://127.0.0.1:7436`; override it with `--api` before the subcommand:

```bash
redline --api http://127.0.0.1:8000 status --provider claude-main
```

When running from source, substitute `go run ./cmd/redline` for `redline`.

## Service

```bash
redline version                                           # release version, commit, build date
redline --config redline.yaml serve                       # run the service
redline --config redline.yaml serve --listen 127.0.0.1:17436
redline dashboard                                         # open the authenticated local dashboard
redline --config redline.yaml --api http://127.0.0.1:17436 dashboard
redline mcp                                               # stdio MCP server (see mcp.md)
redline demo list                                         # list available demo scenarios
redline health
redline health --window 24h
```

`redline dashboard` reuses the protected local API credential and opens your default browser.
Use the same `--config` and `--api` values as the running service. It checks that the service is
reachable before opening the browser, and never prints the credential or authenticated URL.
The command requires a local desktop browser and an HTTP loopback API URL. For another device,
use `redline pair` instead. Opening the bare dashboard URL in a browser shows these sign-in
instructions; API requests continue to require authentication.

## Managed accounts

```bash
redline account list [--json]                          # accounts, where each comes from, and status
redline account discover <claude|codex> [--json]       # OpenUsage cards on this Mac and who reads each
redline account profiles [--prefix .claude-cc-] [--json]   # Claude Code profile dirs in your home folder
redline account add-antigravity [--prefix antigravity] [--pools gemini,partner] [--label L] [--agy-path PATH] [--dry-run] [--json]
redline account add work --provider claude --label Work
redline account add personal --provider muse --muse-beta   # Muse personal assistant (opt-in beta)
redline account add duet-mac --provider duet --duet-beta   # Claude Duet (opt-in beta, macOS only)
redline account edit work --label "Work seat"
redline account disable <id>                           # keep on file, stop watching
redline account enable <id>
redline account remove <id>                            # refused while profiles use it
```

These work on every account, including ones first added to `redline.yaml`: the service
[moves those](getting-started.md#where-accounts-live) to its accounts file when it starts. If it could
not move one, the account stays read-only and the service log says why. `add-antigravity` creates `<prefix>-gemini` and
`<prefix>-partner` accounts (see [Google Antigravity](profiles-and-tasks.md#google-antigravity)). Run
`redline account` with no subcommand for the full usage text.

`account add --provider` takes `claude`, `codex`, `muse` or `duet`. The last two are opt-in betas
and are refused without their `--muse-beta` or `--duet-beta` flag; `account edit` takes neither.
Set up the app or login first: see [Muse personal assistant](profiles-and-tasks.md#muse-personal-assistant)
and [Claude Duet on macOS](profiles-and-tasks.md#claude-duet-on-macos).

`redline account add <id> --provider claude`, `redline account add-profile <id> --dir <path>`,
and `redline account edit <id>` accept
`--weekly-policy session_only` and `--session-reserve 0.50` for Claude seats without
a reported weekly cap. The reserve protects that fraction of every 5-hour window
(`[0,1)`, default 0.50), also just before a reset; it requires `session_only`. Other policy values are rejected;
`--weekly-policy ''` restores the default hold and clears a saved session reserve.
Account changes apply to the running service immediately; no restart is needed.

To read a specific OpenUsage card, run `redline account discover <claude|codex>` to list the
cards on this Mac and which account reads each, then
`redline account add <id> --provider claude --card claude@ab12cd34`. `add` and `edit` also take
`--openusage-url URL` and `--source openusage|auto|native`; `add --card` defaults the source to
`openusage` unless `--source` is given. See
[OpenUsage cards and run logins](scheduling.md#openusage-cards-and-run-logins).
See [session-only scheduling](scheduling.md#claude-team-seats-without-a-reported-weekly-cap)
for the hidden-weekly-cap risk and model-budget gates.

OpenAI API credits accounts are added and keyed only on the machine running Redline:
`redline account add-openai-credits <id> [--org org-…] [--label L] [--min-balance USD]
[--pacing firesale|even] [--firesale-window 72h] [--session-key-file PATH] [--api-key-file PATH]
[--session-key-stdin]`, then `set-session-key <id>` and `set-api-key <id>` read a key from
standard input; `clear-keys <id>` removes both. Keys are never printed and never pass through
the HTTP API. See [OpenAI API credits](scheduling.md#openai-api-credits).

Claude API credits accounts (subscription credit in a linked Claude Console organization) are
added in one command from the login's `sessionKey` cookie:
`pbpaste | redline account add-claude-credits <id> --session-key-stdin [--label L]`. Redline
looks up the one Console organization with API access on that login, saves it as the account's
organization and the key in the secret store, and prints the organization's UUID and name; a
rejected key, a login with no API organization, or one with several (listed by UUID and name)
is refused with what to do, and nothing is saved. The command takes the same flags as
`add-openai-credits`: `[--organization-id UUID] [--min-balance USD] [--pacing firesale|even]
[--firesale-window 72h] [--session-key-file PATH] [--api-key-file PATH]`; with
`--organization-id` there is no lookup. `set-session-key`, `set-api-key` and `clear-keys`
work for both vendors: the Claude session key is the `sessionKey` cookie (`sk-ant-sid…`) from
platform.claude.com, and the API key is a personal (`sk-ant-usr…`) or service account
(`sk-ant-svc…`) key, or a legacy workspace key (`sk-ant-api…`), from the linked Console
organization. It must be scoped to one workspace, ideally a dedicated `redline` workspace with a
spend limit. A key of the
wrong kind or vendor is refused. See
[Claude (Anthropic) API credits](scheduling.md#claude-anthropic-api-credits).

## Device sessions (owner only)

```bash
redline --config redline.yaml devices list
redline --config redline.yaml devices revoke DEVICE_ID
```

Lists show session IDs, names, kind, creation/last-use times and optional revocation time, never
credentials or hashes. Revocation takes effect on the device's next API request. Paired devices
retain job/run/provider/firesale control; banked reset spending requires
`api.paired_devices.allow_reset_redemption: true` (default false). They cannot create pairings,
manage devices or test notifications. See the [API permission table](api.md#principals-and-permissions).

`token rotate` is a local owner action and requires `--yes`. It atomically replaces the master
`api-token` file next to `--config` and does not open the database or contact the service; each
device session is bound to the master token that issued it, so after a restart **all** device
sessions are signed out. Restart Redline to invalidate the old master token and legacy pairings,
then pair devices again. A legacy phone that still holds the master-token bearer credential is
not a device session: `devices list` does not show it and `devices revoke` cannot remove it, so
rotating the token and restarting is the only way to revoke it. Re-pair legacy phones to replace
that credential with a properly scoped device token; existing browser cookies upgrade
transparently without interrupting access.

## Usage and decisions

```bash
redline usage refresh --provider codex-main --json
redline status --provider codex-main
redline decision --provider codex-main
redline calibration --provider claude-main
redline token sync --provider claude-main
redline --config redline.yaml token rotate --yes          # replaces the master token; after a restart every device session and legacy pairing is signed out
redline capacity --provider claude-main
redline metrics launch --days 21 --provider claude-main
redline metrics rollovers --days 56 --provider claude-main   # weekly allowance left at each rollover
redline metrics rollovers --exclude-early                 # hide early (redeemed or provider-issued) rollovers
```

### Public reset-signal preview

```bash
redline reset preview
redline reset preview --timeout 8s
redline reset preview --provider antigravity # default codex
```

This performs one bounded GET of each documented public tracker and prints a JSON likelihood
report. It does not read Redline account state, poll, notify, select jobs, change scheduler state,
or start anything. Tracker percentages remain separately attributed; Redline does not combine
them into its own probability. See [Public reset-signal preview](reset-signal-preview.md).

### Cached reset signals and firesales

```bash
redline reset signals
redline reset firesale start
redline reset firesale stop
redline reset firesale start --provider antigravity # default codex; stop defaults to both
redline reset firesale start --announcement announcement:123
redline reset firesale stop --announcement announcement:123
```

These authenticated service commands print JSON. `signals` reads cached evidence and firesale
state without a live fetch. Start defaults to the current viable announcement; stop defaults to
the active sale's key (and succeeds as a no-op if there is none). Start requires a future announced
deadline and `reset_signals.firesale: notify|auto`. Stop works during tracker outages and does not
require firesale mode to remain enabled. Both use the owner/device firesale API and refuse demo
mode. See [modes and lifecycle](reset-signal-preview.md#announcement-firesales).

### Manual firesales (any provider)

```bash
redline firesale start --provider claude-main --for 15m
redline firesale start --provider codex-main --until-reset
redline firesale stop --provider claude-main
redline firesale status
```

Start requires exactly one of `--for DURATION` (5m–168h) or `--until-reset` (latest cached weekly
reset required). Starting an active sale replaces its deadline. Start and status print JSON;
stop succeeds silently. These owner/device API commands work for any configured account,
independently of announcement monitoring. They override pacing only, never safety gates.
See [manual firesales](scheduling.md#manual-firesales).

To send a synthetic Start-capable notification to a phone (owner only):

```bash
redline notification test --event reset.announced --provider claude-main
```

The sample reads "Test: Start a claude-main firesale?" and includes `manual_account` and
`manual_for: 15m` and a promised window ending in two hours. No sale starts until the action is used. Without `--provider`, the announcement sample
remains a completed reset with no manual Start action.

### Redeem a banked reset

```bash
redline reset redeem --provider claude-main --dry-run
redline reset redeem --provider codex-main --dry-run --json
redline reset redeem --provider claude-main
redline reset redeem --provider codex-main --yes --json
redline reset redeem --provider claude-main --kind auto    # the kind that fits the limit you've hit
redline reset redeem --provider claude-main --kind fable   # a specific kind
```

`--kind` (Claude only) chooses which kind of reset to spend instead of Claude's own next one:
`auto`, `full`, `fable`, `weekly`, `session`, `opus`, or `sonnet`. Redline reads the account's
resets fresh at its limit (one request, the same read Claude Code's `/limit-reset` makes) and
picks the way Claude Code does. `auto` takes the kind made for the limit you've reached: a Fable
reset when only the Fable allowance is used up, which saves full resets, and a full reset when the
weekly limit is used up. A Fable reset is the last choice there, because it gives back only what
Fable used of the week. If the kind you name can't be used, the error says why and which kinds can.

A dry run sends a nonexistent ID, never a real grant or credit. Run it first, then make the first
real redemption manually. Real redemption prompts on a TTY with the provider, reset ID, expiry,
and windows cleared: `This spends a one-time reset. Continue? [y/N]`. Non-interactive use requires
`--yes`; this explicitly waives the prompt. If the available reset changes after confirmation,
Redline refuses rather than spending another reset: re-run to confirm.

`--json` prints the API result, including `outcome`, `code`, `reason`, `reset_id`, `request_id`,
`verified`, and any `cleared` / `cooldown_until` fields. Exit codes: **0** redeemed or dry_run_ok,
**3** nothing_to_reset, **4** cooldown or unavailable, **5** gone, **1** failed, unknown, or error.
An `unknown` result is shown as "outcome unknown"; check the provider before trying another reset.
`verified: false` does not make an acknowledged redemption fail; inspect usage before relying on
new allowance. See [redemption caveats](scheduling.md#redeeming-banked-resets).

## Profiles and tasks

```bash
redline profile add --file examples/codex-devx-profile.yaml --json
redline profile list
redline task add --file examples/add-tests-task.yaml --json
redline task add --name "Parser tests" --prompt "Add table tests for the parser." \
  --profile claude-worktree --tier behind --priority 50 --json
echo "Add table tests for the parser." | redline task add --name "Parser tests" --prompt - --profile auto --json
redline task list
redline task enable add-tests
redline task disable add-tests
redline task retry add-tests
redline task dispatch add-tests
redline task delete add-tests
redline candidates --provider codex-main
```

`task add` without `--file` builds the task from flags. `--prompt -` reads the prompt from stdin
(up to 256 KiB). `--profile auto` picks the Claude Code profile whose `repository` is the git top
level of the current directory (`--cwd` overrides the directory and `--harness` the harness type).
A non-matching `--default-profile` requires `--allow-default-profile`. Other flags: `--prompt-file`, `--type`
(`one_off` default), `--tier` (`behind` default; also `well_behind`, `expiring`, `firesale`),
`--priority` (50 default), `--min-interval`, `--firesale-interval` (optional positive provider-firesale
cooldown), and `--disabled` to save a draft. YAML uses `firesale_min_interval` for that cooldown.
Task updates are available through the API, MCP, or dashboard, not a CLI update command.
`task delete <id>` permanently deletes a task. Running tasks and tasks with run or scheduler
history cannot be deleted (the API returns `409 Conflict`); disable tasks with history instead.

### Queue work for later

```bash
redline later "finish the parser refactor and run go test ./..."
echo "write the migration and its test" | redline later -
redline later --tier expiring --json "sweep the docs for stale flags"
# For hook-supplied text, pass it through stdin: redline later --prompt - --json
```

`later` accepts `--tier firesale` and the optional `--firesale-interval` flag, like `task add`.
It queues free text as a one-off task using `--profile auto` resolution. It never dispatches
and never bypasses limits: the task starts in a fresh harness session only when the provider is
behind pace (or near expiry for `--tier expiring`) and above its reserve
([released shortly before a reset](scheduling.md#releasing-the-reserve-before-a-reset)), or just before the
weekly reset when something is left. A task created with
`--tier firesale` waits for the policy's firesale trigger, not the standard surplus threshold.
If no profile matches, it fails closed unless `--default-profile ID --allow-default-profile` is
passed explicitly; the text output warns that the fallback may target another repository. Hooks should pass untrusted
text via `--prompt -` and stdin, never as positional flags. Put flags before the text: a `later`
flag after quoted text is refused rather than queued as part of it. For positional text starting with a
hyphen, use `redline later -- "-something"`. With `--json` it prints the created task, how the
profile was chosen, and the matched repository. `task add --json`, in both YAML and flag mode,
prints the created task object directly.

## Scheduler

Use `redline scheduler enable` to start automatic dispatch for all eligible tasks and
`redline scheduler disable` to stop future automatic dispatch. Both persist the change
in the service configuration and return scheduling status. Active runs continue.

```bash
redline scheduler evaluate --provider codex-main --json
redline scheduler evaluate --provider codex-main --revision "$(git rev-parse HEAD)"
redline scheduler execute --provider codex-main --json
redline scheduler status
redline scheduler history --provider codex-main
redline scheduler attempts --provider codex-main
redline pause --provider codex-main
redline resume --provider codex-main
```

## Window primer

Start Claude's 5-hour window at chosen times, or right after every reset. See
[Window primer](scheduling.md#window-primer).

```bash
redline primer status --provider claude-main
redline primer set --provider antigravity-partner --mode schedule --at 06:00 --enable
redline primer set --provider claude-main --mode schedule --at 06:00,11:00 --days weekdays \
  --tz America/Chicago --enable
redline primer set --provider claude-main --mode reset --enable   # keep a window open 24/7
redline primer set --provider claude-main --prompt "Reply with only: ok" --model haiku --catch-up 45m
redline primer disable --provider claude-main
redline primer run --provider claude-main            # skips if a window is open; --force to override
redline primer history --provider claude-main --limit 20
```

## Runs

```bash
redline run list
redline run show <run-id>
redline run events <run-id>
redline run events <run-id> --limit 500   # --limit defaults to 100
redline run logs <run-id>
redline run logs <run-id> --stream stderr --tail-bytes 8192
redline run logs <run-id> --stream prepare_stderr
redline run logs <run-id> --stream finalize_stdout
redline run logs <run-id> --json
redline run watch --jsonl
redline run watch --jsonl --interval 30s --count 1
```

`run logs` reads the last `--tail-bytes` bytes (default 32768) of one stream. `--stream` accepts
`stdout` (default), `stderr`, `prepare_stdout`, `prepare_stderr`, `finalize_stdout`,
`finalize_stderr`, `usage_limit_stdout`, or `usage_limit_stderr`.

`run watch --jsonl` prints one JSON line per run that finishes after the watch starts:
`{"task_id", "task", "run_id", "status", "summary", "pr_url", "completed_at"}`. It polls the
loopback API every 10 seconds by default and pages through completions with a durable sequence
cursor, including runs that started before the watch began but finished afterward. Cursor state is
in memory, so restarting a watcher begins at the latest completion, not the previous position.

## Machine-readable output

`task list`, `profile list`, `run list`, `run show`, `run events`, `health`, `candidates`,
`calibration`, `capacity`, `metrics launch`, `metrics rollovers`, `token sync`, `notification list`, `reset preview`,
`reset signals`, `reset firesale start|stop`, and the
`scheduler enable|disable|status|history|attempts` commands print JSON on success. `status`, `decision`,
`usage refresh`, `task add`, `later`, `reset redeem`, `notification test`, `scheduler evaluate|execute`, and `run logs` print JSON with
`--json`. Usage, validation, and API errors print a plain-text error to stderr and exit non-zero.
Some results are reported as JSON instead: `decision --json` exits 2 when the decision is unknown,
`reset redeem --json` exits 3, 4, 5, or 1 for outcomes other than `redeemed` and `dry_run_ok`, and
`reset preview` exits 0 and reports source fetch errors under `uncertainty`.

## Notifications

```bash
redline notification list
redline notification test [--event TYPE|all] [--provider ID] [--push] [--json]
redline notification test --event all
```

The test command sends synthetic data only; it never contacts providers or redeems a reset.
Defaults: `reset.expiring`, first Codex account or otherwise first configured account (sorted by
ID). Supported types: `run.started`, `run.completed`, `run.failed`, `scheduler.error`,
`reset.expiring`, `reset.redeemed`, `reset.redeem_failed`, `reset.announced`, `firesale.started`, `firesale.ended`, `account.needs_login`, `account.session_key_needed`.
An explicit `--provider` turns the `reset.announced` sample into an offer to start a 15-minute
firesale on that account.
`all` sends one of each about a second apart. Output includes the title/message and delivery
status; `--json` returns the delivery record (an array for `all`). Failed deliveries exit 1.
Explicit tests bypass `notifications.events`, but require `notifications.enabled: true` and the
local bearer API token. An empty `command` records deliveries for native Mac alerts without an
external hook. See [notifications](runs-and-notifications.md#notifications).

Add `--push` to await content-free test wakes through the configured transport. It still
records one delivery and runs the normal hook, respects the global enabled flag, and reports
`Push: N devices woken` or `push not configured`. JSON adds `push: {configured, woken}`.
The desktop has no built-in push provider. See [push notifications](push-notifications.md).

## Mobile pairing

```bash
redline --config redline.yaml pair --qr
redline --config redline.yaml pair --qr --host macbook-pro.example.ts.net --port 8443
redline --config redline.yaml pair --qr --relay-only
```

`--qr` is required. Without `--host`, the running service uses the first entry in
`api.trusted_hosts` (it does not auto-detect the Tailscale name); an explicit `--host` must be listed
in `api.trusted_hosts` or the command fails. `--port` defaults to 443 and is overridden by a port
written on the matching `trusted_hosts` entry. `--relay-only` omits the direct tailnet route and
fails if the relay route is not currently usable; `--host` and `--port` then do not affect the
code and are not checked against `api.trusted_hosts`, though `--port` must still be 1–65535. The code includes a relay route whenever the relay
is connected, and the command prints the relay status before the QR code.

The relay is managed with `redline relay status|signin [--label LABEL] [--no-browser]|activate <key>
[--label LABEL]|devices|device deactivate <id>|setup --url URL|off|deactivate`.

`relay signin` signs this Mac into your Crouton HQ account for the hosted relay. It prints a
confirmation code and link, opens the link in your browser unless `--no-browser` is given, waits
for you to approve it, then prints `Signed in as <email>.` and the relay status. `--label` names
this Mac on your account. Use `activate <key>` instead if you have a license key.

See [Mobile dashboard setup](mobile.md) for the full pairing and relay flow.

## Related

- [HTTP API](api.md)
- [Scheduling](scheduling.md)
- [Execution profiles and tasks](profiles-and-tasks.md)
