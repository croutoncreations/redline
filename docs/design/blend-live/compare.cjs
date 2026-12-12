// Compare the classic and Blend views against the same synthetic dashboard response.
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const now = Date.now();
const date = (h) => new Date(now + h * 3600000).toISOString();
function mixed(data) {
  assert(data.demo?.synthetic);
  data.providers.forEach((p) => {
    if (p.snapshot) {
      p.snapshot_stale = false;
      p.snapshot.observed_at = date(0);
      if (p.snapshot.weekly) p.snapshot.weekly.resets_at = date(56);
      if (p.snapshot.short) p.snapshot.short.resets_at = date(2);
    }
  });
  data.generated_at = date(0);
  data.providers = data.providers.map((p) =>
    p.provider === "codex"
      ? {
          ...p,
          pending_reset: { expected_by: date(10), source: "Demo" },
          snapshot: {
            ...p.snapshot,
            short: { remaining: 0.61, resets_at: date(2) },
            banked_resets: 2,
            banked_resets_expire_at: date(24),
          },
        }
      : p,
  );
  for (const [id, provider, label, balance] of [
    ["open", "openai-api-credits", "Studio", 35],
    ["one", "anthropic-api-credits", "Workspace A", 50],
    ["two", "anthropic-api-credits", "Workspace B", 13],
  ]) {
    data.providers.push({
      id,
      provider,
      label,
      snapshot: {
        observed_at: date(0),
        credits: {
          promo_remaining: balance,
          promo_granted: 100,
          expires_at: date(45),
          paid_available: 20,
          pacing: "even",
          grants: [
            {
              kind: "other",
              amount: 100,
              remaining: balance,
              expires_at: date(45),
            },
          ],
        },
      },
    });
  }
  data.providers.push({
    id: "cursor-main",
    provider: "cursor",
    snapshot: {
      weekly: {
        remaining: 0.36,
        resets_at: date(312),
        period_seconds: 2592000,
      },
      observed_at: date(0),
    },
  });
  data.cursor_usage = {
    id: "cursor-usage",
    source: "cursor",
    plan: "Pro",
    fetched_at: date(0),
    expires_at: date(1),
    meters: [
      ["grokBot", "Grok Bot", "weekly", 33],
      ["autoUsage", "Cursor models", "monthly", 45],
      ["apiUsage", "Other models", "monthly", 64],
      ["totalUsage", "Overall", "monthly", 59],
      ["spend", "On demand", "on_demand", 5],
    ].map(([key, label, group, used]) => ({
      key,
      label,
      group,
      used,
      ...(key === "spend"
        ? { unit: "usd" }
        : {
            unit: "percent",
            limit: 100,
            resets_at: date(group === "weekly" ? 55 : 312),
          }),
    })),
    balances: [{ key: "credits", label: "Bonus", available: 10, unit: "usd" }],
  };
  return data;
}
async function compare() {
  const data = mixed(
    await (await fetch("http://127.0.0.1:7481/v1/dashboard")).json(),
  );
  const native = new Map();
  const b = await chromium.launch();
  try {
    for (const classic of [true, false]) {
      const p = await b.newPage({ viewport: { width: 1320, height: 990 } });
      const errors = [];
      p.on("pageerror", (e) => errors.push(e.message));
      p.setDefaultTimeout(3500);
      await p.route("**/v1/dashboard", (r) => r.fulfill({ json: data }));
      await p.route("**/v1/dashboard/events", (r) => r.abort());
      if (classic) await p.addInitScript(() => localStorage.setItem("redline.dashboard.layout","classic"));
      await p.goto("http://127.0.0.1:7481");
      await p.waitForSelector("body[data-updated-at]");
      const cards = await p.locator("#usage-strip .provider-compact").count();
      assert.equal(cards, data.providers.length + 1);
      console.log(classic ? "Classic" : "New", cards, "classic cards");
      if (classic) {
        for (const row of await p
          .locator("#usage-strip [data-provider-id]")
          .all()) {
          native.set(
            await row.getAttribute("data-provider-id"),
            await row
              .locator(
                ".provider-detail .meter-head span,.provider-detail .decision-detail b,.provider-detail .credits-paid span",
              )
              .allTextContents(),
          );
        }
      }
      if (!classic) {
        console.log(
          "visible accounts",
          await p.locator("button.liveAccount:visible").count(),
        );
        await p.click("a[data-view=Usage]");
        await p.waitForSelector("body[data-view=Usage]");
        assert.equal(await p.locator(".radial .pending-reset").count(), 1);
        const accounts = p.locator("#families button[data-account]");
        assert.equal(await accounts.count(), data.providers.length);
        for (const [id, issuer] of [
          ["one", "claude"],
          ["two", "claude"],
          ["open", "codex"],
        ]) {
          const row = p.locator(
            '[data-family="' + issuer + '"] button[data-account="' + id + '"]',
          );
          assert.equal(await row.count(), 1);
          assert.match(await row.innerText(), /left/);
        }
        for (const item of data.providers) {
          const row = p.locator('button[data-account="' + item.id + '"]');
          await row.click();
          await p.waitForSelector("#sheetBody .provider-detail");
          const text = await p
            .locator("#sheetBody .provider-detail")
            .textContent();
          for (const marker of native.get(item.id))
            assert(
              text.includes(marker),
              "missing " + marker + " for " + item.id,
            );
          if (item.provider.includes("credits")) {
            assert.equal(
              await p.locator("#sheetBody [data-testid=credits-promo]").count(),
              1,
            );
            assert.equal(await p.locator("#sheetBody .quotaRing").count(), 0);
          }
          await p.click("#closeSheet");
        }
        for (const section of ["monthly", "weekly", "all"]) {
          await p.click('button[data-cursor="' + section + '"]');
          for (const meter of data.cursor_usage.meters)
            assert.equal(
              await p
                .locator(
                  "#sheetBody [data-testid=cursor-meter-" + meter.key + "]",
                )
                .count(),
              1,
            );
          assert.equal(
            await p
              .locator("#sheetBody [data-testid=cursor-balance-credits]")
              .count(),
            1,
          );
          assert.equal(
            await p
              .locator("#sheetBody [data-provider-policy],#sheetBody #seeJobs")
              .count(),
            0,
          );
          await p.click("#closeSheet");
        }
        await p.click('[data-cursor="weekly"]');
        await p.evaluate(() => {
          latestDashboard.cursor_usage.expires_at = new Date(
            Date.now() - 180000,
          ).toISOString();
        });
        await p.waitForSelector(
          "#sheetBody .cursor-note, #sheetBody .detail-head",
        );
        await p.waitForFunction(() =>
          document
            .querySelector("#sheetBody .detail-head")
            ?.textContent.includes("Last known"),
        );
        assert.equal(await p.locator(".grokUsage .quotaRing").count(), 0);
        await p.click("#closeSheet");
        await p.click("[data-style=bars]");
        assert.equal(await accounts.count(), data.providers.length);
        assert.equal(await p.locator("#families .quotaRing").count(), 0);
        await p.click("[data-style=rings]");
        for (const width of [1280, 940, 768, 390, 320]) {
          await p.setViewportSize({ width, height: 900 });
          assert(
            await p.evaluate(
              () => document.documentElement.scrollWidth <= innerWidth,
            ),
            "overflow " + width,
          );
        }
        await p.click("a[data-view=Queue]");
        await p.waitForSelector("#composeLive:visible");
        for (const width of [320, 390, 768, 1280]) {
          await p.setViewportSize({ width, height: 850 });
          const prompt = await p.locator("#draftPrompt").boundingBox();
          const profileBox = await p
            .locator("#quickProfileSearch")
            .boundingBox();
          const submit = await p
            .locator("#composeLive .primary-button")
            .boundingBox();
          assert(profileBox.y >= prompt.y + prompt.height + 8);
          assert(Math.abs(profileBox.y - submit.y) < 2);
          assert(submit.x + submit.width < width);
        }
        await p.click("#useTemplate");
        await p.waitForSelector("#templateSearch");
        const [firstTemplate, secondTemplate] = await p.evaluate(() =>
          taskTemplates.slice(0, 2),
        );
        await p.fill("#templateSearch", firstTemplate.name);
        await p.press("#templateSearch", "Enter");
        assert.equal(await p.inputValue("#draftPrompt"), firstTemplate.prompt);
        await p.click("#undoStarter");
        assert.equal(await p.inputValue("#draftPrompt"), "");
        await p.fill("#draftPrompt", "Keep my draft");
        await p.click("#useTemplate");
        await p.locator("[data-choice]").first().click();
        assert(await p.locator("#task-dialog").isHidden());
        assert.equal(
          await p.inputValue("#draftPrompt"),
          firstTemplate.prompt + "\n\nKeep my draft",
        );
        await p.click("#useTemplate");
        await p.locator("[data-choice]").nth(1).click();
        assert.equal(
          await p.inputValue("#draftPrompt"),
          secondTemplate.prompt + "\n\nKeep my draft",
        );
        await p.click("#undoStarter");
        assert.equal(
          await p.inputValue("#draftPrompt"),
          firstTemplate.prompt + "\n\nKeep my draft",
        );
        let edited =
          "  Custom instructions\n" +
          firstTemplate.prompt.slice(10) +
          "\nKeep my draft  ";
        await p.fill("#draftPrompt", edited);
        await p.click("#useTemplate");
        p.once("dialog", (d) => d.accept());
        await p.locator("[data-choice]").nth(1).click();
        assert.equal(await p.inputValue("#draftPrompt"), secondTemplate.prompt);
        await p.fill("#draftPrompt", secondTemplate.prompt + "\n\nExtra notes");
        edited += "\n\nExtra notes";
        await p.click("#undoStarter");
        assert.equal(await p.inputValue("#draftPrompt"), edited);
        await p.click("#composeLive .primary-button");
        await p.waitForSelector("#task-dialog[open]");
        assert(await p.locator("#task-template").isHidden());
        assert.equal(await p.inputValue("#task-prompt"), edited);
        assert.equal(
          await p.inputValue("#task-priority"),
          String(firstTemplate.priority ?? 50),
        );
        await p.click("#cancel-task");
        assert.equal(await p.inputValue("#draftPrompt"), edited);
        p.once("dialog", (d) => d.accept());
        await p.click("#undoStarter");
        assert.equal(await p.inputValue("#draftPrompt"), "Keep my draft");
        await p.click("#quickProfileSearch");
        await p.press("#quickProfileSearch", "Enter");
        const profile = await p.inputValue("#quickProfile");
        await p.press("#draftPrompt", "Control+Enter");
        await p.waitForSelector("#task-dialog[open]");
        assert.equal(await p.inputValue("#task-profile"), profile);
        assert.equal(await p.inputValue("#task-prompt"), "Keep my draft");
        await p.click("#cancel-task");
        // Exercise partial and missing reports, credit-only groups, and paging.
        const renderFixture = async (fixture) =>
          p.evaluate((d) => render(d), fixture);
        const variants = structuredClone(data);
        const credit = variants.providers.find((p) => p.id === "one");
        credit.account_status = "signed_out";
        credit.snapshot_stale = true;
        for (let i = 0; i < 4; i++)
          variants.providers.push({ ...credit, id: "copy" + i });
        variants.cursor_usage.meters = variants.cursor_usage.meters
          .filter((m) => m.group === "monthly")
          .map((m) => ({ ...m, limit: null }));
        variants.scheduler.enabled = false;
        variants.tasks = Array.from({ length: 30 }, (_, i) => ({
          ...data.tasks[0],
          id: "sample-" + i,
          name: "Test " + i,
          state: ["running", "failed", "disabled"][i] || "queued",
          enabled: i !== 3,
        }));
        await renderFixture(variants);
        assert.match(
          await p.innerText("#task-count"),
          /1 running · 1 failed · 1 disabled/,
        );
        assert.doesNotMatch(
          await p.innerText('[data-job="sample-3"]'),
          /Scheduler off/i,
        );
        assert.match(
          await p.innerText('[data-job="sample-4"]'),
          /Scheduler off/i,
        );
        await p.click("#next");
        assert.equal(await p.locator(".jobLive").count(), 5);
        await renderFixture(variants);
        assert.equal(await p.locator(".jobLive").count(), 5);
        assert.equal(
          await p.locator("[data-family=claude] .issuer button").count(),
          6,
        );
        assert.match(
          await p.innerText("[data-account=one]"),
          /Session key needed/,
        );
        assert.equal(await p.locator(".grokUsage .quotaRing").count(), 0);
        assert.match(
          await p.innerText("[data-family=cursor]"),
          /Grok Bot not reported/,
        );
        variants.cursor_usage = null;
        await renderFixture(variants);
        assert.equal(await p.locator("[data-cursor]").count(), 0);
        assert.equal(await p.locator("[data-account=cursor-main]").count(), 1);
        variants.providers = variants.providers.filter((p) =>
          p.provider.includes("credits"),
        );
        await renderFixture(variants);
        assert.equal(await p.locator(".issuer").count(), 2);
        await renderFixture(data);
        await p.click("#profilesLink");
        await p.waitForSelector("#profiles-dialog[open]");
        await p.locator("[data-profile]").first().click();
        await p.waitForFunction(
          () => document.querySelector("#profile-id").disabled,
        );
        await p.click("#close-profiles");
        await p.locator(".radial").first().click();
        const policy = p.locator("#sheetBody [data-provider-policy]");
        await policy.focus();
        await renderFixture(data);
        assert(await policy.evaluate((el) => el === document.activeElement));
        await p.click("#closeSheet");
        console.log(
          "Matched all provider details, credit issuers, Grok meters and account controls. Templates, profile and widths passed.",
        );
      }
      assert.deepEqual(errors, []);
      await p.close();
    }
  } finally {
    await b.close();
  }
}
compare().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
