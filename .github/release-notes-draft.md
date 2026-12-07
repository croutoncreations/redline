# Draft release notes (Unreleased)

## What changed

There are no breaking changes or migration steps in the current Unreleased changes.

- **Announced Codex resets are visible on every account surface.** The desktop and mobile web
  dashboards, Android app and macOS menu bar show the promised deadline, announcer and source
  link, whether the reset is confirmed for that account, and whether its firesale is running.
  The note expires with the deadline and never replaces the account's real reset times.
- **Claude API credits accounts are easier to add.** Pipe a Console `sessionKey` to
  `redline account add-claude-credits <id> --session-key-stdin`; Redline finds and saves the one
  eligible Console organization, or lists the choices without saving anything. Personal and
  service-account API keys now work alongside legacy workspace keys when they are scoped to one
  workspace.
- Healthy allowance bars and **Run now** states are green on the web dashboards. Amber still
  means capacity is getting low, while red is reserved for failures and nearly exhausted limits.
- Explicit pairing hosts retain their ports in phone QR codes, and a generic Firebase 404 no
  longer deletes a healthy phone's push registration.
- Keyboard navigation now follows the expected tab pattern on the mobile dashboard, and the
  desktop job form exposes its **Run when** help and firesale warning correctly to assistive
  technology. The mobile account carousel also stays the same height at large text sizes.
- API credits cards call nonschedulable grants **Other credit**, show grant expiries in UTC, and
  use a neutral Android status dot for an ordinary scheduling hold.
- Test notifications now count every phone woken even when a previous wake is still in flight.
- Malformed negative token counts and oversized provider retry delays can no longer distort
  capacity observations or make usage polling resume too soon.
- Green Lane can use GitHub's merge queue to recheck an approved pull request against its exact
  landing commit, and transient GitHub failures are retried during reconciliation.

## Install or update

Download the signed, notarized Universal DMG and matching SHA-256 file below. Redline supports
Apple Silicon and Intel Macs running macOS 13 or later. Existing installations can also choose
**Check for Updates…** from the Redline menu.

See the [getting-started guide](https://github.com/croutoncreations/redline/blob/main/docs/getting-started.md)
for first-run setup.

## Verification

- [ ] Go, dashboard, Swift, and native Intel CI pass.
- [ ] DMG checksum, Developer ID signature, Apple notarization, and stapling pass.
- [ ] Clean-install Tart rehearsal passes.
- [ ] Sparkle update rehearsal retains configuration, database, credential, tasks, and profiles.

---

Redline is built by
[Crouton Creations](https://www.croutoncreations.com/?utm_source=redline&utm_medium=release&utm_campaign=redline).
[Get new open-source tools and practical builder notes](https://buttondown.com/croutoncreations?utm_source=redline&utm_medium=release&utm_campaign=redline).
