// Real compiled popup + background, with a synthetic native host and a routed
// dashboard in an isolated Chromium profile. Never touches the installed copy.
const { chromium, expect } = require("@playwright/test");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

(async () => {
  const extension = fs.mkdtempSync(
    path.join(os.tmpdir(), "redline-flow-smoke-"),
  );
  fs.cpSync(path.resolve(__dirname, "../.output/chrome-mv3"), extension, {
    recursive: true,
  });
  const evidence = path.resolve(__dirname, "../../.artifacts/session-polish");
  fs.mkdirSync(evidence, { recursive: true });
  const context = await chromium.launchPersistentContext("", {
    channel: "chromium",
    headless: true,
    args: [
      `--disable-extensions-except=${extension}`,
      `--load-extension=${extension}`,
    ],
  });
  try {
    await context.route("https://platform.claude.com/**", (route) =>
      route.fulfill({
        contentType: "text/html",
        body: "<title>Synthetic Console</title><p>Local test fixture. No provider traffic.</p>",
      }),
    );
    const worker =
      context.serviceWorkers()[0] ||
      (await context.waitForEvent("serviceworker"));
    const id = new URL(worker.url()).host;
    await worker.evaluate(() => {
      const state = {
        calls: [],
        personalSaved: false,
        locked: false,
        withOpenAI: false,
      };
      globalThis.flowFixture = state;
      const orgCC = "a1111111-1111-4111-8111-111111111111";
      const orgPersonal = "b2222222-2222-4222-8222-222222222222";
      chrome.runtime.connectNative = () => {
        const listeners = [];
        return {
          onMessage: { addListener: (fn) => listeners.push(fn) },
          onDisconnect: { addListener: () => {} },
          disconnect: () => {},
          postMessage: (request) => {
            state.calls.push({ action: request.action, id: request.id });
            setTimeout(() => {
              let data;
              switch (request.action) {
                case "list":
                  data = [
                    {
                      id: "cc-org",
                      label: "CC organization",
                      vendor: "anthropic",
                      organization: orgCC,
                      status: "saved",
                      disabled: false,
                      external: false,
                    },
                    {
                      id: "personal",
                      label: "Personal",
                      vendor: "anthropic",
                      organization: orgPersonal,
                      status: state.personalSaved ? "saved" : "missing",
                      disabled: false,
                      external: false,
                    },
                  ];
                  if (state.withOpenAI)
                    data[1] = {
                      id: "openai-work",
                      label: "OpenAI API",
                      vendor: "openai",
                      organization: "org-work",
                      status: "saved",
                      disabled: false,
                      external: false,
                    };
                  if (state.locked)
                    data = data.map((account) => ({
                      ...account,
                      status: "locked",
                    }));
                  break;
                case "unlock":
                  state.locked = false;
                  data = [
                    {
                      id: "cc-org",
                      label: "CC organization",
                      vendor: "anthropic",
                      organization: orgCC,
                      status: "valid",
                      disabled: false,
                      external: false,
                    },
                    {
                      id: "openai-work",
                      label: "OpenAI API",
                      vendor: "openai",
                      organization: "org-work",
                      status: "valid",
                      disabled: false,
                      external: false,
                    },
                  ];
                  break;
                case "check":
                  data = "valid";
                  break;
                case "inspect": {
                  const personal = request.key.includes("PERSONAL");
                  data = [
                    {
                      token: personal ? "personal-handle" : "cc-handle",
                      vendor: "anthropic",
                      organization: personal ? orgPersonal : orgCC,
                      name: personal
                        ? "Personal organization"
                        : "CC organization",
                      matches: [personal ? "personal" : "cc-org"],
                    },
                  ];
                  break;
                }
                case "save":
                  if (
                    request.id !== "personal" ||
                    request.candidate !== "personal-handle"
                  ) {
                    listeners.forEach((fn) =>
                      fn({ ok: false, error: "Wrong synthetic organization." }),
                    );
                    return;
                  }
                  state.personalSaved = true;
                  data =
                    "Session saved. Redline reads it on its next credit poll.";
                  break;
                default:
                  data = null;
              }
              listeners.forEach((fn) => fn({ ok: true, data }));
            }, 30);
          },
        };
      };
    });
    const page = await context.newPage();
    await page.setViewportSize({ width: 420, height: 680 });
    const errors = [];
    page.on("pageerror", (error) => errors.push(error.message));
    await page.goto(`chrome-extension://${id}/popup.html`);
    await expect(page.getByText("Connected", { exact: true })).toHaveCount(1);
    await expect(page.getByText("Sign-in needed", { exact: true })).toHaveCount(
      1,
    );
    await page.screenshot({
      path: path.join(evidence, "accounts-before.png"),
      fullPage: true,
    });
    await context.addCookies([
      {
        name: "sessionKey",
        value: "sk-ant-sid-CC-SYNTHETIC",
        domain: "platform.claude.com",
        path: "/",
        secure: true,
        httpOnly: true,
      },
    ]);
    await page.locator("#anthropic").click();
    await expect(page.locator("#candidates")).toContainText(
      "Save session to CC organization",
    );
    await context.clearCookies({
      name: "sessionKey",
      domain: "platform.claude.com",
    });
    await expect(page.locator("#review")).toBeHidden();
    await context.addCookies([
      {
        name: "sessionKey",
        value: "sk-ant-sid-PERSONAL-SYNTHETIC",
        domain: "platform.claude.com",
        path: "/",
        secure: true,
        httpOnly: true,
      },
    ]);
    await expect(page.locator("#candidates")).toContainText(
      "Save session to Personal",
    );
    await expect(page.locator("#candidates")).not.toContainText(
      "CC organization",
    );
    await page.screenshot({
      path: path.join(evidence, "personal-review.png"),
      fullPage: true,
    });
    await page
      .locator("#candidates")
      .getByRole("button", { name: "Save session to Personal", exact: true })
      .click();
    await expect(page.getByText("Connected", { exact: true })).toHaveCount(2);
    await expect(page.locator("#progress-text")).toContainText("Session saved");
    await page.screenshot({
      path: path.join(evidence, "sessions-rechecked.png"),
      fullPage: true,
    });
    const calls = await worker.evaluate(() => globalThis.flowFixture.calls);
    if (calls.filter((call) => call.action === "check").length !== 3)
      throw Error("Saved sessions were not all rechecked.");
    // Exercise the quiet-startup gate and both provider marks in the real UI.
    await page.locator("#cancel").click();
    await worker.evaluate(() => {
      globalThis.flowFixture.locked = true;
      globalThis.flowFixture.withOpenAI = true;
    });
    await page.locator("#refresh").click();
    await expect(page.locator("#keystore")).toBeVisible();
    await expect(
      page.getByText("Keychain locked", { exact: true }),
    ).toHaveCount(2);
    const unlockBeforeClick = await worker.evaluate(
      () =>
        globalThis.flowFixture.calls.filter((call) => call.action === "unlock")
          .length,
    );
    if (unlockBeforeClick !== 0)
      throw Error("The popup prompted for unlock automatically.");
    for (const name of ["Claude logo", "OpenAI logo"]) {
      const logo = page.getByRole("img", { name, exact: true });
      await expect(logo).toBeVisible();
      if (
        !(await logo.evaluate(
          (image) => image.complete && image.naturalWidth > 0,
        ))
      )
        throw Error("Broken local provider mark: " + name);
    }
    await page.screenshot({
      path: path.join(evidence, "keystore-locked.png"),
      fullPage: true,
    });
    await page.locator("#unlock").click();
    await expect(page.locator("#keystore")).toBeHidden();
    await expect(page.getByText("Connected", { exact: true })).toHaveCount(2);
    const unlockAfterClick = await worker.evaluate(
      () =>
        globalThis.flowFixture.calls.filter((call) => call.action === "unlock")
          .length,
    );
    if (unlockAfterClick !== 1)
      throw Error("Expected one explicit unlock batch.");
    await page.screenshot({
      path: path.join(evidence, "providers-unlocked.png"),
      fullPage: true,
    });
    if (errors.length) throw Error(errors.join("\n"));
    console.log(
      "PASS quiet Keychain gate: account metadata visible, no automatic unlock; one click checks all sessions",
    );
    console.log("PASS both local provider logos render in the compiled popup");
    console.log(
      "PASS real popup/background: CC login → logout → personal login updates review without any reload",
    );
    console.log(
      "PASS real popup/background: save refreshes all stored sessions and both show Connected",
    );
    console.log(
      "PASS HTTP-only synthetic cookie capture; no page errors; provider traffic routed locally",
    );
  } finally {
    await context.close();
    fs.rmSync(extension, { recursive: true, force: true });
  }
})().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
