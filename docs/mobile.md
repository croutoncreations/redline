# Mobile access setup

The initial native iOS app, build steps, supported features, and hosted-demo
integration contract are documented in [iOS app](ios.md).

Redline has a native phone app and a phone-sized web dashboard at `/m`. A phone reaches
the desktop by one or both of two routes:

- **Direct over your tailnet.** Free, fastest, nothing leaves your network. Needs
  Tailscale on the Mac and the phone.
- **Through the Redline relay.** Works from any network, needs no Tailscale, and carries
  traffic inside an end-to-end encrypted session the relay cannot read. This is the paid
  route; you can also run your own relay.

Set up either, or both. With both, the app uses the tailnet when it can reach it and the
relay when it cannot.

Do not use Tailscale Funnel or any public tunnel: the shared Redline API credential is not
suitable for a public-internet service, and the relay exists so that nothing has to be.

## 1. Direct over the tailnet (optional)

### Trust the MagicDNS hostname

Find the Mac's fully qualified MagicDNS name with `tailscale status --json`, then add it
to the Redline configuration. Do not include a scheme or wildcard. A port is allowed, and
tells Redline which port a phone should pair on when Tailscale Serve is not on 443.

```yaml
api:
  trusted_hosts:
    - macbook-pro.example.ts.net:8443
```

Redline remains bound to loopback:

```sh
redline --config redline.yaml serve --listen 127.0.0.1:7436
```

### Enable tailnet-only HTTPS

Proxy the loopback service through Tailscale Serve:

```sh
tailscale serve --bg --https=8443 localhost:7436
tailscale serve status
```

Tailscale terminates HTTPS and forwards to Redline over loopback. Redline accepts the
forwarded HTTPS scheme only from a loopback peer, requires an exact trusted Host, and
continues to reject cross-origin requests.

## 2. The relay (optional)

The desktop includes hosted entitlement acquisition, protected caching, automatic renewal,
live relay refresh, and an authenticated local management API and CLI. The menu-bar app's
**Pair a Device…** window chooses the connection: tailnet only, the Crouton HQ hosted
relay (**Sign in with Crouton HQ**), or your own relay. It asks on first use; **Change…**
brings the choice back. YAML is only an optional bootstrap. Once `relay-state.json`
exists, managed state wins and the service does not rewrite the YAML.

```yaml
relay:
  enabled: true
  # url: https://relay.example.com  # setting a URL selects self-hosted mode
  # issuer_url: https://issuer.example.com/api  # hosted override only
```

Setting `url` to the hosted relay's own address (`https://redline-relay.croutoncreations.com`),
as earlier builds did, is read as hosted mode rather than self-hosted.

With no `url`, bootstrap selects Redline's hosted relay and reports `needs_license` until
a license is present in the credential store. The service then exchanges it with the configured
HTTPS issuer and dials only with a validated, unexpired session-bound entitlement. A
valid cache is usable immediately while startup renewal runs. Issuer lifetime validation
allows bounded clock skew, but desktop dial authority ends at the signed raw `exp`, matching
the relay alarm. Issuer outages produce `renew_pending` only until that instant and
`unavailable` afterward; retry timers retain nonzero exponential backoff. Issuer 401, 402,
and 409 responses publish `invalid_key`, `lapsed`, and `no_seat`. If the credential store is locked,
denied, or unavailable, hosted relay reports `unavailable`. Cache-write failures are exposed
as sanitized `persistence_degraded` status but do not block expiry, issuer renewal, relay
signals, or license replacement; newer accepted authority supersedes older pending writes.
Every reconnect handshake reads the coordinator's current accepted token synchronously,
while a successful live refresh preserves the existing socket. All of these failures leave
the local API, scheduler, and database running. A custom `url` selects self-hosted mode,
which never reads a license or sends a token. `off` never dials.

The service creates `relay-state.json` beside `relay-identity.json` with owner-only access
(Unix mode `0600` or a protected Windows DACL), an
inter-process transaction lock, descriptor-based no-follow checks, and durable atomic
replacement. Its closed JSON shape is exactly `mode`, `url`, `issuer_url`, `label`, and
`session_id`; it contains no license or entitlement. The separate
`relay-entitlement.json` cache uses the same owner-only, no-follow, process-lock, and
atomic durability rules and contains schema version, credential fingerprint, `token`,
`exp`, `obtained_at`, `sid`, and `max_clients`. The independently locked
`relay-entitlement-revocation.json` has the exact closed schema
`{"schema_version":3,"revocations":{"<credential_fingerprint>":["<SHA-256 lowercase hex>"]}}`.
Each credential maps to sorted, unique hashes of exact revoked entitlement-token
bytes—never token plaintext or a reversible license. Startup loads the stored license,
then the cache, then the ledger immediately before publication. The cache credential's
entry rejects authority if and only if its exact token hash is listed; timestamps do not
affect revocation, so clock rollback and switching away from and back to a credential
cannot revive it. A security- and schema-validated candidate read lets a terminal decision
hash a durable future-dated cache without ever publishing that token. Credential
replacement synchronously enqueues all known startup, current, pending, and in-flight old
hashes before generation advance or cancellation. Every ledger write merges all same- and
different-fingerprint entries under the inter-process lock; completions, failures, and
bounded-shutdown retries are generation-independent. Credential entries and hashes are
never cleared or deleted. After issuer validation and relay acceptance, the controller
reloads the ledger before commit: a listed exact token is not cached or published, while a
distinct token is eligible without a clock comparison or ledger clearing.

