import { brokerOptions } from "./deployment.js";
const SESSION = "/v1/mobile/demo/session";
const HEALTH = "/v1/mobile/demo/health";

export async function handle(request, env, relayFetch) {
  const url = new URL(request.url);
  if (url.origin !== env.PUBLIC_ORIGIN) return problem(421, "untrusted_host");
  if (!brokerOptions(env)) return problem(503, "demo_unavailable");
  const account = env.DEMO_MODE === "account";
  if (url.pathname !== SESSION && url.pathname !== HEALTH) {
    if (account) return problem(404, "not_found");
    // Hosted synthetic demos do not register push tokens or need a push bearer.
    if (url.pathname === "/v1/push") return problem(501, "push_not_configured");
    return relayFetch(request, env);
  }
  if (url.search) return problem(404, "not_found");
  const origin = request.headers.get("Origin");
  if (origin && origin !== env.PUBLIC_ORIGIN) return problem(403, "origin_refused");
  if (url.pathname === HEALTH ? request.method !== "GET" : !["POST", "DELETE"].includes(request.method)) {
    return problem(405, "method_not_allowed");
  }
  // One fixed DO name: public input can never allocate another broker container.
  // Cloudflare overwrites CF-Connecting-IP at its external request boundary.
  const headers = new Headers();
  if (request.headers.has("CF-Connecting-IP")) headers.set("CF-Connecting-IP", request.headers.get("CF-Connecting-IP"));
  if (request.headers.has("Authorization")) headers.set("Authorization", request.headers.get("Authorization"));
  const path = url.pathname === HEALTH ? "/health" : SESSION;
  const forwarded = new Request(`https://container${path}`, {
    method: request.method, headers,
    body: request.method === "POST" ? request.body : undefined,
    // Never follow a redirect with the release credential. Workers supports
    // manual mode without an additional runtime compatibility flag.
    redirect: "manual",
  });
  try { return await env.BROKER.getByName(account ? "synthetic-mobile-account-v1" : "synthetic-mobile-beta-v1").fetch(forwarded); }
  catch { return problem(503, "demo_unavailable"); }
}
export function problem(status, code) {
  return Response.json({ code }, { status, headers: { "Cache-Control": "no-store", "Referrer-Policy": "no-referrer" } });
}
