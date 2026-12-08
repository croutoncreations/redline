# iOS 1.0 submission checklist

In order. Items in **bold** need the account owner.

## Done in the repository

- [x] Privacy manifest declares the Go runtime's required-reason APIs (file timestamp, system
      boot time) alongside UserDefaults, in both the app and the notification extension.
- [x] `ITSAppUsesNonExemptEncryption = YES` in `Info.plist`, so builds don't stall at
      "Missing Compliance" (see Encryption below).
- [x] Full-bleed 1024×1024 opaque app icon (iOS applies the mask), dark launch screen.
- [x] Device-neutral wording for iPad; no purchase or subscription wording in the app.
- [x] `release-ios.sh` works on stock macOS bash with automatic signing.
- [x] CI `ios` job: model tests, gomobile binding, native/integration tests against a synthetic
      desktop, UI tests, Release device compile.
- [x] Listing copy, review notes, privacy answers, privacy policy draft, screenshots.

## Account and infrastructure

1. **Apple Developer (team `VALSDN267N`): register App IDs** `com.croutoncreations.redline`
   (Push Notifications, Keychain Sharing) and `com.croutoncreations.redline.notifications`.
2. **Create an APNs auth key (.p8)** and set `APNS_AUTH_KEY_P8`, `APNS_KEY_ID`,
   `APNS_TEAM_ID`, `APNS_TOPIC=com.croutoncreations.redline` as secrets on the production relay
   Worker. This needs relay deploy authorization (see `relay/README.md`); the relay code that
   uses them is in this PR.
3. **Create the App Store Connect app record** (name, bundle ID, SKU `redline-ios`, primary
   language English (U.S.)).
4. **Publish the privacy policy** at `https://croutoncreations.com/privacy/redline` from
   [privacy.md](privacy.md#privacy-policy-draft), and choose a support URL.
5. **Confirm the hosted demo broker** at `redline-relay.croutonhq.com` is up and can handle
   review traffic, or decide to rely on the offline demo only.
6. **Encryption:** the app uses Noise (ChaCha20-Poly1305, Curve25519) beyond Apple's HTTPS, so
   it isn't exempt. It is a mass-market product whose encryption only protects the user's
   own data in transit, which in the US typically falls under EAR 740.17(b)(1) with no
   annual self-classification report for apps distributed through the App Store. **Confirm
   this classification.** Answer the App Store Connect export compliance questions to match.
   If Apple issues an `ITSEncryptionExportComplianceCode`, add it to `Info.plist`. Distributing
   in France needs the French encryption declaration, or exclude France.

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
15. Answer App Privacy from [privacy.md](privacy.md). Fill in the age rating questionnaire
    (all None → 4+).
16. Paste [review-notes.md](review-notes.md) into App Review Information. Sign-in isn't
    required.
17. Choose manual release. **Submit for review.**
