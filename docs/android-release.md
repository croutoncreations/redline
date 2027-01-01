# Android release

Redline's Android app is distributed through Google Play only. The source remains public
under Apache-2.0; there is no GitHub APK and no other binary channel to keep in sync.

## Desktop compatibility

Ship desktop support for `/v1/android/` before distributing this build. Version 0.1.14
lacks these routes. The public client prompts for an update instead of falling back to
unfiltered telemetry. For direct pairing use private HTTPS (see [mobile setup](mobile.md))
and run `redline pair --qr` on the computer. The menu bar is macOS only.
Compatible Windows, Linux and macOS services support direct pairing and both relay
modes. Hosted activation uses Windows Credential Manager, an unlocked Linux
Secret Service login collection, or macOS Keychain. See [relay setup](mobile.md#2-the-relay-optional)
for session requirements.

For the opt-in `DesktopCompatibilityTest`, use an unpaired, isolated debug install
and disposable test desktops. Forward phone loopback port 17446 with `adb reverse`.
Check the desktop dashboard's `host_os` against the expected `fixtureOS` argument
(`windows` or `linux`). Place a fresh one-use loopback pairing URL in the app's
private `files/fixture-url` without logging it. Run once with `fixtureMode=service`
using CI's empty codex-main service with scheduling off, then with `fixtureMode=demo`
using a fresh authenticated overview fixture. The standard demo command needs an
isolated test harness to supply an owner token to NewDemoServer for pairing.
The service test changes scheduling and uses a synthetic push token. Never point
either test at a personal instance. Remove the forward and test install afterward.

To test the relay, use the same disposable service with `fixtureRoute=relay`
and `fixtureMode=service`. Supply a fresh relay-only pairing URL instead of
the loopback URL. The test requires an empty direct address and checks that
requests resume after dropping the relay connection. Repeat with both
hosted and self-hosted relays. Only the relay should be reachable from the phone.

## Review on a clean install

The standard build includes **Explore demo** and **Connect to hosted demo**. For
Play Console → Sign in details, mark real pairing as restricted. Verify both
paths on the submitted bundle before using these instructions.

> Tap Explore demo. No login, computer, camera or payment needed. Try Usage, Efficiency,
> Queue → Simulate run and Runs. Under Usage → ⋮, open Accounts or Settings to
> test sample alerts and unpair. Tap Simulate reset, allow notifications and use
> Start firesale then Stop firesale. Leave demo clears changes. Connect to hosted
> demo pairs a sample desktop for 10 minutes. Leave and reconnect to repeat.
> If busy, use Explore demo. Real pairing and push require a connected computer.

Check both links on the welcome screen and in Settings. Deny camera permission and verify
that paste and the demo still work. Rotate during a demo, exit and enter again, then verify
real pairing, reconnection and unpairing. Use only synthetic data for screenshots.

**Hosted review.** The app uses the restricted synthetic API on the
[review broker](../deploy/ios-beta/README.md). Android uses its own broker at `https://redline-android-demo.croutonhq.com`.
It supports eight isolated sessions, two per client, lasting up to ten minutes each.
Leave demo and reconnect for a fresh session. HTTP 429 or 503 opens an independent in-memory demo with a notice.
Other failures leave the manual Explore demo path available. Never pass a real
pairing credential to a reviewer. Set `REDLINE_ANDROID_HOSTED_DEMO=false` only
to omit this option, and adjust the instructions for that build.

Use an unpaired test install for `ReviewDemoTest`. Grant notification permission
for `offlineReset` after checking `reviewWithoutNotifications` on a fresh install.
Run `reviewControls` to verify account changes, alert settings and simulated unpair.
Run `hosted` and `hostedControls` with instrumentation argument `reviewDemo=hosted`.
Run `busyHost` with `reviewDemo=busy` using a test broker at its session limit. Verify the first client still works and release it.
Demo alerts are local and never register for push. Check live delivery separately.

## One-time Play Console setup

Do these once, before the first upload.

1. **Create the app in Play Console** with application id `com.croutoncreations.redline`.
   This id can never change after publishing.
2. **Enroll in Play App Signing.** Upload the initial release through the Play Console UI
   (not this repository's workflow) so Google generates its own app-signing key. From then
   on, every automated upload uses a separate *upload key* (below); Google re-signs the
   bundle with its own key before distributing it. The two keys are never the same, and
   losing the upload key is recoverable (request a reset from Google); losing control of the
   app-signing key before enrolling is not.
3. **Generate the upload keystore** locally, once:

   ```sh
   keytool -genkeypair -v -keystore redline-upload.jks -alias redline-upload \
     -keyalg RSA -keysize 2048 -validity 10000
   ```

   Store the resulting `.jks` file and its passwords in a password manager, not in the
   repository. Base64-encode it for the CI secret:

   ```sh
   base64 -i redline-upload.jks | tr -d '\n' > redline-upload.b64
   ```

4. **Create a Google Play Android Developer API service account** (Play Console → Setup →
   API access → Create new service account), grant it Release Manager access to this app,
   and download its JSON key.
5. **Add repository secrets** (Settings → Secrets and variables → Actions → New repository
   secret, or an `android-release` environment's secrets if you want a manual-approval gate
   in front of every upload):
   - `REDLINE_GOOGLE_SERVICES_B64` — the base64 Android Firebase client configuration for `com.croutoncreations.redline`. The workflow decodes this into a temporary runner file and requires it for Play builds. Keep service account keys separate.
   - `REDLINE_ANDROID_KEYSTORE_B64` — the base64 file from step 3.
   - `REDLINE_ANDROID_KEYSTORE_PASSWORD`, `REDLINE_ANDROID_KEY_ALIAS`,
     `REDLINE_ANDROID_KEY_PASSWORD` — from the same keystore.
   - `PLAY_SERVICE_ACCOUNT_JSON` — the full JSON key from step 4, pasted as plain text.
6. **Verify the [privacy policy](https://croutonhq.com/redline/privacy)** and enter its URL
   in Play Console → App content → Privacy policy. Confirm the
   [support page](https://croutonhq.com/redline/support) and contact email work.
7. **Complete Data safety for the actual release build.** Include third-party SDK behavior.
   Review on-device Play Services barcode scanning, encrypted relay routing and network
   metadata, and the hosted broker if enabled. The offline demo uses in-memory sample data.
   The release workflow enables Firebase messaging. Review installation IDs, delivery tokens, routing metadata, notification previews and
   unregister behavior. Verify alerts are opt-in on a fresh installation. Do not infer
   that no data is collected from the encryption of the desktop connection.
   On a paired test device, verify the public announcement, saved reset expiry, and Firesale action before advertising push. Check that an unverified credit never sends a wake or appears in the notification history.
8. **Prepare listing assets**: 4–8 phone screenshots, a 1024×500 feature graphic, a 512×512
   icon, and short/long descriptions. `tests/dashboard/mobile-screenshots.spec.js` and the
   on-device Compose screenshot tests under `mobile/android/app/src/androidTest` can produce
   clean source images.
9. **Run a closed test first if required.** A personal Play Console account created after
   November 2023 must run a closed test with at least 12 testers for 14 continuous days
   before it can publish to production; an organization account with a D-U-N-S number skips
   this. The internal track this repository's workflow uploads to is unaffected either way —
   internal testing has no such wait — but plan the schedule for the first production
   promotion accordingly.

## Per-release steps

Every release after the one-time setup is a single tag push:

```sh
git tag mobile-v0.2.0
git push origin mobile-v0.2.0
```

This triggers `.github/workflows/android-release.yml`, which:

1. Builds the Go core for Android with the pinned `gomobile` toolchain (the same build every
   `ci.yml` PR already exercises, run fresh here rather than reused, since this is a separate
   workflow).
2. Derives `versionName` and `versionCode` with `scripts/android-release-version.sh`, tested by
   `tests/android/release-version.sh` in CI:
   - `versionName` is the tag's version (`0.2.0`), which must be a strict semantic version: no
     leading zeros, no empty prerelease identifiers, no build metadata. `mobile-v01.2.3` or
     `mobile-v1.2.3-..` fails the workflow instead of becoming a Play versionName.
   - `versionCode` is seconds since 2023-11-14 (Unix time 1,700,000,000). Play requires every
     upload to carry a strictly larger code than the last. This increases for any two releases,
     including a rerun after an upload, unless they start in the same second. It also stays
     above every code the earlier minutes-since-epoch scheme produced, and below Play's
     2,100,000,000 ceiling until about 2090. An out-of-range value fails before `bundleRelease`.
     (Minutes repeated for two releases in one minute; the GitHub run id is unbounded and has
     no relationship to Play's ceiling.)
   - Only the newest `mobile-v*` tag, by semver precedence, may release. Because the code comes
     from the clock rather than the tag, rerunning an older tag would give it a newer code than
     a release already on Play, and the older build would become the latest. The workflow
     refuses that. **To ship a missed or cancelled release, push a new tag. Do not rerun an
     old one.**
   - Releases run one at a time. GitHub keeps only one waiting run, so a tag pushed while one
     release runs and another waits cancels the waiting one. The rule above makes that safe.
     The newest tag still ships, and the cancelled one would be refused anyway.
3. Runs the same guards and unit tests `ci.yml`'s `android` job runs
   (`checkNoTestOnlyDeclarations`, `checkCoreFreshness`, `testDebugUnitTest`) before
   assembling anything, so a broken build never reaches signing.
4. Assembles and signs a release App Bundle (`bundleRelease`) using the upload keystore from
   the repository secrets.
5. Uploads the signed `.aab` to the Play **internal** track with `r0adkll/upload-google-play`,
   pinned to a reviewed commit SHA.

Promoting from internal to a wider track (closed testing, open testing, or production) is a
manual step in Play Console — this repository does not automate it, so a release always gets
a human look before it reaches real users beyond the internal testing list.

### Internal builds that show every account

The public app shows a limited set of accounts and readings. A build made with
`REDLINE_ANDROID_FULL_VIEW=true` shows every account the desktop tracks, with a **Show all
accounts** switch in Settings (on by default). Without the variable, the switch is absent and
the limited view always applies. Alerts are the same in both.

The release workflow sets it from the tag:

| Tag | View | Promote beyond the internal track? |
|---|---|---|
| `mobile-v1.0.1-internal.1` (any prerelease, including `-rc.1`) | Every account | **Never**, not even to closed testing |
| `mobile-v1.0.1` | Limited | Yes |

Both go to the internal track, and Play promotes the same bundle it was given, so release a
plain version before promoting. Internal testers then update to that limited build. To give
them the full view back, push the next version's prerelease, such as
`mobile-v1.0.2-internal.1`; `mobile-v1.0.1-internal.2` is refused as older than `1.0.1`.

For a local build:

```sh
REDLINE_ANDROID_FULL_VIEW=true ./gradlew assembleDebug
```

## What is deliberately not automated

- **R8/minification** is off (`isMinifyEnabled = false`). The gomobile-generated
  `redlinecore` classes need keep rules before R8 is safe to enable, and the ~19 MB AAR is
  already handled by the App Bundle's per-ABI delivery without it. Enabling R8 is future
  work, not a gap in this release process.
- **GitHub Releases / APK artifacts.** Android binaries are Play-only by design
  (`docs/handoff-relay-launch-prompt.md`); the workflow above produces no artifact outside
  the Play Console upload.
- **Production promotion.** Moving a build from internal to production is a Play Console
  action, not a CI step, so every wider release is a deliberate choice rather than a side
  effect of tagging.
