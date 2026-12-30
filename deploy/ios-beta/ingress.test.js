import { test } from "node:test";
import assert from "node:assert/strict";
import { brokerOptions } from "./deployment.js";
import { handle } from "./ingress.js";

const origin = "https://redline-demo.croutonhq.com";
const endpoint = `${origin}/v1/mobile/demo/session`;
function environment() {
  const requests = [], names = [];
  return { requests, names, DEMO_MODE: "beta", REDLINE_DEMO_SIGNING_SEED: "beta-seed", PUBLIC_ORIGIN: origin, BROKER: { getByName(name) {
    names.push(name);
    return { async fetch(request) { requests.push(request); return new Response(null, { status: 204 }); } };
  } } };
}
test("broker ingress validates host, origin, method, and query before allocating", async () => {
  const env = environment();
  for (const [url, init, status] of [
    [endpoint.replace(origin, "https://attacker.test"), { method: "POST" }, 421],
    [endpoint, { method: "POST", headers: { Origin: "https://attacker.test" } }, 403],
    [endpoint, { method: "GET" }, 405],
    [endpoint + "?instance=other", { method: "POST" }, 404],
  ]) assert.equal((await handle(new Request(url, init), env)).status, status);
  assert.deepEqual(env.requests, []);
});
test("all leases and health checks use one container, forwarding only necessary headers", async () => {
  const env = environment();
  await handle(new Request(endpoint, { method: "POST", headers: {
    "CF-Connecting-IP": "192.0.2.3", "X-Forwarded-For": "attacker", Origin: origin,
    Cookie: "private=should-not-forward", "X-Redline-Entitlement": "caller-value",
  } }), env);
  await handle(new Request(endpoint, { method: "DELETE", headers: { Authorization: "Bearer test-release" } }), env);
  await handle(new Request(`${origin}/v1/mobile/demo/health`), env);
  assert.equal(new Set(env.names).size, 1);
  assert.equal(env.requests[0].url, "https://container/v1/mobile/demo/session");
  assert.equal(env.requests[0].headers.get("CF-Connecting-IP"), "192.0.2.3");
  assert.equal(env.requests[0].headers.has("X-Forwarded-For"), false);
  assert.equal(env.requests[0].headers.has("Cookie"), false);
  assert.equal(env.requests[0].headers.has("Origin"), false);
  assert.equal(env.requests[0].headers.has("X-Redline-Entitlement"), false);
  assert.equal(env.requests[1].headers.get("Authorization"), "Bearer test-release");
  assert.equal(env.requests[1].redirect, "manual");
  assert.equal(env.requests[2].url, "https://container/health");
});
test("container failures redact internals and demo deployment cannot send push", async () => {
  const env = environment();
  env.BROKER.getByName = () => ({ fetch() { throw new Error("private issuer material"); } });
  const failure = await handle(new Request(endpoint, { method: "POST" }), env);
  assert.equal(failure.status, 503);
  assert.equal(failure.headers.get("Cache-Control"), "no-store");
  assert.equal(await failure.text(), '{"code":"demo_unavailable"}');
  assert.equal((await handle(new Request(`${origin}/v1/push`, { method: "POST" }), env)).status, 501);
});
test("relay routes are delegated intact to the existing relay handler", async () => {
  const env = environment();
  const socket = new Request(`${origin}/v1/session/ABCDEFGHIJKLMNOP?role=host`, { headers: { Upgrade: "websocket" } });
  const response = new Response("relay result", { status: 402 });
  assert.equal(await handle(socket, env, (request, forwardedEnv) => {
    assert.equal(request, socket); assert.equal(forwardedEnv, env); return response;
  }), response);
  assert.deepEqual(env.names, []);
});

test("account deployments never delegate relay routes or forward broker credentials", async () => {
  const env = { ...environment(), REDLINE_DEMO_SIGNING_SEED: undefined, DEMO_MODE: "account", REDLINE_DEMO_ACCOUNT_KEY: "test-key", REDLINE_DEMO_ACCOUNT_SESSION: "test-session" };
  const localRelay = () => assert.fail("unexpected local relay");
  for (const path of ["/v1/session/ABCDEFGHIJKLMNOP?role=host", "/health", "/v1/push"]) {
    assert.equal((await handle(new Request(origin + path), env, localRelay)).status, 404);
  }
  assert.equal((await handle(new Request(endpoint, { method: "POST" }), env, localRelay)).status, 204);
  assert.equal(env.requests.length, 1);
  assert.equal(env.names[0], "synthetic-mobile-account-v1");
  assert.deepEqual([...env.requests[0].headers], []);
});

