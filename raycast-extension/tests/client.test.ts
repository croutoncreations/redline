import {
  runReadTool,
  checkStatus,
  findWork,
  prepareDraft,
} from "../src/lib/ai";
import assert from "node:assert/strict";
import {
  createServer,
  type IncomingMessage,
  type ServerResponse,
} from "node:http";
import {
  chmod,
  mkdir,
  mkdtemp,
  writeFile,
  rm,
  symlink,
} from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { test } from "node:test";
import {
  RedlineClient,
  RedlineError,
  jobBody,
  localOrigin,
  tokenPath,
} from "../src/lib/client";

const TOKEN = "synthetic-test-credential-not-a-real-secret";

async function fixture(
  handle: (request: IncomingMessage, response: ServerResponse) => void,
) {
  const directory = await mkdtemp(join(tmpdir(), "rl-"));
  const credential = join(directory, "api-token");
  await writeFile(credential, TOKEN + "\n", { mode: 0o600 });
  const server = createServer(handle);
  const sockets = join(directory, ".launcher");
  await mkdir(sockets, { mode: 0o700 });
  const origin = "http://127.0.0.1:7436";
  await new Promise<void>((resolve, reject) => {
    server.once("error", reject);
    server.listen(join(sockets, "7436.sock"), resolve);
  });
  return {
    client: new RedlineClient({
      apiUrl: origin,
      tokenFile: credential,
      timeoutMs: 300,
    }),
    origin,
    credential,
    async close() {
      server.closeAllConnections();
      await new Promise<void>((resolve) => server.close(() => resolve()));
      await rm(directory, { recursive: true, force: true });
    },
  };
}

test("an unrelated HTTP listener never receives requests when the launcher socket is missing", async () => {
  let hits = 0;
  const other = createServer((_req, res) => {
    hits++;
    res.end("{}");
  });
  await new Promise<void>((resolve) => other.listen(0, "127.0.0.1", resolve));
  const address = other.address();
  assert(address && typeof address !== "string");
  const directory = await mkdtemp(join(tmpdir(), "rl-"));
  try {
    const tokenFile = join(directory, "api-token");
    await writeFile(tokenFile, TOKEN, { mode: 0o600 });
    const client = new RedlineClient({
      apiUrl: "http://127.0.0.1:" + address.port,
      tokenFile,
    });
    await assert.rejects(client.dashboard(), /Update and open Redline/);
    await assert.rejects(
      client.createJob({ prompt: "test", profile: "x" }),
      /private launcher socket/,
    );
    assert.equal(hits, 0);
  } finally {
    await new Promise<void>((resolve) => other.close(() => resolve()));
    await rm(directory, { recursive: true, force: true });
  }
});

test("refuses a shared launcher directory or a symlink to a socket", async () => {
  let hits = 0;
  const f = await fixture((_req, res) => {
    hits++;
    res.end("{}");
  });
  const directory = join(dirname(f.credential), ".launcher");
  try {
    await chmod(directory, 0o755);
    await assert.rejects(f.client.runs(), /Cannot reach/);
    await chmod(directory, 0o700);
    await symlink(join(directory, "7436.sock"), join(directory, "7437.sock"));
    const client = new RedlineClient({
      apiUrl: "http://127.0.0.1:7437",
      tokenFile: f.credential,
    });
    await assert.rejects(client.runs(), /Cannot reach/);
    assert.equal(hits, 0);
  } finally {
    await f.close();
  }
});

test("only accepts local service origins before reading any credential", () => {
  for (const input of [
    "https://example.com",
    "http://evil.test",
    "http://127.0.0.1.evil.test",
    "http://user:pass@localhost:7436",
    "http://localhost:7436/path",
    "http://localhost/?token=x",
    "http://localhost/#fragment",
    "file:///tmp/x",
  ]) {
    assert.throws(
      () => new RedlineClient({ apiUrl: input, tokenFile: "/does-not-exist" }),
      (error) => error instanceof RedlineError && error.issue === "config",
    );
  }
  assert.equal(localOrigin("http://[::1]:7436/"), "http://[::1]:7436");
  assert.throws(() => tokenPath("api-token"), /absolute path/);
});

