import type {
  Dashboard,
  Job,
  Provider,
  Run,
  SearchDashboard,
  UsageWindow,
} from "./types";

export function escapeMarkdown(value: string): string {
  return value.replace(/[\\`*_{}[\]()<>#+!|]/g, "\\$&");
}

export function logCodeBlock(value?: string): string {
  const content = value || "(empty)";
  const longest = Math.max(
    0,
    ...(content.match(/`+/g) || []).map((run) => run.length),
  );
  const fence = "`".repeat(Math.max(3, longest + 1));
  return `${fence}text\n${content}\n${fence}`;
}

export function dateTime(value?: string): string {
  if (
    !value ||
    !Number.isFinite(Date.parse(value)) ||
    value.startsWith("0001-")
  )
    return "Not reported";
  return new Date(value).toLocaleString();
}

export function percent(value: number): string {
  return Number.isFinite(value)
    ? `${Math.round(Math.min(1, Math.max(0, value)) * 100)}%`
    : "Unknown";
}

export function safeArtifactURL(value?: string): string | undefined {
  if (!value) return undefined;
  try {
    const url = new URL(value);
    return ["https:", "http:"].includes(url.protocol) &&
      !url.username &&
      !url.password
      ? url.toString()
      : undefined;
  } catch {
    return undefined;
  }
}

// Avoid launcher-specific fuzzy matching: every query word must occur in the
// job/run's searchable text. Normalize accents so "cafe" can find "café".
function normalize(value: string) {
  return value
    .toLocaleLowerCase()
    .normalize("NFKD")
    .replace(/\p{Diacritic}/gu, "");
}

export function searchText(...values: (string | undefined)[]) {
  return normalize(values.filter(Boolean).join(" "));
}

export function searchMatcher(query: string) {
  const words = normalize(query).trim().split(/\s+/).filter(Boolean);
  return (text: string) => words.every((word) => text.includes(word));
}

// The service stores a run that stopped at the account's usage limit as
// "failed" and requeues its job to resume. Show it as neither.
export function runState(run: Run): string {
  return run.state === "failed" && run.outcome === "usage_limit_waiting"
    ? "usage limit"
    : run.state;
}

export function buildSearchIndex(dashboard: SearchDashboard, runs: Run[]) {
  const providers = new Map(dashboard.providers.map((p) => [p.id, p]));
  const jobs = new Map(dashboard.tasks.map((job) => [job.id, job]));
  return {
    tasks: dashboard.tasks.map((job) => ({
      job,
      text: searchText(
        job.name,
        job.id,
        job.execution_profile_id,
        job.provider_account_id,
        job.harness_type,
        job.dispatch_tier,
      ),
      markdown: jobMarkdown(
        job,
        providers.get(job.provider_account_id || ""),
        dashboard.scheduler.enabled,
      ),
    })),
    runs: runs.map((run) => {
      const job = jobs.get(run.task_id);
      const title = job?.name || run.task_id;
      return {
        run,
        title,
        state: runState(run),
        text: searchText(
          title,
          run.id,
          run.task_id,
          job?.execution_profile_id,
          run.provider_account_id,
          run.summary,
        ),
        markdown: runMarkdown(run, title),
      };
    }),
  };
}

function accountIssue(provider: Provider) {
  if (provider.run_login_unknown)
    return {
      state: "Login needs attention",
      reason: provider.run_login_unknown,
    };
  // Redline suppresses the previous decision if its policy no longer exists.
  // Do not pass the raw configuration error through to Raycast AI.
  if (!provider.latest_decision && provider.error?.startsWith("Dispatch held:"))
    return {
      state: "Dispatch held",
      reason:
        "The configured dispatch policy is unavailable. Choose another policy in Redline.",
    };
  if (provider.account_status === "signed_out")
    return {
      state: "Signed out",
      reason:
        "Sign this account in on the machine running Redline. Open Redline for account recovery instructions.",
    };
  if (provider.account_status === "error")
    return {
      state: "Usage error",
      reason:
        "Usage collection failed. Open Redline for account recovery instructions.",
    };
}

