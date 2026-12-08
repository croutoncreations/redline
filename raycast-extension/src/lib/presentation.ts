import type { Dashboard, Job, Provider, Run, UsageWindow } from "./types";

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
export function matchesSearch(
  query: string,
  ...values: (string | undefined)[]
): boolean {
  const normalize = (value: string) =>
    value
      .toLocaleLowerCase()
      .normalize("NFKD")
      .replace(/\p{Diacritic}/gu, "");
  const words = normalize(query).trim().split(/\s+/).filter(Boolean);
  const text = normalize(values.filter(Boolean).join(" "));
  return words.every((word) => text.includes(word));
}

export function providerState(provider: Provider): string {
  if (provider.paused) return "Paused";
  if (provider.run_login_unknown) return "Login needs attention";
  if (provider.account_status === "signed_out") return "Signed out";
  if (provider.snapshot_stale || provider.account_status === "stale")
    return "Stale data";
  if (!provider.snapshot || provider.account_status === "no_data")
    return "No usage data";
  if (provider.account_status === "error") return "Usage error";
  return provider.latest_decision?.decision || "Waiting for a decision";
}

export function providerReason(
  provider: Provider,
  schedulerEnabled: boolean,
): string {
  if (provider.paused)
    return "Automatic dispatch is paused for this account. Existing runs may continue.";
  if (provider.run_login_unknown) return provider.run_login_unknown;
  if (provider.account_status === "signed_out")
    return "Sign this account in on the machine running Redline. Open Redline for account recovery instructions.";
  if (provider.snapshot_stale || provider.account_status === "stale")
    return "Usage data is stale. Redline waits for fresh telemetry before dispatching.";
  if (!provider.snapshot || provider.account_status === "no_data")
    return "Redline has not received usage data for this account yet.";
  if (provider.account_status === "error")
    return "Usage collection failed. Open Redline for account recovery instructions.";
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
  const lines = [
    `# ${escapeMarkdown(provider.label || provider.id)}`,
    `${escapeMarkdown(provider.id)} · ${escapeMarkdown(provider.provider)}`,
    `## ${providerState(provider)}`,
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
  return [
    `# ${escapeMarkdown(title)}`,
    `**State:** ${escapeMarkdown(run.state)}${run.outcome && run.outcome !== run.state ? ` · ${escapeMarkdown(run.outcome)}` : ""}`,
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
