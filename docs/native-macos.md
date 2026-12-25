# Native macOS app

Redline's native shell is a menu-bar app built with AppKit. It keeps the local HTTP service as the
process boundary, so the web dashboard, CLI, and native UI all observe the same durable state.

## Service ownership

At launch the app decodes `http://127.0.0.1:7436/v1/dashboard`, which verifies both process
availability and API compatibility:

1. If a compatible Redline service is already healthy, the app adopts it and does not start a
   second process. This supports existing launchd installs and prevents duplicate OpenUsage polling.
2. Otherwise, the app starts the Go binary embedded at `Contents/Resources/bin/redline` using the
   persisted configuration selection or `~/Library/Application Support/Redline/redline.yaml`.
3. A bundled service is owned by the app and stopped when the app quits. An externally managed
   service is left running.

App-owned service output is retained under `~/Library/Logs/Redline/app-service.*.log`.

The app never exposes the service beyond its configured loopback address. It creates a random
local API credential beside the selected configuration with mode `0600`, sends it as a bearer
credential for native requests, and exchanges it for an HttpOnly same-site cookie when opening the
dashboard. On a fresh install it copies the bundled starter configuration into Application Support
with mode `0600`. The starter
enables read-only monitoring but leaves automatic dispatch disabled, so merely installing the app
cannot spend subscription capacity.

## First run and legacy migration

The first-run setup resolves configuration in this order: an explicitly persisted path, an
existing launchd configuration path, the standard Application Support path, then a new starter
configuration. This preserves a legacy service's exact storage locations and never overwrites an
existing file.

When a legacy LaunchAgent plist exists under `~/Library/LaunchAgents/` (either
`com.croutoncreations.redline.plist` or the pre-rename `com.jfox.redline.plist`), **App Setup…**
offers an explicit migration. Redline first refuses migration while a task is active, enables the main app as a macOS
login item, and only then stops the legacy service. The old plist is moved into
`~/Library/Application Support/Redline/Legacy LaunchAgents/`; the config, SQLite database, run
history, queue, and artifacts remain in their existing locations. If macOS requires login-item
approval, Redline opens System Settings and leaves the legacy service untouched until approval.

Choosing **Keep Existing Service** preserves the current adoption behavior. App Setup remains
available from the quick panel for migration later. While the legacy LaunchAgent remains,
Redline keeps an installation-safety warning visible in the quick panel and marks the menu-bar
status as needing attention. The warning identifies the configured executable and links back to
the recoverable migration flow so an obsolete service cannot fail repeatedly without surfacing in
the app.

## Current menu

- Gauge-style status icon with a red limit segment and a state indicator.
- A state-colored gauge with a usage-sensitive needle plus compact provider logos and weekly
  availability; the full `WAIT`, `RUN`, or `ATTN` description remains in accessibility text and
  the quick panel. A separate connectivity check reports when Redline itself is offline or failed
  to start, outside that state vocabulary.
- Current weekly and five-hour availability for Codex and Claude.
- Model-specific allowances such as Fable in a provider submenu.
- Active-run, scheduler, operational-health, and service-ownership summaries.
- A primary **Open Redline** app window backed by `WKWebView`, with connection status, refresh, and
  an optional Open in Browser action. Reopening the app brings this window back, while external
  links leave the local interface and open in the default browser.
- A native quick-status popover with provider capacity, scheduler and run state, the next queued
  tasks, the latest dispatch decision, and a link to the full dashboard.
- Per-provider pause/resume controls and direct native access to recent stdout/stderr and lifecycle
  hook logs.
