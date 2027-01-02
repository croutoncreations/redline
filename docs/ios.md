# iOS app and hosted beta

The iPhone/iPad app lives in `mobile/ios`. SwiftUI renders native screens, and
the same `mobile/core` Go package as Android handles API calls, pairing, direct
transport, and the encrypted relay. Minimum deployment target: iOS 17.

Implemented in this pass:

- QR scanning and manual pairing URLs; one atomic, device-only Keychain record
  for the device credential and all pinned routes. No plaintext fallback.
- Direct, relay-only, and direct-with-relay-fallback connections; usage streaming
  on the visible Usage tab, foreground polling when the stream cannot run,
  refresh on resume, and cancellation/generation checks against late results.
- Ring tiles, account details, usage meters/reserves/floors, credit grants,
  banked-reset details, announced resets, and Grok model/Bot usage cards.
  Every reported meter is visible on Usage; tapping a card opens full details.
- The ring layout follows Android's (`CapacityRings.kt`); its pure rules live in
  `RedlineMobileKit/CapacityRingsModels.swift` with the Android tests ported to
  `CapacityRingsModelsTests.swift`. Grid: one column at accessibility text
  sizes or for one account, two up to six, three beyond; a lone last tile in
  two columns goes wide. Filter chips appear only for 7+ accounts across more
  than one provider. Tiles use provider initials or a credit symbol. Launch with
  `--demo --demo-fleet` for an 11-account demo fleet.
- Queue by account, dispatch confirmation and started/held/refused results,
  run history and stdout/stderr logs, provider pause/resume, settings and unpair.
- An explicit offline demo using synthetic fixtures and simulated actions.
- Short-lived hosted demos using isolated synthetic desktops behind the normal
  Noise relay, including expiry and explicit release on exit.
- Visible generic APNs alerts, optional private content fetch in a notification
  service extension, and local signing/TestFlight packaging scripts.
- Account firesale start/stop with duration selection and eligibility checks;
  task enable/disable and dispatch; run timelines and shared read markers.
- Account discovery/linking, rename, enable/disable and removal through the Mac,
  plus a persisted Classic layout with horizontal allowance meters.
- Authenticated background notification firesale actions with unlock required,
  fresh delivery checks, persistent duplicate prevention and a bounded deadline.
- An Efficiency tab between Usage and Queue, matching Android's: allowance used,
  lost at reset and used by Redline jobs per account, with range and early-reset controls.

App Store submission materials (listing, review notes, privacy answers,
screenshots, checklist) are in [docs/app-store](app-store/README.md). APNs
delivery and background action presentation still need physical device verification; the deployed broker has
live smoke coverage. There is no always-running background connection.

## Build and run

Requires macOS, full Xcode, the repository's Go toolchain, gomobile, and XcodeGen
(`brew install xcodegen`). Install gomobile using the version pinned in `go.mod`:

```bash
go install golang.org/x/mobile/cmd/gomobile
gomobile init
./scripts/build-ios-app.sh
open mobile/ios/Redline.xcodeproj
```

Choose the **Redline** scheme and an iPhone simulator in Xcode and Run. Tap
**Explore demo** to try the app with no server or credentials. All demo actions
remain in memory and the demo does not replace a persisted real pairing.

The generated Xcode project and shared scheme are checked in for easy opening;
`project.yml` is the source of truth. The build script regenerates the project
and the XCFramework every time, avoiding stale native bindings. Generated
frameworks and build output are ignored by Git.

Simulator builds use local ad-hoc signing (`CODE_SIGN_IDENTITY=-`), requiring
no paid developer account or provisioning profile. Disabling signing entirely
makes Keychain access fail even though the offline demo can still render.

The configured developer team is Crouton Creations LLC (`VALSDN267N`), matching
the desktop app. For a physical iPhone, sign into that account in Xcode. The unsigned
`./scripts/build-ios-app.sh device` command checks device compilation only.
Pair with the QR from a reachable Mac. A simulator cannot test a real camera;
paste the full pairing URL to test that path in the simulator instead.