export function providerState(
  provider: Provider,
  schedulerEnabled: boolean,
): string {
  const issue = accountIssue(provider);
  if (provider.paused) return issue ? "Paused · " + issue.state : "Paused";
  if (issue) return issue.state;
  if (provider.snapshot_stale || provider.account_status === "stale")
    return "Stale data";
  if (!provider.snapshot || provider.account_status === "no_data")
    return "No usage data";
  if (!schedulerEnabled) return "Dispatch off";
  return provider.latest_decision?.decision || "Waiting for a decision";
}

export function providerReason(
  provider: Provider,
  schedulerEnabled: boolean,
): string {
  const issue = accountIssue(provider);
  if (provider.paused) {
    const paused =
      "Automatic dispatch is paused for this account. Existing runs may continue.";
    return issue ? paused + " " + issue.reason : paused;
  }
  if (issue) return issue.reason;
  if (provider.snapshot_stale || provider.account_status === "stale")
    return "Usage data is stale. Redline waits for fresh telemetry before dispatching.";
  if (!provider.snapshot || provider.account_status === "no_data")
    return "Redline has not received usage data for this account yet.";
  if (!schedulerEnabled)
    return "Automatic dispatch is off. Enable it in Redline when you are ready.";
  return (
    provider.latest_decision?.reason ||
    "No scheduler decision has been recorded yet."
  );
}

function windowLine(label: string, window: UsageWindow): string {
  return `**${label}:** ${percent(window.remaining)} remaining · resets ${dateTime(window.resets_at)}`;
}

export function providerAllowance(provider: Provider): string {
  const snapshot = provider.snapshot;
  if (!snapshot || provider.account_status === "signed_out")
    return "Usage unavailable";
  const prefix =
    provider.snapshot_stale || provider.account_status === "stale"
      ? "Last known: "
      : "";
  if (snapshot.credits)
    return `${prefix}$${snapshot.credits.promo_remaining.toFixed(2)} promotional credit`;
  const windows: string[] = [];
  if (!snapshot.weekly_unavailable)
    windows.push(
      `${percent(snapshot.weekly.remaining)} ${snapshot.weekly.period_seconds && snapshot.weekly.period_seconds > 8 * 86400 ? "monthly" : "weekly"}`,
    );
  if (snapshot.short)
    windows.push(`${percent(snapshot.short.remaining)} 5-hour`);
  if (snapshot.short_window_not_started) windows.push("5-hour unused");
  return prefix + (windows.join(" · ") || "Allowance not reported");
}

export function providerMarkdown(
  provider: Provider,
  dashboard: Dashboard,
): string {
  const snapshot = provider.snapshot;
  const state = providerState(provider, dashboard.scheduler.enabled);
  const lines = [
    `# ${escapeMarkdown(provider.label || provider.id)}`,
    `${escapeMarkdown(provider.id)} · ${escapeMarkdown(provider.provider)}`,
    state === provider.latest_decision?.decision
      ? `## Last decision · ${state}\n\n**Decided at:** ${dateTime(provider.latest_decision_at)}`
      : `## ${state}`,
    escapeMarkdown(providerReason(provider, dashboard.scheduler.enabled)),
    `**Active runs:** ${provider.active_runs}`,
  ];
  if (snapshot && provider.account_status !== "signed_out") {
    lines.push(
      `## ${provider.snapshot_stale || provider.account_status === "stale" ? "Last known allowance (stale)" : "Allowance"}`,
    );
    if (snapshot.credits) {
      lines.push(
        `**Promotional credit:** $${snapshot.credits.promo_remaining.toFixed(2)}`,
      );
      lines.push(
        `**Other credit:** $${snapshot.credits.paid_available.toFixed(2)} (not scheduled)`,
      );
      const expiry = snapshot.credits.expires_at;
      lines.push(
        `**Promotional expiry (UTC):** ${expiry && Number.isFinite(Date.parse(expiry)) ? new Date(expiry).toISOString() : "Not reported"}`,
      );
    } else {
      lines.push(
        snapshot.weekly_unavailable
          ? "**Weekly allowance:** Not reported"
          : windowLine(
              snapshot.weekly.period_seconds &&
                snapshot.weekly.period_seconds > 8 * 86400
                ? "Monthly"
                : "Weekly",
              snapshot.weekly,
            ),
      );
      if (snapshot.short) lines.push(windowLine("5-hour", snapshot.short));
      if (snapshot.short_window_unavailable)
        lines.push("**5-hour allowance:** Temporarily unavailable");
      if (snapshot.short_window_not_started)
        lines.push(
          "**5-hour allowance:** Fully available; reset clock starts on first use",
        );
    }
    lines.push(`**Observed:** ${dateTime(snapshot.observed_at)}`);
  }
  if (dashboard.demo?.synthetic)
    lines.unshift("> DEMO — synthetic data; no agent commands run.");
  return lines.join("\n\n");
}

