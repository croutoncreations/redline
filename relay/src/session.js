import { DurableObject } from "cloudflare:workers";

export const CHANNEL_BYTES = 8;
// This is the pre-multiplexing encrypted-frame limit. The host-side wire
// limit is this payload plus CHANNEL_BYTES, so adding a channel never shrinks
// a frame that was valid before multiplexing.
export const MAX_PAYLOAD_BYTES = 1024 * 1024;
export const MAX_HOST_FRAME_BYTES = MAX_PAYLOAD_BYTES + CHANNEL_BYTES;
// Application close code sent to a host displaced by a newer connection for
// the same session. 4409 mirrors the HTTP 409 this used to be.
export const HOST_REPLACED_CLOSE_CODE = 4409;
const TOKEN_HASH_PATTERN = /^[0-9a-f]{64}$/;

export class RelaySession extends DurableObject {
  constructor(ctx, env) {
    super(ctx, env);
    this.ctx = ctx;
    this.env = env;
  }

  async fetch(request) {
    const url = new URL(request.url);
    if (request.method === "POST" && url.pathname.endsWith("/entitlement")) {
      return this.refreshEntitlement(request);
    }

    const role = url.searchParams.get("role");
    if (role === "host") return this.connectHost(request);
    if (role === "client") return this.connectClient();
    return new Response("role must be host or client", { status: 400 });
  }

  async connectHost(request) {
    const claims = this.claimsFromTrustedHeaders(request);
    if (!claims) return jsonError(402, "not_entitled");
    if (claims.tokenHash && await this.isTokenRevoked(claims.tokenHash)) {
      return jsonError(402, "not_entitled");
    }

    // A new host replaces any attached one rather than being refused. A host
    // whose network path vanished without a close frame stays registered
    // until the runtime notices -- observed at 30 to 100 minutes -- and
    // refusing the real desktop's reconnect for that window left phones
    // handshaking into a socket nobody answers. The desktop only redials
    // after its own socket has failed, so a live host is not displaced in
    // normal operation. Claims are checked first so an unentitled caller
    // cannot evict an entitled host.
    this.evictHosts();

    const previousGeneration = await this.ctx.storage.get("hostGeneration");
    const generation = bytesToHex(allocateChannelId(new Set(previousGeneration ? [previousGeneration] : [])));
    await this.storeClaims(claims, generation);

    const { 0: client, 1: server } = new WebSocketPair();
    this.ctx.acceptWebSocket(server, ["host", `host:${generation}`]);
    return new Response(null, { status: 101, webSocket: client });
  }

  // Close every attached host and its phones. Storage is rewritten by the
  // caller's storeClaims with a fresh generation, so the evicted sockets'
  // delayed close callbacks fail clearClaims' generation check and leave the
  // replacement untouched.
  evictHosts() {
    for (const host of this.ctx.getWebSockets("host")) {
      const generation = hostGenerationFromSocket(this.ctx, host);
      if (generation) {
        for (const client of this.clientsForGeneration(generation)) {
          safeClose(client, 1000, "peer disconnected");
        }
      }
      safeClose(host, HOST_REPLACED_CLOSE_CODE, "replaced by a newer host connection");
    }
  }

  async connectClient() {
    const generation = await this.ctx.storage.get("hostGeneration");
    const host = generation ? this.hostForGeneration(generation) : null;
    if (!host) return jsonError(423, "no_host");

    const maxClients = await this.ctx.storage.get("maxClients");
    if (!Number.isInteger(maxClients) || maxClients < 1 || maxClients > 25) {
      return jsonError(503, "session_unavailable");
    }
    const clients = this.clientsForGeneration(generation);
    if (clients.length >= maxClients) return jsonError(409, "too_many_clients");

    const existingChannels = new Set(clients.map((ws) => channelHexFromSocket(this.ctx, ws)));
    const channel = allocateChannelId(existingChannels);
    const channelHex = bytesToHex(channel);
    const { 0: client, 1: server } = new WebSocketPair();
    server.serializeAttachment({ generation, channelHex, closeNotified: false });
    this.ctx.acceptWebSocket(server, [
      "client",
      `generation:${generation}`,
      `client:${generation}:${channelHex}`,
    ]);
    return new Response(null, { status: 101, webSocket: client });
  }

