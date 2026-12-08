# App Privacy

## App Store Connect questionnaire

**Do you or your third-party partners collect data from this app?** → **No, we do not collect
data from this app.**

Why that holds (Apple's definition of "collect" is transmitting data off the device in a way
that lets you or a partner access it beyond servicing the request in real time):

- Usage, queue, run and log data go from the user's own Mac to the device. They pass
  directly over the user's network, or through the relay as Noise-encrypted frames the relay
  can't read. Crouton Creations never receives them.
- There are no analytics, crash-reporting, advertising or attribution SDKs. The only linked
  code is the app, the Redline Go core and the Go standard library.
- Push: the APNs device token is sent to the user's own Mac, which stores it. When an event
  happens, the Mac asks the relay to send an alert. The relay forwards the token, a delivery
  number and a coarse kind (`job`, `reset`, `firesale`, `test`) to Apple, and stores none of
  them (`relay/src/apns.js`).
- Hosted demo: the broker sees the requester's IP address only to rate-limit demo creation,
  in memory, and stores no identifiers. Its sessions contain only synthetic data.

**TODO (owner):** confirm that the production relay and the demo broker keep no request logs
containing IP addresses or push tokens beyond Cloudflare's standard handling. If they do,
answer "Yes" and declare *Identifiers → Device ID* (push token) and/or *Usage Data*, not
linked to identity and not used for tracking.

**Tracking:** No. `NSPrivacyTracking` is false and there are no tracking domains.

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

## Privacy policy draft

Publish at `https://croutoncreations.com/privacy/redline` and enter that URL in App Store
Connect and Google Play.

```markdown
# Redline Privacy Policy

Last updated: <date of publication>

Redline is made by Crouton Creations LLC. This policy covers the Redline apps for macOS,
iPhone, iPad and Android, and the optional hosted relay.

## The short version

Redline doesn't have accounts, analytics, ads or tracking. Your usage data, jobs and logs stay
on your Mac. The phone apps read them from your Mac directly, or through an end-to-end
encrypted relay that can't read them.

## What stays on your devices

- The Mac app reads your AI coding subscriptions' usage from your existing command-line
  logins and stores it, your jobs and their logs in a local database on your Mac.
- The phone apps store a pairing credential and connection details in the device's secure
  storage (the Keychain on iOS), plus display preferences. Unpairing deletes them.
- The camera is used only to scan the pairing code. Images are not stored or sent anywhere.

## What passes through our servers

- **Relay (optional).** If you pair through the Redline relay, your phone and Mac exchange
  messages encrypted end to end with the Noise protocol. The relay forwards them without being
  able to read them. It processes connection metadata (IP addresses, timing, a session
  identifier) only to route traffic and enforce connection limits.
- **Notifications (optional).** If you turn on notifications, your phone's push token is sent
  to your Mac. When something happens, your Mac asks the relay to deliver a generic alert
  through Apple Push Notification service or Firebase Cloud Messaging. The alert contains a
  delivery number and a category, never your usage or job details. The phone fetches the
  details from your Mac. The relay doesn't store push tokens.
- **Hosted demo (iOS).** The hosted demo creates a temporary synthetic Mac for up to 30
  minutes. We use your IP address in memory to limit how many demos can be created. The demo
  contains no personal data and is deleted when it ends.
- **Relay subscription.** If you buy a relay subscription on the Mac, payment is handled by
  our payment provider under its privacy policy. We receive the details needed to manage the
  subscription.

## Third parties

Apple (APNs), Google (Firebase Cloud Messaging) and Cloudflare (which hosts the relay) process
the data described above to provide their services. We don't sell or share personal data, and
we don't use it for advertising.

## Children

Redline is a developer tool and isn't directed at children.

## Contact

<support email>. Changes to this policy will be posted on this page.
```
