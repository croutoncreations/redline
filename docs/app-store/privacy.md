# Redline data disclosures

## Before answering the app privacy questionnaire

Review the exact archive and deployed services. Do not preselect “Data Not Collected”.
[The questionnaire](https://developer.apple.com/app-store/app-privacy-details/)
covers partners and readable data retained beyond servicing a request. In-memory retention
and pseudonymous identifiers still need review.

- **Local use.** The user controls the computer that stores usage, accounts, jobs, logs and
  push registrations. The mobile client reads them directly or through an encrypted tunnel.
  No advertising or usage analytics SDK ships in the iOS app. The public website has separate
  analytics. Open the policy externally without attaching identifiers.
- **Relay.** Encrypted job data is separate from visible session identifiers, address,
  timing, access expiry and connection limits. Check how long operational records persist
  and whether they can be tied to a subscription, device or user. Include retained identifiers
  under app functionality as appropriate.
- **Alerts.** The push relay sees the platform, provider, device token, delivery number and
  event category in cleartext. The handler does not persist them. Check infrastructure logs,
  upstream retention and error reporting before treating this as transient. Evaluate retained
  device tokens as Device ID. Private text comes from the paired computer.
- **Hosted demo.** The default release omits it. If enabled, verify the deployed broker
  version. Earlier versions retained readable addresses. The revised broker uses a keyed
  fingerprint of an IPv4 address or IPv6 network prefix for active sessions (up to 30 minutes)
  and ten-minute rate buckets. Those values persist across requests. Check address logging
  at the ingress separately. Assess the identifier category and linkage based on actual use,
  including abuse prevention. Do not claim precise location from rate limiting alone.
- **Tracking.** No cross-app advertising tracking is implemented. Recheck third-party handling
  and separately evaluate the other platform’s messaging and scanning dependencies.

Record the reviewed build, enabled services, retention, purpose and linkage decisions before
submission. Confirm provider protections, account/billing practices and the support inbox
before publishing the [public notice](https://croutoncreations.com/privacy/redline).
Its source lives in the website repository at `app/privacy/redline/page.tsx`.

## Privacy manifest

`mobile/ios/Sources/Redline/PrivacyInfo.xcprivacy` is bundled in both the app and the
notification extension. It declares:

| API category | Reason | Why |
| --- | --- | --- |
| UserDefaults | CA92.1 | App-only preferences (layout, notification flags). |
| File timestamp | C617.1 | Go runtime `fstat`/`fstatat` on files the app opens itself. |
| System boot time | 35F9.1 | Go runtime monotonic clock (`mach_absolute_time`) for elapsed time. |

Rerun this check whenever `mobile/core` dependencies change:

```bash
nm -u mobile/build/RedlineCore.xcframework/ios-arm64/RedlineCore.framework/RedlineCore \
  | grep -E '_(stat|fstat|lstat|fstatat|getattrlist|statfs|statvfs|mach_absolute_time|sysctl)'
```
