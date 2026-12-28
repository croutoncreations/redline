import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const output = process.argv[2];
const repository = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
if (!output || !path.isAbsolute(output)) throw new Error("Pass an absolute private seed path outside the checkout.");
fs.mkdirSync(path.dirname(output), { recursive: true, mode: 0o700 });
const directory = fs.realpathSync(path.dirname(output));
if (directory === repository || directory.startsWith(repository + path.sep)) throw new Error("Keep the private issuer outside the checkout.");
const seed = crypto.randomBytes(32);
const privateKey = crypto.createPrivateKey({ key: Buffer.concat([Buffer.from("302e020100300506032b657004220420", "hex"), seed]), type: "pkcs8", format: "der" });
const publicKey = crypto.createPublicKey(privateKey).export({ type: "spki", format: "der" }).subarray(-32);
// Fail rather than rotate/overwrite an existing issuer by accident.
fs.writeFileSync(output, seed.toString("base64") + "\n", { mode: 0o600, flag: "wx" });
console.log(`ENTITLEMENT_PUBLIC_KEY=${publicKey.toString("base64")}`);