## Operating from iOS

- **Usage → account → Firesale** offers 15 minutes, 2 hours, or until the
  reported weekly reset. A missing/past reset disables that duration. Accounts
  with an active sale, paused/stale data, exhausted allowance, or a desktop
  eligibility blocker cannot start another. Stop requires confirmation and
  does not cancel a job already running. Active sales also appear on usage tiles.
- **Queue → Manage tasks** or **Runs → Run actions → Manage tasks** lists enabled
  and disabled tasks. Enable/disable requires confirmation and refreshes the
  queue. Run now is offered only for enabled, queued tasks and still lets the
  scheduler return a held/refused result. Turning a task off affects future
  scheduling; a running job may finish.
- **Runs → run** shows timeline events beside stdout/stderr. Opening a run
  marks its activity read on the Mac; **Run actions → Mark all read** clears all
  markers. These markers are shared across the Mac's clients, rather than
  stored privately on each phone. Unknown event types remain visible. An empty
  timeline or a failed timeline request does not hide available logs.

- **Usage → Accounts** or **Settings → Manage accounts** lists accounts on the
  paired Mac. Link Claude/Codex cards already available in OpenUsage there,
  rename managed accounts, turn them on/off, or remove them. Current desktops
  apply changes immediately. Restart only when the Mac reports pending changes.
  Accounts the Mac could not migrate from its config remain read-only, and the
  Mac refuses removal while task profiles use an account. Provider sign-in and
  credentials remain on the Mac. Older desktops without the accounts API prompt
  an update. Hosted demos keep this API disabled. The offline demo simulates
  the workflow without writing files.
- **Usage → Grok** shows one nested ring per allowance group, with up to three
  layers in the Mac's reported order. The centre shows the outer layer's
  remaining allowance; the legend names the layers from outside in. Tap a card
  for a larger ring and full-width meters on the same 0–100% scale. Previous /
  Next switches between the monthly and weekly groups without leaving details.
- **Resume and reconnect** immediately re-fetches usage when the app becomes
  active after lock or background. Open Grok details observe the live model
  instead of retaining the snapshot from navigation. Cancelled reads and old
  stream callbacks cannot supersede the resumed session. Foreground polling also
  refreshes stale data when the stream reports live but has no fresh snapshot.
- **Allowance colors** match Android: healthy green `#72D9A4`, spare-capacity
  cyan `#62C9D0`, amber below 35% remaining and red below 15%. Primary and inner
  allowance rings use health colors; the hatched spare segment is cyan.
- **Pacing charts** use an outlined white tick for even pace. Solid fill stops
  at the pace mark when spare capacity exists; the spare segment is hatched cyan.
  Behind pace, a red hatched segment extends from actual remaining allowance to
  the expected mark. Bars also state the even-pace percentage numerically. Stale
  or unknown pacing has no live marker or hypothetical gap. Scheduler reserve
  and floor marks remain red and extend below the bar.
- **Efficiency** shows the paired Mac's `GET /v1/metrics/efficiency` report for
  the last window, the last 4 or 12 of each account's windows, or all time.
  The layout follows Android: fill-up charts for one or two weekly accounts,
  then a ranked list; history bars or a leaderboard for longer ranges; monthly
  quotas (Cursor) in their own section, outside the weekly totals. Blue is use
  by you, green Redline jobs, grey usage whose split is unmeasured, and red
  hatching allowance lost at reset. An unmeasured Redline share shows "—",
  never zero. **Early resets** off leaves early-reset windows out. Tapping an
  account opens its fill chart and every window; on the last window the
  timeline and "vs. all time" come from a second, all-time request. A 404
  shows an "update Redline on your Mac" message. The offline demo uses
  synthetic history; the hosted demo broker does not serve metrics, so the
  tab says efficiency is unavailable there.
