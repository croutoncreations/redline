# Android push notifications

Push is optional. Builds without Firebase client configuration run normally and
hide notification settings. For relay/FCM setup, see
[Push self-hosting](push-self-hosting.md). Never use a Firebase **service-account
key** as Android client configuration.

## Behaviour

After pairing, Redline offers a one-line permission rationale on Android 13+
before requesting notification permission. In the Usage overflow menu, open
**Settings → Notifications** to enable or disable alerts. If Android has already
denied permission permanently, allow it in Android's app notification settings.
Disabling unregisters the phone and stops local alerts; a failed removal retries
on app start. Unpairing attempts removal before forgetting the credential. If
the desktop is unreachable, revoke that device on the desktop as well.

With alerts enabled, Android registers after pairing and when the Firebase token
changes. On resume, it checks whether the desktop still has this device's
registration. If the desktop confirms it is missing, Android requests a fresh
Firebase token, registers it and fetches alerts since the saved cursor. Older
desktops without this check keep the seven-day refresh schedule. The first
registration records the newest delivery ID without showing history. The cursor
is held in plain private preferences; credentials stay in encrypted storage.

FCM carries only a high-priority data wake, not notification content. Redline
fetches deliveries from the desktop, direct first and then through the existing
encrypted relay fallback. Each new delivery produces an alert; duplicate wakes
do not replay seen IDs. Full pages are drained while the nine-second service
budget allows. A failed or timed-out fetch leaves unseen IDs for a later wake.
Time-boxed core calls allow three seconds for direct access and eight seconds
overall, leaving time for relay fallback. A late native result cannot post alerts
or advance the cursor.

Each kind of alert has its own Android channel, listed under **Settings →
Notifications**; tap one to silence or turn it off on this phone:

- **Banked resets** (high importance): `reset.expiring`, `reset.redeemed` and `reset.redeem_failed`
- **Reset announcements** (high): `reset.announced`
- **Accounts** (default): `account.*`, an account that needs signing in or a new session key
- **Errors** (default): `run.failed`, `scheduler.error` and `primer.failed`
- **Firesale** (high): `firesale.*`
- **Jobs** (default): `run.started`, `run.completed`, a run paused at a usage limit that will
  resume by itself, and anything else

To hear only about problems and resets, turn off **Jobs**. The desktop must still
list an event in `notifications.events` for any phone to receive it. Test deliveries
keep their event's channel and have a `Test` title prefix.

Every alert has **Open**. An active `reset.announced` of kind `PROMISED` or
`SCHEDULED` has **Start firesale**; retracted/completed announcements do not, except an
Antigravity reset that has not reached an account yet (`firesale_action: start`).
`firesale.started` has **Stop firesale**. Actions run off the main thread and
update the alert with success or failure. If an action times out, open Redline
to check its result: an already-running native request may still complete.

## On-demand firesale

Each account (a single-account card or a page in an account carousel) has a
**Firesale** action beside View queue when a start could help: the desktop
lists the account, nothing is running there yet, and nothing blocks it (weekly
usage not reported, allowance used up, paused). It opens a sheet for that
account with 15 minutes, 2 hours or Until weekly reset. While a firesale runs,
the account shows "Firesale on · until …" with **Stop**, and its overview row
shows the same marker. Desktops without `/v1/firesales` show no action.

## Build and test (no device needed)

With a Go toolchain, gomobile, Android SDK/NDK, and JDK 17 installed:

```sh
go test ./mobile/core/...
./scripts/build-mobile-core.sh android
mkdir -p mobile/android/app/libs
cp mobile/build/redlinecore.aar mobile/android/app/libs/
cd mobile/android
# Set ANDROID_HOME to your SDK path if it is not already configured.
env -u REDLINE_GOOGLE_SERVICES_JSON ./gradlew assembleDebug testDebugUnitTest
```

The last command builds with `BuildConfig.PUSH_ENABLED=false` provided there is
no `app/google-services.json`. To build with push:

```sh
REDLINE_GOOGLE_SERVICES_JSON="/absolute/path/to/google-services.json" \
  ./gradlew assembleDebug testDebugUnitTest
```

The Google Services plugin reads that external client file in place. Alternatively,
an existing `app/google-services.json` works and is gitignored. No client config
needs to be copied into the checkout. Keep client config, generated resources,
APKs and service-account secrets out of commits. Output (both modes, overwritten
by the last build): `mobile/android/app/build/outputs/apk/debug/app-debug.apk`.

Device checks are manual: pair and grant/deny permission, send a test wake,
verify channels/actions, duplicate wakes, direct/relay access, toggling and
unpairing. JVM tests cover notification policy, cursor first-run/advance rules,
registration cadence, and cancellation of late native results.