- User-enabled macOS notifications when a run starts, completes, or fails, for banked-reset
  expiry reminders and redemption successes/failures, announced Codex and Antigravity resets, firesale
  starts/ends, and accounts that need a new Claude Code sign-in or session key.
  **Notifications…** switches each kind on or off. Reset, firesale
  and account alerts read recorded API deliveries using the local bearer token every 20 seconds;
  no external notifier is needed. Enable `notifications.enabled`, list those events,
  and leave `command` empty for record-only mode. Existing history is seeded silently on first
  use, with the highest delivery ID saved across restarts. Clicking one of these alerts opens the
  dashboard. Failed runs, redeem-now reminders, failed redemptions and account alerts play a
  sound; other alerts are silent.
  Use `redline notification test` or `redline notification test --event all` to send samples after
  the app has completed its first refresh. See [notifications](runs-and-notifications.md#notifications).
- Sparkle-backed automatic update checks in configured release builds, plus a manual
  **Check for Updates…** action.
- Show Dashboard, update and notification setup, refresh, and quit actions.
- App Setup for launch-at-login status and recoverable legacy-service migration.
- Automatic refresh every 20 seconds.

The native window intentionally reuses the live web dashboard for full task/profile CRUD. This
keeps one implementation of the management interface while giving it normal app-window behavior
instead of sending the user to a browser tab.

## Build

```bash
./scripts/build-macos-app.sh
open dist/Redline.app
```

The build creates one `Redline.app` containing the Swift menu process, Go service, Sparkle
framework, and safe starter configuration. It automatically uses the first installed Developer ID
Application identity so macOS can retain Redline's privacy decisions across rebuilds. When no
Developer ID identity is available, it falls back to an ad-hoc signature with a warning. Set
`REDLINE_SIGN_IDENTITY=-` to request an ad-hoc build explicitly, or provide an exact identity to
override automatic selection. `REDLINE_APP_OUTPUT_DIR` changes the output directory.

Native-architecture builds also remove unused architecture slices from every bundled Sparkle
component. An ARM64 build therefore contains no Intel helper code; universal release builds retain
both ARM64 and x86_64 throughout the bundle.

Local builds omit Sparkle feed settings, do not start the updater, and show a clear informational
message when update checks are requested.

Every build signs the menu process and nested Go service separately with Hardened Runtime enabled.
Developer ID builds use a secure timestamp; ad-hoc builds do not. Version metadata is configurable:

```bash
REDLINE_VERSION=0.2.0 REDLINE_BUILD_NUMBER=2 ./scripts/build-macos-app.sh
```

## Agent permissions

Redline launches the configured harness without removing its tools or capabilities. When that
agent, an MCP server, a browser, or a test process requests protected macOS access, macOS may name
Redline in the prompt because it is the responsible parent application. The exact access therefore
depends on the job and harness rather than a fixed Redline permission list.

Redline does not request broad access in advance. Use **… → Agent Permissions…** in the menu-bar
popover for this explanation, then inspect the active or recent run to identify the responsible job
before allowing an unexpected request.

## Sparkle updates

Redline pins Sparkle 2.9.2 through Swift Package Manager. Release builds enable it only when both an
HTTPS appcast URL and a valid base64-encoded 32-byte Ed25519 public key are supplied:

```bash
REDLINE_SPARKLE_FEED_URL="https://updates.example.com/redline/appcast.xml" \
REDLINE_SPARKLE_PUBLIC_KEY="BASE64_PUBLIC_KEY" \
./scripts/build-macos-app.sh
```

Generate the signing key once with Sparkle’s bundled tool. By default the private key remains in
the login Keychain and only the public key is copied into release configuration:

```bash
macos/.build/artifacts/sparkle/Sparkle/bin/generate_keys \
  --account redline-release
```

The release packager runs `scripts/generate-sparkle-appcast.sh` after the notarized DMG is complete.
It signs the update archive with the Keychain identity and writes `appcast.xml` alongside the
release:

```bash
REDLINE_SPARKLE_FEED_URL="https://updates.example.com/redline/appcast.xml" \
REDLINE_SPARKLE_DOWNLOAD_URL_PREFIX="https://updates.example.com/redline/releases/" \
REDLINE_SPARKLE_PUBLIC_KEY="BASE64_PUBLIC_KEY" \
REDLINE_SPARKLE_KEY_ACCOUNT="redline-release" \
./scripts/package-macos-release.sh
```

For isolated CI, `REDLINE_SPARKLE_PRIVATE_KEY_FILE` may point to a Sparkle-exported private-key
file containing the base64 encoding of the 32-byte Ed25519 private seed. Treat that file like a
password: keep it out of the repository and update host. Redline validates the exported format
before invoking Sparkle and retains compatibility with Sparkle’s legacy 128-character key format.
The generated appcast is rejected unless it contains an Ed25519 signature and the configured HTTPS
download prefix. Sparkle compares the incrementing `CFBundleVersion`, while
`CFBundleShortVersionString` remains the human-facing release version.

## Release DMG and notarization

The release packager creates an architecture-labelled drag-to-Applications DMG. A distributable
build fails closed unless both a Developer ID Application identity and a `notarytool` Keychain
profile are supplied. Create that profile interactively once:

```bash
xcrun notarytool store-credentials redline-notary \
  --apple-id "you@example.com" \
  --team-id YOUR_TEAM_ID \
  --password YOUR_APP_SPECIFIC_PASSWORD
```

Then build the release:

```bash
REDLINE_VERSION=0.2.0 \
REDLINE_BUILD_NUMBER=2 \
REDLINE_SIGN_IDENTITY="Developer ID Application: Example, Inc. (TEAMID)" \
REDLINE_NOTARY_PROFILE=redline-notary \
REDLINE_SPARKLE_FEED_URL="https://updates.example.com/redline/appcast.xml" \
REDLINE_SPARKLE_DOWNLOAD_URL_PREFIX="https://updates.example.com/redline/releases/" \
REDLINE_SPARKLE_PUBLIC_KEY="BASE64_PUBLIC_KEY" \
REDLINE_SPARKLE_KEY_ACCOUNT="redline-release" \
./scripts/package-macos-release.sh
```

The script signs with a secure timestamp, notarizes and staples the app, builds and signs the DMG,
notarizes and staples the DMG, validates it with Gatekeeper, and retains Apple’s result and issue
logs, a SHA-256 checksum, and a signed Sparkle appcast beside the release. For a local packaging
test only, set `REDLINE_SIGN_IDENTITY=-` and `REDLINE_ALLOW_UNNOTARIZED=1`; the resulting DMG is
clearly reported as non-distributable. Set `REDLINE_GENERATE_APPCAST=1` only when that local test
also supplies an isolated signing key.

`tests/macos/release-packaging.sh` exercises the complete local archive path with two configured
versions. It verifies both appcast entries, the generated binary delta, and the Ed25519 signatures
on the new archive and delta. This test uses a published Ed25519 test vector, not a production key.

## Clean-install release rehearsal

The packaging test proves the archive, signatures, appcast, and updater mechanics, but it cannot
faithfully reproduce a first launch on a user's Mac. Use three layers before a public release:

1. Let CI build and test the app plus the complete two-version packaging/update path.
2. Install the candidate DMG from a fresh macOS user account. This gives Redline an empty
   Application Support directory, no API credential, no login item, and no inherited preferences,
   while retaining the machine's real Codex, Claude, Pi, DevX, and Hermes installations.
3. Before public beta, restore a clean Apple Silicon macOS VM snapshot (Tart or UTM), download the
   published DMG and checksum as a user would, and verify Gatekeeper, first-run configuration,
   background-service ownership, pause-by-default onboarding, and an update from the prior release.

GitHub's macOS runner is useful for deterministic build and package checks; it is not a substitute
for the user-facing Gatekeeper dialogs, login persistence, or a real Sparkle update rehearsal.

The repository includes a Tart-based rehearsal for the third layer. Tart's first Sequoia base-image
download is large, but the retained base is reused and each disposable test VM is an inexpensive
APFS clone:

```bash
# Current Homebrew releases may require formula-level trust for the third-party tap.
brew trust --formula cirruslabs/cli/tart
brew trust --formula cirruslabs/cli/softnet
brew install cirruslabs/cli/tart

# Optional: inspect the exact rehearsal before changing VM state.
./scripts/rehearse-macos-release-vm.sh plan-upgrade v0.1.0 0.1.1

# Download/reuse the base, create a disposable graphical VM, install v0.1.0,
# and seed a profile/task that must survive the update.
./scripts/rehearse-macos-release-vm.sh prepare-upgrade v0.1.0

# In the VM, inspect first-run behavior and choose Redline > Check for Updates.
# After Sparkle replaces and relaunches the app:
./scripts/rehearse-macos-release-vm.sh verify-upgrade 0.1.1

# Remove only the disposable VM. The clean base remains for the next release.
./scripts/rehearse-macos-release-vm.sh destroy
```

`verify-upgrade` checks the new bundle version and distribution signatures, retained configuration
and SQLite state, the protected API credential, the seeded task/profile, API health, and single
service ownership. To exercise a candidate DMG as a clean installation before publishing it:

```bash
REDLINE_TART_REPLACE=1 \
  ./scripts/rehearse-macos-release-vm.sh prepare-candidate \
  /absolute/path/to/Redline-0.1.2-universal.dmg 0.1.2
```

Use `REDLINE_TART_REPLACE=1` only when intentionally discarding an existing disposable rehearsal
VM. The script never deletes the retained base VM. If host VPN or DNS settings produce an
unreachable resolver in the guest, the rehearsal falls back to Cloudflare and Google public DNS
inside the disposable clone only.

Release packages are Universal by default and contain both `arm64` and `x86_64` slices for the
Swift menu-bar executable and bundled Go service. Set `REDLINE_BUILD_ARCH=arm64` or
`REDLINE_BUILD_ARCH=x86_64` only when intentionally producing an architecture-specific local
package. `tests/macos/universal-build.sh` verifies both slices, code signing, and command startup
through macOS's native architecture selector (using Rosetta for the Intel slice on Apple Silicon).
CI also builds, tests, and starts the x86_64 service on GitHub's native `macos-15-intel` runner.

GitHub's `releases/latest` endpoint excludes prereleases. To rehearse a prerelease without changing
the stable feed, build a signed baseline DMG whose `SUFeedURL` points directly to the prerelease
appcast, then prepare it with:

```bash
REDLINE_TART_TEST_VM=redline-upgrade-test \
  ./scripts/rehearse-macos-release-vm.sh prepare-upgrade-from-dmg \
  /absolute/path/to/test-channel-baseline.dmg 0.1.0
```

This mode performs the same distribution checks and retained-state seeding as a published baseline.
