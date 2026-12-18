/**
 * Redline relay request boundary. Session payloads remain Noise-encrypted end
 * to end. Push is a separate authenticated, content-free wake-hint endpoint.
 */

import { WorkerEntrypoint } from "cloudflare:workers";
import { handlePush } from "./push.js";

export { RelaySession } from "./session.js";

const SESSION_ID_PATTERN = /^[A-Za-z0-9_-]{16,128}$/;
const SID_PATTERN = /^[A-Za-z0-9_-]{43}$/;
const VALID_ROLES = new Set(["host", "client"]);
const ENTITLEMENT_HEADER = "X-Redline-Entitlement";
const INTERNAL_EXP_HEADER = "X-Redline-Internal-Exp";
const INTERNAL_MAX_CLIENTS_HEADER = "X-Redline-Internal-Max-Clients";
const INTERNAL_TOKEN_HASH_HEADER = "X-Redline-Internal-Token-Hash";
const NOT_ENTITLED = Object.freeze({ ok: false, status: 402, code: "not_entitled" });

/**
 * Internal Cloudflare Service Binding entrypoint for the Crouton HQ accounts
 * issuer. Revokes a session by its derived `sid` (`base64url(sha256(session_id))`)
 * without ever exposing the raw `session_id` to the issuer.
 */
export class RelayControl extends WorkerEntrypoint {
  async revokeSession(sid, revokedTokens = []) {
    if (typeof sid !== "string" || !SID_PATTERN.test(sid)) {
      return { ok: false, error: "invalid_sid" };
    }
    const id = this.env.SESSIONS.idFromName(sid);
    return this.env.SESSIONS.get(id).revoke(revokedTokens);
  }
}

export default {
  async fetch(request, env) {
    const url = new URL(request.url);
    if (url.pathname === "/health") {
      return new Response("ok", { headers: { "content-type": "text/plain; charset=utf-8" } });
    }

    if (url.pathname === "/v1/push") return handlePush(request, env);

    const refreshMatch = url.pathname.match(/^\/v1\/session\/([^/]+)\/entitlement$/);
    const socketMatch = url.pathname.match(/^\/v1\/session\/([^/]+)$/);
    if (!refreshMatch && !socketMatch) return new Response("not found", { status: 404 });

    let sessionId;
    try {
      sessionId = decodeURIComponent((refreshMatch || socketMatch)[1]);
    } catch {
      return new Response("invalid session id", { status: 400 });
    }
    if (!SESSION_ID_PATTERN.test(sessionId)) {
      return new Response("invalid session id", { status: 400 });
    }

    const sid = await sidForSession(sessionId);

    if (refreshMatch) {
      if (request.method !== "POST") return new Response("method not allowed", { status: 405 });
      const result = await checkSignedEntitlement(env, request, sessionId);
      if (!result.ok) return jsonError(result.status, result.code);
      const id = env.SESSIONS.idFromName(sid);
      let forwarded = requestWithoutEntitlement(request);
      if (result.claims) forwarded = withInternalHostClaims(forwarded, result.claims);
      return env.SESSIONS.get(id).fetch(forwarded);
    }

    const role = url.searchParams.get("role");
    if (!VALID_ROLES.has(role)) return new Response("role must be host or client", { status: 400 });
    if (request.headers.get("Upgrade") !== "websocket") {
      return new Response("expected a websocket upgrade", { status: 426 });
    }

    let claims = null;
    if (role === "host") {
      const result = await checkEntitlement(env, request, sessionId);
      if (!result.ok) return jsonError(result.status, result.code);
      claims = result.claims;
    }

    const id = env.SESSIONS.idFromName(sid);
    let forwarded = requestWithoutEntitlement(request);
    if (claims) forwarded = withInternalHostClaims(forwarded, claims);
    return env.SESSIONS.get(id).fetch(forwarded);
  },
};

export function requestWithoutEntitlement(request) {
  const cleanURL = new URL(request.url);
  cleanURL.searchParams.delete("entitlement");
  const cleanHeaders = new Headers(request.headers);
  cleanHeaders.delete(ENTITLEMENT_HEADER);
  cleanHeaders.delete(INTERNAL_EXP_HEADER);
  cleanHeaders.delete(INTERNAL_MAX_CLIENTS_HEADER);
  cleanHeaders.delete(INTERNAL_TOKEN_HASH_HEADER);
  const moved = new Request(cleanURL.toString(), request);
  return new Request(moved, { headers: cleanHeaders });
}