  async refreshEntitlement(request) {
    const generation = await this.ctx.storage.get("hostGeneration");
    if (!generation || !this.hostForGeneration(generation)) return jsonError(423, "no_host");
    const claims = this.claimsFromTrustedHeaders(request);
    if (!claims) return jsonError(402, "not_entitled");
    if (claims.tokenHash && await this.isTokenRevoked(claims.tokenHash)) {
      return jsonError(402, "not_entitled");
    }
    await this.storeClaims(claims, generation);
    return new Response(null, { status: 204 });
  }

  async revoke(revokedTokens = []) {
    const nowMs = Date.now();
    const existing = (await this.ctx.storage.get("revokedTokens")) || {};
    const active = {};
    for (const [hash, exp] of Object.entries(existing)) {
      if (TOKEN_HASH_PATTERN.test(hash) && Number.isFinite(exp) && exp * 1000 > nowMs) {
        active[hash] = exp;
      }
    }
    if (Array.isArray(revokedTokens)) {
      for (const entry of revokedTokens) {
        if (
          entry
          && typeof entry.hash === "string"
          && TOKEN_HASH_PATTERN.test(entry.hash)
          && Number.isFinite(entry.exp)
          && entry.exp * 1000 > nowMs
        ) {
          active[entry.hash] = Math.max(active[entry.hash] ?? 0, entry.exp);
        }
      }
    }
    const currentHash = await this.ctx.storage.get("hostTokenHash");
    const currentExp = await this.ctx.storage.get("exp");
    if (
      typeof currentHash === "string"
      && TOKEN_HASH_PATTERN.test(currentHash)
      && Number.isFinite(currentExp)
      && currentExp * 1000 > nowMs
    ) {
      active[currentHash] = Math.max(active[currentHash] ?? 0, currentExp);
    }

    if (Object.keys(active).length > 0) {
      await this.ctx.storage.put("revokedTokens", active);
    } else {
      await this.ctx.storage.delete("revokedTokens");
    }

    const hosts = this.ctx.getWebSockets("host");
    for (const host of hosts) {
      const generation = hostGenerationFromSocket(this.ctx, host);
      if (generation) {
        for (const client of this.clientsForGeneration(generation)) {
          safeClose(client, 1008, "entitlement revoked");
        }
      }
      safeClose(host, 1008, "entitlement revoked");
    }
    await this.ctx.storage.delete(["exp", "maxClients", "hostGeneration", "hostTokenHash"]);
    await this.ctx.storage.deleteAlarm();
    return { ok: true, disconnectedHosts: hosts.length };
  }

  async isTokenRevoked(tokenHash) {
    const existing = await this.ctx.storage.get("revokedTokens");
    if (!existing || typeof existing !== "object") return false;
    const nowMs = Date.now();
    const active = {};
    let changed = false;
    for (const [hash, exp] of Object.entries(existing)) {
      if (TOKEN_HASH_PATTERN.test(hash) && Number.isFinite(exp) && exp * 1000 > nowMs) {
        active[hash] = exp;
      } else {
        changed = true;
      }
    }
    if (changed) {
      if (Object.keys(active).length > 0) await this.ctx.storage.put("revokedTokens", active);
      else await this.ctx.storage.delete("revokedTokens");
    }
    return Object.prototype.hasOwnProperty.call(active, tokenHash);
  }

