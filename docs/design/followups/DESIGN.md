# Follow-ups: one-tap "do this" from finished runs

Status: draft for review (2026-12-07; revised with Jon's decisions on badge, account choice and expiry). Mockups: `mockups.html` in this folder.

## Problem

Audit, walkthrough and review jobs find things worth doing, but the results sit in a run log or a
report nobody opens. Turning a finding into work today means reading the report, writing a new job
by hand and choosing an account. Most findings die there.

## Idea

A run can **propose follow-ups**. Each one has two parts:

1. **Finding (for you):** what the run found and why it matters, with evidence (what it saw, where,
   how often, screenshots or report links). Written for a person deciding whether it's worth doing.
2. **Agent prompt (for the job):** the self-contained instructions the follow-up job will run with:
   the repro, where the code probably lives, the constraints, and what "done" means. You can review
   and edit it before queueing; nothing reaches an agent until you've had the chance to. Redline keeps them with the run and shows
them in an **Inbox** (the web dashboard, mobile web, Android, and the macOS menu bar). One tap
queues a follow-up as a normal one-off job. It then runs on surplus like everything else, on
whichever account has room.

It's built into Redline, not into one job. Any job can propose follow-ups, including a bug hunt
that found a second bug, a dependency audit that deferred a major upgrade, or an onboarding
walkthrough that hit friction. External inboxes such as Async Decisions plug in through the
existing notification hook as an optional adapter.

### Principles

- **Quiet by default.** A follow-up never runs without a person tapping Queue. A badge count, not
  a pop-up. Push notifications only for high-severity items, or when you opt in to all of them.
- **One tap, then out of the way.** Queue, Dismiss and Snooze are always one tap. Editing the
  prompt is optional and secondary.
- **Proposals are data, not instructions.** A run proposes; Redline validates the proposal (known
  repo or profile, length limits). The queued job's prompt shows where it came from. Proposals can't
  pick their own account, tier or priority above what the inbox allows.
- **Same scheduler.** A queued follow-up is a regular one-off task. No new execution path.

## Concepts

| Term | Meaning |
|---|---|
| Follow-up | One proposed job attached to a finished run. States: `proposed` → `queued` / `dismissed` / `snoozed` / `expired`. Queued follow-ups link to their task, then to its run. Separately, each one is *read* or *unread*. |
| Inbox | Every follow-up in `proposed` or `snoozed`-and-due, newest first, grouped by source run. |
| Badge count | Open follow-ups you haven't acted on or marked read. Opening the inbox doesn't clear it. Acting (Queue, Snooze, Dismiss) or **Mark all as read** does. Marked-read items stay in the inbox, just without the badge and highlight. Shown on the dashboard topbar, the mobile Inbox tab, the menu-bar icon and the Android launcher. |
| Severity | `critical`, `high`, `medium`, `low`. It drives ordering and whether a push goes out. |
| Target | Where the follow-up runs: an existing profile, or a repository that Redline resolves to the profiles pointing at it ("any account with surplus"). |

## How a run proposes follow-ups

The harness gets `REDLINE_FOLLOWUPS_FILE`, a path inside the run's artifact directory. When the
run finishes, Redline reads that file if it exists. The run's own output is never parsed for
proposals, so prompt-injected text in a log can't create one.

```json
{
  "version": 1,
  "report_url": "https://agentlibrary.croutonhq.com/…",
  "summary": "Signup works; 3 friction points on the first-run page.",
  "followups": [
    {
      "id": "signup-copy",
      "title": "Clarify the 'Create account' button state",
      "finding": {
        "summary": "After an invalid email the button greys out with no message; I retried twice before guessing why.",
        "evidence": ["Seen on 3 of 3 attempts, Chrome 131 at 1440x900", "screenshot 04 in the report"],
        "impact": "First-run users can stall at signup."
      },
      "severity": "medium",
      "kind": "fix",
      "repository": "/Users/jfox/projects/toneclone",
      "size": "small",
      "prompt": "Self-contained instructions: repro steps, likely files, constraints, done = ready-for-review PR with a test…"
    }
  ]
}
```

- At most 10 follow-ups per run. Title ≤ 80 characters; finding summary ≤ 600, up to 8 evidence lines
  (≤ 300 each, links allowed), impact ≤ 300; prompt ≤ 16 KiB.
- The prompt must stand alone: the follow-up job won't see the report, screenshots or the source run's
  context. Redline adds a provenance footer (source run, report link) automatically, so the prompt
  doesn't need one.

### One finding = one follow-up

Jobs propose **one follow-up per independent finding**, not one big follow-up for the whole report.
Five findings from an onboarding audit become five items, so you can queue two, snooze one and dismiss
two, and each queued job opens one focused PR that's easy to review.

Guidance shipped with the job templates (and enforced loosely by validation):

- **Split** when findings have different fixes, different code areas, or different priorities.
- **Combine** only when the fixes are one change: the same root cause seen in several places, or the
  same copy fix on three pages. Say so in the finding ("same cause in 3 places").
- **Skip** findings that aren't worth a job (cosmetic nits, things already tracked). Mention them in the
  report only.
- Order by value: most important first. At most 10; if a run finds more, it proposes the top 10 and
  lists the rest in the report.
- Each item still has to make sense alone. A follow-up may say "related to <other id>", but it must
  not depend on another one being done first. If it truly does, combine them.
- `repository` must match at least one existing profile's repository, or `profile` must name an
  existing profile. Anything else is rejected and noted on the run, not silently dropped.
- Duplicates: a proposal whose `id` and repository match a still-open follow-up from an earlier run
  of the same task becomes "seen again" (count +1, newest evidence) instead of a new row. Recurring
  audits then don't flood the inbox with the same finding every week.

A skill or short prompt section ("How to propose follow-ups") ships with the job templates, so
template jobs get it for free.

## Reviewing a follow-up

Every follow-up opens to a two-part view:

- **Finding** (top or left): title, severity, the run's summary, evidence lines and impact, with links
  to the report and the source run. Read-only.
- **Agent prompt** (bottom or right): the instructions the job will receive, in an editor. Shows
  "Edited" once changed, with a diff against the proposed text and "Reset to proposed". The provenance
  footer and your note are shown underneath as read-only, so you can see exactly what the agent will get.

Queue from the list without opening anything is still allowed: the proposed prompt is used as-is. A
setting, **Require review before queueing**, turns the list's Queue buttons into Review buttons, so every
prompt is seen before it runs. It's off by default and can be set per job.

## Acting on a follow-up

| Action | Effect |
|---|---|
| **Queue** | Creates a one-off task. Its prompt is the agent prompt as it stands (yours if you edited it), plus a provenance footer (source run, report link) and your optional note. Its profile follows the queue preference below. Tier `behind` by default. |
| **Queue now** (secondary) | Same, plus an immediate dispatch attempt (still budget-checked, as with "Run now" today). |
| **Review & queue** | Opens the follow-up with its agent prompt in an editor next to the finding. Edits are saved as a draft on the follow-up (with "Reset to proposed") until you queue it. Nothing is created until you queue. |
| **Snooze** | Hidden for 1 day / 1 week; it comes back unread. |
| **Dismiss** | Gone from the inbox; kept on the run for history. Optional one-line reason. |
| **Queue all / Dismiss all** | Per source run. Queue all uses each item's current prompt, edited or not. |
| **Mark all as read** | Clears the badge for everything open (or per source run). Nothing is queued or dismissed. Also per item: "Mark read" in the ⋯ menu. |

**Account choice:** every Queue button is a split button. The main part queues on the **default**;
the ▾ opens an account picker for that one follow-up:

- The picker lists the profiles for the follow-up's repository, one per account, with each account's
  current state ("94% weekly · surplus", "paused", "signed out"). Accounts that can't run it are shown
  but disabled, with the reason.
- **Default (setting, Settings → Follow-ups):** "Any account with surplus" (out of the box), "Same
  account as the source run", or a specific account. A job or a repository can override it.
- "Any account with surplus" targets every profile for that repository, and the scheduler picks
  whichever account has room. v1 can approximate it by creating the task on the profile whose account
  currently has the most surplus, falling back to the source run's profile.
- On mobile the ▾ opens a bottom sheet; the Android push action always uses the default.

## Expiry (TTL)

Follow-ups expire when nobody acts on them, so recurring audits don't pile up.

- **Global default:** 30 days (Settings → Follow-ups → "Expire untouched follow-ups after"). Choices:
  7, 14, 30, 90 days, or Never.
- **Per job override:** a job can set its own TTL in the job dialog (for example 7 days for a daily
  smoke check, Never for a quarterly security review). A run's proposal can ask for a *shorter* TTL,
  never a longer one.
- **Per severity (optional):** critical and high can be set to Never independently, so important items
  never silently vanish.
- The clock starts when the follow-up is proposed and restarts when a later run sees it again. Snoozing
  pauses it. Marking read does not.
- Expired follow-ups move to the Done tab with an "Expired" label and can be restored. A daily
  housekeeping pass does the expiring. Nothing is deleted until normal run retention removes the run;
  queued follow-ups are always kept.
- The item shows "expires in 3 days" once it's within 20% of its TTL.

## Notifications

- New event type `followup.proposed`, one per run (not per follow-up). Payload: run, task, counts by
  severity, the top 3 titles, `report_url`.
- Push (existing relay → Android/web push) when any follow-up is `high` or `critical`, or when the
  user enabled "All follow-ups". Default: high and critical only.
- **Android notification actions:** "Queue" (only when the push is about exactly one follow-up) and
  "Open inbox". Uses the existing `NotificationActionReceiver` path that firesale actions use.
- macOS: native notification on the same rule; clicking opens the dashboard Inbox.
- The `notifications.command` hook gets the full proposal list. That's where the Async Decisions
  adapter lives: it submits one multi-select approval, and answers come back through
  `POST /v1/followups/{id}/queue`. Not required, not installed by default.

## API

```
GET    /v1/followups?state=proposed|snoozed|queued|dismissed|expired&run=&task=     list (paged)
GET    /v1/followups/{id}                       finding + proposed and edited prompt
PATCH  /v1/followups/{id}                       {prompt}   save an edited prompt (draft)
POST   /v1/followups/{id}/reset-prompt          back to the proposed prompt
GET    /v1/followups/summary                    {open, unread, by_severity}  (badge = unread)
POST   /v1/followups/{id}/queue                 {note?, profile_id?, now?, prompt?} -> {task_id}
POST   /v1/followups/{id}/dismiss               {reason?}
POST   /v1/followups/{id}/snooze                {until}
POST   /v1/followups/read                       {ids[] | run | all}   mark read (clears the badge)
POST   /v1/followups/{id}/restore               expired or dismissed -> proposed
GET    /v1/settings/followups  / PATCH          default account, TTLs, push level
POST   /v1/runs/{run}/followups/queue-all       / dismiss-all
```

The MCP server exposes `list_followups` and `queue_followup`, so an agent session ("what did
last night's audits find?") can act on them too. The CLI gets `redline followups [list|queue|dismiss]`.

## Storage

`followups` table: id, run_id, task_id, proposal_key, title, finding_summary, finding_evidence (JSON),
finding_impact, severity, kind, repository, profile_id, size, proposed_prompt, edited_prompt (nullable),
edited_at, report_url, state, read_at, snoozed_until, expires_at, ttl_source, queued_task_id,
queued_profile_id, dismissed_reason, seen_again_count, created_at, updated_at. Tasks gain `followup_ttl`
(nullable). Settings gain `followups.default_target`, `followups.ttl`, `followups.ttl_by_severity` and
`followups.push`. Index on (state, created_at) and on (task_id, proposal_key)
for dedupe. Run deletion and retention keep follow-ups that were queued.

## Surfaces (see mockups)

1. **Web dashboard:** an Inbox bell with a count in the topbar; an Inbox panel above the queue when
   anything is open (collapsible, remembers state); a "Follow-ups" chip on activity rows; a run
   detail section listing that run's follow-ups.
2. **Mobile web / PWA:** a fourth bottom tab, **Inbox**, with a badge; cards with Queue / Snooze /
   Dismiss; swipe right to queue, left to dismiss.
3. **Android app:** the same Inbox tab in Compose; a launcher badge through the notification channel;
   push with actions.
4. **macOS menu bar:** a dot on the gauge icon when there are open high-severity follow-ups; an
   "Inbox (3)" row in the popover that opens the dashboard.

## Out of scope for v1

- Automatic queueing (rules like "auto-queue low-risk docs fixes"). Maybe later, behind a setting.
- Follow-ups that target repositories with no profile (a "create profile" flow).
- Cross-machine sync beyond what the relay already provides.

## Decisions (2026-12-07)

1. **Badge:** counts open follow-ups until you act on them, with a **Mark all as read** option (and Mark
   read per item). Opening the inbox doesn't clear it.
2. **Account:** a configurable default, with a per-follow-up picker on every Queue button.
3. **Expiry:** a configurable TTL (global default 30 days, per job and per severity overrides, restorable).
4. **Two parts per item:** a finding for the person and an agent prompt for the job; the prompt is
   reviewable and editable before queueing.
5. **Granularity:** one follow-up per independent finding (5 findings → 5 items), combined only when it's
   one change.

## Open questions

1. Should "Mark all as read" also silence the Android launcher badge and the macOS dot for those items
   until something new arrives? (Assumed yes.)
2. Per-repository default account, or per-job only? (Mockups show per-job plus global.)
