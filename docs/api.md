# HTTP API

Redline's service exposes a local HTTP API on `http://127.0.0.1:7436` by default. The dashboard,
native app, CLI, and MCP server are all clients of this API. The service owns operational SQLite
access.

## Authentication

The service accepts loopback hosts by default. On first service or app launch, Redline creates a
random API credential named `api-token` beside the selected configuration with mode `0600`. The
native app exchanges it for an HttpOnly, same-site dashboard session; CLI and MCP clients read it
automatically from the `--config` location or the platform default data directory
(`~/Library/Application Support/Redline` on macOS, `~/.config/redline` on Linux,
`%AppData%\redline` on Windows).

For a direct API call:

```bash
# macOS
REDLINE_API_TOKEN="$(<"$HOME/Library/Application Support/Redline/api-token")"
# Linux
# REDLINE_API_TOKEN="$(<"$HOME/.config/redline/api-token")"
curl -H "Authorization: Bearer $REDLINE_API_TOKEN" \
  http://127.0.0.1:7436/v1/health
```

Do not copy the credential into logs. On Windows the file is created with an owner-only ACL; on
other platforms it is mode `0600`.

### Principals and permissions

The master API token sent as `Authorization: Bearer` is the **owner** credential. Pairing redeem
and local dashboard bootstrap instead issue fresh **device** tokens in the HttpOnly
`redline_api_session` cookie (the redeem response remains `204` with `Set-Cookie`). Native pairing
clients can extract that cookie value and send it as a bearer token. Only a SHA-256 hash is stored;
active device sessions survive restarts, and `last_used_at` updates at most once per minute.

