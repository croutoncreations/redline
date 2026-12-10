# Follow-ups

A follow-up is a job that a finished run proposes. An audit or walkthrough finds five things worth
doing; instead of burying them in a report, it proposes five follow-ups. You review them in the
dashboard, the phone app or the CLI and queue the ones you want with one tap. Nothing runs until you
queue it.

Each follow-up has two parts:

- **The finding**, written for you: what was found, a few lines of evidence, and why it matters.
- **The agent prompt**, written for the job that will do the work. You can read and edit it before
  queueing. Redline adds a short provenance footer (source job, run, report link) and your optional note.

## Suggested jobs

Choose **Suggest worthwhile jobs** in the new-job template picker, choose a repository, and select
a local execution profile for that repository without repository-writing or publishing lifecycle
hooks. Repository choices come from configured profiles; add a profile first for a new repository.
The template defaults to a one-off job, eligible when the account is well behind pace; it does not enable automatic dispatch. Its
editable prompt reads the selected repository's backlog documents and, when access exists, issues
and open pull requests. It proposes at most three repairs, documentation tasks or research jobs.
It does not scan personal notes or session history.

The result uses this same inbox: inspect the evidence, edit the agent prompt, then queue, snooze or
dismiss each item. Turn on **Require review** in Follow-ups settings if every queue action should
require the review screen. The discovery run only writes its proposals artifact; it does not execute
the suggested work. The profile prerequisite matters because lifecycle hooks still execute normally;
a prompt alone cannot stop a configured hook from writing or publishing.

No new source service or proposal format is needed. The proposing job and run supply provenance,
and each finding carries paths or URLs in its evidence and executable brief. Missing sources are
reported as evidence gaps, not treated as proof that no competing work exists. The template is
one-off by default. To schedule discovery, choose one of these cadences:

- **Once:** discover one batch when eligible capacity is available.
- **Regular interval:** discover another batch after the minimum interval, even if earlier
  suggestions remain in the inbox.
- **After previous suggestions are resolved:** wait until earlier suggestions from this discovery
  job have been handled, and the minimum interval has elapsed. You choose whether queueing counts
  as handled, or whether queued jobs must finish successfully. Dismissed and expired suggestions
  count as handled; proposed and snoozed suggestions still block the next batch. When waiting for
  successful completion, failed, disabled or missing queued jobs remain unresolved.

If queued work fails, retry that job to keep waiting for success. If you intentionally want discovery
to proceed without its success, edit the discovery schedule to count queueing as handled. This is
an explicit policy change; a failed job does not silently count as done.

Intervals are minimum spacing between completed discovery runs, not an exact wall-clock time.
Both recurring modes still require eligible capacity and automatic dispatch to be enabled. A
positive minimum interval also prevents an empty discovery result from immediately starting another
scan. A quota continuation belongs to the same discovery run sequence and can continue even if its
earlier attempt already produced suggestions.

If you make it recurring, retain the same discovery job and use stable finding IDs. Repeated keys
from that discovery job do not create new items after queueing, dismissal or expiry. Re-seeing an
open or snoozed suggestion preserves its review state, draft and expiry instead of making it unread
again. Restore the existing suggestion explicitly when you want to reconsider it. This does not
deduplicate across different discovery jobs; ordinary follow-up producers retain their existing
refresh behavior. Check existing jobs and inbox history when access is available.
**Any account with surplus** snapshots the compatible subscription profiles when queueing. The job
can run on any of those accounts as capacity becomes available; profiles added later are not silently
included. The run records the account actually used.

## For job authors: proposing follow-ups

Every run gets `REDLINE_FOLLOWUPS_FILE` in its environment: a path in the run's artifact folder. To
propose follow-ups, write JSON there before the run ends. Redline reads it once the run finishes.
Nothing else in the run's output can create a follow-up, so log text can't inject one.

```json
{
  "version": 1,
  "report_url": "https://example.com/reports/toneclone-onboarding-2026-12-08",
  "summary": "Signup works end to end; 2 friction points and 1 bug.",
  "followups": [
    {
      "id": "slow-confirmation-email",
      "title": "Confirmation email takes 3+ minutes to arrive",
      "finding": {
        "summary": "The confirmation email took over 2 minutes on 4 of 5 attempts.",
        "evidence": ["Attempts: 2m12s, 2m48s, 3m41s, 1m05s, 2m30s"],
        "impact": "New users wait on a blank 'check your email' screen; some give up."
      },
      "severity": "high",
      "kind": "investigate",
      "size": "medium",
      "prompt": "Find out why signup confirmation emails take 2-4 minutes. Check the send path ..."
    }
  ]
}
```

| Field | Rules |
|---|---|
| `version` | Must be `1`. |
| `report_url` | Optional. Must be `https`. Shown as "Report" on every item from this run. |
| `summary` | Optional one-line summary of the run, up to 600 characters. |
| `followups[].id` | Required. Stable key, lowercase letters, digits and hyphens, up to 64 characters. Use the same id for the same finding on every run; see below. |
| `title` | Required, up to 80 characters. |
| `finding.summary` | Required, up to 600 characters. Plain text. |
| `finding.evidence` | Optional, up to 8 lines of up to 300 characters. |
| `finding.impact` | Optional, up to 300 characters. |
| `severity` | `critical`, `high`, `medium` or `low`. |
| `kind`, `size` | Optional labels, for example `fix` / `investigate` / `docs`, `small` / `medium` / `large`. |
| `repository` or `profile` | Where the work happens. Must be a repository or profile Redline already has. If neither is given, the job runs in the proposing job's repository. |
| `prompt` | Required, up to 16 KiB. A complete brief for an agent with no other context. |