- **Usage → Resets** lists announced resets (pending and past, with a link to the
  original post) and banked resets with their expiry and effect on scheduling. The
  banner above Usage can be dismissed; it returns for a new reset or a moved
  deadline. Reset alerts open the page on the reset they name. Post text is not
  copied to the phone, and only X posts and known trackers are linked. The expiry
  action is set on the Mac. The hosted demo does not include the page.
- **Settings → Appearance → Classic** switches Usage to provider cards with
  horizontal allowance meters. Swipe between a provider's accounts or use Next
  account; Details and View queue retain the ordinary controls. Accessibility
  text sizes stack cards to avoid clipping. The layout preference survives
  relaunch and pairing changes; Rings remains the default.

Firesale GET 404 means an older desktop and hides that feature. A start/stop
404 remains an action error; it must not make the feature disappear. Failed
mutations are not retried automatically, and failed/stale operational reads
disable their controls until refreshed. Late reads cannot repopulate another
pairing after unpairing. Active run timelines/logs refresh while open; there is
no background polling when the app is suspended.

The offline demo simulates the complete workflow. The hosted demo allows task
toggles and read markers only inside its isolated database; it deliberately
blocks firesale mutations and account/provider management. Use the offline demo
to review firesale UI and an ordinarily paired desktop for real scheduling.

| Android feature | iOS status |
| --- | --- |
| Pairing, usage rings/details, queue dispatch, run logs, pause/resume | Implemented |
| Scheduling | Disable in Settings and enable from Usage after confirmation. Requires a fresh snapshot. |
| Alert categories | Configurable in Settings with a compatible desktop. Times use the phone’s locale. |
| Follow-ups | Inbox supports review, editing, queuing, snoozing, dismissal, restore and undo. Appears in Explore demo and when the paired desktop confirms support. Hidden on older desktops and in the hosted demo. |
| Account firesale start/stop and duration selection | Implemented |
| Task enable/disable and dispatch | Implemented |
| Run event timeline and read markers | Implemented |
| Account discovery and editing | Implemented; staged on the paired Mac |
| Classic layout option | Implemented; Rings remains the default |
| Ring layout (summary strip, tiles, sections, Grok tiles, account detail) | Implemented; iOS navigation bar instead of the Android app bar |
| Resets page, dismissible banner and alert links | Implemented; opening from a real APNs alert needs device verification |
| Efficiency tab (ranges, early resets, account detail charts) | Implemented; hosted demo shows it as unavailable |
| Notification firesale actions | Implemented; real APNs/device verification remains |
| Camera, VPN/cellular, locked-device APNs, TestFlight | Device/account verification remains |

## Tests

Run portable model, decoding, fixture isolation, and pace/countdown tests:

```bash
cd mobile/ios
swift test
```

For the complete simulator suite, boot a dedicated iOS simulator and pass its
UUID from `xcrun simctl list devices available`:

```bash
./scripts/test-ios.sh <simulator-uuid>
```

This runs the Go core tests, builds the XCFramework, starts an isolated
loopback-only synthetic desktop on port **17446**, then runs native bridge,
session-isolation, desktop integration, and UI tests. It stops its fixture at
exit and prints the `.xcresult` evidence location. It refuses to reuse an
occupied fixture port. The fixture never reads your Redline configuration or
credentials and uses the existing synthetic executor, not provider harnesses.

Native bridge tests specifically exercise the Objective-C/Go boundary: pairing
must retain `Set-Cookie`, a 401 must retain its error classification, and a 409
dispatch refusal must not become success. The tiny Objective-C adapter exists
because Swift imports gomobile's `Do` and `DoFull` callback selectors with
colliding names. Non-null string-returning methods also retain explicit
`NSErrorPointer` arguments; they must be checked even when a string is returned.

