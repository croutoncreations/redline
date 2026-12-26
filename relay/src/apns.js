// APNs gets only a generic visible alert and an opaque delivery cursor. Private
// notification text is fetched by the phone over its authenticated Noise route.
let cached;
const genericAlert = { title: "Redline", body: "A Redline update is available. Open the app to view it." };

export function iosPayload(hint) {
  return {
    aps: { alert: genericAlert, "mutable-content": 1, sound: "default", category: "REDLINE_UPDATE", "thread-id": "redline" },
    type: "wake", delivery_id: String(hint.delivery_id), kind: hint.kind,
  };
}

export async function sendAPNs(body, env) {
  if (!env.APNS_AUTH_KEY_P8 || !/^[A-Z0-9]{10}$/.test(env.APNS_KEY_ID || "") ||
      !/^[A-Z0-9]{10}$/.test(env.APNS_TEAM_ID || "") ||
      !/^[A-Za-z0-9.-]{3,200}$/.test(env.APNS_TOPIC || "")) return result(501, "push_not_configured");
  if (body.platform !== "ios" || !/^(?:[a-fA-F0-9]{2}){32,128}$/.test(body.token)) return result(400, "invalid_request");
  const origin = body.provider === "apns_sandbox" ? "https://api.sandbox.push.apple.com" : "https://api.push.apple.com";
  try {
    const token = await authorization(env);
    const response = await fetch(`${origin}/3/device/${body.token}`, {
      method: "POST", redirect: "manual",
      headers: {
        authorization: `bearer ${token}`, "apns-topic": env.APNS_TOPIC,
        "apns-push-type": "alert", "apns-priority": "10",
        "apns-expiration": String(Math.floor(Date.now() / 1000) + 3600),
        "apns-collapse-id": `redline-${body.hint.delivery_id}`, "content-type": "application/json",
      },
      body: JSON.stringify(iosPayload(body.hint)),
    });
    if (response.status === 200) return result(202);
    if (response.status === 410) return result(410, "unregistered");
    if (response.status === 429 || response.status >= 500) return result(503, "push_upstream_unavailable");
    // Do not reflect APNs bodies or redirect a device token/JWT anywhere.
    if (response.status === 403) { cached = undefined; return result(502, "push_upstream_auth"); }
    return result(502, "push_upstream_error");
  } catch { return result(502, "push_upstream_error"); }
}

async function authorization(env) {
  if (cached?.key === env.APNS_AUTH_KEY_P8 && cached.id === env.APNS_KEY_ID &&
      cached.team === env.APNS_TEAM_ID && Date.now() < cached.until) return cached.token;
  const raw = env.APNS_AUTH_KEY_P8.match(/^-----BEGIN PRIVATE KEY-----\s+([A-Za-z0-9+/=\s]+)-----END PRIVATE KEY-----\s*$/);
  if (!raw) throw new Error("invalid APNs configuration");
  const bytes = Uint8Array.from(atob(raw[1].replace(/\s/g, "")), x => x.charCodeAt(0));
  const key = await crypto.subtle.importKey("pkcs8", bytes, { name: "ECDSA", namedCurve: "P-256" }, false, ["sign"]);
  const header = encode(new TextEncoder().encode(JSON.stringify({ alg: "ES256", kid: env.APNS_KEY_ID })));
  const claims = encode(new TextEncoder().encode(JSON.stringify({ iss: env.APNS_TEAM_ID, iat: Math.floor(Date.now() / 1000) })));
  const input = `${header}.${claims}`;
  const signature = await crypto.subtle.sign({ name: "ECDSA", hash: "SHA-256" }, key, new TextEncoder().encode(input));
  const token = `${input}.${encode(new Uint8Array(signature))}`;
  cached = { key: env.APNS_AUTH_KEY_P8, id: env.APNS_KEY_ID, team: env.APNS_TEAM_ID, token, until: Date.now() + 45*60*1000 };
  return token;
}
function encode(bytes) { return btoa(String.fromCharCode(...bytes)).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, ""); }
function result(status, code) { return Response.json(code ? { code } : { ok: true }, { status }); }
