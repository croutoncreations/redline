// @vitest-environment jsdom
import { readFileSync } from "node:fs";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
const mock = vi.hoisted(() => ({ id: "a".repeat(32) }));
vi.mock("wxt/browser", () => ({
  browser: {
    runtime: {
      get id() {
        return mock.id;
      },
    },
  },
}));
beforeEach(() => {
  vi.resetModules();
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
