import assert from "node:assert/strict";
import { test } from "node:test";
import { checkStatus, findWork, type RedlineReader } from "../src/lib/ai";
import {
  dateTime,
  jobMarkdown,
  logCodeBlock,
  buildSearchIndex,
  searchMatcher,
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

test("indexed search matches across job, run, and summary fields and normalizes accents", () => {
  const job = {
    id: "task",
    name: "Café tests",
    enabled: true,
    state: "queued",
    execution_profile_id: "repo-codex",
    type: "one_off",
    dispatch_tier: "behind",
    priority: 50,
  };
  const index = buildSearchIndex(
    { ...dashboard, providers: [], tasks: [job] },
    [
      {
        id: "run",
        task_id: "task",
        provider_account_id: "work",
        state: "completed",
        started_at: "",
        summary: "Fixed cache refresh",
      },
    ],
  );
  assert(searchMatcher("cafe codex")(index.tasks[0].text));
  assert(searchMatcher("cache cafe work codex")(index.runs[0].text));
  assert(!searchMatcher("cache")(index.tasks[0].text));
  assert(searchMatcher(" ")(index.tasks[0].text));
  assert.match(index.runs[0].markdown, /Café tests/);
});

test("dispatch off overrides a historical RUN and a collection error without a snapshot stays visible", () => {
  const disabled = {
    ...dashboard,
    scheduler: { enabled: false, running: false },
  };
  assert.equal(providerState(provider, false), "Dispatch off");
  assert.doesNotMatch(providerMarkdown(provider, disabled), /## RUN/);
  const failure = { ...provider, snapshot: undefined, account_status: "error" };
  assert.equal(providerState(failure, true), "Usage error");
  assert.equal(
    providerState({ ...failure, snapshot_stale: true }, true),
    "Usage error",
  );
  const paused = { ...provider, paused: true, account_status: "signed_out" };
  assert.equal(providerState(paused, true), "Paused · Signed out");
  assert.match(providerReason(paused, true), /Sign this account in/);
  assert.match(providerReason(failure, true), /collection failed/);
  assert.equal(
    providerState({ ...failure, account_status: "no_data" }, true),
    "No usage data",
  );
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
  assert.equal(providerState({ ...provider, paused: true }, true), "Paused");
  assert.equal(
    providerState({ ...provider, snapshot_stale: true }, true),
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

test("Status labels a recorded decision with its own time and hides superseded decisions", () => {
  const decidedAt = "2026-12-01T11:00:00Z";
  const account = { ...provider, latest_decision_at: decidedAt };
  const markdown = providerMarkdown(account, dashboard);
  assert.match(markdown, /Last decision · RUN/);
  assert(markdown.includes(dateTime(decidedAt)));
  assert.doesNotMatch(
    providerMarkdown({ ...account, paused: true }, dashboard),
    /Decided at|Last decision/,
  );
  assert.match(
    providerMarkdown(provider, dashboard),
    /Decided at:\*\* Not reported/,
  );
});

// The service stores a run that stopped at the account's usage limit as
// "failed" and requeues its job to resume. It is waiting, not a failure.
const limitedRun = {
  id: "run-limited",
  task_id: "task",
  provider_account_id: "work",
  state: "failed",
  outcome: "usage_limit_waiting",
  started_at: "2026-12-02T12:00:00Z",
};

test("a run paused at the usage limit is not presented as failed", () => {
  const markdown = runMarkdown(limitedRun, "Nightly tidy");
  assert.match(markdown, /\*\*State:\*\* usage limit\n/);
  assert.doesNotMatch(markdown, /failed/);

  const [entry] = buildSearchIndex({ ...dashboard, providers: [], tasks: [] }, [
    limitedRun,
  ]).runs;
  assert.equal(entry.state, "usage limit");

  assert.match(
    runMarkdown({ ...limitedRun, outcome: "failed" }, "Nightly tidy"),
    /\*\*State:\*\* failed\n/,
  );
});

test("AI search does not report a run paused at the usage limit as failed", async () => {
  const reader = {
    dashboard: async () => ({ ...dashboard, providers: [], tasks: [] }),
    runs: async () => [limitedRun],
  } as unknown as RedlineReader;
  const found = await findWork(reader, "run-limited");
  assert.equal(found.runs?.[0].state, "usage limit");
  assert.equal((await findWork(reader, "failed")).runs?.length, 0);
});

test("AI tools do not cut an emoji in half when shortening text", async () => {
  // Each emoji is two UTF-16 units and straddles its field's length limit.
  const name = "n".repeat(119) + "🚀 and more";
  const reason = "r".repeat(239) + "🚀 and more";
  const reader = {
    dashboard: async () => ({
      ...dashboard,
      providers: [
        { ...provider, latest_decision: { decision: "RUN", reason } },
      ],
      tasks: [{ id: "task", name, state: "queued" }],
    }),
    runs: async () => [limitedRun],
  } as unknown as RedlineReader;

  const found = await findWork(reader, "task");
  assert.equal(found.jobs?.[0].title, "n".repeat(119) + "🚀");
  assert.equal(found.runs?.[0].title, "n".repeat(119) + "🚀");
  const status = await checkStatus(reader);
  assert.equal(status.accounts[0].reason, "r".repeat(239) + "🚀");
});