export function jobMarkdown(
  job: Job,
  provider?: Provider,
  schedulerEnabled = false,
): string {
  return [
    `# ${escapeMarkdown(job.name)}`,
    `**State:** ${escapeMarkdown(job.enabled ? job.state : "disabled")}`,
    `**Profile:** ${escapeMarkdown(job.execution_profile_id)}`,
    `**Dispatch tier:** ${escapeMarkdown(job.dispatch_tier)} · **Priority:** ${job.priority}`,
    `**Recurrence:** ${escapeMarkdown(job.type)}`,
    "## Scheduling",
    !job.enabled || job.state === "disabled"
      ? "This job is disabled. Enable it in Redline when you are ready."
      : job.state === "completed" && job.type === "one_off"
        ? "This one-off job has completed. Review its run result."
        : job.state === "running"
          ? "This job is running. Pausing its provider does not stop active work."
          : job.state === "failed"
            ? "The latest run failed. Review its result before retrying in Redline."
            : provider
              ? escapeMarkdown(providerReason(provider, schedulerEnabled))
              : "Redline's service decides when this job is eligible.",
    "Queueing an enabled job makes it eligible for automatic scheduling. It may start immediately if Redline already has capacity. Use a draft when it should wait for your review.",
  ].join("\n\n");
}

export function runMarkdown(run: Run, title: string): string {
  const state = runState(run);
  // A relabelled state already says what the outcome code says.
  const outcome =
    state === run.state && run.outcome !== run.state ? run.outcome : "";
  return [
    `# ${escapeMarkdown(title)}`,
    `**State:** ${escapeMarkdown(state)}${outcome ? ` · ${escapeMarkdown(outcome)}` : ""}`,
    `**Started:** ${dateTime(run.started_at)}${run.completed_at ? `\n\n**Finished:** ${dateTime(run.completed_at)}` : ""}`,
    `**Account:** ${escapeMarkdown(run.provider_account_id)} · **Run:** ${escapeMarkdown(run.id)}`,
    "## Result",
    escapeMarkdown(
      run.summary ||
        (run.state === "running" || run.state === "preparing"
          ? "Work is in progress."
          : "No result summary was recorded."),
    ),
    ...(run.error ? ["## Error", escapeMarkdown(run.error)] : []),
    ...(run.warnings?.length
      ? ["## Warnings", ...run.warnings.map(escapeMarkdown)]
      : []),
    ...(run.artifacts?.length
      ? [
          "## Delivery artifacts",
          ...run.artifacts.map(
            (artifact) =>
              `- ${escapeMarkdown(artifact.label || artifact.type)}${artifact.path ? `: ${escapeMarkdown(artifact.path)}` : ""}`,
          ),
        ]
      : []),
  ].join("\n\n");
}
