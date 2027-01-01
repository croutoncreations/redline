# Launch metrics

Redline exposes an auditable metrics report through the service API and CLI:

```bash
redline metrics launch --days 21
redline metrics launch --days 7 --provider claude-main
```

The equivalent authenticated service endpoint is `GET /v1/metrics/launch?days=21`.

The report deliberately separates exact operational counters from empirical allowance estimates.

## Exact counters

- **RUN, WAIT, and UNKNOWN** count automatic scheduler decisions. Manual evaluations and executions are excluded.
- **Wait rate** is `WAIT / (RUN + WAIT + UNKNOWN)`. Dispatch errors with no decision are reported separately and excluded from the denominator.
- **Admitted, completed, failed, and active jobs** follow automatic admissions by their persisted run ID. A terminal run only counts when it completed inside the requested report window.
- **Completion rate** is `completed / (completed + failed)`. A run paused at a usage limit and queued to
  continue (`usage_limit_waiting`) is admitted but counts as neither completed, failed nor active.

`RUN` can be higher than admitted jobs. A RUN decision may find no eligible queued task, which is reported separately as `no_eligible_task`.

## 5-hour window limits

These show how often a provider's 5-hour window, rather than its weekly one, held work back. Each provider account
is reported separately. Each Antigravity pool (Gemini, partner models) is its own account, so these are per pool.

- **`short_window_blocks`** counts automatic checks that waited because the 5-hour window was down to its protected
  reserve (reason `current 5-hour reserve protected`, or its session-only form), or was nearly empty once that
  reserve was released before a reset (`less than 2% of the 5-hour window left`). **`short_window_block_rate`** is
  that count over `RUN + WAIT + UNKNOWN`. Attempts stored before this metric existed count too, because the reason
  text is the same.
- **`short_windows`** (accounts with at least one fresh 5-hour reading in the range) summarizes the stored usage
  readings. `windows` counts the distinct windows read in the report range. A reading starts a new window when its
  reset time moves by an hour or more; smaller drift is the same window. `exhausted` counts those
  read at or under 1% left, and `exhausted_rate` is `exhausted / windows`. `minutes_exhausted` adds up, for each
  exhausted window, the time from the first such reading until capacity came back: the reset, the first reading of
  the next window when an early (banked) reset replaced it, a mid-window recovery, or the end of the range.
- **Mid-window recoveries.** Some providers (Antigravity, so far) occasionally report a little more left with no
  reset, from noisy readings or an up-front charge settling to a smaller one. `mid_window_recoveries` counts only
  rises of more than 5 points that hold for two readings in a row, measured from a low that also held for two
  readings. `recovered_without_reset` adds up those rises (fractions of a window). A recovery also ends
  `minutes_exhausted`. Smaller or one-reading changes are ignored. `lowest_remaining` is the least left in any reading. Stale readings are skipped.
- **`jobs.short_limit_failures`** counts failed runs, from automatic admissions like the other job counters, that
  Antigravity stopped with its 5-hour limit error. A weekly quota error is still a plain failure.

## Allowance conversion estimate

For each provider, Redline prices the tokens attributed to completed `redline-run` observations using its versioned provider accounting card. It divides that usage by the empirically calibrated weekly bucket range, then divides by the number of seven-day entitlement periods in the report window.

The API reports a low/high range, evidence coverage, calibration confidence, and one of:

- `available`: every completed job has usable evidence and calibration is medium or high confidence;
- `partial`: some jobs lack usable evidence or calibration confidence is low;
- `unavailable`: no defensible estimate can be calculated.

Redline does not fill evidence gaps with an average.
Fractional `conversion_rate_*` fields and display-ready `conversion_percent_*` fields are both included.

## Profile usage totals

`profile_usage` reports raw Redline-managed token totals for each execution profile and provider account. It counts
every completed or failed run whose completion time falls in `[since, until)` (manual runs too), and splits them into
`automatic`, `manual` (including `manual-task`), `unknown_trigger` (no retained dispatch attempt, or an unrecognized
trigger), and `all`. The `provider` filter limits the
list to runs on that provider account.

- **Identity.** The profile comes from the `run.started` audit snapshot, which records the profile the run actually used.
  If that snapshot is missing, Redline falls back to the task's current profile and counts the run in
  `runs_with_inferred_profile`. `provider_account_id` is the configured account the run was admitted on.
  `usage_providers` lists the usage families seen in evidence. A Hermes profile can bill a different family than its account.
  `harness_type` is taken from the first run of that profile in the window.