  claimsFromTrustedHeaders(request) {
    if (String(this.env.ALLOW_UNENTITLED).toLowerCase() === "true") {
      return { maxClients: selfHostedMaxClients(this.env.MAX_CLIENTS_DEFAULT) };
    }

    const exp = Number(request.headers.get("X-Redline-Internal-Exp"));
    const maxClients = Number(request.headers.get("X-Redline-Internal-Max-Clients"));
    if (!Number.isFinite(exp) || exp <= 0 || !Number.isInteger(maxClients) || maxClients < 1 || maxClients > 25) {
      return null;
    }
    const rawHash = request.headers.get("X-Redline-Internal-Token-Hash");
    const tokenHash = typeof rawHash === "string" && TOKEN_HASH_PATTERN.test(rawHash) ? rawHash : null;
    return { exp, maxClients, ...(tokenHash ? { tokenHash } : {}) };
  }

  async storeClaims(claims, generation) {
    const updates = {
      hostGeneration: generation,
      maxClients: claims.maxClients,
    };
    const removals = [];
    if (claims.exp === undefined) removals.push("exp");
    else updates.exp = claims.exp;
    if (!claims.tokenHash) removals.push("hostTokenHash");
    else updates.hostTokenHash = claims.tokenHash;
    if (removals.length > 0) await this.ctx.storage.delete(removals);
    await this.ctx.storage.put(updates);
    if (claims.exp === undefined) {
      await this.ctx.storage.deleteAlarm();
      return;
    }
    await this.ctx.storage.setAlarm(claims.exp * 1000);
  }

  async webSocketMessage(ws, message) {
    const frame = messageBytes(message);
    const tags = this.ctx.getTags(ws);
    if (tags.includes("host")) {
      if (frame.byteLength < CHANNEL_BYTES) {
        await this.closeMalformedHost(ws, 1002, "host frame missing channel");
        return;
      }
      if (frame.byteLength > MAX_HOST_FRAME_BYTES) {
        await this.closeMalformedHost(ws, 1009, "frame too large");
        return;
      }
      const generation = hostGenerationFromSocket(this.ctx, ws);
      if (!generation) {
        safeClose(ws, 1002, "host generation missing");
        return;
      }
      const channelHex = bytesToHex(frame.subarray(0, CHANNEL_BYTES));
      const client = this.ctx.getWebSockets(`client:${generation}:${channelHex}`)[0];
      if (client) client.send(frame.slice(CHANNEL_BYTES));
      return;
    }

    if (frame.byteLength > MAX_PAYLOAD_BYTES) {
      safeClose(ws, 1009, "frame too large");
      return;
    }
    const generation = clientGenerationFromSocket(this.ctx, ws);
    const host = generation ? this.hostForGeneration(generation) : null;
    if (!host) return;
    const channelHex = channelHexFromSocket(this.ctx, ws);
    if (!channelHex) return;
    host.send(concatBytes(hexToBytes(channelHex), frame));
  }

  async closeMalformedHost(ws, code, reason) {
    const generation = hostGenerationFromSocket(this.ctx, ws);
    safeClose(ws, code, reason);
    if (!generation) return;
    for (const client of this.clientsForGeneration(generation)) {
      safeClose(client, 1000, "peer disconnected");
    }
    await this.clearClaims(generation);
  }

  async webSocketClose(ws) {
    await this.releaseSocket(ws);
  }

  async webSocketError(ws) {
    await this.releaseSocket(ws);
  }

  async releaseSocket(ws) {
    const tags = this.ctx.getTags(ws);
    if (tags.includes("host")) {
      const generation = hostGenerationFromSocket(this.ctx, ws);
      if (!generation) return;
      for (const client of this.clientsForGeneration(generation)) {
        safeClose(client, 1000, "peer disconnected");
      }
      await this.clearClaims(generation);
      return;
    }

    const generation = clientGenerationFromSocket(this.ctx, ws);
    const host = generation ? this.hostForGeneration(generation) : null;
    const channelHex = channelHexFromSocket(this.ctx, ws);
    if (!host || !channelHex) return;

    let attachment = ws.deserializeAttachment() || {};
    if (attachment.closeNotified) return;
    attachment = { ...attachment, closeNotified: true };
    ws.serializeAttachment(attachment);
    try {
      host.send(hexToBytes(channelHex));
    } catch {
      // The owning host is already closing.
    }
  }

