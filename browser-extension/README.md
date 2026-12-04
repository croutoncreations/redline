# Redline Session Helper

A WXT + TypeScript extension for Chrome and Firefox, with a small Go native
messaging host. It reads Redline's configured OpenAI and Claude API credit
accounts, checks saved sessions, opens the provider dashboard for sign-in, and
saves verified sessions in the **same secret store Redline already uses**.
No Redline HTTP API changes, API token, or listening socket are required.

## First-time setup

Install and open the Redline macOS app, then open **First-time setup** in the
extension. Choose **Open Redline settings**, turn on **Enable browser integration**,
and click **Connect**. The app includes the signed native helper and supplies its
actual service configuration; no build or terminal command is required for the helper.
The extension ID and browser are filled in by the link. Select Chromium in the
guide if needed. You can also reach **Browser Extension…** from Redline’s menu.

Integration is off by default. Opening a `redline://settings/browser-extension`
link only opens settings: it cannot enable integration or approve an extension.
Only explicitly approved IDs are allowlisted. Turning integration off removes
app-managed registrations; saved approvals can be reused when you enable it again.
Remove an individual approval to revoke that extension. The app refreshes its
launcher on startup if Redline has moved or updated. No accounts or sessions are
sent through the deep link.

If the helper is unavailable, the popup offers **Get Redline** and **Connect local
helper** without assuming the app is absent. The setup guide shows app installation
links side by side. On macOS, command instructions are collapsed under Advanced;
on Linux, they are expanded. An older macOS app without browser integration needs
an update or the manual registration below. The app and extension must run under
the same OS account. The extension itself currently loads unpacked or as a temporary
Firefox add-on, as described below; browser-store distribution is separate.

## Build

Requires Node 22.22.2+, 24.15+ or 26+ and the Go version in the repository's `go.mod`. From this folder:

```sh
npm ci
npm run typecheck
npm test
npm run build
npm run build:firefox
npm run build:host
```

- Chrome: enable Developer mode in `chrome://extensions`, select **Load unpacked**,
  and select `browser-extension/.output/chrome-mv3`. Copy the extension ID.
- Firefox: open `about:debugging#/runtime/this-firefox`, choose **Load Temporary
  Add-on**, and select `.output/firefox-mv3/manifest.json`. Temporary add-ons
  disappear when Firefox closes. A permanent installation needs Mozilla signing;
  `npm run zip:firefox` produces the submission ZIP. The fixed Firefox ID is
  `redline-session-helper@redline.local`.

## Advanced: register a source-built helper (macOS / Linux)

The browser and Redline must run as the **same OS user on the same machine**.
Pass the **actual service configuration path**, not `config.example.yaml`.
The configuration is selected during installation; the extension cannot choose
arbitrary local paths or execute commands.

```sh
npm run install:host -- --browser chrome --extension-id YOUR_32_CHARACTER_ID --config /absolute/path/redline.yaml
npm run install:host -- --browser firefox --config /absolute/path/redline.yaml
```

Use `--browser chromium` for Chromium. If the service uses
`REDLINE_SECRETS_DIR`, add `--secrets-dir /absolute/private/secrets` so the helper
and service use the same store. An installed release binary can be selected
with `--binary /absolute/path/redline-browser-host`. Keep that binary in place;
rebuild it after changing host code. Registration does not start or restart Redline.

The installer writes a private launcher beneath
`~/.local/share/redline/browser-hosts/<browser>/` and a browser-native host manifest
allowlisting only this extension ID. Repeat registration if Chrome's unpacked
extension ID changes. Remove those two files to unregister it. Windows native
host registration and Firefox containers/private browsing are not currently
supported by the installer/UI. Use a regular browser window; the capture uses
the cookie store of its login tab and never searches other profiles.

## Use

1. Open the extension. **Check sessions** reads accounts from the selected
   configuration (including disabled and newly managed accounts) and checks
   saved keys directly against the provider. Connection failures and rate
   limits are shown as unverified, rather than expired.
2. Choose **Sign in** or **Connect a dashboard**. The extension opens a new tab
   and arms capture for that tab for ten minutes. Sign in yourself, including
   any MFA. To use a different account, switch accounts in that tab.
3. For Claude, the `sessionKey` cookie is read after the Console loads or the
   cookie changes. For OpenAI, select the organization and visit **Credit grants**;
   the extension observes the `sess-…` Authorization header and
   `OpenAI-Organization` on that tab's credit-grants request. An OpenAI login
   cookie alone is not the session key Redline needs. If the dashboard was already
   open when capture began, refresh it. If provider access fails, retry capture.
4. Reopen the extension when the toolbar badge shows a count. Capture keeps watching
   the same tab for the remainder of its ten-minute window: signing out immediately
   clears old choices, and signing in to another account offers its organizations
   automatically. No page or popup reload is required. Review the verified
   organization. **Save session to …** replaces only that account's session.
   An unknown organization prompts **Add account & save session**, with an
   editable account ID and label. Nothing is added or overwritten until you click.
   Multiple Claude API organizations are listed individually.