test("missing credentials produce actionable onboarding without exposing file contents", async () => {
  const client = new RedlineClient({
    tokenFile: "/no-such-redline-raycast-token",
  });
  await assert.rejects(
    client.dashboard(),
    (error) =>
      error instanceof RedlineError &&
      error.issue === "token" &&
      /Launch Redline/.test(error.message),
  );
});

test("uses bearer auth and reloads the credential after token rotation", async () => {
  const seen: string[] = [];
  const f = await fixture((req, res) => {
    seen.push(req.headers.authorization || "");
    res.end("{}");
  });
  try {
    await f.client.request("/v1/health");
    await writeFile(f.credential, "rotated-synthetic-credential-for-this-test");
    await f.client.request("/v1/health");
    assert.deepEqual(seen, [
      `Bearer ${TOKEN}`,
      "Bearer rotated-synthetic-credential-for-this-test",
    ]);
  } finally {
    await f.close();
  }
});

test("job creation posts literal instructions once, with explicit profile and draft semantics", async () => {
  let calls = 0;
  let received: unknown;
  const f = await fixture((req, res) => {
    calls++;
    assert.equal(req.url, "/v1/tasks");
    assert.equal(req.method, "POST");
    let body = "";
    req.on("data", (chunk) => (body += chunk));
    req.on("end", () => {
      received = JSON.parse(body);
      res.writeHead(201, { "Content-Type": "application/json" });
      res.end('{"id":"created","name":"Regression tests"}');
    });
  });
  try {
    const prompt =
      "Test $(touch /tmp/never-run) and `literal backticks`\nKeep Unicode: café 🦊";
    const job = await f.client.createJob({
      name: "Regression tests",
      prompt,
      profile: "repo-codex",
      draft: true,
    });
    assert.equal(job.id, "created");
    assert.equal(calls, 1);
    assert.deepEqual(received, {
      name: "Regression tests",
      prompt,
      execution_profile_id: "repo-codex",
      type: "one_off",
      dispatch_tier: "behind",
      priority: 50,
      enabled: false,
    });
  } finally {
    await f.close();
  }
});

test("validates job input, derives a name, and preserves Unicode boundaries", () => {
  assert.throws(() => jobBody({ prompt: " ", profile: "x" }), /instructions/);
  assert.throws(() => jobBody({ prompt: "test", profile: " " }), /profile/);
  assert.throws(
    () => jobBody({ prompt: "test", profile: "x", tier: "force" }),
    /tier/,
  );
  assert.throws(
    () => jobBody({ prompt: "é".repeat(131073), profile: "x" }),
    /256 KiB/,
  );
  assert.equal(
    jobBody({ prompt: "🦊".repeat(81), profile: "x" }).name,
    "🦊".repeat(80),
  );
  assert.equal(
    jobBody({ prompt: "First line\nSecond line", profile: "x" }).enabled,
    true,
  );
});

test("a derived job name is the first line, whatever its line endings", () => {
  for (const newline of ["\n", "\r\n", "\r"]) {
    const prompt = `Fix the flaky test${newline}Then open a PR.`;
    const body = jobBody({ prompt, profile: "x" });
    assert.equal(body.name, "Fix the flaky test", JSON.stringify(newline));
    assert.equal(body.prompt, prompt);
  }
});

test("auth and API errors do not expose response bodies containing secrets", async () => {
  for (const status of [401, 403, 500]) {
    const f = await fixture((_req, res) => {
      res.writeHead(status);
      res.end(TOKEN);
    });
    try {
      await assert.rejects(
        f.client.dashboard(),
        (error) =>
          error instanceof RedlineError &&
          !error.message.includes(TOKEN) &&
          error.issue === (status === 500 ? "api" : "auth"),
      );
    } finally {
      await f.close();
    }
  }
});

test("does not forward the credential or a POST through a redirect", async () => {
  let forwarded = 0;
  const target = await fixture((_req, res) => {
    forwarded++;
    res.end("{}");
  });
  const f = await fixture((_req, res) => {
    res.writeHead(307, { Location: target.origin + "/v1/tasks" });
    res.end();
  });
  try {
    await assert.rejects(
      f.client.createJob({ prompt: "test", profile: "x" }),
      /HTTP 307/,
    );
    assert.equal(forwarded, 0);
  } finally {
    await f.close();
    await target.close();
  }
});