| Action | Owner bearer | Paired device (bearer or cookie) / legacy master cookie |
| --- | --- | --- |
| View data; create/edit/manage jobs and profiles; start runs | Allowed | Allowed |
| Pause/resume providers; start/stop firesales | Allowed | Allowed |
| Redeem banked resets (including dry runs) | Allowed | Only with `api.paired_devices.allow_reset_redemption: true` (default false) |
| Change what happens when a banked reset is about to expire | Allowed | Only with `api.paired_devices.allow_reset_redemption: true`, or from the [local dashboard](#banked-reset-settings) |
| Point a runtime connection at a new URL, credential, or Grok Bot callback destination (create, or change `transport`/`url`/`credential_*`/`desktop_config_path`/`callback_base_url`/`callback_store`) | Allowed | Forbidden (Hermes Desktop import excepted; the import cannot carry `callback_base_url` or `callback_store`) |
| Update a runtime connection after another request changed that row | HTTP 409 | HTTP 409 |
| Create pairing tokens (`POST /v1/pairing`) | Allowed | Forbidden |
| List/revoke devices | Allowed | Forbidden |
| List push registrations | Allowed | Forbidden |
| Register/remove own push token | Forbidden | Allowed (device session required) |
| Test notifications (`POST /v1/notifications/test`) | Allowed | Forbidden |
| Rotate API token | Local owner CLI only | No HTTP endpoint |

Existing pairings keep working. A legacy cookie equal to the master token has device permissions
and upgrades transparently to a fresh device cookie on its next request. A legacy master-token
**bearer** cannot be distinguished from CLI/Mac/MCP owner use and remains owner-authorized.
Re-pairing gives that phone a properly scoped device token. Each device session is bound to the
master token that issued it (an HMAC fingerprint, never the token itself), so local
`redline token rotate --yes` followed by a restart signs out every device session, legacy pairing
and old master token at once, including any session the old process issued after the rotation.
The CLI never needs to locate the service database. Existing sessions are not revoked merely by
upgrading.

`GET /v1/devices` returns an array of `id`, `name`, `kind` (`browser` or `mobile`), `created_at`,
`last_used_at`, and optional `revoked_at`; neither raw tokens nor hashes are returned.
`DELETE /v1/devices/{id}` revokes a session (`204`, or `404` for an unknown ID). Revoked credentials
receive `401`. Pairing redeem optionally accepts `name` and `kind` (default `browser`).

`POST /v1/devices/session` (owner only) exchanges the owner credential for a new device session:
body `{"name":"Pixel 9","kind":"mobile"}`, response `201`
`{"token":"...","device":{"id","name","kind"}}` with `Cache-Control: no-store`. Phones paired
before device sessions hold the owner token; they call this once to move to a scoped, revocable
credential without re-pairing. A device session calling it gets `403`.

## Pairing status and relay management

All of these are owner only; a paired device gets `403`.

`GET /v1/pairing/status` takes the pairing token in an `X-Redline-Pairing-Token` header (never a
path or query string) and returns `{"status":"pending"|"redeemed"|"expired"}`; a missing header is
`400`. The Mac app uses it to see whether a phone has redeemed the code.

The `/v1/relay/*` endpoints back `redline relay` and the dashboard's relay settings; every one
returns `503` (`management_unavailable`) when the service cannot manage the relay.
`GET /v1/relay/status` returns the relay state. `POST /v1/relay/configure` takes
`{"mode":"hosted"|"self_hosted"|"off","url","license_key","label"}` and returns the new state; the
key is never echoed. `hosted` rejects a `url`, and a switch to it from another mode needs an
explicit `license_key` even when one is saved (`license_key_required`, `409`). `self_hosted`
requires a custom `url` and rejects a `license_key`. `off` rejects all three of `url`,
`license_key` and `label`. A request that breaks these rules gets `400` (`invalid_request`). `GET /v1/relay/devices` returns
`{"devices":[...]}`, the Macs activated on the license, and `DELETE /v1/relay/devices/{id}` removes
one (`204`). `POST /v1/relay/portal` returns `{"url":"..."}`, a fresh short-lived subscription
portal link. `POST /v1/relay/deactivate` releases this Mac's seat and returns the state.
`POST /v1/relay/signin` with `{"label":"..."}` starts the browser sign-in, `GET` reports its
progress, and `DELETE` cancels it; each returns the sign-in status. Failures use stable `code`
values with matching HTTP statuses, for example `invalid_key` (`422`), `no_seat` and `lapsed`
(`409`), `rate_limited` (`429`) and `issuer_unavailable` (`503`).

## Push registrations

See [push notifications](push-notifications.md) for configuration, privacy, validation, and examples.
`PUT /v1/push/registration` and `DELETE /v1/push/registration` require a device session and
return 204; the owner bearer gets 403. Owner-only `GET /v1/push/registrations` returns
`{registrations: [...], dropped: N, coalesced: N}` with device id/name, platform, provider,
a token suffix (never the full token), and updated_at. Revoked/rotated sessions are excluded.
`POST /v1/notifications/test` accepts `"push": true` to await test wakes and adds
`"push": {"configured": false, "woken": 0}` to its delivery response when push is disabled.
The global notifications enabled switch still applies (409 when off).

## Remote access

Cross-origin requests and untrusted Host headers are rejected independently. Exact Tailscale
MagicDNS hostnames may be added under `api.trusted_hosts` for HTTPS access through Tailscale Serve;
keep Redline bound to loopback and proxy it with `tailscale serve --bg localhost:7436`. Remote
session cookies are Secure. Never expose Redline publicly (for example with Tailscale Funnel).
See [Mobile dashboard setup](mobile.md) for the HTTPS proxy and pairing flow.

## Dashboard

Without the native app, sign a browser in once by opening `/?access_token=<api-token>` on a
loopback address (for example `open "http://127.0.0.1:7436/?access_token=$(<api-token)"` from the
directory holding the token). Redline sets the HttpOnly session cookie and redirects to the clean
URL; a bare `/` request returns `401` until then.

The dashboard at `/` summarizes current provider allowances, the dispatch queue, recent runs,
scheduler decisions, and bounded run-log tails. Jobs and execution profiles can be created and
managed there. A server-sent event stream (`/v1/dashboard/events`) keeps the page current while it
is open; the aggregate API does not expose task prompts or lifecycle commands.

`GET /v1/dashboard` and `GET /v1/dashboard/events` accept `?fields=` with a comma-separated list of
top-level members (`providers`, `health`, `scheduler`, `usage_monitor`, `tasks`, `runs`,
`attempts`, `unread_runs`, `active_policy`, `policies`, `cursor_usage`, `reset_signal`, `demo`,
`mac_alerts`, `host_os`, `listen_address`, `config_path`) to return only those, which keeps phone and relay
traffic small. `generated_at` is always included, members that are omitted from the full response
(such as `reset_signal` when monitoring is off) stay omitted, and an unknown name returns **400**.

`providers[]` is in display order, and clients keep it rather than sorting:

1. Accounts whose `account_status` is not `ok`, in ID order.
2. Accounts with something to lose, soonest deadline first. The deadline is the earlier of:
   - the reset of the window the account is paced against, if at least 10% of that window is left.
     That is the weekly, monthly or credit-grant window; or the 5-hour window when no weekly limit
     is reported, or when the weekly reset has passed since the last reading. A current weekly
     window with less than 10% left gives no deadline; the 5-hour window is not used instead.
   - the expiry of a spendable banked reset (not paused, already started). This counts however
     little of the window is left.
3. Accounts with neither.

Ties keep ID order. Paused accounts are not treated differently.

When `cursor_usage` is enabled, `/v1/dashboard` also carries a `cursor_usage` report.
`GET /v1/cursor-usage` returns the same report under the `cursor` key in a stable envelope:

```json
{"generated_at":"2026-11-24T18:30:00Z","cursor":{"source":"openusage","meters":[],"balances":[]}}
```

`cursor` is `null` when no report is available. The report is display-only and includes Grok Bot,
on-demand spend and credits. A separate `provider: cursor` account is scheduled only from the
monthly subscription pools; see [Cursor](profiles-and-tasks.md#cursor). A monthly account window
carries `snapshot.weekly.period_seconds` (about 2592000); clients should label it monthly.

An API credits account (`provider` is `openai-api-credits` or `anthropic-api-credits`) carries
its dollar balance in `snapshot.credits`. Its `snapshot.weekly` window mirrors the promotional
balance as a fraction so generic clients keep working, but clients should show dollars:

```json
{"promo_remaining":62.40,"promo_granted":100,"next_expiring":62.40,
 "effective_at":"2026-11-01T00:00:00Z","expires_at":"2026-12-01T00:00:00Z",
 "paid_available":7.25,"min_promo_balance":5,"pacing":"firesale","firesale_window_seconds":259200,
 "grants":[{"kind":"promo","amount":100,"remaining":62.40,"expires_at":"2026-12-01T00:00:00Z"},
           {"kind":"other","amount":10,"remaining":7.25}]}
```

- Only the promotional balance (`promo_*`, `next_expiring`, `expires_at`) is scheduling
  capacity. `paid_available` is purchased and other credit, shown but never scheduled; the
  dashboards label it "Other credit".
- `grants` lists grants that still hold money, soonest expiry first. `kind` is `promo`,
  `purchase`, `auto_recharge` or `other`.
- Grants end at 00:00 UTC, so show expiry dates in UTC.
- An account whose session key is missing or rejected has `account_status: "signed_out"`; show
  the fix (`redline account set-session-key <account>`), not the last balance.

Keys are never accepted or returned over HTTP; they are set only with the CLI on the machine
running Redline, and the API refuses to create API credits accounts.

A provider with `run_login_unknown` set never dispatches work, whatever its latest decision
says: it reads a non-default OpenUsage card, and a run would start as the default login. The
field is the sentence to show. Its scheduler decisions have mode `login_unknown`, and the
dashboard's `latest_decision` for it is always `WAIT` in that mode, with the same sentence as
`reason` and no `latest_decision_at`. See
[scheduling](scheduling.md#openusage-cards-and-run-logins).

## Endpoints

```text
GET  /v1/health
GET  /v1/health/details?window={duration}
GET  /v1/dashboard
GET  /v1/dashboard/events
GET  /v1/cursor-usage
GET|POST /v1/accounts
POST /v1/accounts/reload
PATCH|DELETE /v1/accounts/{account}
GET  /v1/accounts/discover/{provider}?openusage_url={loopback-url}
POST /v1/pairing
GET  /v1/pairing/status
POST /v1/pairing/redeem
GET  /v1/relay/status
POST /v1/relay/configure
GET  /v1/relay/devices
DELETE /v1/relay/devices/{id}
POST /v1/relay/portal
POST /v1/relay/deactivate
POST|GET|DELETE /v1/relay/signin
GET  /v1/devices
POST /v1/devices/session
DELETE /v1/devices/{id}
POST /v1/providers/{account}/refresh
GET  /v1/providers/{account}/status
GET  /v1/providers/{account}/candidates
GET  /v1/providers/{account}/calibration
GET  /v1/providers/{account}/capacity
POST /v1/providers/{account}/token-sync
POST /v1/providers/{account}/decision
PATCH /v1/providers/{account}/policy
PATCH /v1/providers/{account}/concurrency
POST /v1/providers/{account}/pause|resume
GET|PUT|DELETE /v1/providers/{account}/banked-resets/settings
GET|PATCH /v1/providers/{account}/primer
POST /v1/providers/{account}/primer/run?force={true|false}
GET  /v1/providers/{account}/primer/history?limit={n}
GET|POST /v1/profiles
GET  /v1/profile-options?refresh={true|false}
GET|PATCH|DELETE /v1/profiles/{id}
GET  /v1/runtime-connections/imports
GET|POST /v1/runtime-connections
GET|PATCH|DELETE /v1/runtime-connections/{id}
POST /v1/runtime-connections/{id}/discover
GET  /v1/runtime-connections/{id}/jobs
POST /v1/runtime-connections/{id}/jobs/{job}/run
POST /v1/external/grok-bot/callback
GET|POST /v1/agent-contexts
GET|PATCH|DELETE /v1/agent-contexts/{id}
GET|POST /v1/tasks
GET  /v1/task-templates
GET|PATCH|DELETE /v1/tasks/{id}
POST /v1/tasks/{id}/enable|disable|retry
POST /v1/tasks/{id}/dispatch
POST /v1/scheduler/evaluate
POST /v1/scheduler/execute
GET  /v1/scheduler/decisions?provider={account}
GET  /v1/scheduler/status
POST /v1/scheduler/enable
POST /v1/scheduler/disable
GET  /v1/usage-monitor/status
GET  /v1/scheduler/attempts?provider={account}
GET  /v1/metrics/launch?days={n}&provider={account}
GET  /v1/metrics/rollovers?days={n}&provider={account}&exclude_early={bool}
GET  /v1/metrics/efficiency?range={last|4|12|all}&provider={account}&exclude_early={bool}
GET  /v1/runs
GET  /v1/runs/completions?baseline=true
GET  /v1/runs/completions?after={cursor}&limit={n}
GET  /v1/runs/{id}
GET  /v1/runs/{id}/events?limit={n}
GET  /v1/runs/{id}/logs?stream={stream}&tail_bytes={n}
POST /v1/runs/{id}/read
POST /v1/runs/read-all
GET  /v1/notifications
GET  /v1/notifications/mac
PATCH /v1/notifications/mac
GET|POST /v1/firesales
DELETE /v1/firesales/{account}
```

`/v1/runs/completions?baseline=true` returns `{"cursor": n, "runs": []}` to start watching
only future completions. Then request `?after=n&limit=100`, process the returned `runs` in
completion order, and use the returned `cursor` for the next page. `limit` defaults to 100 and
must be an integer from 1 through 100; out-of-range values return **400**. The cursor is a durable,
transactionally allocated completion sequence, not a wall clock; it covers tied timestamps,
delayed commits, and service-recovered failed runs. A client
that restarts without saving its cursor should request a new baseline; it won't replay old runs.

`POST /v1/tasks/{id}/retry` accepts an optional `{"resume_account":"codex-main"}`, which also resumes
scheduling for all jobs on that paused account. Both changes happen together or not at all. It returns
**409** if the job now uses another account or its state can't be retried, and **404** if the job or
account doesn't exist. Without the field (`{}` or no body), a retry never resumes an account. Malformed
JSON and unknown fields return **400**. Services that support the field report `"resume_retry":"v1"` in
`GET /v1/health`; older ones ignore it and leave the account paused.

`PATCH /v1/providers/{account}/primer` is a partial update of the window primer: send only the
fields to change (`enabled`, `mode` = `schedule`|`reset`, `times` as `HH:MM`, `days`,
`timezone` as an IANA name or `""` for the service's zone, `prompt`, `model`,
`catch_up_seconds`). It returns the same status document as `GET`; invalid settings and
unsupported accounts (`supported: false` with `unsupported_reason`) return 400, and a ping already
in progress returns 409 from `run`. See [Window primer](scheduling.md#window-primer).

Run log responses are tail-bounded to 64 KiB and may only resolve regular files beneath the
configured `run_artifacts_dir`; paths and symlinks that escape that root are rejected.

`POST /v1/external/grok-bot/callback` is authenticated only by the per-job `callback_token`
Growth Bot received at dispatch. It does not use the Redline API token, and it skips the
trusted-host gate so a temporary public tunnel can deliver the callback. One runtime
connection may hold at most 15 of the 16 in-flight callback reads. When a Grok Bot
run was dispatched with a `callback_store` secret, paired devices and MCP
requests see run state without the remote identifier, summary, failure text,
logs, or event payloads. That stays true if the connection's `callback_store`
is cleared later. The owner API still returns the stored values. See
[Grok Bot integration](grok-bot.md).

## Firesale task fields

Task create/update requests accept `dispatch_tier: "firesale"` and `firesale_min_interval`, a
positive duration string such as `"10m"`. Omit the interval to use the normal cooldown; PATCH
with `""` clears it. It may be shorter or longer than `min_interval`. Task responses represent
both intervals as integer nanoseconds. Decision results expose `firesale`, `effective_reset_at`,
and `effective_reset_source`; automatic scheduler records also retain `provider_firesale` when
provider usage was evaluated, independently of model-pool tier unlocks.

## Banked reset settings

`GET /v1/providers/{id}/banked-resets/settings` returns what applies to a Claude or Codex account
now: `on_expiry` (`redeem`, `notify` or `off`), `redeem_lead`, `remind_before`, and `source`:
`override` (saved through this API), `config` (the config file) or `default`. `configured` holds the
values that apply without an override. `automatic_available` and `automatic_unavailable_reason` say
whether `redeem` can work for the account, `reminders_enabled` whether `reset.expiring`
notifications are on, and `editable` whether the caller may change the settings.

`PUT` saves an override. All three fields are required:

```json
{"on_expiry":"redeem","redeem_lead":"1h","remind_before":["24h"]}
```

It applies immediately, survives restarts, and replaces the account's whole `banked_resets` block.
Durations also accept days (`2d`). `remind_before: []` means no early reminders. Invalid values
return **400**, and `redeem` returns **409** with the reason where automatic use is unavailable.
`DELETE` removes the override, so the config file or the defaults apply again. An override belongs to
where the account signs in: the provider's default login, a Claude Code profile directory, or an
OpenUsage card. An account that later reuses the ID with a different one doesn't get the override. One
with the same one does, even after the account was removed. As with the config file, Redline doesn't
notice a different vendor account signing in at the same place, so review the setting if you do that.

`PUT` and `DELETE` need the owner token, a device when `api.paired_devices.allow_reset_redemption`
is `true`, or the local dashboard: a browser session opened with the owner token on the computer
running Redline (the Mac app or `redline dashboard`). Such sessions
show `local_dashboard: true` in `GET /v1/devices`. Unless `allow_reset_redemption` is `true`, they
can't change these settings through a trusted host or redeem a reset directly.
Sessions opened before this was added must be reopened that way once.

## Banked reset redemption

Redemption POSTs require the owner, or a device when `api.paired_devices.allow_reset_redemption`
is `true`. Otherwise devices receive **403** naming that setting (including dry runs). The GET
history route accepts both owner and device authentication.

- `POST /v1/providers/{id}/banked-resets/redeem` with `{"dry_run": true}` validates the provider
  request using a nonexistent reset ID. `{"dry_run": false}` spends the selected one-time reset.
  Automatic redemption is opt-in in dashboard Settings or via `banked_resets.on_expiry: redeem`
  ([setup](scheduling.md#redeeming-banked-resets)); this endpoint always performs a manual or
  dry-run redemption. An optional `expected_reset_id` binds real redemption to
  a previously confirmed ID; a different current selection returns **409**, names both IDs, and
  spends nothing. It is ignored for dry runs. Unresolved redemptions are retried before selecting
  another reset. Completed successes return `replayed: true` and `completed_at` without a new
  provider call or verification claim.
- Claude only: `"kind"` in the redeem body chooses which kind of reset to spend (`auto`, `full`,
  `fable`, `weekly`, `session`, `opus`, `sonnet`). It reads the account's resets fresh at its limit
  (`at_wall`) and picks as Claude Code's `/limit-reset` does; `auto` fits the limit reached.
  `GET /v1/providers/{id}/banked-resets/choice?kind=…` returns the reset that would be spent,
  without spending it, for a confirmation to bind with `expected_reset_id`. It answers **422** with
  the reason and the kinds that can be used when none fits. Same authorization as redeem.
- Both routes answer **409** for an account Redline cannot spend from: a non-default OpenUsage
  card, or a second account on the provider's default login. A Claude Code profile account spends
  from its own login ([details](scheduling.md#redeeming-banked-resets)).
- `GET /v1/providers/{id}/banked-resets/redemptions` returns at most 20 recent attempts, newest
  first, including pending operations whose idempotency keys survive restarts. An ambiguous
  request finalized at expiry has outcome `unknown`; check the provider before trying another reset.

Example result:

```json
{"outcome":"redeemed","code":"reset","reason":"","reset_id":"grant_1","request_id":"a-persisted-key","verified":true,"cleared":["five_hour","weekly"]}
```

Outcomes are `redeemed`, `nothing_to_reset`, `unavailable`, `cooldown`, `gone`, `failed`, and
`dry_run_ok`. The redemption history can also show `unknown` if the reset expires before Redline
can confirm whether the provider honored the request. Check the provider for the result.
`cooldown_until` is an optional RFC3339 timestamp. `resets_left` is optional.
Refill verification compares weekly remaining allowance and the reset boundary after a usage
refresh. Unverified redemption still returns `redeemed` with a note. HTTP errors cover invalid
requests, unknown providers, transport/storage failures, and **409** for an in-progress redemption
or an account Redline cannot spend from (see above). Refused accounts retain reminder
notifications but cannot shorten the automatic reset horizon. Demo servers
refuse both real and dry-run redemption with **409**, without reading credentials or sending requests.

Attempts include `id`, `provider_account_id`, `reset_id`, `request_id`, `trigger`
(`manual`, `automatic`, or `dry_run`), `state` (`pending` or `done`), `outcome`, `code`, `reason`,
`created_at`, and optional `completed_at`. A new pending attempt starts with an empty
`outcome` (`""`). A transport failure sets `outcome` to `failed` and leaves `state` as `pending`
so retries reuse the original key. Provider endpoints are fixed, not user-configurable, to prevent
sending bearer tokens to another host. See [redemption safety and caveats](scheduling.md#redeeming-banked-resets).

## Adding a managed account

`POST /v1/accounts` requires `id` and `provider`, where `provider` is `claude`, `codex`, `muse` or
`duet`; any other value returns **400**. iPhone and iPad device sessions can add only `codex`
accounts and get **404** for anything else. The two opt-in betas also need their flag:
`"muse_beta": true` for `muse` or `"duet_beta": true` for `duet`. A missing flag, or a flag sent
with another provider, returns **400**. The service checks the local `muse-cli` session or the
Claude Duet app before saving, and returns **409** for either provider in demo mode. See
[Muse personal assistant](profiles-and-tasks.md#muse-personal-assistant) and
[Claude Duet on macOS](profiles-and-tasks.md#claude-duet-on-macos) for setup.

## Managed account weekly policy

`POST /v1/accounts` and `PATCH /v1/accounts/{account}` accept `weekly_policy`
(`""` for default hold, or `"session_only"` for Claude only) and `session_reserve`
(a fraction in `[0,1)`, default 0.50 with `session_only`). A reserve without
`session_only`, an unknown policy, or session-only on another provider is rejected.
Both fields persist in `accounts.yaml` and appear in account responses.
Setting `weekly_policy` to `""` clears a saved reserve.

Account changes made through the API apply immediately. `DELETE /v1/accounts/{account}` returns
**409** while an execution profile uses the account or a job is running on it. Removing an account
or changing which login it reads returns **409** while a banked reset request it sent in the last 24
hours has no confirmed result.
`POST /v1/accounts/reload` applies changes made directly to `accounts.yaml`; if the file is invalid
it returns an error and the current accounts keep running.
Accounts have `origin: managed` and can be changed through this API. `origin: config` marks one the
service could not [move out of the main config file](getting-started.md#where-accounts-live); it is
read-only until that is fixed.

Dashboard providers include `weekly_policy` and the effective `session_reserve`.
For opted-in accounts whose snapshot has `weekly_unavailable`, scheduling uses the
session pool (plus required model pools), mode `session_only`, with no weekly number.
See [scheduling](scheduling.md#claude-team-seats-without-a-reported-weekly-cap).

## Manual firesales (any provider)

Owner and paired-device principals may use all three routes; unauthenticated calls receive **401**.

- `GET /v1/firesales` returns `{"manual":[{"account":"claude-main","started_at":"2026-10-27T12:00:00Z","deadline":"2026-10-27T12:15:00Z","started_by":"owner"}],"eligible":[{"account":"claude-main","label":"claude-main","provider":"claude","weekly_resets_at":null,"reason_unavailable":"weekly usage not reported"}]}`.
  All configured accounts are listed, including paused accounts. Seats without a reported
  weekly cap are unavailable unless they opt into `weekly_policy: session_only`; these
  seats can start duration-based firesales, never spend the session reserve, and still
  have a null `weekly_resets_at`. `weekly_resets_at` and
  `reason_unavailable` are nullable. Reasons include `weekly usage not reported`,
  `weekly allowance used up`, and `provider paused`; these warnings do not prevent a start,
  except that a seat whose snapshot marks the weekly cap unavailable (`weekly_unavailable`)
  and has not opted into `session_only` answers **409** `weekly usage not reported`.
- `POST /v1/firesales` accepts `{"account":"claude-main","until":"15m"}` or
  `{"account":"claude-main","until":"weekly_reset"}`. Durations must be **5m–168h** (seven days).
  Returns **201** with the sale object shown in `manual`; restarting an active sale replaces its
  deadline and returns **200**, preserving its original start time and actor. Invalid durations
  receive **400**, unknown accounts **404**, unknown/past weekly resets **409** for `weekly_reset`,
  and demo mode **409**. Reads use cached usage; they never fetch the provider.
- `DELETE /v1/firesales/{account}` returns **204**, or **404** if no sale is active or the account
  is unknown. It does not stop an announcement firesale.

Sales survive restarts and end on stop (`stopped`), expiry (`deadline_passed`), or a weekly reset
moving later by at least one hour (`completed`). Missing telemetry at start, or a last known
weekly reset that had already passed, means there is no reset baseline: only stop or deadline
can end that sale. Increasing remaining alone does not end it.
`firesale.started` and `firesale.ended` data contain `trigger: "manual"`, `account`, `deadline`,
`started_by` (`owner` or `device:<name>`), and `reason` (empty on start). Notices are claimed after
persistence, delivered outside lifecycle locks, and not retried if delivery fails.

To test a phone's Start action without a new event type, send
`POST /v1/notifications/test` with `{"event":"reset.announced","provider":"claude-main"}`
(owner only). This synthetic **PROMISED** announcement, titled "Test: Start a claude-main firesale?"
and worded about that account rather than Codex, has a window end two hours ahead and adds
`data.manual_account: "claude-main"` and `data.manual_for: "15m"`. Clients should prefer these keys
when present: show **Start firesale (15m)** and POST `{"account":"claude-main","until":"15m"}`
to `/v1/firesales`. Sending the sample without `provider` retains the **COMPLETED** kind, with no
manual Start keys. Sending the test never itself starts work; using its Start action can start a
real manual sale.

## Reset signals and firesales

- `GET /v1/resets` is the Resets page: `announced` (`pending`, `recent`), `banked` (`available`,
  `recent`) and `notices`. It only reads stored data. An announcement's `status` is `promised`,
  `scheduled`, `completed`, `superseded` (a later post reported a completed reset), `unconfirmed` or
  `withdrawn`; a passed deadline is never reported as completed. Past banked resets cover 30 days and
  are `redeemed`, `expired` or `gone` (disappeared early, for example used outside Redline).
  `check_failed` means no tracker answered the last check, so an empty `pending` may be out of date;
  `last_checked_at` is the last good one. `banked.limited` means a phone is not shown every account.
  `effect.affects_schedule` says whether a reset changes scheduling now. Clients hide dismissed
  `notices` by `id`, which changes when the deadline does. The scoped Android and iOS routes
  show banked resets only from Codex App Server readings, and link a post without quoting it.
- `GET /v1/reset-signals` reads the cached report, viable announcement, errors, and last poll
  time without fetching trackers. It adds `firesale: {active, mode, announcement_key, deadline,
  started_at, providers}`; times are RFC3339 UTC or null when inactive. Dashboard JSON includes
  this same state under `reset_signal` when monitoring is enabled. These fields are Codex's; when
  Antigravity monitoring is on, `antigravity` holds the same fields for Antigravity.
- Each Codex account, and each Antigravity account whose pool the reset covers, in dashboard `providers[]` carries `pending_reset: {kind, expected_by,
  window_certainty, source, url, announcement_key, firesale}` while the viable announcement is
  PROMISED or SCHEDULED with a future deadline; it is absent otherwise. `expected_by` is the
  deadline (the reset is due by then), and `firesale` is true when this account is in that
  announcement's firesale. It is tracker evidence, not an account reset time. See
  [reset signals](reset-signal-preview.md#expected-reset-note-on-account-cards).
- `POST /v1/reset-signals/firesale` accepts `{"announcement_key":"announcement:123","action":"start"}`
  or `"action":"stop"`, returning the firesale object. Both owner and device principals may
  start/stop firesales (bearer or cookie); demo mode refuses with **409**. Both actions are idempotent.
  Start returns **409** for a missing/mismatched current viable announcement, a missing/past
  deadline, or firesale off. Only source-backed PROMISED/SCHEDULED announcements qualify
  (with one Antigravity exception below), for the announced provider's accounts. A different active key also returns **409** naming its key/deadline and telling
  the user to stop it first. Stop needs no current tracker announcement: omit the key to stop
  the active sale. An explicit key conflicting with an active sale returns **409** naming it.
  No active sale (including firesale off) is a **200** no-op with `active: false`.

  The key selects the provider. A `COMPLETED` Antigravity announcement can also be started while an
  account is [still waiting for it](reset-signal-preview.md#antigravity-resets), otherwise **409**.
  Omitting the key on stop ends both providers' sales.

See [announcement firesales](reset-signal-preview.md#announcement-firesales) for modes,
persistence, lifecycle, and notification data.

## Related

- [MCP and agent interface](mcp.md)
- [CLI reference](cli.md)
- [Architecture](architecture.md)

### Automatic scheduling

Enable and disable persist `scheduler.enabled` in the loaded configuration and return
scheduler status. Enabling immediately evaluates eligible jobs across providers. Disabling
leaves active jobs running. The first-job wizard passes `?only_task_id=<id>` when enabling.
If there is another job, prior run history, or a configuration write conflict, the service
returns HTTP 409 and keeps scheduling off. Job creation remains a separate operation.

### Mac notification preferences

A loopback owner bearer or a dashboard session opened locally by the owner can read
`GET /v1/notifications/mac`. It returns a boolean for each of `accounts`, `job_started`,
`job_completed`, `job_failed`, `banked_resets`, `reset_announcements`, `firesales` and
`scheduler_errors`. Only scheduler errors default to off. PATCH the same path with
`{"category":"job_started","enabled":false}` to set one preference and receive the
updated map. The signed Mac service uses the menu app's preference domain.
Paired devices cannot change these settings. Demo mode keeps them in memory.
They do not change OS permission, service delivery hooks or phone preferences.