5. After a save or account addition, all saved sessions are checked automatically.
   Previously checked statuses stay visible while those checks run.
   Session replacements take effect at the next credit poll. New accounts need
   a Redline restart. No API spending key is captured; monitoring works without
   one. Configure it separately with `redline account set-api-key ID` if needed.

Accounts must have an explicit `api_credits.organization_id` before their
session can be replaced. A legacy account using the session's default org cannot
be safely matched to a new login. Set that ID in its main config or managed
accounts file first, then reload/check sessions. Accounts using `session_key_file`
are read and checked but their external files are never overwritten.

## Quiet Keychain access

Opening the popup and **Check sessions** use noninteractive Keychain reads.
Accessible items are shown and checked normally. When macOS requires an unlock
or item approval, accounts stay listed with **Keychain locked** and an
**Unlock & check sessions** button. Clicking it checks accessible items silently
and requests authorization only for blocked session keys. Each key is loaded
once for that batch and checked immediately; there is no second interactive read.
Canceling or denying a request stops further prompts in the batch. No spending
API keys are read by this action.

macOS may require separate authorization for individual items, even when the
login Keychain itself is unlocked. The extension does not change their access
controls or retain a Keychain password. Future automatic reads remain silent;
permission that macOS does not remember may require another explicit unlock.
Saving a captured session can also require normal Keychain write authorization.

The native boundary uses [Apple’s noninteractive read policy](https://developer.apple.com/documentation/security/ksecuseauthenticationuifail)
and restores the legacy login-Keychain interaction setting after each quiet read.
The shared service/CLI default behavior is unchanged.

## Credential handling

- No content scripts, page injection, password handling, clipboard access,
  analytics, broad site permissions, or background login automation.
- Capture occurs only after a click, only for the login tab and cookie store,
  and stays active through account switches until cancellation, tab closure, or ten minutes.
  Chrome worker suspension preserves only capture metadata in `storage.session`.
- Credentials are never put in local/sync/session extension storage, UI,
  logs, error text, YAML, command-line arguments, or environment variables.
  The browser's native messaging pipe carries a captured key to the host;
  the host holds it in memory for at most ten minutes (and drops it on exit),
  returning only opaque candidate handles and organization metadata.
- Native validation uses Redline's existing fixed provider endpoints, response
  parsers, timeouts and redirect rejection. A key is verified again before saving.
  An account can be refreshed only when **vendor and organization both match**.
- Redline's store uses macOS Keychain when available, otherwise private owner-only
  files (0600 inside 0700 directories); a locked Keychain does not fall back to files.
  API keys remain untouched. Existing/orphaned secrets block reuse of an account ID.
- Host requests are bounded to 64 KiB and candidates expire after ten minutes.
  Only this extension's popup may request actions; no website messaging bridge
  or generic file/command operations are exposed. Closing the browser destroys
  in-memory pending captures. Dismiss clears pending keys immediately.
- A session provides full dashboard access. Treat the extension and native host
  as trusted local software. The provider dashboard endpoints are private and may
  change; live provider login must be checked manually after such changes.
- Account additions validate the merged config, use its atomic accounts writer,
  and serialize extension writers across browsers. Existing CLI/API writers do
  not share that lock: avoid simultaneously editing accounts there. A failed
  config write attempts to remove the newly saved session.

## Development and verification

```sh
npm run dev              # Chrome with reload support
npm run dev:firefox      # Firefox MV3
npm run zip              # distributable Chrome ZIP
npm run zip:firefox
npm test                 # parsing, capture, consent and popup regression tests
npm run typecheck
npm run verify           # typecheck, tests, both bundles, host build and host tests
npm run test:browser     # real popup/background regressions with synthetic sessions; root npm ci first
cd .. && go test ./browser-extension/native
```

Source layout: `entrypoints/background.ts` scopes capture and owns the native
port; `entrypoints/popup` renders metadata and consent forms; `lib/protocol.ts`
holds shared types and strict header parsing; `native/` owns validation, matching,
config writes and secret storage. `scripts/install-host.mjs` registers the host.
WXT's `wxt/browser` API wrapper keeps one implementation for Chrome and Firefox.

The automated suite uses synthetic credentials, mock provider endpoints and
private temporary stores. It does not sign in to your real accounts or replace
any real credentials. Both browser bundles are build-checked; the final live
login/MFA flow requires a manual smoke test with your chosen browser profile.

The toolbar icons reuse Redline’s existing gauge and ship at 16/32/48/128 px.
`npm run icons` regenerates them from the native SVG geometry using
`rsvg-convert` (librsvg). No runtime dependency is added.