test("bounds stalled requests and never retries an uncertain mutation", async () => {
  let calls = 0;
  const f = await fixture(() => {
    calls++;
  });
  try {
    const started = Date.now();
    await assert.rejects(
      f.client.createJob({ prompt: "test", profile: "x" }),
      /Cannot reach/,
    );
    assert(Date.now() - started < 2000);
    assert.equal(calls, 1);
  } finally {
    await f.close();
  }
});

test("rejects incompatible services; accepts null collection responses", async () => {
  const f = await fixture((req, res) => {
    res.setHeader("Content-Type", "application/json");
    res.end(
      req.url?.startsWith("/v1/dashboard") ? '{"other_service":true}' : "null",
    );
  });
  try {
    await assert.rejects(f.client.dashboard(), /compatible Redline/);
    assert.deepEqual(await f.client.profiles(), []);
    assert.deepEqual(await f.client.runs(), []);
  } finally {
    await f.close();
  }
});

test("pause/resume uses the explicit provider and missing logs do not hide other output", async () => {
  const requests: { path?: string; method?: string }[] = [];
  const f = await fixture((req, res) => {
    requests.push({ path: req.url, method: req.method });
    if (req.url?.includes("stderr")) {
      res.writeHead(404);
      res.end("missing");
    } else if (req.url?.includes("stdout")) {
      res.end('{"content":"Tests passed"}');
    } else {
      res.writeHead(204);
      res.end();
    }
  });
  try {
    await f.client.setPaused("claude-main", true);
    await f.client.setPaused("claude-main", false);
    assert.equal(await f.client.logs("run-1", "stdout"), "Tests passed");
    assert.match(await f.client.logs("run-1", "stderr"), /not available/);
    assert.deepEqual(requests.slice(0, 2), [
      { path: "/v1/providers/claude-main/pause", method: "POST" },
      { path: "/v1/providers/claude-main/resume", method: "POST" },
    ]);
  } finally {
    await f.close();
  }
});

test("launch codes stay in fragments, IDs are encoded, and opener errors are redacted", async () => {
  const code = "Z".repeat(43);
  const f = await fixture((req, res) => {
    assert.equal(req.method, "POST");
    assert.equal(req.url, "/v1/dashboard/launch");
    assert.equal(req.headers.authorization, "Bearer " + TOKEN);
    res.end(JSON.stringify({ code }));
  });
  try {
    const id = "review/auth café 🦊?#%";
    for (const kind of ["jobs", "runs"] as const) {
      await f.client.openDashboard(
        async (url) => {
          assert.equal(
            url,
            f.origin +
              "/launch#" +
              code +
              "/" +
              kind +
              "/" +
              encodeURIComponent(id),
          );
          assert(!url.includes(TOKEN));
          assert(!new URL(url).search);
        },
        { kind, id },
      );
    }
    await f.client.openDashboard(async (url) => {
      assert.equal(url, f.origin + "/launch#" + code);
    });
    await assert.rejects(
      f.client.openDashboard(async (url) => {
        throw new Error(url);
      }),
      (error) => error instanceof Error && !error.message.includes(code),
    );
  } finally {
    await f.close();
  }
});

test("legacy services offer previews and open only a clean dashboard root", async () => {
  const f = await fixture((req, res) => {
    if (req.url === "/v1/health") res.end('{"status":"ok"}');
    else {
      res.writeHead(404);
      res.end("Not found");
    }
  });
  try {
    assert.equal(await f.client.supportsLinks(), false);
    await f.client.openDashboard(async (url) => {
      assert.equal(url, f.origin + "/");
    });
    await assert.rejects(
      f.client.openDashboard(async () => assert.fail(), {
        kind: "runs",
        id: "run-1",
      }),
      /preview/,
    );
  } finally {
    await f.close();
  }
});

