import { execFileSync } from "node:child_process";
import { mkdir, mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { parse } from "smol-toml";
import { describe, expect, it } from "vitest";
import {
  RETIRED_PRODUCTION_PUBLIC_KEY,
  assertClosedDeployable,
  assertProductionDeployable,
} from "../scripts/production-deploy-preflight.mjs";

describe("deployment configuration", () => {
  it("keeps the default self-host profile open and hosted production closed", async () => {
    const source = await readFile(new URL("../wrangler.toml", import.meta.url), "utf8");
    const config = parse(source);

    expect(config.vars.ALLOW_UNENTITLED).toBe("true");
    expect(config.vars.ENTITLEMENT_PUBLIC_KEY).toBe("");
    expect(config.vars.MAX_CLIENTS_DEFAULT).toBe("5");
    expect(config.routes).toBeUndefined();
    expect(config.durable_objects.bindings).toHaveLength(1);
    expect(config.migrations).toHaveLength(1);

    const production = config.env.production;
    expect(production.vars.ALLOW_UNENTITLED).toBe("false");
    expect(production.vars.ENTITLEMENT_PUBLIC_KEY).toMatch(/\S+/);
    const publicKey = Buffer.from(production.vars.ENTITLEMENT_PUBLIC_KEY, "base64");
    expect(publicKey).toHaveLength(32);
    expect(publicKey.toString("base64")).toBe(production.vars.ENTITLEMENT_PUBLIC_KEY);
    expect(production.vars.MAX_CLIENTS_DEFAULT).toBe("5");
    expect(production.routes).toEqual([
      { pattern: "redline-relay.croutoncreations.com", custom_domain: true },
    ]);
    expect(production.durable_objects.bindings).toHaveLength(1);
    expect(production.migrations).toHaveLength(1);
  });

  it("blocks only the retired production verifier key pending issuer rotation", async () => {
    const source = await readFile(new URL("../wrangler.toml", import.meta.url), "utf8");
    const config = parse(source);
    expect(config.env.production.vars.ENTITLEMENT_PUBLIC_KEY).toBe(RETIRED_PRODUCTION_PUBLIC_KEY);
    expect(() => assertProductionDeployable(config)).toThrow(/retired production entitlement key/);

    const malformed = structuredClone(config);
    malformed.env.production.vars.ENTITLEMENT_PUBLIC_KEY = "merely-nonempty";
    expect(() => assertProductionDeployable(malformed)).toThrow(/canonical base64/);

    const replacement = structuredClone(config);
    replacement.env.production.vars.ENTITLEMENT_PUBLIC_KEY = Buffer.alloc(32, 7).toString("base64");
    expect(() => assertProductionDeployable(replacement)).not.toThrow();
  });

  it("keeps the Crouton HQ relays closed, on their own routes and keys", async () => {
    const config = parse(await readFile(new URL("../wrangler.toml", import.meta.url), "utf8"));
    const staging = config.env.hq_staging;
    const hq = config.env.hq;
    expect(staging.account_id).toBe("98a4c025049f138b40b32a83d52a088c");
    expect(hq.account_id).toBe("98a4c025049f138b40b32a83d52a088c");
    expect(staging.routes).toEqual([{ pattern: "redline-relay.croutonhq.online", custom_domain: true }]);
    expect(hq.routes).toEqual([{ pattern: "redline-relay.croutonhq.com", custom_domain: true }]);
    for (const env of [staging, hq]) {
      expect(env.vars.ALLOW_UNENTITLED).toBe("false");
      expect(env.durable_objects.bindings).toEqual([{ name: "SESSIONS", class_name: "RelaySession" }]);
      expect(env.migrations).toHaveLength(1);
      expect(env.workers_dev).toBe(false);
    }
    expect(() => assertClosedDeployable(config, "hq_staging")).not.toThrow();
    expect(() => assertClosedDeployable(config, "hq")).not.toThrow();

    const empty = structuredClone(config);
    empty.env.hq.vars.ENTITLEMENT_PUBLIC_KEY = "";
    expect(() => assertClosedDeployable(empty, "hq")).toThrow(/requires an entitlement public key/);

    const shared = structuredClone(config);
    shared.env.hq.vars.ENTITLEMENT_PUBLIC_KEY = staging.vars.ENTITLEMENT_PUBLIC_KEY;
    expect(() => assertClosedDeployable(shared, "hq")).toThrow(/must not share its entitlement key/);

    const open = structuredClone(config);
    open.env.hq_staging.vars.ALLOW_UNENTITLED = "true";
    expect(() => assertClosedDeployable(open, "hq_staging")).toThrow(/must require entitlements/);
    expect(() => assertClosedDeployable(config, "self-hosted")).toThrow(/unknown hosted relay environment/);
  });

  it("runs the preflight before every hosted deploy script invokes Wrangler", async () => {
    const pkg = JSON.parse(await readFile(new URL("../package.json", import.meta.url), "utf8"));
    expect(pkg.scripts["deploy:hq-staging"]).toBe("node scripts/production-deploy-preflight.mjs hq_staging && wrangler deploy --env hq_staging");
    expect(pkg.scripts["deploy:hq"]).toBe("node scripts/production-deploy-preflight.mjs hq && wrangler deploy --env hq");
  });

  it("runs the production preflight before npm deploy invokes Wrangler", async () => {
    const pkg = JSON.parse(await readFile(new URL("../package.json", import.meta.url), "utf8"));
    expect(pkg.scripts.deploy).toBe(
      "node scripts/production-deploy-preflight.mjs && wrangler deploy --env production",
    );
  });
});

describe("Firebase secret scan", () => {
  it.each(["untracked", "google-services.json", "nested/google-services.json", "account.json", "binary.json"])("checks tracked files without printing secrets: %s", async (fixture) => {
    const directory = await mkdtemp(join(tmpdir(), "redline-firebase-scan-"));
    const script = fileURLToPath(new URL("../../scripts/check-no-firebase-secrets.sh", import.meta.url));
    const secret = "-----BEGIN" + " PRIVATE KEY-----throwaway-not-a-key";
    try {
      const run = (command, args) => execFileSync(command, args, { cwd: directory, encoding: "utf8", stdio: "pipe" });
      run("git", ["init", "--quiet"]);
      await writeFile(join(directory, "clean.txt"), "not a credential\n");
      run("git", ["add", "clean.txt"]);
      await writeFile(join(directory, "google-services.json"), "{}\n");
      await mkdir(join(directory, "nested"));
      await writeFile(join(directory, "nested/google-services.json"), "{}\n");
      await writeFile(join(directory, "account.json"), JSON.stringify({ private_key: secret }));
      await writeFile(join(directory, "binary.json"), "\0" + JSON.stringify({ private_key: secret }));
      if (fixture !== "untracked") run("git", ["add", fixture]);
      if (fixture === "untracked") {
        expect(run("bash", [script])).toBe("");
      } else {
        let failure;
        try { run("bash", [script]); } catch (error) { failure = error; }
        expect(failure?.status).toBe(1);
        expect(failure?.stderr).toContain("Firebase check failed");
        expect(failure?.stderr.includes(secret)).toBe(false);
      }
    } finally {
      await rm(directory, { recursive: true, force: true });
    }
  });
});
