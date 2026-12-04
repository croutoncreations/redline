// @vitest-environment jsdom
import { readFileSync } from "node:fs";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
const mock = vi.hoisted(() => ({
  id: "a".repeat(32),
  os: "mac",
  platformFails: false,
}));
vi.mock("wxt/browser", () => ({
  browser: {
    runtime: {
      getPlatformInfo: async () => {
        if (mock.platformFails) throw new Error("Unavailable");
        return { os: mock.os };
      },
      get id() {
        return mock.id;
      },
    },
  },
}));
beforeEach(() => {
  vi.resetModules();
  mock.os = "mac";
  mock.platformFails = false;
  document.documentElement.innerHTML = readFileSync(
    "entrypoints/setup/index.html",
    "utf8",
  );
});
afterEach(() => vi.unstubAllEnvs());
it.each(["chrome", "firefox"])(
  "shows correct %s instructions and extension identity",
  async (browser) => {
    vi.stubEnv("BROWSER", browser);
    mock.id =
      browser === "firefox"
        ? "redline-session-helper@redline.local"
        : "a".repeat(32);
    await import("../entrypoints/setup/main");
    expect(document.getElementById("extension-id")!.textContent).toBe(mock.id);
    expect(document.getElementById("install-command")!.textContent).toContain(
      "--browser " + browser,
    );
    expect(document.getElementById("chromium-hint")!.hidden).toBe(
      browser === "firefox",
    );
    if (browser === "firefox")
      expect(
        document.getElementById("install-command")!.textContent,
      ).not.toContain("--extension-id");
    else
      expect(document.getElementById("install-command")!.textContent).toContain(
        "--extension-id " + mock.id,
      );
    expect(
      document.querySelector<HTMLAnchorElement>("#cli-install")!.href,
    ).toContain("README.md#cli-and-headless-service");
  },
);

it("puts installation links in one row and keeps terminal setup collapsed on macOS", async () => {
  vi.stubEnv("BROWSER", "chrome");
  mock.id = "a".repeat(32);
  await import("../entrypoints/setup/main");
  expect(document.querySelectorAll(".install-links > a").length).toBe(3);
  expect((document.getElementById("advanced") as HTMLDetailsElement).open).toBe(
    false,
  );
  expect(document.getElementById("mac-setup")!.hidden).toBe(false);
  const link = document.getElementById("open-settings") as HTMLAnchorElement;
  expect(link.href).toBe(
    `redline://settings/browser-extension?browser=chrome&extension_id=${mock.id}`,
  );
  const picker = document.getElementById("browser") as HTMLSelectElement;
  picker.value = "chromium";
  picker.dispatchEvent(new Event("change"));
  expect(link.href).toContain("browser=chromium&extension_id=");
  const advanced = document.getElementById("advanced") as HTMLDetailsElement;
  advanced.open = true;
  picker.value = "chrome";
  picker.dispatchEvent(new Event("change"));
  expect(advanced.open).toBe(true);
});
it.each(["linux", "failure"])(
  "resolves %s platform state after a deferred lookup",
  async (platform) => {
    vi.stubEnv("BROWSER", "chrome");
    mock.id = "a".repeat(32);
    let resolve!: (value: { os: string }) => void;
    let reject!: (reason: Error) => void;
    const { browser } = await import("wxt/browser");
    const lookup = vi
      .spyOn(browser.runtime, "getPlatformInfo")
      .mockImplementationOnce(
        () =>
          new Promise((ok, fail) => {
            resolve = ok;
            reject = fail;
          }),
      );
    await import("../entrypoints/setup/main");
    // Change the initial fallback so only a settled platform handler can restore it.
    document.getElementById("mac-setup")!.hidden = false;
    (document.getElementById("advanced") as HTMLDetailsElement).open = false;
    if (platform === "failure") reject(new Error("Unavailable"));
    else resolve({ os: "linux" });
    await vi.waitFor(() => {
      expect(document.getElementById("mac-setup")!.hidden).toBe(true);
      expect(
        (document.getElementById("advanced") as HTMLDetailsElement).open,
      ).toBe(true);
    });
    lookup.mockRestore();
  },
);
it("only builds settings links for supported browsers and valid IDs", async () => {
  const { browserSettingsURL } = await import("../lib/setup");
  for (const [browser, id] of [
    ["safari", "a".repeat(32)],
    ["chrome", "bad&enabled=true"],
    ["firefox", "unknown@elsewhere"],
  ]) {
    expect(() => browserSettingsURL(browser!, id!)).toThrow();
  }
  expect(
    browserSettingsURL("firefox", "redline-session-helper@redline.local"),
  ).toContain(
    "browser=firefox&extension_id=redline-session-helper%40redline.local",
  );
});

it("unsupported Firefox identities cannot break platform setup or produce approval links", async () => {
  vi.stubEnv("BROWSER", "firefox");
  mock.id = "unknown@elsewhere";
  mock.os = "linux";
  await import("../entrypoints/setup/main");
  expect(document.getElementById("mac-setup")!.hidden).toBe(true);
  expect((document.getElementById("advanced") as HTMLDetailsElement).open).toBe(
    true,
  );
  expect(document.getElementById("open-settings")!.hasAttribute("href")).toBe(
    false,
  );
});
