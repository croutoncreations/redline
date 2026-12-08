import fs from "node:fs";
import crypto from "node:crypto";
// Require a deliberate dedicated public key before any deploy can expose the
// broker. The private half is supplied with `wrangler secret put`, never here.
const config = JSON.parse(fs.readFileSync(new URL("./wrangler.jsonc", import.meta.url), "utf8"));
const key = Buffer.from(config.vars.ENTITLEMENT_PUBLIC_KEY, "base64");
if (key.length !== 32 || key.every(value => value === 0) || config.vars.ALLOW_UNENTITLED !== "false") {
  throw new Error("Configure the dedicated demo issuer public key and keep the relay closed before deployment.");
}
const retired = "GvAg4IZvAvBKgx3STrizOwtSLT62TYmMnny+xOq1FlI=";
if (config.vars.ENTITLEMENT_PUBLIC_KEY === retired) throw new Error("Never reuse the retired production issuer.");
crypto.createPublicKey({ key: Buffer.concat([Buffer.from("302a300506032b6570032100", "hex"), key]), format: "der", type: "spki" });
console.log("HQ beta uses its own closed relay and dedicated demo issuer.");
