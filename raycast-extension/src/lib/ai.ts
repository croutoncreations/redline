import { RedlineClient, RedlineError, type ConnectionOptions } from "./client";
import {
  providerAllowance,
  providerReason,
  providerState,
  runState,
  searchMatcher,
  searchText,
} from "./presentation";

// Pass only the three read methods to AI tool handlers. No generic requests,
// browser handoffs, log reads or write operations are exposed.
export type RedlineReader = Pick<
  RedlineClient,
  "dashboard" | "profiles" | "runs"
>;

export async function runReadTool<T>(
  options: ConnectionOptions & { allowAI?: boolean },
  read: (reader: RedlineReader) => Promise<T>,
) {
  if (options.allowAI !== true)
    return {
      error:
        "Redline AI access is off. Enable Allow read-only access for Raycast AI in Redline extension preferences, or use the regular commands.",
    };
  try {
    const client = new RedlineClient(options);
    return await read({
      dashboard: client.dashboard.bind(client),
      profiles: client.profiles.bind(client),
      runs: client.runs.bind(client),
    });
  } catch (error) {
    // Never pass transport errors, raw responses or local paths to the model.
    return {
      error:
        error instanceof RedlineError
          ? error.message
          : "Could not read Redline. Open Redline Status in Raycast for setup and connection help.",
    };
  }
}

// Count code points: slicing UTF-16 units can cut an emoji in half.
function shorten(value: string, limit: number) {
  return Array.from(value).slice(0, limit).join("");
}

export async function checkStatus(client: RedlineReader) {
  const { providers, scheduler, demo, generated_at } = await client.dashboard();
  return {
    demo: !!demo?.synthetic,
    as_of: generated_at,
    automatic_dispatch: scheduler.enabled,
    accounts: providers.slice(0, 20).map((p) => {
      const state = providerState(p, scheduler.enabled);
      const isDecision = state === p.latest_decision?.decision;
      return {
        account_id: p.id,
        state: isDecision ? `Last decision · ${state}` : state,
        decided_at: isDecision ? p.latest_decision_at : undefined,
        reason: p.run_login_unknown
          ? "Check the account login in Redline."
          : shorten(providerReason(p, scheduler.enabled), 240),
        allowance: providerAllowance(p),
        active_runs: p.active_runs,
      };
    }),
    omitted_accounts: Math.max(0, providers.length - 20),
  };
}

function matcher(query: string) {
  if (query.length > 160)
    throw new RedlineError(
      "api",
      "Use at most 160 characters for your search.",
    );
  const matches = searchMatcher(query);
  return (...values: (string | undefined)[]) => matches(searchText(...values));
}

export async function findWork(client: RedlineReader, query: string) {
  if (!query.trim())
    return { error: "Provide a job name, state, profile or ID." };
  const matches = matcher(query);
  const [dashboard, history] = await Promise.all([
    client.dashboard("search"),
    client.runs(),
  ]);
  const byId = new Map(dashboard.tasks.map((job) => [job.id, job]));
  // Search only metadata that the user opted to share. Run contents, log
  // text and task instructions are excluded even from matching.
  const jobs = dashboard.tasks.filter((job) =>
    matches(job.name, job.id, job.execution_profile_id, job.state),
  );
  const runs = history.filter((run) => {
    const job = byId.get(run.task_id);
    return matches(
      job?.name,
      run.id,
      run.task_id,
      job?.execution_profile_id,
      runState(run),
    );
  });
  return {
    demo: !!dashboard.demo?.synthetic,
    jobs: jobs.slice(0, 5).map((job) => ({
      job_id: job.id,
      title: shorten(job.name, 120),
      state: job.state,
    })),
    runs: runs.slice(0, 5).map((run) => ({
      run_id: run.id,
      job_id: run.task_id,
      title: byId.has(run.task_id)
        ? shorten(byId.get(run.task_id)!.name, 120)
        : undefined,
      state: runState(run),
      started_at: run.started_at,
    })),
    more_matches: jobs.length > 5 || runs.length > 5,
    recent_runs_searched: history.length,
  };
}

export async function prepareDraft(client: RedlineReader, profile = "") {
  const matches = matcher(profile);
  const profiles = (await client.profiles()).filter((p) =>
    matches(p.id, p.provider_account_id),
  );
  return {
    saved: false,
    profiles: profiles
      .slice(0, 10)
      .map((p) => ({ profile_id: p.id, account_id: p.provider_account_id })),
    more_matches: profiles.length > 10,
    guidance: profiles.length
      ? "Open Queue Redline Job in Raycast, enter Instructions, choose the Execution Profile by profile ID, check Save disabled as a draft, then select Save Disabled Draft. Review the repository in the form before saving."
      : "No matching profile. Check the profile ID or create an execution profile in Redline first.",
  };
}