A cache Save may return parent-directory-fsync uncertainty after its rename is already
visible. That status remains `persistence_degraded` in the running process, but it is not an
authorization failure: a later restart may use the observed record when it is structurally
valid, unexpired, fingerprint-bound, and its exact token hash is not revoked. No cross-file
commit receipt is required. `redline serve` permits one service/controller owner, while
store locks preserve monotonic hash-set merges across supported processes. Entitlements have a maximum lifetime of 14 days. The session id is
generated on first hosted or self-hosted use and persisted only in managed state. YAML
containing `session_id`, `entitlement_token`, or `license_key` is rejected, and the service
refuses to start with an error naming each key and how to recover: remove them, run
`redline relay activate <key>` (or use Pair a Device), and re-pair phones, since the new
session id differs from the old one.

Run `redline relay signin` as a client of the running service. The service
stores the hosted credential under **its own OS account**. The phone never
receives the credential. There is no plaintext fallback.

- **Windows** uses Credential Manager. Use a private folder in your profile for
  the database and relay files. Run the service in a session with access to the
  credential vault. A public-key SSH session may not have this access.
- **Linux** uses Secret Service on the user's D-Bus session. An unlocked login
  collection is required, including on a headless machine. For example, start
  GNOME Keyring through PAM and run Redline as a user service in that session.
  If the vault is unavailable, direct pairing and self-hosted relay still work.
- **macOS** uses Keychain service `ai.redline.mac.relay-license`, account
  `hosted`.

Check `redline relay status` for a connected relay, then use
`redline pair --qr --relay-only` to pair without a direct route.

A closed relay verifies an entitlement only on the desktop `host` connection. Phone
`client` connections present none: pairing URLs contain only `relay`, `key`, and `session`,
and clients are admitted only while the entitled host owns the session and while its
signed `max_clients` cap permits. Updated phones tolerate and discard the legacy fragment
instead of retaining it. The relay assigns each connected phone an opaque eight-byte
channel on the single desktop socket. The desktop keeps a separate serialized Noise state
and idle timeout per channel, so concurrent phones cannot share nonces or block one
another; closing or invalidating one channel leaves the others connected.

**Running your own relay.** Follow [Self-host the Redline relay](self-hosted-relay.md),
then run `redline relay setup --url https://your-relay.example` against the running
service (or use the YAML bootstrap before managed state exists). The committed self-host profile uses
`ALLOW_UNENTITLED=true`, while still requiring an attached desktop host and enforcing
`MAX_CLIENTS_DEFAULT` (five unless validly configured otherwise).

The desktop's relay identity (a Noise static keypair) is created on first use beside the
database. Every paired phone pins it; rotating it unpairs them all.

## 3. Pair the phone

The pairing code is composed by the Redline service from whatever is configured, so the
menu-bar app and the CLI always produce the same code.

**From the menu bar:** open **Pair a Device...** and scan. The window says which routes the
code offers, and turns into a confirmation when the phone has paired.

**From a terminal:**

```sh
redline --config redline.yaml pair --qr
```

The CLI asks the authenticated running service to compose the complete pairing URL from
resolved managed state; it never reconstructs relay fields from YAML. `--host` and
`--port` are sent as authenticated overrides and validated against the service's trusted
hosts. Otherwise the service uses the first trusted host. A relay route is included only
for `active`, `renew_pending`, or `self_hosted` entitlement state while the host socket is
actually connected. If it is connecting or unavailable, the response carries a structured
reason and a direct route remains usable; `--relay-only` fails clearly instead of emitting
a code that cannot work.

Relay lifecycle commands all use the same authenticated local API:

```sh
redline relay status
redline relay signin --label "work computer"
redline relay activate <license-key> --label "work computer"
redline relay devices
redline relay device deactivate <opaque-id>
redline relay setup --url https://your-relay.example
redline relay off
redline relay deactivate
```

