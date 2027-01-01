# Redline 0.1.15 (draft)

## What changed

- **A new dashboard built around the job queue**, with editable templates, profile search and grouped
  usage rings.
- **Pick up jobs cut off by a usage limit.** Redline can queue them again after the limit resets,
  continuing the same Claude Code session, or hand them to a command you choose.
- **Choose when your five-hour windows start** with the optional window primer.
- **Manage accounts from the apps.** Add, rename, switch off and remove them without a restart.
- **Decide what happens to expiring banked resets.** Automatic redemption, which was not running,
  now does.
- **Use Redline from more places**: a native iPhone and iPad app, a Raycast extension, a Claude Code
  plugin, and relay support on Windows and Linux.

## Before upgrading

- **Update your computer before your phone.** The new iPhone and iPad app and the updated Android
  pairing need this version of Redline on the computer.
- **Your accounts move to `accounts.yaml`.** On first start, Redline backs up `redline.yaml` and
  `accounts.yaml` and moves accounts out of `providers:`. Config files that share a folder now need
  their own `accounts_file:`. See [Where accounts live](https://github.com/croutoncreations/redline/blob/main/docs/getting-started.md#where-accounts-live).
- **Automatic banked reset redemption now works, so upgrading can spend resets.** If an account
  has `banked_resets.on_expiry: redeem`, Redline will now use its expiring resets. It did not
  before because of a bug. Choose **Remind me** in dashboard Settings, or set `on_expiry: notify`,
  if you would rather decide each time.
- **Usage-limit stops are handled differently.** A Claude Code, Codex CLI or pi run that stops at
  the limit is recorded as a usage-limit stop, even if Claude exits 0, and its workspace is not
  removed by your cleanup policy. Automatic retries and the hand-off command are off until you
  set them on a profile.
- **The desktop dashboard has a new layout.** Switch to **Classic** to keep the previous one in this
  browser.
- **New Android notification channels start on**, even if you had turned **Jobs** or **Resets**
  off. Check **Settings → Notifications** in the app after upgrading.
- **An untouched five-hour window no longer counts as no five-hour limit.** The bundled `late`
  policy's `weekly_only_pace_thresholds` no longer apply to such Claude or Antigravity accounts, so
  jobs that started days before the weekly reset may now wait.
- **Check your scripts.** Many `redline` commands that used to ignore extra arguments now reject
  them, and `redline account discover --json` exits 1 when OpenUsage cannot be read.
  `redline reset redeem` exits 1 instead of 5 when another Claude grant has to be used first.
- **Source builds require Go 1.26.12 or later**, and self-hosting the relay needs Node.js 22.19 or
  later on the 22.x line, or 24 or later.
- **Before downgrading to 0.1.14**,
  [restore the configuration backups](https://github.com/croutoncreations/redline/blob/main/docs/getting-started.md#where-accounts-live) and remove
  settings that 0.1.14 does not know, such as `reset_signals.antigravity` and `primer.failed` in
  `notifications.events`. The database is also migrated.

Android updates ship separately through Google Play.

See the [full changelog](https://github.com/croutoncreations/redline/blob/main/CHANGELOG.md).

## Install or update

Once published, download the Universal DMG and its matching SHA-256 file from this release. Redline supports
Apple Silicon and Intel Macs running macOS 13 or later. Existing installations can also choose
**Check for Updates…** from the Redline menu.

See the [getting-started guide](https://github.com/croutoncreations/redline/blob/main/docs/getting-started.md)
for first-run setup.

## Release checklist (remove before publishing)

- [ ] Go, dashboard, Swift, and native Intel CI pass.
- [ ] DMG checksum, Developer ID signature, Apple notarization, and stapling pass.
- [ ] Clean install of the signed DMG passes in a fresh MacBroker VM.
- [ ] Sparkle update rehearsal retains configuration, database, credential, tasks, and profiles.

---

Redline is built by
[Crouton Creations](https://www.croutoncreations.com/?utm_source=redline&utm_medium=release&utm_campaign=redline).
[Get new open-source tools and practical builder notes](https://buttondown.com/croutoncreations?utm_source=redline&utm_medium=release&utm_campaign=redline).
