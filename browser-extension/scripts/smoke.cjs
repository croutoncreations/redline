const { chromium, expect } = require("@playwright/test");
const fs = require("fs");
const path = require("path");
const os = require("os");
(async () => {
  const source = path.resolve(__dirname, "../.output/chrome-mv3");
  // A random unpacked path gets a fresh extension ID. An installed real host
  // cannot allowlist this test copy, so the smoke test cannot read real accounts.
  const extension = fs.mkdtempSync(
    path.join(os.tmpdir(), "redline-extension-smoke-"),
  );
  fs.cpSync(source, extension, { recursive: true });
  const dir = path.resolve(
    __dirname,
    "../../.artifacts/proof-of-work/browser-extension",
  );
  fs.mkdirSync(dir, { recursive: true });
  const context = await chromium.launchPersistentContext("", {
    channel: "chromium",
    headless: true,
    args: [
      `--disable-extensions-except=${extension}`,
      `--load-extension=${extension}`,
    ],
  });
  try {
    let worker =
      context.serviceWorkers()[0] ||
      (await context.waitForEvent("serviceworker"));
    const id = new URL(worker.url()).host;
    const page = await context.newPage();
    await page.setViewportSize({ width: 420, height: 720 });
    const errors = [];
    page.on("pageerror", (e) => errors.push(e.message));
    await page.goto(`chrome-extension://${id}/popup.html`);
    await expect(page.locator("#onboarding")).toBeVisible();
    await expect(
      page.getByRole("link", { name: "Get Redline", exact: true }),
    ).toHaveAttribute(
      "href",
      "https://github.com/croutoncreations/redline/releases/latest",
    );
    const opened = context.waitForEvent("page");
    await page
      .getByRole("link", { name: "Connect local helper", exact: true })
      .click();
    const guide = await opened;
    await guide.waitForLoadState();
    await expect(guide.locator("#extension-id")).toHaveText(id);
    await expect(guide.locator("#install-command")).toContainText(
      `--extension-id ${id}`,
    );
    await expect(
      guide.getByRole("heading", { name: "Install and open Redline" }),
    ).toBeVisible();
    await expect(guide.locator("#cli-install")).toHaveAttribute(
      "href",
      "https://github.com/croutoncreations/redline/blob/main/README.md#cli-and-headless-service-macos-linux-windows",
    );
    // Render the macOS path on isolated Chromium/Linux; no custom URL is opened.
    await guide.evaluate(() => {
      document.getElementById("mac-setup").hidden = false;
      document.getElementById("advanced").open = false;
    });
    await expect(guide.locator("#open-settings")).toHaveAttribute(
      "href",
      `redline://settings/browser-extension?browser=chrome&extension_id=${id}`,
    );
    for (const width of [780, 420]) {
      await guide.setViewportSize({ width, height: 1000 });
      const buttons = await guide.locator(".install-links a").all();
      const boxes = await Promise.all(
        buttons.map((button) => button.boundingBox()),
      );
      if (boxes.some((box) => !box || Math.abs(box.y - boxes[0].y) > 1))
        throw new Error("Install buttons must share a row");
    }
    await guide.setViewportSize({ width: 780, height: 1000 });
    await guide.screenshot({
      path: path.join(dir, "onboarding-guide.png"),
      fullPage: true,
    });
    await guide.close();
    await page.screenshot({
      path: path.join(dir, "setup-error.png"),
      fullPage: true,
    });
    console.log(
      "PASS actual Chromium popup introduces Redline; included setup guide uses this extension ID",
    );
    // Exercise the compiled popup with an explicitly mocked, metadata-only worker
    // transport. Provider login and native host behavior are verified separately.
    await page.addInitScript(() => {
      const account = {
        id: "claude-work",
        label: "Work Console",
        vendor: "anthropic",
        organization: "a1111111-1111-4111-8111-111111111111",
        status: "expired",
        external: false,
        disabled: false,
      };
      const state = {
        accounts: [account],
        candidates: [
          {
            token: "opaque-fixture",
            vendor: "openai",
            organization: "org-demo",
            name: "Demo organization",
            matches: [],
          },
        ],
        busy: false,
        message:
          "Dashboard verified. Review the organization below to save its session.",
        error: "",
      };
      chrome.runtime.sendMessage = async (message) => {
        if (message.action === "add") {
          state.message = "Account added. Restart Redline to begin monitoring.";
          state.candidates = [];
        }
        return structuredClone(state);
      };
    });
    await page.reload();
    await page.getByText("Session expired", { exact: true }).waitFor();
    await page
      .getByRole("button", { name: "Add account & save session" })
      .waitFor();
    await page.getByLabel("Account ID").fill("openai-review");
    await page.waitForTimeout(1100);
    if ((await page.getByLabel("Account ID").inputValue()) !== "openai-review")
      throw new Error("polling lost edits");
    await page.screenshot({
      path: path.join(dir, "organization-review.png"),
      fullPage: true,
    });
    await page
      .getByRole("button", { name: "Add account & save session" })
      .click();
    await page
      .getByRole("status")
      .filter({ hasText: "Account added." })
      .waitFor();
    await page.screenshot({
      path: path.join(dir, "account-added.png"),
      fullPage: true,
    });
    if (errors.length) throw new Error(errors.join("\n"));
    console.log(
      "PASS compiled popup renders review, preserves edits, and sends explicit add consent (mock transport)",
    );
    console.log(`Extension ID: ${id}`);
  } finally {
    await context.close();
    fs.rmSync(extension, { recursive: true, force: true });
  }
})().catch((e) => {
  console.error(e);
  process.exit(1);
});
