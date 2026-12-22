# Redline 0.1.14 (draft)

## What changed

- **Start scheduling with your first job.** Choose **Create job & enable scheduling** or
  **Queue only**. Mobile shows a warning when scheduling is off. Disable it from Settings
  without interrupting active runs.
- **Track unused allowance.** The new Efficiency view on the dashboard and Android shows
  usage, expired allowance and Redline’s share. The Mac menu and Android app also show
  how quickly you’re using each account’s capacity.
- **Plan around banked resets.** See each usable reset’s deadline. Android now groups resets
  by kind and explains why some can’t be used yet.
- **Schedule against more accounts.** Redline supports eligible OpenAI and Claude subscription
  API credits, Google Antigravity and an opt-in Claude Duet beta for Mac. Purchased credits
  don’t count toward scheduling capacity. Set a provider spending limit if you need a hard cap.
- **Pair through Crouton HQ.** Sign in from **Pair a Device** on Mac or use
  `redline relay signin` for the hosted encrypted relay.
- **Fewer false alarms.** An unused, signed-out account no longer raises a system-wide
  dispatch warning. Redline still flags problems that block queued work.

## Before upgrading

Your scheduling setting carries over. Separate Claude Code profiles now renew automatically
outside Windows. Renewal can use tokens and start a five-hour window on an idle seat.
Set `usage_monitor.keep_profile_logins_fresh: false` to opt out. Source builds require Go 1.26.11
or later. Android updates ship separately through Google Play.

See the [full changelog and downgrade notes](https://github.com/croutoncreations/redline/blob/main/CHANGELOG.md#0114---2026-12-21).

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
