import { readFile } from "node:fs/promises";
import { pathToFileURL } from "node:url";
import { parse } from "smol-toml";

// This verifier predates the coordinated issuer cutover and is intentionally
// unusable for a new production deployment. The corresponding private key
// must not be recreated or placed in this repository.
export const RETIRED_PRODUCTION_PUBLIC_KEY = "GvAg4IZvAvBKgx3STrizOwtSLT62TYmMnny+xOq1FlI=";

// Hosted (closed) environments a deploy script may target. Each must be closed, carry a valid verifier key, and have
// its own route and key, so a staging token can never open the production relay.
export const CLOSED_ENVIRONMENTS = ["production", "hq_staging", "hq"];

export function assertClosedDeployable(config, envName) {
  if (!CLOSED_ENVIRONMENTS.includes(envName)) throw new Error(`unknown hosted relay environment: ${envName}`);
  const env = config?.env?.[envName];
  const vars = env?.vars;
  if (vars?.ALLOW_UNENTITLED !== "false") {
    throw new Error(`${envName} relay must require entitlements`);
  }
  const publicKey = vars.ENTITLEMENT_PUBLIC_KEY;
  if (typeof publicKey !== "string" || publicKey.trim() === "") {
    throw new Error(`${envName} relay requires an entitlement public key`);
  }
  const decoded = Buffer.from(publicKey, "base64");
  if (decoded.byteLength !== 32 || decoded.toString("base64") !== publicKey) {
    throw new Error(`${envName} entitlement public key must be canonical base64 for 32 bytes`);
  }
  if (publicKey === RETIRED_PRODUCTION_PUBLIC_KEY) {
    throw new Error(`${envName} deploy blocked: retired production entitlement key is still configured`);
  }
  if (!env.routes?.length) throw new Error(`${envName} relay needs its own route`);
  for (const other of CLOSED_ENVIRONMENTS) {
    if (other === envName) continue;
    const otherEnv = config.env?.[other];
    if (otherEnv?.vars?.ENTITLEMENT_PUBLIC_KEY === publicKey) throw new Error(`${envName} must not share its entitlement key with ${other}`);
    const patterns = new Set((otherEnv?.routes ?? []).map((r) => r.pattern));
    if (env.routes.some((r) => patterns.has(r.pattern))) throw new Error(`${envName} must not share a route with ${other}`);
  }
}

export function assertProductionDeployable(config) {
  assertClosedDeployable(config, "production");
}

async function main() {
  const source = await readFile(new URL("../wrangler.toml", import.meta.url), "utf8");
  assertClosedDeployable(parse(source), process.argv[2] ?? "production");
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  main().catch((error) => {
    console.error(error.message);
    process.exitCode = 1;
  });
}
