import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { mkdtemp, writeFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { once } from "node:events";
import { checkStatus, findWork, prepareDraft } from "../src/lib/ai";
import { RedlineClient } from "../src/lib/client";

async function main() {
  const binary = process.env.REDLINE_BIN;
  if (!binary)
    throw new Error(
      "Set REDLINE_BIN to a locally built Redline binary. See docs/raycast.md in the Redline repository.",
    );
  const root = await mkdtemp(join(tmpdir(), "redline-raycast-service-"));
  const tokenFile = join(root, "api-token");
  // Demo mode does not authenticate; a synthetic credential exercises the client file path.
  await writeFile(tokenFile, "synthetic-demo-client-token-not-a-secret\n", {
    mode: 0o600,
  });
  const child = spawn(
    binary,
    [
      "demo",
      "serve",
      "--listen",
      "127.0.0.1:0",
      "--scenario",
      "overview",
      "--state-dir",
      join(root, "demo"),
      "--keep",
    ],
    { stdio: ["ignore", "pipe", "pipe"] },
  );
  let output = "";
  let stderr = "";
  child.stderr.on("data", (chunk) => (stderr += chunk.toString()));
  try {
    const origin = await new Promise<string>((resolve, reject) => {
      const timer = setTimeout(
        () => reject(new Error("Demo service did not become ready.")),
        15000,
      );
      child.on("error", (error) => {
        clearTimeout(timer);
        reject(error);
      });
      child.on("exit", (code) => {
        clearTimeout(timer);
        reject(new Error(`Demo exited ${code}: ${stderr}`));
      });
      child.stdout.on("data", (chunk) => {
        output += chunk.toString();
        const match = output.match(/listening on (http:\/\/127\.0\.0\.1:\d+)/);
        if (match) {
          clearTimeout(timer);
          resolve(match[1]);
        }
      });
    });
    const client = new RedlineClient({ apiUrl: origin, tokenFile });
    const [dashboard, profiles, runs] = await Promise.all([
      client.dashboard(),
      client.profiles(),
      client.runs(),
    ]);
    assert(dashboard.demo?.synthetic);
    assert(profiles.length > 0);
    assert(dashboard.providers.length > 0);
    assert(runs.some((run) => run.state === "completed" && run.summary));
    console.log(
      "PASS actual Go demo: providers, execution profiles, job definitions, completed results",
    );

    const profile = profiles[0];
    const before = await client.dashboard("search");
    const status = await checkStatus(client);
    assert(status.demo);
    assert.equal(status.accounts.length, dashboard.providers.length);
    const matches = await findWork(client, "release notes");
    assert(matches.jobs?.some((job) => job.job_id === "release-notes"));
    assert(matches.runs?.some((run) => run.run_id === "demo-run-release"));
    const advice = await prepareDraft(client, profile.id);
    assert.equal(advice.saved, false);
    assert(
      advice.profiles.some(
        (p) =>
          p.profile_id === profile.id &&
          p.account_id === profile.provider_account_id,
      ),
    );
    assert.deepEqual((await client.dashboard("search")).tasks, before.tasks);
    assert.deepEqual(await client.runs(), runs);
    console.log(
      "PASS AI status, search and draft guidance without job or run changes",
    );

    const draft = await client.createJob({
      name: "Raycast API smoke draft",
      prompt: "Synthetic test: do not start a real agent.",
      profile: profile.id,
      draft: true,
    });
    assert.equal(draft.state, "disabled");
    assert.equal(draft.enabled, false);
    assert.equal(draft.execution_profile_id, profile.id);
    const queued = await client.createJob({
      name: "Raycast API smoke queue",
      prompt: "Synthetic test: verify queueing.",
      profile: profile.id,
    });
    assert.equal(queued.state, "queued");
    assert.equal(queued.enabled, true);
    const updated = await client.dashboard("search");
    assert(await client.isDemo());
    const links = await client.supportsLinks();
    assert.equal(links, process.env.REDLINE_LEGACY !== "1");
    if (links) {
      for (const [kind, id] of [
        ["jobs", draft.id],
        ["runs", runs[0].id],
      ] as const) {
        await client.openDashboard(
          async (url) => {
            assert.equal(
              url,
              origin + "/#/" + kind + "/" + encodeURIComponent(id),
            );
          },
          { kind, id },
        );
      }
    } else {
      await client.openDashboard(async (url) => {
        assert.equal(url, origin + "/");
      });
    }
    console.log(
      "PASS dashboard links:",
      links ? "exact target" : "legacy previews",
    );
    assert(updated.tasks.some((job) => job.id === draft.id && !job.enabled));
    assert(updated.tasks.some((job) => job.id === queued.id));
    console.log(
      "PASS actual Go task writes: explicit profile, enabled queue, disabled draft, dashboard readback",
    );

    const provider = dashboard.providers[0];
    await client.setPaused(provider.id, true);
    assert(
      (await client.dashboard()).providers.find(
        (item) => item.id === provider.id,
      )?.paused,
    );
    await client.setPaused(provider.id, false);
    assert.equal(
      (await client.dashboard()).providers.find(
        (item) => item.id === provider.id,
      )?.paused,
      false,
    );
    console.log(
      "PASS actual Go provider controls: pause and resume with state readback",
    );

    const run = runs.find((item) => item.state === "completed")!;
    const stdout = await client.logs(run.id, "stdout");
    assert.equal(typeof stdout, "string");
    assert(stdout.length > 0);
    console.log("PASS actual Go logs: bounded run output");
    console.log(
      "All service smoke checks passed; no provider credentials or agent execution used.",
    );
  } finally {
    if (child.exitCode === null) {
      const exited = once(child, "exit");
      child.kill("SIGTERM");
      await exited;
    }
    await rm(root, { recursive: true, force: true });
  }
}

main().catch((error) => {
  console.error(error.message);
  process.exitCode = 1;
});
