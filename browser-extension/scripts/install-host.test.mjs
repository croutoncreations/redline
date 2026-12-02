import { test } from "node:test";
import assert from "node:assert/strict";
import {
  mkdtemp,
  writeFile,
  readFile,
  realpath,
  rm,
  stat,
} from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { execFileSync } from "node:child_process";
import { install } from "./install-host.mjs";

test("registers browser allowlists, private files and safely quoted launchers", async () => {
  const home = await mkdtemp(join(tmpdir(), "redline-extension-"));
  try {
    const binary = join(home, "host ' with $(ignored) spaces");
    const config = join(home, "config ' $(ignored).yaml");
    await writeFile(config, "synthetic configuration");
    await writeFile(
      binary,
      "#!/usr/bin/env node\nconsole.log(JSON.stringify(process.argv.slice(2)))\n",
      { mode: 0o700 },
    );
    const id = "a".repeat(32);
    for (const browser of ["chrome", "chromium", "firefox"]) {
      for (const os of ["darwin", "linux"]) {
        const result = await install(
          {
            browser,
            config,
            binary,
            "extension-id": browser === "firefox" ? undefined : id,
          },
          { home, os },
        );
        const manifest = JSON.parse(await readFile(result.destination, "utf8"));
        assert.equal(manifest.name, "ai.redline.session_helper");
        assert.equal(manifest.path, result.wrapper);
        if (browser === "firefox") {
          assert.deepEqual(manifest.allowed_extensions, [
            "redline-session-helper@redline.local",
          ]);
          assert.equal(manifest.allowed_origins, undefined);
        } else {
          assert.deepEqual(manifest.allowed_origins, [
            `chrome-extension://${id}/`,
          ]);
          assert.equal(manifest.allowed_extensions, undefined);
        }
        assert.equal((await stat(result.destination)).mode & 0o777, 0o600);
        assert.equal((await stat(result.wrapper)).mode & 0o777, 0o700);
        const args = JSON.parse(
          execFileSync(result.wrapper, ["chrome-extension://origin/"], {
            encoding: "utf8",
          }),
        );
        assert.deepEqual(args, [
          "--config",
          await realpath(config),
          "chrome-extension://origin/",
        ]);
      }
    }
  } finally {
    await rm(home, { recursive: true, force: true });
  }
});
test("rejects wildcard callers and unsupported platforms before writing", async () => {
  await assert.rejects(
    install({ browser: "chrome", config: "/unused", "extension-id": "*" }),
    /Usage/,
  );
  await assert.rejects(
    install({ browser: "firefox", config: "/unused", "extension-id": "*" }),
    /Usage/,
  );
  await assert.rejects(
    install(
      { browser: "firefox", config: "/unused" },
      { home: "/unused", os: "win32" },
    ),
    /macOS and Linux/,
  );
});