test("invalid mode and incomplete account configuration fail closed", async () => {
  for (const config of [
    { DEMO_MODE: "bad" },
    { DEMO_MODE: "account" },
    { DEMO_MODE: "account", REDLINE_DEMO_ACCOUNT_KEY: "test-key" },
    { DEMO_MODE: "account", REDLINE_DEMO_ACCOUNT_SESSION: "test-session" },
  ]) {
    const env = { ...environment(), REDLINE_DEMO_SIGNING_SEED: undefined, ...config };
    const response = await handle(new Request(endpoint, { method: "POST" }), env);
    assert.equal(response.status, 503);
    assert.deepEqual(env.names, []);
  }
});

test("only the selected mode's credentials enter the container and never its command line", () => {
  const secrets = { REDLINE_DEMO_ACCOUNT_KEY: "test-key", REDLINE_DEMO_ACCOUNT_SESSION: "test-session" };
  const account = brokerOptions({ DEMO_MODE: "account", ...secrets });
  assert.deepEqual(account.envVars, secrets);
  assert.ok(account.entrypoint.includes("--relay-url=https://redline-relay.croutonhq.com"));
  assert.ok(account.entrypoint.includes("--max-sessions=1"));
  assert.ok(account.entrypoint.includes("--sessions-per-client=1"));
  assert.ok(account.entrypoint.includes("--lifetime=10m"));
  assert.doesNotMatch(account.entrypoint.join(" "), /test-key|test-session/);
  assert.equal(brokerOptions({ ...environment(), ...secrets }), null);
  assert.equal(brokerOptions({ ...environment(), ...secrets, DEMO_MODE: "account" }), null);
  const beta = brokerOptions(environment());
  assert.deepEqual(beta.envVars, { REDLINE_DEMO_SIGNING_SEED: "beta-seed" });
  assert.ok(beta.entrypoint.includes("--relay-url=" + origin));
  assert.ok(beta.entrypoint.includes("--max-sessions=8"));
  assert.ok(beta.entrypoint.includes("--lifetime=30m"));
});

test("deployment preflight checks routing, credential names and beta verifier", async () => {
  const { validate } = await import("./preflight.js");
  const { readFileSync } = await import("node:fs");
  const config = JSON.parse(readFileSync(new URL("./wrangler.jsonc", import.meta.url), "utf8"));
  const account = { ...config, vars: { ...config.vars, DEMO_MODE: "account" } };
  const beta = { ...config, vars: { ...config.vars, DEMO_MODE: "beta" } };
  const seed = ["REDLINE_DEMO_SIGNING_SEED"];
  const pair = ["REDLINE_DEMO_ACCOUNT_KEY", "REDLINE_DEMO_ACCOUNT_SESSION"];
  validate(account, pair);
  validate(beta, seed);
  assert.throws(() => validate(account, []));
  assert.throws(() => validate(account, [...pair, ...seed]));
  assert.throws(() => validate(beta, pair));
  assert.throws(() => validate({ ...account, routes: [{ pattern: "redline-relay.croutonhq.com", custom_domain: true }] }));
  assert.throws(() => validate({ ...account, vars: { ...account.vars, REDLINE_DEMO_ACCOUNT_KEY: "inline" } }));
  assert.throws(() => validate({ ...beta, vars: { ...beta.vars, ENTITLEMENT_PUBLIC_KEY: "" } }));
  assert.throws(() => validate({ ...beta, vars: { ...beta.vars, ALLOW_UNENTITLED: "true" } }));
});

test("broker image uses the Go version required by the repository", async () => {
  const { readFileSync } = await import("node:fs");
  const read = path => readFileSync(new URL(path, import.meta.url), "utf8");
  const version = read("../../go.mod").match(/^go (\S+)$/m)[1];
  assert.equal(read("Dockerfile").split("\n")[0], `FROM golang:${version}-bookworm AS build`);
});

test("Android uses a separate closed relay with overlapping synthetic leases", async () => {
  const { validate } = await import("./preflight.js");
  const { readFileSync } = await import("node:fs");
  const config = JSON.parse(readFileSync(new URL("./wrangler.android.jsonc", import.meta.url), "utf8"));
  validate(config, ["REDLINE_DEMO_SIGNING_SEED"]);
  const env = { ...config.vars, REDLINE_DEMO_SIGNING_SEED: "sample" };
  const { entrypoint } = brokerOptions(env);
  assert.ok(entrypoint.includes("--relay-url=https://redline-android-demo.croutonhq.com"));
  assert.ok(entrypoint.includes("--sessions-per-client=2"));
  assert.ok(entrypoint.includes("--lifetime=10m"));
  assert.throws(() => validate({ ...config, name: "redline-hq-ios-beta" }));
  assert.throws(() => validate({ ...config, vars: { ...config.vars, DEMO_MODE: "account" } }));
  assert.throws(() => validate({ ...config, vars: { ...config.vars, ALLOW_UNENTITLED: "true" } }));
});
