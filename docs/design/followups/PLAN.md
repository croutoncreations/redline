# Follow-ups: implementation plan

Design: `DESIGN.md` (decisions 1–5). Mockups: `mockups.html` and `screenshots/`.
Branch: `jf-followups` (from origin/main 8ac0f0f). Test-first, one vertical slice per commit.

## Slices (each: failing test → minimal code → commit)

### A. Service (Go)
1. **Store: propose + list.** Migration 47 `followups` table. `ProposeFollowups(runID, taskID, []Proposal, now)`
   stores proposals; `ListFollowups(filter)` returns open ones newest first. Two-part content
   (finding summary/evidence/impact + proposed prompt).
2. **Store: dedupe.** Same task + same proposal key + still open → `seen_again_count++`, newer finding,
   TTL clock restarted; no new row.
3. **Store: read state + summary.** `MarkFollowupsRead(ids | run | all)`; `FollowupSummary()` → open,
   unread, by severity. Acting (queue/snooze/dismiss) also marks read.
4. **Store: edit prompt.** `SaveFollowupPrompt`, `ResetFollowupPrompt`; edited prompt kept separately.
5. **Store: dismiss / snooze / restore / expire.** Snoozed items reappear unread when due; snooze
   pauses expiry. `ExpireFollowups(now)` moves untouched items past `expires_at` to `expired`.
6. **Queue.** `QueueFollowup(id, {profile_id?, note?, prompt?})` creates a one-off task in one
   transaction: prompt = current prompt + note + provenance footer; follow-up → `queued` with task id.
   Target resolution: explicit profile, else the default target (any account with surplus →
   profile for that repository whose account has the most weekly allowance left; same as source;
   specific account), falling back to the source run's profile.
7. **Proposal intake.** Harness gets `REDLINE_FOLLOWUPS_FILE` (in the run's artifact dir). Executor
   reads and validates it after the run (limits, known repository/profile, ids); invalid items are
   recorded as a run event, not silently dropped. Followups are never parsed from output.
8. **Notification.** `followup.proposed` event once per run with counts by severity, top titles and
   report URL; push-worthy when any item is high/critical (or the push setting says all).
9. **API.** `GET /v1/followups`, `GET /v1/followups/summary`, `GET/PATCH /v1/followups/{id}`,
   `POST …/{id}/queue|dismiss|snooze|restore|reset-prompt`, `POST /v1/followups/read`,
   `POST /v1/runs/{run}/followups/queue-all|dismiss-all`, `GET/PATCH /v1/settings/followups`.
   Also queue targets: `GET /v1/followups/{id}/targets` (profiles for the repo with account state).
10. **Settings.** Default target, TTL default (30d), TTL per severity, per-task override
    (`followup_ttl` on tasks), push level, require-review. Stored in a settings row (no config edit).
11. **Expiry sweep** in the scheduler loop (daily-ish, idempotent).
12. **CLI.** `redline followups list|show|queue|dismiss|read`.

### B. Web dashboard
13. Topbar inbox button + unread badge; popover with Mark all as read.
14. Inbox panel above the queue (only when open items exist), grouped by run, split Queue button with
    account picker, Review / Snooze / Dismiss, Queue all / Dismiss all, collapse state remembered.
15. Review dialog: finding (left) and editable prompt (right), edited/diff/reset, note, account, queue.
16. Activity chip "N follow-ups · M new" opens the run's follow-ups; job rows show "↳ follow-up".
17. Settings dialog section for follow-ups.

### C. Mobile web / PWA
18. Fourth tab "Inbox" with unread badge, cards (Queue ▾ / Snooze / Dismiss), Mark all read,
    Review screen with Finding / Agent prompt tabs, account bottom sheet.

### D. Android app
19. Go mobile core: followups client calls (list, summary, queue, dismiss, snooze, read, prompt).
20. Inbox tab (Compose) with badge, cards, review screen, account sheet.
21. Push: `followup.proposed` channel "Follow-ups", actions "Queue" (single high item) / "Open inbox";
    launcher badge from unread count.

### E. macOS menu bar
22. Inbox row with unread count + "Mark all follow-ups as read"; dot on the gauge when a
    high/critical item is unread; native notification follows the push rule.

### F. Docs
23. `docs/followups.md` (for job authors: file format, one finding per follow-up, two parts) and API docs.

## Verification
- `go test -race ./...`, `go vet ./...`; dashboard Playwright specs on boat (`boat-test`).
- Android unit tests locally; instrumented/screenshot checks on motog5g2022 via devicectl.
- macOS: `swift test` for RedlineKit; build the app.
- Adversarial reviews (Opus 5.5): plan/correctness, and UI/UX against the mockups.
