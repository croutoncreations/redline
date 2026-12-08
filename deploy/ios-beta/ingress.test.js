import { test } from "node:test";
import assert from "node:assert/strict";
import { handle } from "./ingress.js";

const origin = "https://redline-relay.croutonhq.com";
const endpoint = `${origin}/v1/mobile/demo/session`;
function environment() {
  const requests = [], names = [];
  return { requests, names, PUBLIC_ORIGIN: origin, BROKER: { getByName(name) {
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