test("launch failures and malformed codes never fall back to owner-token links", async () => {
  for (const status of [200, 401, 429, 500]) {
    const f = await fixture((_, res) => {
      res.writeHead(status);
      res.end('{"code":"invalid"}');
    });
    try {
      let opened = false;
      await assert.rejects(
        f.client.openDashboard(async () => {
          opened = true;
        }),
      );
      assert(!opened);
    } finally {
      await f.close();
    }
  }
});

test("commands request only their dashboard fields and never duplicate run history", async () => {
  const paths: string[] = [];
  const f = await fixture((req, res) => {
    paths.push(req.url!);
    res.end(
      JSON.stringify({
        generated_at: "now",
        providers: [],
        tasks: [],
        scheduler: { enabled: false },
        dashboard_launch: "v1",
      }),
    );
  });
  try {
    assert(await f.client.supportsLinks());
    assert.equal(await f.client.isDemo(), false);
    await f.client.dashboard();
    await f.client.dashboard("search");
    assert.deepEqual(paths, [
      "/v1/health",
      "/v1/dashboard?fields=demo",
      "/v1/dashboard?fields=providers,scheduler,demo",
      "/v1/dashboard?fields=providers,scheduler,demo,tasks",
    ]);
  } finally {
    await f.close();
  }
});

test("AI tools require explicit opt-in before configuring or reading the service", async () => {
  for (const allowAI of [undefined, false]) {
    let called = false;
    const result = await runReadTool(
      { allowAI, apiUrl: "https://invalid.example" },
      async () => {
        called = true;
      },
    );
    assert.equal(called, false);
    assert.match(result?.error ?? "", /access is off/);
  }
});

test("AI tools only expose reads and filter private data from both results and matching", async (t) => {
  const calls: string[] = [];
  const secret = "private-fixture-value";
  const jobs = Array.from({ length: 7 }, (_, i) => ({
    name: "Café review " + "x".repeat(130),
    id: "j" + i,
    execution_profile_id: "p",
    prompt: secret,
    state: "completed",
  }));
  const runs = jobs.map((j, i) => ({
    task_id: j.id,
    id: "r" + i,
    state: "completed",
    summary: secret,
    error: secret,
    artifacts: [{ path: secret }],
  }));
  const profiles = Array.from({ length: 12 }, (_, i) => ({
    id: "p" + i,
    provider_account_id: "a",
    repository: secret,
    model: secret,
  }));
  const base = {
    snapshot: { weekly: { remaining: 0.3 } },
    latest_decision: { decision: "RUN", reason: secret },
    error: secret,
  };
  const providers = [
    { ...base, id: "stale", snapshot_stale: true },
    { ...base, id: "paused", paused: true },
    { ...base, id: "login", run_login_unknown: secret },
    { ...base, id: "missing", snapshot: undefined },
  ];
  const f = await fixture((req, res) => {
    calls.push(req.method + " " + req.url);
    res.end(
      JSON.stringify(
        req.url === "/v1/profiles"
          ? profiles
          : req.url?.startsWith("/v1/runs")
            ? runs
            : { providers, scheduler: { enabled: true }, tasks: jobs },
      ),
    );
  });
  t.after(f.close);
  const options = { allowAI: true, apiUrl: f.origin, tokenFile: f.credential };
  const result = await runReadTool(options, async (reader) => ({
    keys: Object.keys(reader).sort(),
    status: await checkStatus(reader),
    found: await findWork(reader, "review cafe"),
    hidden: await findWork(reader, secret),
    advice: await prepareDraft(reader, "a"),
    unknown: await prepareDraft(reader, "unknown"),
  }));
  assert("status" in result);
  assert.deepEqual(result.keys, ["dashboard", "profiles", "runs"]);
  assert.deepEqual(
    result.status.accounts.map((a) => a.state),
    ["Stale data", "Paused", "Login needs attention", "No usage data"],
  );
  assert.match(result.status.accounts[0].allowance, /Last known: 30%/);
  assert.equal(result.found.jobs?.length, 5);
  assert.equal(result.found.jobs?.[0].title.length, 120);
  assert.equal(result.found.runs?.length, 5);
  assert(result.found.more_matches);
  assert.deepEqual(result.hidden.jobs, []);
  assert.deepEqual(result.hidden.runs, []);
  assert.equal(result.advice.saved, false);
  assert.equal(result.advice.profiles.length, 10);
  assert(result.advice.more_matches);
  assert.deepEqual(result.advice.profiles[0], {
    profile_id: "p0",
    account_id: "a",
  });
  assert.match(result.unknown.guidance, /No matching profile/);
  assert(!JSON.stringify(result).includes(secret));
  assert.deepEqual([...new Set(calls)].sort(), [
    "GET /v1/dashboard?fields=providers,scheduler,demo",
    "GET /v1/dashboard?fields=providers,scheduler,demo,tasks",
    "GET /v1/profiles",
    "GET /v1/runs?limit=100",
  ]);
});