`relay deactivate` first makes the local relay non-dialable, durably records a non-secret
retry intent, requires exactly one issuer activation marked as the current computer, and then
deletes that activation. If the issuer already reports no current activation for this
credential (it was already deleted remotely, e.g. by a prior interrupted attempt), the
deactivation is treated as idempotently complete rather than an error, so it can never
strand the intent. If issuer deletion fails, relay access stays off while the intent
and stored credential remain available for a retry (including after service restart);
a pending intent unconditionally gates the entitlement controller from any renewal call for
the rest of that process's lifetime, even if the retry attempt embedded in service startup
itself fails transiently. After remote deletion succeeds, Redline clears the stored
credential and the intent and commits `off`. Reconfiguration is refused while an intent is
pending. Deleting the current id with `relay device deactivate` uses this same transaction;
deleting another id does not turn off this computer. Activation ids contain only ASCII letters,
digits, `_`, and `-`.

A stored hosted credential is bound to the issuer it was activated against. Switching
`hosted` configuration to a different issuer (including moving to or from a custom
`issuer_url`, or enabling hosted mode after any non-hosted generation) requires a fresh
`license_key`; reusing a credential across issuers without an explicit key is refused
with `license_key_required` rather than silently sent to the new issuer. A label-only or
other presentation-only hosted change with no issuer change may still reuse the existing
credential without a new key.

`relay off` only disables local relay use and does not delete a seat. Hosted activation
waits for the correlated first issuer attempt. If that bounded wait expires, the API
returns `503` with code `pending`; `redline relay status` shows the eventual result. Public
status values are the closed union `off`, `self_hosted`, `needs_license`, `active`
(with `renews_at`), `renew_pending` (with `expires_at`), `unavailable` (with `since`),
`lapsed`, `no_seat` (with `activations`), and `invalid_key`. Connection is independently
reported as `disconnected`, `connecting`, or `connected`. CLI and API responses never
include the license key, entitlement token, issuer URL, or relay session id, and activation
errors redact the exact key supplied on the command line.

Pairing itself goes over whichever route the phone can reach. A phone with no Tailscale
pairs through the relay; nothing about pairing requires the tailnet.

The code is a one-time credential that expires after ten minutes and, until then, grants a
scanner the same API authority as the Redline CLI. Keep it private.

### The web dashboard instead of the app

The same code works in a phone browser over the tailnet: the scanner opens a public
Redline pairing page with the credential in the URL fragment, which is not sent in HTTP
requests or consumed by link previews. Tap **Pair this browser** to redeem it once, create
a Secure, HttpOnly, SameSite=Strict session cookie, and continue to `/m`. The web dashboard
is direct-only; the relay carries the native app.

The session cookie lasts 30 days and is renewed on every authenticated request. A browser
left unused past that window, or one whose cookie was cleared, shows a "Session expired"
prompt on `/m` and needs a fresh scan.

## Android data and job controls

Android filters quota readings, history, alerts, account details and firesale
choices at the service. Job lists and run logs remain available from the
paired desktop, including jobs without a supported mobile quota source. A
timed firesale requests extra work and leaves capacity checks to the desktop.
It does not grant a new quota or guarantee that a job will start.

## The ring layout (Android)

The Android app's Usage tab shows each account as a tile with rings. Turn it off in **⋮ ›
Settings › Display › Ring layout for Capacity** to get the classic cards and carousels back; the
choice is kept on the phone, and both layouts read the same data.

- **Outer ring: weekly** (monthly for Cursor, labelled **Mo**). Its percent left is the big
  number in the middle. **Inner ring: the 5-hour window**, with its percent under the big number.
  An account with no 5-hour window (most Codex plans) has one ring and says "no 5h"; a Team seat
  whose weekly limit is not reported shows a dotted outer ring and "Wk —".
- **The white notch** on every ring and bar is where an even spend would be by now. A **red
  hatch** between the fill and the notch means the account is spending faster than that (5 or
  more points behind); a **teal hatch** means at least 15 points to spare before the reset. The
  tile footer shows the gap as +N, −N, "on" or "?" (pace unknown). This is arithmetic on the
  reported percent and the time left; no run-out time is projected.
- **API credits** show the promotional balance in dollars in the middle, with the ring as the
  share of the grant left, paced over the grant's life (from the grant's start to its expiry).
- **↺ N** next to the provider mark is the account's banked quota resets. It turns amber with the
  hours left when one expires within a day.
- **Needs attention** lists only accounts whose session is broken: signed out, a rejected key,
  a source error, or numbers out of date for a known reason. Waiting, paused, low and used-up
  accounts stay with the others; their badge and rings say so.
- Cursor's usage card becomes two tiles, **Grok models** (the monthly pools as nested rings) and
  **Grok Bot**. Tap either for its detail: each meter as a bar with its pace, then on-demand
  spend, credits and what Cursor did not report; ‹ › step between the two. The ring layout
  names Cursor "Grok", the name it is moving to; configuration and the classic layout still say
  `cursor`.

