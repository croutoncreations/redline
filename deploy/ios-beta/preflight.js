import fs from "node:fs";
import crypto from "node:crypto";
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { brokerOptions, origin } from "./deployment.js";

export function validate(config, secretNames) {
  const vars = config.vars;
  if (config.name !== "redline-hq-ios-beta" || vars.PUBLIC_ORIGIN !== origin || config.routes?.length !== 1 ||
      config.routes[0].pattern !== new URL(origin).hostname || config.routes[0].custom_domain !== true ||
      config.workers_dev !== false || config.preview_urls !== false || vars.ALLOW_UNENTITLED !== "false") {
    throw new Error("Only the dedicated, closed demo deployment is permitted.");
  }
  if (!["account", "beta"].includes(vars.DEMO_MODE) || Object.keys(vars).some(name => name.startsWith("REDLINE_DEMO_"))) {
    throw new Error("Choose account or beta mode and use runtime secrets only.");
  }
  if (secretNames) {
    const present = Object.fromEntries(secretNames.map(name => [name, "present"]));
    if (!brokerOptions({ ...present, DEMO_MODE: vars.DEMO_MODE })) {
      throw new Error("Wrong demo secrets. Configure only the account key and session, or only the beta signing seed.");
    }
  }
  if (vars.DEMO_MODE === "account") return;

  const key = Buffer.from(vars.ENTITLEMENT_PUBLIC_KEY || "", "base64");
  if (key.length !== 32 || key.every(value => value === 0)) throw new Error("Configure the dedicated beta issuer public key.");
  const retired = "GvAg4IZvAvBKgx3STrizOwtSLT62TYmMnny+xOq1FlI=";
  if (vars.ENTITLEMENT_PUBLIC_KEY === retired) throw new Error("Never reuse the retired production issuer.");
  crypto.createPublicKey({ key: Buffer.concat([Buffer.from("302a300506032b6570032100", "hex"), key]), format: "der", type: "spki" });
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const config = JSON.parse(fs.readFileSync(new URL("./wrangler.jsonc", import.meta.url), "utf8"));
  validate(config);
  if (process.argv.includes("--remote")) {
    const entries = JSON.parse(execFileSync("wrangler", ["secret", "list", "--format", "json"], { encoding: "utf8" }));
    validate(config, entries.map(entry => entry.name));
  }
  console.log("Demo broker configuration checked for " + config.vars.DEMO_MODE + " mode.");
}
