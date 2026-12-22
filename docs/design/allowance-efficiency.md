# Allowance efficiency

How much paid allowance each account used, how much expired unused at reset, and how much
Redline jobs put to work. Shown on the web dashboard **Efficiency** page and the Android
**Efficiency** tab, from `GET /v1/metrics/efficiency`.

## Decisions

- **Lost** is the allowance left at the last reading before a window ended. That includes
  windows ended by an early reset (redeemed banked reset or provider reset): the allowance was
  paid for and unused. `exclude_early=true` leaves early windows out entirely.
- **Ranges:** `last` (each account's most recent completed window; the default), `4`, `12`, `all`.
  `4` and `12` count the account's own windows: 4 or 12 weeks for a weekly account, 4 or 12 months
  for a monthly one (Cursor). A window belongs to a range when it ended inside it.
- **Window bounds:** a window ends at its scheduled reset, or when an early reset was first seen. It
  starts one period before its reset, or where the previous window ended if that is later. Windows
  are contiguous, so runs completing while polling was paused across a reset are still counted.
- **Unobserved windows are not counted.** If Redline wasn't polling across a whole window (two
  resets between consecutive readings), that window is left out, not counted as lost: its usage
  is unknown, and the account may have been used from elsewhere.
- **Recovered %** (web call-out) = Redline use ÷ (Redline use + lost) on the accounts whose
  Redline share was measured, so unmeasured accounts' losses don't dilute it.
- **Groups:** accounts whose window is about a week long are in `weekly`; longer ones (Cursor's
  month) are in `monthly`. Group totals never mix the two. Units: `wk` / `mo` of allowance.
  API credits accounts are left out: their "reset" is a grant expiry, not an allowance window.
- **Redline share** of a window is the run-scoped (`redline-run`) token usage of Redline runs on
  that account inside the window, priced with the provider accounting card and divided by the
  calibrated weekly capacity (midpoint of the low/high estimate), capped at what was used in the
  window. If calibration is unavailable, or the window had runs and none of them could be priced,
  the share is `null`, never zero. An account's total is `null` if any of its windows is; a group's
  total sums the accounts that were measured. A run completes in a window if `started_at <= completed_at <
  ended_at`. Failed runs are not counted, so their usage stays with "you". Every window is priced
  against today's calibration, so if a plan's size changed, older shares are approximate.
- **Used** = 1 - lost. **You** = used - Redline.

## Response

```json
{
  "range": "last", "exclude_early": false,
  "groups": [{
    "period": "weekly", "unit": "wk",
    "totals": {"windows": 3, "early_windows": 0, "used": 0.6, "lost": 1.2, "redline": 0.1},
    "accounts": [{
      "provider_account_id": "claude-main", "label": "Claude · main", "provider": "claude",
      "windows": 1, "early_windows": 0, "used": 0.6, "lost": 0.4, "redline": 0.05,
      "history": [{"started_at": "...", "ended_at": "...", "kind": "scheduled",
                   "used": 0.6, "lost": 0.4, "redline": 0.05, "redline_runs": 3}],
      "last_window": {"started_at": "...", "ended_at": "...", "kind": "scheduled",
                      "used": 0.6, "lost": 0.4, "redline": 0.05, "redline_runs": 3,
                      "curve": [{"at": "...", "used": 0.0, "redline": 0.0}]}
    }]
  }]
}
```

- `used` on accounts and totals is the mean fraction used per window; `lost` and `redline` are
  summed in units of one window's allowance (weeks or months). `redline` is `null` when no
  account in scope could be priced (no calibration), never 0 for "unknown".
- The calibration behind `redline` is cached for 15 minutes; used/lost are always fresh.
- Accounts are sorted by `used` (descending, compared as the whole percentage shown), then by `lost` (ascending), so the "most efficient" account never has the bigger loss among accounts shown at the same percentage.
- `history` is oldest first. `curve` is the cumulative used fraction and cumulative Redline
  fraction through the last window, at most 96 points.

## Storage and speed

Ended windows are summarised in `usage_rollovers` (one row per account per reset), with a per-account
cursor in `usage_rollover_cursors` (the highest snapshot id summarised and the last usable reading).
Both reports bring the summary up to date on each request by reading only the snapshots saved since
the cursor, then read the summary. The efficiency report also reads the readings of the last window it
shows, for its curve. The cost of a request depends on the number of resets, not on how long Redline
has been polling.

The summary is derived data and can always be rebuilt from `usage_snapshots`:

- An account with no summary yet is built on its first request (about a second for a year of
  5-minute readings, using the covering index `idx_usage_snapshots_weekly_readings`).
- A reading saved out of order (older than the newest summarised one), or a summarised reading later
  marked stale, makes the next refresh rebuild that account.
- After a change to how rollovers are detected, add a migration that empties `usage_rollovers` and
  `usage_rollover_cursors`; each account is rebuilt on its next request.
  Migration 46 did this when the one-minute jitter allowance and the `window_ended_at` key column were added.
- Rows are keyed by account, the first new-window reading's time and the ended window's reset. Detection ignores a
  second reading at the same instant whose reset is at least an hour later (two sources disagreeing about a rollover),
  since that window was never observed; a smaller difference is jitter, and that reading is paired with next.

On a 1.6 GB database (206k readings, 8 accounts, a year of history) a request takes about 0.1 s.
Before the summary it took 0.7 s warm and 5–9 s cold.
