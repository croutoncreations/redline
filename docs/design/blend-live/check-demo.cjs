// Exercise edits only on the isolated synthetic service.
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
async function test() {
  const browser = await chromium.launch();
  let cleanupName;
  try {
    const page = await browser.newPage();
    page.setDefaultTimeout(7000);
    const errors = [];
    page.on("pageerror", (e) => errors.push(e.message));
    await page.goto("http://127.0.0.1:7481");
    await page.waitForSelector("#demo-pill:visible");
    assert.equal(
      await page.evaluate(() => latestDashboard.demo.synthetic),
      true,
    );
    // Check the pace boundaries shared with the Android Capacity tab.
    assert.deepEqual(
      await page.evaluate(() => {
        const reference = Date.UTC(2026, 0, 1);
        const states = [44, 45, 50, 64, 65].map(
          (value) =>
            liveWindow(
              {
                remaining: value / 100,
                resets_at: new Date(reference + 150 * 60000).toISOString(),
              },
              18000,
              reference,
            ).state,
        );
        const stale = windowsFor({
          snapshot_stale: true,
          snapshot: { weekly: { remaining: 0.8 } },
        });
        const notStarted = windowsFor({
          snapshot: { short_window_not_started: true },
        });
        return [states, stale, notStarted[1].state, notStarted[1].left];
      }),
      [
        ["behind", "even", "even", "even", "spare"],
        [null, null],
        "unknown",
        100,
      ],
    );
    const name = "Preview smoke " + Date.now();
    cleanupName = name;
    assert.deepEqual(
      await page.evaluate(() => {
        const now = Date.now();
        return [300, 0, -1].map(
          (minutes) =>
            liveWindow(
              {
                remaining: 1,
                resets_at: new Date(now + minutes * 60000).toISOString(),
              },
              18000,
              now,
            ).state,
        );
      }),
      ["unknown", "even", "even"],
    );
    await page.click("#quickProfileSearch");
    await page.press("#quickProfileSearch", "Enter");
    await page.fill("#composeLive textarea", name);
    await page.click("#composeLive .primary-button");
    await page.waitForSelector("#task-dialog[open]");
    assert.equal(await page.inputValue("#task-name"), name);
    await page.uncheck("#task-enabled");
    page.on("dialog", (d) => d.accept());
    await page.click("#save-task");
    await page.waitForSelector("#task-dialog:not([open])", {
      state: "attached",
    });
    await page.fill("#query", name);
    const row = page.locator(".jobLive").filter({ hasText: name });
    await row.click();
    await page.waitForSelector("#task-dialog[open]");
    await page.click(".moreJob summary");
    await page.fill("#task-priority", "84");
    await page.click("#save-task");
    await page.waitForSelector("#task-dialog:not([open])", {
      state: "attached",
    });
    await page.waitForFunction(
      () => document.querySelector(".jobLive .priority")?.textContent === "P84",
    );
    await row.click();
    await page.click("#delete-task");
    await page.waitForSelector("#task-dialog:not([open])", {
      state: "attached",
    });
    await page.waitForFunction(() => !document.querySelector(".jobLive"));
    cleanupName = null;
    await page.click("a[data-view=Usage]");
    await page.locator(".radial").first().click();
    await page.waitForSelector("#accountSheet .quotaRing");
    await page.click("#closeSheet");
    const family = page
      .locator(".accountGroup")
      .filter({ hasText: "Claude" })
      .first();
    await family.locator(".liveAccount").first().click();
    const chooser = page.locator(".switchAccount select");
    const before = await chooser.inputValue();
    await chooser.selectOption({ index: 1 });
    if ((await chooser.inputValue()) === before)
      await chooser.selectOption({ index: 0 });
    const selection = await chooser.inputValue();
    assert.notEqual(selection, before);
    await page.evaluate(() => refresh());
    assert.equal(await chooser.inputValue(), selection);
    await page.click("#seeJobs");
    await page.waitForSelector("body[data-view=Queue]");
    assert.equal(await page.inputValue("#accountFilter"), selection);
    await page.click("a[data-view=Usage]");
    await page.click("[data-style=bars]");
    await page.waitForSelector(".linear");
    await page.click("a[data-view=Activity]");
    await page.locator("[data-run]").first().click();
    await page.waitForSelector("#logs-dialog[open]");
    await page.click("#close-logs");
    await page.click("a[data-view=Decisions]");
    await page.waitForSelector("#attempts-list");
    await page.click("a[data-view=Efficiency]");
    await page.waitForSelector("#eff-body > *");
    assert.deepEqual(errors, []);
    console.log(
      "Passed create, search, edit, delete, usage, logs, decisions and efficiency",
    );
  } finally {
    await browser.close();
    if (cleanupName) {
      const target = "http://127.0.0.1:7481/v1/";
      const demo = await (await fetch(target + "dashboard")).json();
      const item =
        demo.demo?.synthetic &&
        demo.tasks.find((t) => t.name === cleanupName && !t.enabled);
      if (item)
        await fetch(target + "tasks/" + encodeURIComponent(item.id), {
          method: "DELETE",
        });
    }
  }
}
test().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