Running Xcode tests without the fixture skips desktop integration cases. The
ordinary script starts the direct fixture; the hosted script additionally runs
HTTPS and the actual closed Cloudflare relay Worker:

```bash
cd ../..
./scripts/test-ios-hosted-demo.sh <simulator-uuid>
```

The hosted script accepts only a simulator whose name starts with **Redline**.
It uses ports 17446, 17447, and 18788, installs a throwaway public test CA into
that dedicated simulator only, and keeps its private key in memory. It never
changes host TLS trust. The tests pair two native clients over Noise, verify
separate state, release one, and confirm that it becomes unreachable while the
other remains usable. A UI test connects, displays relay data, and leaves.
Model/native/UI suites currently contain 66/25/14 tests,
including staged account
changes against a disposable accounts file, Classic layout persistence, actual
Keychain pairing changes, native notification category options, and replay guards. This does not validate
real camera hardware, cellular/VPN changes, or delivery while the phone is locked.

## Crouton HQ hosted demo

The live beta endpoint is
`https://redline-demo.croutonhq.com/v1/mobile/demo/session`. Deployment files
live in [deploy/ios-beta](../deploy/ios-beta/README.md). Live smoke checks cover
HTTPS bootstrap, Noise pairing, usage/queue/runs, session isolation, and release.
This is a bounded testing service; load/availability checks are still needed
before relying on it throughout App Review. A default development
build leaves `REDLINE_DEMO_SESSION_URL` empty and offers the offline demo only.
Release builds also require explicit opt-in. See the release instructions below. To override a simulator build:

```bash
cd mobile/ios
xcodebuild -project Redline.xcodeproj -scheme Redline \
  -destination 'generic/platform=iOS Simulator' -derivedDataPath .build-xcode \
  REDLINE_DEMO_SESSION_URL=https://redline-demo.croutonhq.com/v1/mobile/demo/session \
  CODE_SIGNING_ALLOWED=YES CODE_SIGN_IDENTITY=- build
```

When configured, onboarding shows **Connect to hosted demo**. The client sends
an empty POST and expects a no-store HTTP 201 JSON response:

```json
{
  "pairing_url": "https://relay/pair#token=ONE_TIME_TOKEN&relay=HTTPS_RELAY&key=PINNED_KEY&session=ISOLATED_SESSION",
  "expires_at": "2026-12-02T20:30:00Z",
  "release_token": "RANDOM_43_CHARACTER_BASE64URL_RELEASE_CREDENTIAL"
}
```

The broker command (`go run ./cmd/redline-demo-broker --help`) wraps
`api.NewDemoServer` and the safe demo executor. Each lease gets its own private
state directory, SQLite database, owner credential, pairing code and Noise identity.
Creation waits for the host socket. The broker endpoint stays on the demo domain.
The review configuration uses a dedicated account and one stable relay session
on `https://redline-relay.croutonhq.com`. Only the broker holds the account
credential and obtains a fresh entitlement before each lease. A stable session
keeps the account at one activation. The broker holds the slot through teardown.
Never use a personal pairing or run multiple brokers with that session.

Provision the review credential using [the deployment runbook](../deploy/ios-beta/README.md).
Account mode permits one ten-minute lease at a time. Leave demo releases it
early. Two minutes without a successful pairing or authenticated request also
triggers teardown. Foreground polling every twenty seconds keeps the lease
active while reading a screen. A long background interval or outage may require
leaving the demo and connecting again. The separate legacy
beta mode uses a dedicated signer and up to eight 30-minute leases.
Both modes limit a network to five creations per ten minutes and enforce
32 dispatch attempts and 256 mutations per lease, 16 simultaneous requests per
host. Discovery, provider authentication, real harnesses, reset redemption, extra
pairings, and push registration are denied. State and host sockets are removed
on expiry, release, startup failure, and broker shutdown. A crash/redeploy loses
its disposable sessions. IP limits are bounded in memory; ingress must supply
trusted client IPs. The container's permissive proxy setting is for its private
Worker binding only.