At most 10 items per run. The file may be up to 256 KiB. Invalid items are rejected one by one, with
their reasons recorded on the run as a `followups.proposed` event; the valid ones are kept.

### Writing good follow-ups

- **One finding, one follow-up.** Five independent findings are five items, so each can be queued,
  snoozed or dismissed on its own. Combine findings only when they are one change.
- **Write the finding for a person deciding in ten seconds.** Lead with the problem, not the method.
- **Write the prompt for an agent starting cold.** Say what to change, where, how to verify it and what
  "done" means. Don't rely on the report.
- **Keep ids stable.** If the same problem is still there on the next run, propose it again with the
  same `id`. While the earlier item is still open, Redline refreshes it ("seen again") instead of
  adding a duplicate.
- **Propose nothing when there is nothing to do.** No file, or an empty `followups` list, is fine.

## Reviewing and queueing

- **Badge.** The unread count shows in the dashboard topbar, the mobile Inbox tab, the Android app and
  the Mac menu bar. It counts open follow-ups you haven't acted on. Opening the inbox doesn't clear
  it; acting on an item or **Mark all as read** does.
- **Queue** creates one one-off task using your target setting. **Any account with surplus** keeps
  it eligible across compatible subscription profiles; an explicitly chosen profile, source account
  or specific-account default stays pinned. Accounts are listed with their weekly allowance left;
  ones that can't run now are shown with the reason. **Queue now** checks the approved routes until
  one admits the task, using the normal budget checks. If none can run, the task stays queued.
- **Review** shows the finding beside the prompt. Edit the prompt; it's saved as a draft, marked
  *Edited*, with **Reset to proposed** to go back.
- **Snooze** hides an item for 1, 3 or 7 days, and its expiry pauses while snoozed. **Dismiss** closes
  it. Both can be undone, and dismissed or expired items can be restored.
- **Queue all / Dismiss all** act on one run's open items.

## Settings

**Settings → Follow-ups** (or `PATCH /v1/settings/followups`):

| Setting | Default | |
|---|---|---|
| Default account | Any account with surplus | `any` snapshots compatible subscription profiles and selects an eligible account at dispatch. `source` uses the proposing run's profile. Or pick one account. |
| Expiry | 30 days | 7, 14, 30, 90 days or never. Untouched items expire after this; expired items can be restored. |
| Expiry by severity | Critical and high never expire | Overrides the default for a severity. |
| Expiry per job | None | `task_ttl_days: {"<task id>": 14}` overrides the default for one job's items (not the severity overrides). |
| Push | High and critical | `high`, `all` or `off`. |
| Require review | Off | Every Queue becomes Review: a follow-up can only be queued from its review screen (or `redline followups queue --reviewed` after `show`). Queue all, one-tap notification Queue and the MCP queue tool are refused. |

### Which profiles can share a queued follow-up?

Automatic alternatives share the proposing profile's repository, base branch, workspace and lifecycle
settings. A proposal naming another profile uses that profile as its compatibility anchor. Ordinary
local harnesses may differ when both use default arguments and commands. Custom arguments or commands
must match within a harness; cross-harness custom policies require explicit job-route configuration.
Remote contexts, incompatible hooks, unconfigured accounts and API-credit accounts are not added by
**Any account with surplus**. Choose an API-credit profile explicitly if that is where you want the job.
A proposal's repository must match its named profile.

Waiting, paused or signed-out subscription accounts may be retained as alternatives: queueing does
not spend quota, and dispatch still requires valid login, fresh telemetry, policy permission and a
free concurrency slot. If the requested repository differs from the proposing profile without a named
matching profile, select the execution profile explicitly. Source/specific-account defaults never
silently fall back to a different account. The initially preferred profile shown on the queued item is
not a promise about which account will eventually execute it; inspect the run for that attribution.

## Notifications

Each run that proposes follow-ups records one `followup.proposed` event, never one per item. It is
always recorded in `/v1/notifications`, because it feeds the inbox badges, and wakes paired phones
when the push setting covers the run's most severe item. Your notification hook receives it only if
you add `followup.proposed` to `notifications.events`, so existing hooks don't see a new event type.
When a run proposes exactly one high or critical item and review isn't required, the Android
notification offers **Queue**. Items seen again on a later run don't push again.

Event data: `count`, `critical`, `high`, `medium`, `low`, `titles` (up to three, one per line), `push`
(`"true"` or `"false"`), `task_name`, and `report_url` and `followup_id` when present.

## CLI and MCP

```sh
redline followups                     # open items, most severe first (* = unread)
redline followups show fu_…
redline followups queue fu_… [--profile P] [--note "…"] [--now] [--reviewed]
redline followups dismiss fu_… [--reason "…"]
redline followups snooze fu_… --for 3d
redline followups restore fu_…
redline followups read --all
```

The MCP server has `redline_followups_list` and `redline_followup_queue`, so an agent session can
answer "what did last night's audits find?" and queue what you agree to.

## API

See [api.md](api.md#follow-ups).
