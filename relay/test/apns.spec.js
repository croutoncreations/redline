import { beforeAll, afterEach, describe, expect, it, vi } from "vitest";
import { sendAPNs, iosPayload } from "../src/apns.js";

let env, publicKey;
const token = "ab".repeat(32);
function body(provider = "apns") { return { provider, platform: "ios", token, hint: { delivery_id: 42, kind: "reset" } }; }
beforeAll(async () => {
  const key = await crypto.subtle.generateKey({ name: "ECDSA", namedCurve: "P-256" }, true, ["sign", "verify"]);
  publicKey = key.publicKey;
  const encoded = btoa(String.fromCharCode(...new Uint8Array(await crypto.subtle.exportKey("pkcs8", key.privateKey))));
  env = { APNS_AUTH_KEY_P8: `-----BEGIN PRIVATE KEY-----\n${encoded}\n-----END PRIVATE KEY-----`,
    APNS_KEY_ID: "TESTKEY001", APNS_TEAM_ID: "TESTTEAM01", APNS_TOPIC: "com.example.redline" };
});
afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks(); });

describe("APNs visible-alert transport", () => {
  it("signs a valid ES256 token and sends only a generic alert to the fixed APNs host", async () => {
    const upstream = vi.fn(async () => new Response(null, { status: 200 })); vi.stubGlobal("fetch", upstream);
    expect((await sendAPNs(body(), env)).status).toBe(202);
    const [url, request] = upstream.mock.calls[0];
    expect(url).toBe(`https://api.push.apple.com/3/device/${token}`);
    expect(request.redirect).toBe("manual");
    expect(request.headers["apns-push-type"]).toBe("alert");
    expect(request.headers["apns-priority"]).toBe("10");
    const jwt = request.headers.authorization.slice(7).split(".");
    const decode = value => Uint8Array.from(atob(value.replace(/-/g, "+").replace(/_/g, "/")), c => c.charCodeAt(0));
    expect(JSON.parse(new TextDecoder().decode(decode(jwt[0])))).toEqual({ alg: "ES256", kid: env.APNS_KEY_ID });
    expect(await crypto.subtle.verify({ name: "ECDSA", hash: "SHA-256" }, publicKey, decode(jwt[2]), new TextEncoder().encode(jwt.slice(0, 2).join(".")))).toBe(true);
    const payload = JSON.parse(request.body);
    expect(payload.aps["mutable-content"]).toBe(1);
    expect(payload.aps.alert.body).toContain("Open the app");
    expect(payload.delivery_id).toBe("42");
    expect(Object.keys(payload).sort()).toEqual(["aps", "delivery_id", "kind", "type"]);
  });
  it("keeps sandbox tokens on the sandbox APNs endpoint", async () => {
    const upstream = vi.fn(async () => new Response(null, { status: 200 })); vi.stubGlobal("fetch", upstream);
    await sendAPNs(body("apns_sandbox"), env);
    expect(upstream.mock.calls[0][0]).toBe(`https://api.sandbox.push.apple.com/3/device/${token}`);
  });
  it.each([302, 400, 403, 410, 429, 503])("redacts upstream errors and never follows redirects (%i)", async status => {
    const upstream = vi.fn(async () => new Response(`secret ${token}`, { status, headers: { location: "https://evil.example.com" } })); vi.stubGlobal("fetch", upstream);
    const result = await sendAPNs(body(), env);
    expect(result.status).toBe(status === 410 ? 410 : status === 429 || status === 503 ? 503 : 502);
    expect(await result.text()).not.toContain(token);
    expect(upstream).toHaveBeenCalledTimes(1);
  });
  it("fails closed without configuration or with a non-token path", async () => {
    const upstream = vi.fn(); vi.stubGlobal("fetch", upstream);
    expect((await sendAPNs(body(), {})).status).toBe(501);
    expect((await sendAPNs({ ...body(), token: "../other" }, env)).status).toBe(400);
    expect(upstream).not.toHaveBeenCalled();
  });
  it("does not include event content or credentials in the APNs payload", () => {
    expect(JSON.stringify(iosPayload({ delivery_id: 7, kind: "job", title: "private", message: "secret" }))).not.toMatch(/private|secret/);
  });
});