export function withInternalHostClaims(request, claims) {
  const headers = new Headers(request.headers);
  headers.set(INTERNAL_EXP_HEADER, String(claims.exp));
  headers.set(INTERNAL_MAX_CLIENTS_HEADER, String(claims.maxClients));
  if (claims.tokenHash) headers.set(INTERNAL_TOKEN_HASH_HEADER, claims.tokenHash);
  return new Request(request, { headers });
}

async function checkEntitlement(env, request, sessionId) {
  const allowUnentitled = String(env.ALLOW_UNENTITLED).toLowerCase() === "true";
  if (allowUnentitled) return { ok: true, claims: null };
  return checkSignedEntitlement(env, request, sessionId);
}

async function checkSignedEntitlement(env, request, sessionId) {
  const publicKeyB64 = env.ENTITLEMENT_PUBLIC_KEY || "";
  const token = request.headers.get(ENTITLEMENT_HEADER);
  if (!publicKeyB64 || !token) return NOT_ENTITLED;
  const result = await verifyEntitlementToken(token, publicKeyB64, sessionId);
  if (!result.ok) return result;
  return { ok: true, claims: { ...result.claims, tokenHash: await sha256Hex(token) } };
}

/** Verify the signature before parsing or inspecting any signed claim byte. */
export async function verifyEntitlementToken(token, publicKeyB64, sessionId) {
  const parts = String(token).split(".");
  if (parts.length !== 2 || !parts[0] || !parts[1]) return NOT_ENTITLED;

  let claimsBytes;
  let signature;
  let publicKeyBytes;
  try {
    claimsBytes = base64ToBytes(parts[0]);
    signature = base64ToBytes(parts[1]);
    publicKeyBytes = base64ToBytes(publicKeyB64);
  } catch {
    return NOT_ENTITLED;
  }
  // Reject non-canonical base64 (missing padding, embedded whitespace, non-zero
  // trailing bits) so every verified token has one unique string representation
  // and cannot evade exact-hash revocation.
  if (bytesToBase64(claimsBytes) !== parts[0] || bytesToBase64(signature) !== parts[1]) {
    return NOT_ENTITLED;
  }

  try {
    const key = await crypto.subtle.importKey(
      "raw",
      publicKeyBytes,
      { name: "Ed25519" },
      false,
      ["verify"],
    );
    if (!(await crypto.subtle.verify("Ed25519", key, signature, claimsBytes))) {
      return NOT_ENTITLED;
    }
  } catch {
    return NOT_ENTITLED;
  }

  let claims;
  try {
    claims = JSON.parse(new TextDecoder().decode(claimsBytes));
  } catch {
    return NOT_ENTITLED;
  }
  if (claims === null || typeof claims !== "object" || Array.isArray(claims)) {
    return NOT_ENTITLED;
  }
  if (typeof claims.exp !== "number" || !Number.isFinite(claims.exp) || claims.exp * 1000 <= Date.now()) {
    return NOT_ENTITLED;
  }
  if (typeof claims.sid !== "string" || claims.sid.length === 0) return NOT_ENTITLED;
  if (!Number.isInteger(claims.max_clients) || claims.max_clients < 1 || claims.max_clients > 25) {
    return NOT_ENTITLED;
  }

  if (claims.sid !== await sidForSession(sessionId)) {
    return { ok: false, status: 402, code: "different_session" };
  }
  return { ok: true, claims: { exp: claims.exp, maxClients: claims.max_clients } };
}

export async function sidForSession(sessionId) {
  const digest = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(sessionId));
  return base64UrlFromBytes(new Uint8Array(digest));
}

export async function sha256Hex(value) {
  const digest = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(value));
  return Array.from(new Uint8Array(digest), (byte) => byte.toString(16).padStart(2, "0")).join("");
}

function bytesToBase64(bytes) {
  let binary = "";
  for (const byte of bytes) binary += String.fromCharCode(byte);
  return btoa(binary);
}

function base64UrlFromBytes(bytes) {
  return bytesToBase64(bytes).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

function base64ToBytes(value) {
  const binary = atob(value);
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i += 1) bytes[i] = binary.charCodeAt(i);
  return bytes;
}

function jsonError(status, code) {
  return new Response(JSON.stringify({ code }), {
    status,
    headers: { "content-type": "application/json" },
  });
}