Tap a tile for the account: a large ring, every meter (5-hour, weekly and each model's weekly)
as bars on one 0–100% scale with the scheduler's reserve and floor marks, the scheduling line,
banked resets by kind with their expiry dates, and the account's actions. ‹ › step through
accounts of the same provider; Back returns to the grid.

Provider marks are the owners' own published files, unaltered: Claude (claude.com), OpenAI's
Blossom for Codex and OpenAI API credits (openai.com/brand), and Grok (xAI's brand kit).

## Cursor and Grok Bot usage

The Usage tab, in the Android app and on the `/m` web page, can show a Cursor card with Cursor's
monthly **Cursor Models** and **Other Models** pools, the weekly **Grok Bot** allowance,
**On-demand** spend and **Credits**, each with its reset date in the phone's own time zone. The
card has no controls. To queue jobs on Cursor, add a `provider: cursor` account (see
[Cursor](profiles-and-tasks.md#cursor)); that account gets its own card with a **Monthly
allowance** and is scheduled from the two monthly pools only. Without such an account the Cursor
card says it is not used for scheduling; with one, it says the monthly pools schedule Cursor jobs
and that Grok Bot, on-demand spend and credits never do. A queued `grok-bot` job on that Cursor
account is admitted from those monthly pools when automatic dispatch is on. The weekly Grok Bot
meter is not consulted. Dispatch Grok Bot jobs manually through the
[Grok Bot webhook harness](grok-bot.md) when you want to spend surplus weekly quota on purpose.

The Android app needs a build from this version to show the card. It asks the Mac for the card
alongside the provider accounts, and falls back to the accounts alone when paired with an older
Mac that does not know it.

Tracking is off by default. Turn it on in the Redline configuration:

```yaml
cursor_usage:
  # off (default), openusage, native, or auto
  source: openusage
  # optional; defaults to the first provider's openusage_url, then 127.0.0.1:6736
  # openusage_url: http://127.0.0.1:6736
  poll_interval: 5m   # at least 1m
```

- `openusage` reads OpenUsage's cached Cursor card (`GET /v1/limits/cursor`). It never asks
  OpenUsage to refresh and never reads the separate Grok card, which tracks the Grok Build CLI,
  not Grok Bot.
- `native` is Redline's built-in collector. It reads the access token of the Cursor app already
  signed in on this Mac (Cursor's state database, then its keychain item) without refreshing,
  rewriting or storing it, and calls Cursor's dashboard usage, Grok Bot, plan and credit-grant
  endpoints. When the token is about to expire it waits for Cursor to renew its own sign-in.
  Prepaid balance and spend history are not collected.
- `auto` uses OpenUsage while its data is current and falls back to the built-in collector.

Values are shown as Cursor reports them. A missing meter is listed as not reported instead of
being shown as zero, an unreported reset is shown as unknown, and on-demand spend without a limit is
shown as spend with no bar. When a refresh partly fails, the meters that were read stay visible
and the card is marked **Partial**; once the data passes its expiry on the phone's clock it is
marked **Out of date** and each value is labelled "Last known".

## Revoking access

Each paired browser or phone is a separate device session. List them and revoke one without
affecting the others (revocation applies on that device's next API request):

```bash
redline --config redline.yaml devices list
redline --config redline.yaml devices revoke DEVICE_ID
```

A phone paired before device sessions existed may still hold the master API token itself. It
does not appear in `devices list` and cannot be revoked by ID; until it upgrades to its own
device session, the only way to cut it off (for example, if it is lost) is to rotate the token
and restart Redline.

To sign out **every** paired device and invalidate saved CLI credentials, rotate the API token
instead:

```bash
redline --config redline.yaml token rotate --yes
```

The command replaces the protected `api-token` file atomically and never prints the new
secret. A running service keeps serving the previous token until it reloads, so **restart
Redline** after rotating, then pair each device again.

## Operational checks

- The dashboard URL must begin with `https://`; service workers and PWA installation do
  not work on a non-local HTTP origin.
- The app's header says how it is connected: `live` over the tailnet, `relayed` through the
  relay, `offline` over numbers that are no longer current.
- On Android, `adb logcat -s RedlineRelay` shows every relay dial and its outcome,
  including the relay's own reason for refusing a session.
- `redline candidates --provider <account>` previews the stored-snapshot decision and
  per-task reasons without collecting usage or writing scheduler history.
- `redline task dispatch <task-id>` resolves repository revisions server-side and still
  applies every budget, cooldown, concurrency, repository-change, and pressure-tier gate.
- A hard usage refresh is explicit. Candidate preview itself never contacts a provider.
