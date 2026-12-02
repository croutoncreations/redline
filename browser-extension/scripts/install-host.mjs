#!/usr/bin/env node
// Register only the explicitly named extension. Never read credentials here.
import { mkdir, writeFile, chmod, access, realpath } from "node:fs/promises";
import { homedir, platform } from "node:os";
import { resolve, join } from "node:path";
import { fileURLToPath } from "node:url";
import { parseArgs } from "node:util";

export async function install(
  values,
  { home = homedir(), os = platform() } = {},
) {
  const browser = values.browser;
  const id =
    values["extension-id"] ??
    (browser === "firefox" ? "redline-session-helper@redline.local" : "");
  if (
    !["chrome", "chromium", "firefox"].includes(browser) ||
    !values.config ||
    (browser !== "firefox" && !/^[a-p]{32}$/.test(id)) ||
    (browser === "firefox" && id !== "redline-session-helper@redline.local")
  ) {
    throw new Error(
      "Usage: npm run install:host -- --browser chrome|chromium|firefox --config /absolute/redline.yaml [--extension-id CHROME_ID] [--binary PATH] [--secrets-dir PATH]",
    );
  }
  if (!["darwin", "linux"].includes(os))
    throw new Error("Host installation currently supports macOS and Linux.");
  const root = fileURLToPath(new URL("..", import.meta.url));
  const config = await realpath(resolve(values.config));
  const binary = await realpath(
    resolve(values.binary ?? join(root, ".output/redline-browser-host")),
  );
  await access(binary);
  const hostName = "ai.redline.session_helper";
  const hostDirectory = join(
    home,
    ".local",
    "share",
    "redline",
    "browser-hosts",
    browser,
  );
  await mkdir(hostDirectory, { recursive: true, mode: 0o700 });
  await chmod(hostDirectory, 0o700);
  const wrapper = join(hostDirectory, "launch");
  const quote = (value) => "'" + value.replaceAll("'", "'\\''") + "'";
  const environment = values["secrets-dir"]
    ? `export REDLINE_SECRETS_DIR=${quote(resolve(values["secrets-dir"]))}\n`
    : "";
  await writeFile(
    wrapper,
    `#!/bin/sh\n${environment}exec ${quote(binary)} --config ${quote(config)} "$@"\n`,
    { mode: 0o700 },
  );
  await chmod(wrapper, 0o700);
  const locations =
    os === "darwin"
      ? {
          chrome:
            "Library/Application Support/Google/Chrome/NativeMessagingHosts",
          chromium: "Library/Application Support/Chromium/NativeMessagingHosts",
          firefox: "Library/Application Support/Mozilla/NativeMessagingHosts",
        }
      : {
          chrome: ".config/google-chrome/NativeMessagingHosts",
          chromium: ".config/chromium/NativeMessagingHosts",
          firefox: ".mozilla/native-messaging-hosts",
        };
  const directory = join(home, locations[browser]);
  await mkdir(directory, { recursive: true, mode: 0o700 });
  const manifest = {
    name: hostName,
    description: "Redline local API credit session helper",
    path: wrapper,
    type: "stdio",
    ...(browser === "firefox"
      ? { allowed_extensions: [id] }
      : { allowed_origins: [`chrome-extension://${id}/`] }),
  };
  const destination = join(directory, `${hostName}.json`);
  await writeFile(destination, JSON.stringify(manifest, null, 2) + "\n", {
    mode: 0o600,
  });
  await chmod(destination, 0o600);
  return { destination, wrapper };
}

if (
  process.argv[1] &&
  fileURLToPath(import.meta.url) === resolve(process.argv[1])
) {
  try {
    const { values } = parseArgs({
      options: {
        browser: { type: "string" },
        "extension-id": { type: "string" },
        config: { type: "string" },
        binary: { type: "string" },
        "secrets-dir": { type: "string" },
      },
    });

    const { destination } = await install(values);
    console.log(`Registered Redline local helper: ${destination}`);
    console.log("Reload the extension, then choose Check sessions.");
  } catch (error) {
    console.error(error.message);
    process.exitCode = 1;
  }
}