  async alarm() {
    const exp = await this.ctx.storage.get("exp");
    if (!Number.isFinite(exp)) return;
    if (exp * 1000 > Date.now()) {
      await this.ctx.storage.setAlarm(exp * 1000);
      return;
    }

    const generation = await this.ctx.storage.get("hostGeneration");
    if (!generation) return;
    const host = this.hostForGeneration(generation);
    if (host) safeClose(host, 1008, "entitlement expired");
    for (const client of this.clientsForGeneration(generation)) {
      safeClose(client, 1008, "entitlement expired");
    }
    await this.clearClaims(generation);
  }

  async clearClaims(generation) {
    if (await this.ctx.storage.get("hostGeneration") !== generation) return false;
    await this.ctx.storage.delete(["exp", "maxClients", "hostGeneration", "hostTokenHash"]);
    await this.ctx.storage.deleteAlarm();
    return true;
  }

  hostForGeneration(generation) {
    return this.ctx.getWebSockets(`host:${generation}`)[0];
  }

  clientsForGeneration(generation) {
    return this.ctx.getWebSockets(`generation:${generation}`);
  }

  async debugStorageDump() {
    return Object.fromEntries(await this.ctx.storage.list());
  }
}

/** Generate a collision-free random identifier. fillRandom is injectable for collision tests. */
export function allocateChannelId(existingChannels, fillRandom = crypto.getRandomValues.bind(crypto)) {
  for (;;) {
    const channel = new Uint8Array(CHANNEL_BYTES);
    fillRandom(channel);
    if (!existingChannels.has(bytesToHex(channel))) return channel;
  }
}

/** Invalid self-host configuration keeps the historical five-client cap. */
export function selfHostedMaxClients(value) {
  const configured = Number(value);
  return Number.isInteger(configured) && configured >= 1 && configured <= 25 ? configured : 5;
}

function hostGenerationFromSocket(ctx, ws) {
  const tag = ctx.getTags(ws).find((value) => value.startsWith("host:"));
  return tag ? tag.slice("host:".length) : null;
}

function clientGenerationFromSocket(ctx, ws) {
  const tag = ctx.getTags(ws).find((value) => value.startsWith("generation:"));
  return tag ? tag.slice("generation:".length) : null;
}

function channelHexFromSocket(ctx, ws) {
  const tag = ctx.getTags(ws).find((value) => value.startsWith("client:"));
  return tag ? tag.slice(tag.lastIndexOf(":") + 1) : null;
}

function messageBytes(message) {
  if (typeof message === "string") return new TextEncoder().encode(message);
  if (message instanceof ArrayBuffer) return new Uint8Array(message);
  return new Uint8Array(message.buffer, message.byteOffset, message.byteLength);
}

function concatBytes(first, second) {
  const combined = new Uint8Array(first.byteLength + second.byteLength);
  combined.set(first, 0);
  combined.set(second, first.byteLength);
  return combined;
}

function bytesToHex(bytes) {
  return Array.from(bytes, (byte) => byte.toString(16).padStart(2, "0")).join("");
}

function hexToBytes(hex) {
  const bytes = new Uint8Array(hex.length / 2);
  for (let i = 0; i < bytes.length; i += 1) bytes[i] = Number.parseInt(hex.slice(i * 2, i * 2 + 2), 16);
  return bytes;
}

function safeClose(socket, code, reason) {
  try {
    socket.close(code, reason);
  } catch {
    // Already closing.
  }
}

function jsonError(status, code) {
  return new Response(JSON.stringify({ code }), {
    status,
    headers: { "content-type": "application/json" },
  });
}
