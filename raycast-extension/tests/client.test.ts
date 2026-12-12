import assert from "node:assert/strict";
import {
  createServer,
  type IncomingMessage,
  type ServerResponse,
} from "node:http";
import { mkdtemp, writeFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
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
  const directory = await mkdtemp(join(tmpdir(), "redline-raycast-"));
  const credential = join(directory, "api-token");
  await writeFile(credential, TOKEN + "\n", { mode: 0o600 });
  const server = createServer(handle);
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  const address = server.address();
  assert(address && typeof address !== "string");
  const origin = `http://127.0.0.1:${address.port}`;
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