The phone rejects bootstrap redirects, non-HTTPS URLs, responses over 16 KiB,
malformed release tokens, excessive expiry, and non-relay-only pairing codes.
It keeps hosted credentials in memory, labels all data synthetic, releases a
lease on failed pairing or exit, and stops actions after expiry. Killing the
app relies on the broker TTL. Release uses DELETE on the same endpoint with
`Authorization: Bearer <release_token>`. Normal pairings still use Keychain.
Keep session bodies, pairing fragments, tokens, and issuer seeds out of logs.

The offline demo remains available for outages. App Review instructions should
explicitly describe both demo paths and the synthetic nature of the data.

## iOS notifications

Notifications are opt-in after ordinary pairing. The app registers its APNs
token through the existing authenticated desktop API (`apns_sandbox` in Debug,
`apns` in Release), refreshes registration on launch/token changes, and attempts
to remove it on disable/unpair. Hosted/offline demos do not register for push.
A desktop that is offline when unpairing may retain its registration until the
device is revoked there. Disable retries pending removal on reconnect. Settings reports
desktop configuration separately from actual delivery. Run `redline notification test --push`
on the computer to send a test to all registered devices.

The relay sends a visible generic alert containing only a delivery ID and coarse
kind. `RedlineNotificationService` reads the same device-only Keychain item in a
shared access group and fetches just that delivery from the paired Mac using the
normal direct/Noise route. A ten-second deadline, denied Keychain access, a locked
phone before its first unlock, an offline Mac, or a changed pairing keeps the
generic text. Late/superseded requests cannot replace another notification.
The extension is optional enrichment; iOS controls when it runs.

App and extension use only their parent app's Keychain group. The app needs the
Push Notifications capability and both targets need matching provisioning
profiles. Neither requires an always-on background socket or silent background
fetch entitlement. Fresh authenticated deliveries expose **Start firesale** or
**Stop firesale** only when their stored event supports it. Both require device
unlock and run without foregrounding the app; **Open Redline** remains available.
The generic fallback offers only Open. iOS handles each delivered alert rather
than draining Android's notification cursor in a background receiver.

On action, the app checks the saved pairing hash, re-fetches the exact delivery,
rejects entries older than 24 hours or over five minutes in the future, and
checks Keychain pairing/notification enablement again before mutation. APNs
metadata never supplies the target or URL. One eight-second budget covers fetch
and mutation. Reads can use the relay fallback; the command uses the route that
fetched the delivery and never switches routes on an uncertain response. A
native relay guard also blocks a queued command after dialing if its deadline,
pairing or notification setting changed. An already-sent command may finish.

