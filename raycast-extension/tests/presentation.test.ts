import assert from "node:assert/strict";
import { test } from "node:test";
import {
  dateTime,
  jobMarkdown,
  logCodeBlock,
  matchesSearch,
  percent,
  providerAllowance,
  providerMarkdown,
  providerReason,
  providerState,
  runMarkdown,
  safeArtifactURL,
} from "../src/lib/presentation";
import type { Dashboard, Job, Provider } from "../src/lib/types";

const provider: Provider = {
  id: "claude-main",
  provider: "claude",
  paused: false,
  account_status: "ok",
  snapshot_stale: false,
  active_runs: 0,
  latest_decision: { decision: "RUN", reason: "Capacity available" },
  snapshot: {
    observed_at: "2026-12-02T12:00:00Z",
    weekly: { remaining: 0.63, resets_at: "2026-12-05T12:00:00Z" },
  },
};
const dashboard = { scheduler: { enabled: true } } as Dashboard;

test("logs use a literal code fence longer than anything in agent output", () => {
  const output = "```\n[link](javascript:alert(1))\n```";
  const block = logCodeBlock(output);
  assert.equal(block, "````text\n" + output + "\n````");
  assert.equal(logCodeBlock("hello\nworld"), "```text\nhello\nworld\n```");
});

test("search finds words across fields without fuzzy matches and normalizes accents", () => {
  assert(matchesSearch("cafe codex", "Café regression tests", "repo-codex"));
  assert(
    matchesSearch("cache", "Find a real bug", "Fixed a cache refresh race"),
  );
  assert(
    !matchesSearch(
      "cache",
      "Raycast native capture: Synthetic validation only.",
    ),
  );
  assert(matchesSearch("  ", "Any job"));
});

test("job state explains holds before provider capacity", () => {
  const job = {
    name: "Test",
    enabled: false,
    state: "disabled",
    type: "one_off",
    dispatch_tier: "behind",
    execution_profile_id: "claude",
    priority: 50,
  } as Job;
  assert.match(jobMarkdown(job, provider, true), /This job is disabled/);
  assert.doesNotMatch(jobMarkdown(job, provider, true), /Capacity available/);
  assert.match(
    jobMarkdown({ ...job, enabled: true, state: "completed" }, provider, true),
    /one-off job has completed/,
  );
});

test("stale, paused, signed-out and login-mismatch states override old RUN decisions", () => {
  assert.equal(providerState({ ...provider, paused: true }), "Paused");
  assert.equal(
    providerState({ ...provider, snapshot_stale: true }),
    "Stale data",
  );
  assert.match(
    providerAllowance({ ...provider, snapshot_stale: true }),
    /^Last known/,
  );
  assert.equal(
    providerAllowance({ ...provider, account_status: "signed_out" }),
    "Usage unavailable",
  );
  assert.match(
    providerReason(
      { ...provider, run_login_unknown: "Account login mismatch" },
      true,
    ),
    /mismatch/,
  );
  assert.match(providerReason(provider, false), /Automatic dispatch is off/);
});

test("does not invent weekly or 5-hour reset windows", () => {
  const p = {
    ...provider,
    snapshot: {
      ...provider.snapshot!,
      weekly_unavailable: true,
      short_window_not_started: true,
    },
  };
  const text = providerMarkdown(p, dashboard);
  assert.match(text, /Weekly allowance:\*\* Not reported/);
  assert.match(text, /reset clock starts on first use/);
  assert.doesNotMatch(providerAllowance(p), /63%/);
  assert.equal(dateTime("0001-01-01T00:00:00Z"), "Not reported");
  assert.equal(dateTime("bad-date"), "Not reported");
  assert.equal(percent(NaN), "Unknown");
});

test("labels monthly subscriptions and API credits correctly", () => {
  const monthly = {
    ...provider,
    snapshot: {
      ...provider.snapshot!,
      weekly: { ...provider.snapshot!.weekly, period_seconds: 2592000 },
    },
  };
  assert.match(providerAllowance(monthly), /63% monthly/);
  const credits = {
    ...provider,
    snapshot: {
      ...provider.snapshot!,
      credits: {
        promo_remaining: 62.4,
        paid_available: 7.25,
        expires_at: "2026-12-05T00:00:00Z",
      },
    },
  };
  assert.match(providerAllowance(credits), /\$62.40 promotional credit/);
  const text = providerMarkdown(credits, dashboard);
  assert.match(text, /\$7.25 \(not scheduled\)/);
  assert.match(text, /2026-12-05T00:00:00.000Z/);
});

test("delivery links reject executable schemes and result summaries remain literal", () => {
  for (const value of [
    "javascript:alert(1)",
    "file:///etc/passwd",
    "redline://run",
    "https://user:password@example.com",
  ])
    assert.equal(safeArtifactURL(value), undefined);
  assert.equal(
    safeArtifactURL("https://github.com/example/repo/pull/1"),
    "https://github.com/example/repo/pull/1",
  );
  const text = runMarkdown(
    {
      id: "run",
      task_id: "task",
      provider_account_id: "claude",
      state: "completed",
      started_at: "2026-12-02T00:00:00Z",
      summary: "[click](javascript:alert(1))",
    },
    "Test",
  );
  assert(text.includes("\\[click\\]"));
});