test("AI rejects unbounded searches before I/O and hides unexpected errors", async (t) => {
  let calls = 0;
  const f = await fixture((_, res) => {
    calls++;
    res.writeHead(503);
    res.end(TOKEN);
  });
  t.after(f.close);
  const options = { allowAI: true, apiUrl: f.origin, tokenFile: f.credential };
  for (const term of ["  ", "z".repeat(161)]) {
    const result = await runReadTool(options, (reader) =>
      findWork(reader, term),
    );
    assert(result.error);
  }
  assert.equal(calls, 0);
  const failure = await runReadTool(options, checkStatus);
  assert("error" in failure && failure.error.includes("503"));
  assert(!JSON.stringify(failure).includes(TOKEN));
  const unexpected = await runReadTool(options, async () => {
    throw new Error(f.credential);
  });
  assert(!JSON.stringify(unexpected).includes(f.credential));
});

test("AI distinguishes prior decisions, missing policy and ordinary waits without exposing service errors", async (t) => {
  const last = "2026-12-01T11:00:00Z";
  const refresh = "2026-12-03T13:00:00Z";
  const snapshot = { weekly: { remaining: 0.65 } };
  const previous = { decision: "RUN", reason: "Capacity available" };
  const f = await fixture((_, res) =>
    res.end(
      JSON.stringify({
        generated_at: refresh,
        scheduler: { enabled: true },
        providers: [
          {
            id: "older",
            snapshot,
            latest_decision: previous,
            latest_decision_at: last,
          },
          {
            id: "held",
            snapshot,
            error:
              "Dispatch held: private-policy-name. Choose another dispatch policy.",
          },
          { id: "waiting", snapshot },
          {
            id: "stale",
            snapshot,
            snapshot_stale: true,
            latest_decision: previous,
            latest_decision_at: last,
          },
        ],
      }),
    ),
  );
  t.after(f.close);
  const result = await runReadTool(
    { allowAI: true, apiUrl: f.origin, tokenFile: f.credential },
    checkStatus,
  );
  assert("accounts" in result);
  assert.equal(result.as_of, refresh);
  const [older, held, waiting, stale] = result.accounts;
  assert.equal(older.state, "Last decision · RUN");
  assert.equal(older.decided_at, last);
  assert.equal(held.state, "Dispatch held");
  assert.match(held.reason, /Choose another policy/);
  assert(!JSON.stringify(result).includes("private-policy-name"));
  assert.equal(waiting.state, "Waiting for a decision");
  assert.equal(stale.state, "Stale data");
  assert.equal(stale.decided_at, undefined);
});

test("account IDs may contain consecutive dots but path traversal stays blocked", async (t) => {
  const requests: string[] = [];
  const f = await fixture((req, res) => {
    requests.push(req.method + " " + req.url);
    res.writeHead(204).end();
  });
  t.after(f.close);
  await f.client.setPaused("claude..work", true);
  await f.client.setPaused("claude..work", false);
  for (const segment of [".", "..", "%2e", ".%2E", "%2e%2e", "%2E."]) {
    await assert.rejects(
      f.client.request("/v1/providers/" + segment + "/pause"),
      /Invalid Redline endpoint/,
    );
  }
  assert.deepEqual(requests, [
    "POST /v1/providers/claude..work/pause",
    "POST /v1/providers/claude..work/resume",
  ]);
});