An opaque claim is saved before sending, so duplicate callbacks/process restarts
cannot replay an uncertain command. Claims remain for 48 hours; at capacity the
app refuses another action until old claims expire. Generic outcome text appears
in a local alert and Settings. On failure, open Redline and inspect the current
state before retrying manually. Unpair removes delivered/pending alerts; late
results from the old pairing are discarded.
See [push self-hosting](push-self-hosting.md#native-ios-apns) for server setup.
No APNs key is included in the binary or repository.

## Signing and TestFlight

Bundle IDs: `com.croutoncreations.redline` and
`com.croutoncreations.redline.notifications`. The existing host certificate is
for Crouton Creations LLC, team `VALSDN267N`. A Mac Developer ID certificate is
not an iOS provisioning profile. Create/verify the app IDs/capabilities and a
new iOS App Store Connect app record under that team.

```bash
REDLINE_IOS_BUILD_NUMBER=1 ./scripts/release-ios.sh preflight
REDLINE_IOS_BUILD_NUMBER=1 ./scripts/release-ios.sh archive
REDLINE_IOS_BUILD_NUMBER=1 ./scripts/release-ios.sh export
# Explicitly submits the reviewed archive to Apple:
REDLINE_IOS_BUILD_NUMBER=1 ./scripts/release-ios.sh upload
```

Archive and export are local. Version 1.0.0 includes the offline demo by default.
To include the hosted option, select `hosted_demo` in CI or set
`REDLINE_IOS_DEMO_SESSION_URL=https://redline-demo.croutonhq.com/v1/mobile/demo/session`
during archive. Upload checks the privacy URL and any archived broker health endpoint. Archives
are not overwritten. Use an increasing build number and set
`REDLINE_IOS_VERSION` as needed. Automatic signing uses Xcode's signed-in account;
App Store Connect API auth can instead use `REDLINE_ASC_KEY_PATH`,
`REDLINE_ASC_KEY_ID`, and `REDLINE_ASC_ISSUER_ID`. For manual distribution provide
both `REDLINE_IOS_APP_PROFILE` and `REDLINE_IOS_EXTENSION_PROFILE`.

`.github/workflows/ios-beta.yml` is manually dispatched, exports a signed package
as an artifact, and uploads only when its upload input is selected. The
`ios-beta` GitHub environment needs these secrets:

- `IOS_CERTIFICATE_P12_B64`, `IOS_CERTIFICATE_PASSWORD`: existing Apple Distribution
  identity exported with its private key and protected by an import password.
- `IOS_APP_PROFILE_B64`, `IOS_EXTENSION_PROFILE_B64`: matching distribution profiles.
- `APP_STORE_CONNECT_KEY_B64`, `APP_STORE_CONNECT_KEY_ID`,
  `APP_STORE_CONNECT_ISSUER_ID`: App Store Connect API authentication.

The credential setup script refuses to run outside disposable Actions runners,
uses a temporary keychain, validates team/bundle IDs and profile expiry, and
removes temporary credentials after the job. This workflow is prepared but has
not run in GitHub. Do not copy the desktop's notarization credentials into it.

Development signing and direct device installation were verified on December 7,
2026, on an iPhone 14 running iOS 26.3.1. Xcode is signed into the Crouton
Creations team and generated development profiles for both the app and its
notification extension. The app was installed and launched successfully.
On December 8, 2026 the native suite (real Keychain, Go bridge; fixture-backed
desktop tests skip on hardware) and all UI tests except the hosted demo passed on
that iPhone 14. Settings > Developer > Enable UI Automation must be on, or the UI
test runner fails with "Authentication failure".
App Store distribution signing/export, an App Store Connect app record, APNs
key setup/delivery, and TestFlight upload remain unverified; no distribution
archive or TestFlight upload has been created by this workflow.

## Remaining iOS-specific risks

- Visible APNs and private enrichment compile and have provider/policy tests,
  but actual alert delivery, locked-device behavior, and extension memory under
  the Go runtime still need physical iPhone checks. Generic text must remain
  useful when private content cannot be fetched.
- Blocking Go calls run off the main actor, but Swift cancellation does not
  abort an already-running native operation. Generation/request checks discard
  late reads. Mutations show an uncertain-result warning rather than being
  automatically retried by the UI. After acquiring a direct connection, a write cannot replay over the relay.
  Missing valid usage snapshots trigger reconnect after 20 seconds.
- Test Tailscale DNS, VPN changes, sleep/wake, TLS trust, and local-network
  permission on physical hardware. Do not assume simulator loopback proves
  these routes work on a real phone.
- Shared Go output is reused, but some ring presentation rules are separately
  implemented in Swift and Kotlin. Their threshold tests must stay aligned.
  Missing windows, unknown limits, stale values, and zero allowance are distinct.
- Finish VoiceOver/device checks, large text and iPad/landscape QA, privacy
  disclosures and dependency review, signing, and App Store review preparation.
  The privacy manifest covers preferences, file timestamps and boot time. Audit the
  linked Go runtime and dependencies before upload. Noise uses cryptography: do
  not mark the app exempt from export compliance without the appropriate review.
