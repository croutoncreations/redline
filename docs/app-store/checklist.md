# iOS 1.0 submission checklist

In order. Items in **bold** need the account owner.

## Done in the repository

- [x] Privacy manifest declares the Go runtime's required-reason APIs (file timestamp, system
      boot time) alongside UserDefaults, in both the app and the notification extension.
- [ ] Complete the export compliance questionnaire for each build. Leave
      [ITSAppUsesNonExemptEncryption](https://developer.apple.com/documentation/bundleresources/information-property-list/itsappusesnonexemptencryption)
      unset pending a determination. Redline embeds encryption outside the OS.
      Setting YES without a matching Apple-issued compliance code failed upload validation.
      Do not declare an exemption without confirming it.
- [x] Full-bleed 1024×1024 opaque app icon (iOS applies the mask), dark launch screen.
- [x] Device-neutral wording for iPad; no purchase or subscription wording in the app.
- [x] `release-ios.sh` works on stock macOS bash with automatic signing.
- [x] CI `ios` job: model tests, gomobile binding, native/integration tests against a synthetic
      desktop, UI tests, Release device compile.
- [x] Listing copy, review notes, disclosure checklist and screenshot instructions.

## Account and infrastructure

1. **Apple Developer (team `VALSDN267N`): register App IDs** `com.croutoncreations.redline`
   (Push Notifications, Keychain Sharing) and `com.croutoncreations.redline.notifications`.
2. **Create an APNs auth key (.p8)** and set `APNS_AUTH_KEY_P8`, `APNS_KEY_ID`,
   `APNS_TEAM_ID`, `APNS_TOPIC=com.croutoncreations.redline` as secrets on the production relay
   Worker. This needs relay deploy authorization (see `relay/README.md`); the relay code that
   uses them is in this PR.
3. **Create the App Store Connect app record** (name, bundle ID, SKU `redline-ios`, primary
   language English (U.S.)).
4. The [privacy policy](https://croutonhq.com/redline/privacy) is live. Recheck it from onboarding and
   Settings. Check that the support URL accepts reports. Review [data flows](privacy.md).
5. **Prepare the [dedicated hosted review account](../../deploy/ios-beta/README.md).** Check seat availability and expiry through the entire review period. The public broker runs in account mode. Verify one real lease, busy fallback, release, a clean second pairing, and force-quit expiry. Check retained network data and service availability. Only then select `hosted_demo` and repeat on the signed archive on a fresh phone install. Keep Explore demo available. Match the [review notes](review-notes.md) to the actual build.
   Confirm compatibility with the desktop shipping at submission. Test Inbox against a follow-ups desktop and an older desktop, and verify alert selection with a real device token before advertising those features.
6. **Encryption review.** Document the use of Noise and its algorithms in the app and
   extension. Complete the [export questionnaire](https://developer.apple.com/help/app-store-connect/manage-app-information/overview-of-export-compliance/)
   for the intended territories, including any additional documentation for France.
   Record the determination and include a compliance code only if issued.
7. **Protect the `ios-beta` GitHub environment**: deployment branches limited to `main` and a
   required reviewer. It holds the distribution certificate and App Store Connect key, and
   `ios-beta.yml` can be dispatched from any branch. Signing secrets should only be released
   after review.

## Device verification (before submitting)

8. Done Dec 8: native and UI suites pass on an iPhone 14 (iOS 26.3.1) in the offline demo.
   Also done Dec 8 on that iPhone: camera QR pairing with a real Mac over Tailscale,
   Tailscale off → relay in ~7s (was ~40s before the fallback fix), and back to
   direct within seconds.
   **Still on a physical iPhone:** lock the phone and
   receive a push; confirm the notification extension enriches it, and measure its peak memory
   in Instruments (the limit is about 24 MB). Try Start/Stop firesale from a notification.
9. **Decide iPad for 1.0.** The iPad screenshots work but look phone-sized: the Usage grid
   stops at 2–3 columns and Runs/Queue leave wide margins. Either add width-aware columns
   before submitting, or ship iPhone-only. Then run the offline demo in portrait and
   landscape and check the layout. (The app targets
   iPhone and iPad. To ship iPhone-only, set `TARGETED_DEVICE_FAMILY: "1"` in
   `mobile/ios/project.yml`; then iPad screenshots aren't needed.)
10. VoiceOver and largest Dynamic Type pass on Usage, Queue, Runs and Settings.

## Build and upload

11. `REDLINE_IOS_BUILD_NUMBER=1 ./scripts/release-ios.sh preflight`, then `archive` and
    `export`. Or dispatch `.github/workflows/ios-beta.yml` once the `ios-beta` environment
    secrets exist (see `docs/ios.md`).
12. In Xcode Organizer, run **Validate App** on the archive.
13. **Upload** (`release-ios.sh upload` or the workflow's upload input). Then do TestFlight
    internal testing on a real device.

## Listing and submission

14. Paste [listing.md](listing.md) into the version page. Upload screenshots from
    [screenshots.md](screenshots.md) (6.9" iPhone required; 13" iPad if iPad is supported).
15. Verify [App Privacy](privacy.md), content rights and age rating against the release build.
16. Paste [review-notes.md](review-notes.md) into App Review Information. Sign-in isn't
    required.
17. Choose manual release. **Submit for review.**

## First release with the scoped iOS API

- Publish a compatible desktop and update the hosted broker before distributing the new phone build. Verify both direct and relay connections use `/v1/ios/` for data and controls. Pairing still uses the existing one-time exchange. The scope is a product filter, not a restricted bearer credential. Older clients still request legacy data.
- Run the account-backed hosted smoke test. Check the Codex queue and run history, the offline demo, an older desktop, and a mixed desktop with and without a fresh [Claude status line](../claude-statusline.md). Verify hidden jobs produce no iOS alerts and that Codex banked and announced alerts and actions still work.
- Replace screenshots and the walkthrough where they show unavailable features. Reconcile the listing and review notes with the signed build. Reassess content rights separately. This change does not establish authorization for desktop collection or remaining integrations.