- **Evidence.** Only `redline-run` observations parsed from Redline-owned harness output are counted. Interactive,
  Gatepost, and Pi session usage are never included. Harnesses without a usage parser (such as `pi` and `command`) are
  shown with `tokens: null` and `evidence_coverage: 0`, meaning unknown rather than zero.
- **Token semantics.** `input_tokens` excludes cache reads and cache writes: Codex cached input is subtracted at parse time,
  and Claude reports cache tokens separately. Hermes `input` is stored as reported, on the assumption that it already
  excludes cache reads, as Hermes's separate `cache_read` and `cache_write` fields imply. `total_tokens` is therefore
  `input + output + cache_read + cache_creation` with no double-counting. Claude results with several models are stored as
  one row per model and summed. If a run has both a run-wide row and per-model rows for one provider, the run-wide row is
  dropped and counted in `duplicate_observations_ignored`.
- **Interpretation.** Cache reads usually dominate the total and cost far less than fresh input. A token total is a volume
  measure, not an allowance, cost, or savings figure. Use the allowance estimates above for allowance-equivalent claims.

## Weekly rollover leftovers

```bash
redline metrics rollovers --days 56
redline metrics rollovers --provider claude-main
redline metrics rollovers --exclude-early      # hide early (redeemed or provider-issued) rollovers
```

`GET /v1/metrics/rollovers?days=56&provider={account}` (default 56 days) reports, per account, every weekly
window that rolled over in the report window and how much allowance was still unused when it did.

- **Detection.** A rollover is counted when the account's weekly `resets_at` moves forward by at least an hour between
  consecutive stored usage readings. Readings with no weekly limit or marked stale by their source are skipped.
  A rollover belongs to the report window when the first reading of the new window falls in `[since, until)`.
- **Leftover.** `final_remaining` (0–1) and `final_remaining_percent` are the weekly value at the last reading of the old
  window. `observation_gap_seconds` is how long before the reset that reading was taken; for an `early` rollover it is the
  time from that reading to the first reading of the new window. Use in that gap is not seen, so
  the value is an upper bound on what was forfeited. At the default 5-minute polling interval the gap is normally small.
- **Kinds.** `scheduled` rollovers reached their reset time. `early` ones (a redeemed banked reset or a provider reset)
  started a new window more than a minute before the old reset time; estimates drift by seconds, so closer is scheduled. What was left when an early reset replaced the window was still paid for
  and unused, so it counts as lost like any other leftover. The summary (`average_*`, `min_*`, `max_*`, and
  `total_final_remaining`, in weeks of allowance, or months for a monthly account) covers every rollover listed, with `early_rollovers` counting the early
  ones. `exclude_early=true` (`--exclude-early`) leaves early rollovers out of both the lists and the summaries.
- **Coverage.** The report reads the usage snapshots Redline already keeps, so it covers past weeks without new tracking.
  Accounts with a monthly allowance (Cursor) report monthly rollovers.

## Allowance efficiency

`GET /v1/metrics/efficiency` feeds the dashboard **Efficiency** page and the Android **Efficiency** tab. For each
subscription account it reports the share of each window's allowance that was used, the allowance lost at reset
(windows ended by an early reset included, unless `exclude_early=true`), and the share used by Redline jobs.

- `range` is `last` (each account's latest completed window; the default), `4`, `12` or `all`. `4` and `12` are
  4 or 12 weeks for weekly accounts and 4 or 12 months for monthly ones (Cursor). A window belongs to a range when
  it ended inside it.
- Weekly accounts and monthly ones (Cursor) are reported in separate groups, in weeks and months of allowance.
  Accounts with no account window (API credits) are left out.
- The Redline share prices the run-scoped (`redline-run`) token evidence of Redline runs that completed inside the
  window with the provider's accounting card, divides it by the calibrated weekly capacity (midpoint of the
  estimate), and caps it at what the window used. Without a calibration it is `null` (unknown), never 0. It is an
  estimate with the same caveats as the allowance conversion estimate above.
- The response format is in [design/allowance-efficiency.md](design/allowance-efficiency.md).

## Capacity reclaimed estimate

This is the weekly-allowance equivalent used by completed jobs admitted in `window_slots` mode - the discrete-window rule that identified weekly allowance exceeding the capacity of the remaining five-hour windows. Pace-threshold admissions are excluded.

The value is best read as **measured managed usage while capacity was at risk**. It is not a counterfactual claim that every unit would certainly have expired without Redline.
