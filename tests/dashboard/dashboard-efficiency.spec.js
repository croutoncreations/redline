const { test, expect } = require('@playwright/test');
const { efficiencyFixture, loadDashboard } = require('./harness');

// The Efficiency page: how much paid allowance each account used, lost at
// reset, and how much Redline jobs put to work. Mocked API, synthetic data.

test.use({ timezoneId: 'UTC', locale: 'en-US' });

const newLayout = () => test.info().project.name === 'queue';

async function openEfficiency(page, options = {}) {
  const state = await loadDashboard(page, { newLayout: newLayout(), path: options.query ? `/efficiency?${options.query}` : '/efficiency', waitForReady: false, ...options });
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
  return state;
}

test('topbar navigation reaches Efficiency and returns to the control room', async ({ page }) => {
  const state = await loadDashboard(page, { newLayout: newLayout() });
  const home = newLayout() ? 'Queue' : 'Control room';
  const jobs = newLayout() ? 'Jobs' : 'Scheduled jobs';
  const nav = page.getByRole('navigation', { name: 'Dashboard pages' });
  await expect(nav.getByRole('link', { name: home })).toHaveAttribute('aria-current', 'page');
  await nav.getByRole('link', { name: 'Efficiency' }).click();
  await expect(page).toHaveURL(/\/efficiency$/);
  await expect(nav.getByRole('link', { name: 'Efficiency' })).toHaveAttribute('aria-current', 'page');
  await expect(page.getByRole('heading', { name: 'How much of the last window did you use?' })).toBeVisible();
  await expect(page.getByRole('heading', { name: jobs })).toBeHidden();
  expect(state.efficiencyRequests[0]).toEqual({ range: 'last' });
  await page.getByRole('navigation', { name: 'Dashboard pages' }).getByRole('link', { name: home }).click();
  await expect(page.getByRole('heading', { name: jobs })).toBeVisible();
});

test('range control requests the range, retitles the page and keeps it in the URL', async ({ page }) => {
  const state = await openEfficiency(page);
  const ranges = page.getByRole('radiogroup', { name: 'Range' });
  await expect(ranges.getByRole('radio', { name: 'Last window' })).toHaveAttribute('aria-checked', 'true');
  await ranges.getByRole('radio', { name: 'All' }).click();
  await expect(page).toHaveURL(/\/efficiency\?range=all$/);
  await expect(page.getByRole('heading', { name: 'How much allowance have you lost?' })).toBeVisible();
  await expect(page.getByText('Every completed window since tracking began, read just before it reset.')).toBeVisible();
  expect(state.efficiencyRequests.at(-1)).toEqual({ range: 'all' });
  await ranges.getByRole('radio', { name: '4 wk' }).click();
  await expect(page).toHaveURL(/range=4$/);
  expect(state.efficiencyRequests.at(-1)).toEqual({ range: '4' });
  await page.reload();
  await expect(page.getByRole('radiogroup', { name: 'Range' }).getByRole('radio', { name: '4 wk' })).toHaveAttribute('aria-checked', 'true');
  await expect(page.getByText('Every completed window in the last 4 weeks (4 months for monthly quotas), read just before it reset.')).toBeVisible();
});

// Weekly accounts count weeks; monthly quotas (Cursor) count months.
test('numbered ranges are weeks for weekly accounts and months for monthly quotas', async ({ page }) => {
  await openEfficiency(page, { query: 'range=12' });
  const ranges = page.getByRole('radiogroup', { name: 'Range' });
  await expect(ranges.getByRole('radio')).toHaveText(['Last window', '4 wk', '12 wk', 'All']);
  await expect(ranges.getByRole('radio', { name: '12 wk' })).toHaveAttribute('title', 'Last 12 weeks (12 months for monthly quotas)');
  await expect(page.locator('.eff-hero .eff-stat').nth(0)).toContainText('Allowance used · last 12 weeks');
  await expect(page.getByRole('heading', { name: 'Leaderboard · last 12 weeks' })).toBeVisible();
  await expect(page.getByRole('region', { name: /^Monthly quotas/ })).toContainText('last 12 months');
});

test('turning off early resets sends exclude_early=true and survives reload', async ({ page }) => {
  const state = await openEfficiency(page, { query: 'range=all' });
  const toggle = page.getByRole('switch', { name: 'Include early resets' });
  await expect(toggle).toHaveAttribute('aria-checked', 'true');
  await toggle.click();
  await expect(toggle).toHaveAttribute('aria-checked', 'false');
  await expect(page).toHaveURL(/range=all&early=off/);
  expect(state.efficiencyRequests.at(-1)).toEqual({ range: 'all', exclude_early: 'true' });
  await page.reload();
  await expect(page.getByRole('switch', { name: 'Include early resets' })).toHaveAttribute('aria-checked', 'false');
});

test('one account, last window: hero numbers, fill-up chart and the all-time comparison', async ({ page }) => {
  const state = await openEfficiency(page, { efficiency: { accounts: 1 } });
  await expect(page.getByText('EFFICIENCY · 1 ACCOUNT', { exact: true })).toBeVisible();
  const hero = page.locator('.eff-hero');
  await expect(hero.locator('.eff-stat').nth(0)).toContainText('54%');
  await expect(hero.locator('.eff-stat').nth(0)).toContainText('window ended Jul 17');
  await expect(hero.locator('.eff-stat').nth(1)).toContainText('0.46wk');
  await expect(hero.locator('.eff-stat').nth(2)).toContainText('0.05wk');
  await expect(hero.locator('.eff-stat').nth(3)).toContainText('Vs. its all-time average');
  await expect(hero.locator('.eff-stat').nth(3)).toContainText(/[▲▼] \d+ pts/);
  expect(state.efficiencyRequests.map(request => request.range)).toEqual(['last', 'all']);
  await expect(page.locator('.eff-callout b')).toHaveText('Redline recovered 10% of the allowance that was going to expire');
  const chart = page.getByRole('img', { name: /Claude · main: 54% used \(49% by you, 5% by Redline jobs\), 46% expired at reset/ });
  await expect(chart).toBeVisible();
  await expect(chart).toContainText('46% never used');
  await expect(chart).toContainText('100% of weekly allowance');
  await expect(page.locator('.eff-legend').first()).toContainText('Lost at reset');
  await expect(page.locator('.eff-table')).toHaveCount(0);
});

test('two accounts, last window: side-by-side cards, no table', async ({ page }) => {
  await openEfficiency(page, { efficiency: { accounts: 2 } });
  const cards = page.locator('.eff-grid2 > .eff-card');
  await expect(cards).toHaveCount(2);
  await expect(cards.nth(0)).toContainText('Codex · main');
  await expect(cards.nth(0)).toContainText('96%');
  await expect(cards.nth(0)).toContainText('(early)');
  await expect(cards.nth(1)).toContainText('Claude · main');
  await expect(cards.nth(1)).toContainText('54%');
  const [first, second] = [await cards.nth(0).boundingBox(), await cards.nth(1).boundingBox()];
  expect(Math.abs(first.y - second.y)).toBeLessThan(2);
  await expect(page.locator('.eff-hero .eff-stat').nth(3)).toContainText('Most efficient');
  await expect(page.locator('.eff-hero .eff-stat').nth(3)).toContainText('Codex · main');
  await expect(page.locator('.eff-table')).toHaveCount(0);
});

// A well-used account leaves only a thin lost slice, so its final-split labels
// sit close together; they must never be drawn on top of one another.
test('final-split labels stay apart when the lost slice is small', async ({ page }) => {
  await openEfficiency(page, { efficiency: { accounts: 2 } });
  const chart = page.getByRole('img', { name: /Codex · main: 96% used/ });
  const boxes = await chart.locator('text.side-value, text.side-label').evaluateAll(nodes => nodes.map(node => {
    const box = node.getBBox(); return { top: box.y, bottom: box.y + box.height, text: node.textContent };
  }));
  expect(boxes.length).toBeGreaterThanOrEqual(4);
  boxes.sort((a, b) => a.top - b.top);
  for (let i = 1; i < boxes.length; i++) {
    expect(boxes[i].top, `${boxes[i - 1].text} overlaps ${boxes[i].text}`).toBeGreaterThanOrEqual(boxes[i - 1].bottom - 0.5);
  }
});

// Every date on the page is in the viewer's time zone, the same way the
// Android app shows it. Codex's last window ends Jul 18 09:20 UTC, which is
// still Jul 18 in Los Angeles but its month ticks and heatmap must agree too.
test.describe('in a time zone behind UTC', () => {
  test.use({ timezoneId: 'America/Los_Angeles' });
  test('window dates use local time consistently', async ({ page }) => {
    await openEfficiency(page, { efficiency: { accounts: 1, end: '2026-07-17T03:00:00Z' } });
    // 03:00 UTC on Jul 17 is the evening of Jul 16 in Los Angeles.
    await expect(page.locator('.eff-hero .eff-stat').nth(0)).toContainText('window ended Jul 16');
    await expect(page.locator('.eff-card').first()).toContainText('– Jul 16');
  });
  test('heatmap weeks start on a local Monday', async ({ page }) => {
    await openEfficiency(page, { query: 'range=all', efficiency: { accounts: 8 } });
    const weeks = await page.locator('.eff-hm svg g title').evaluateAll(nodes => nodes.map(node => node.textContent.match(/week of (\w+ \d+)/)?.[1]).filter(Boolean));
    expect(weeks.length).toBeGreaterThan(0);
    for (const label of new Set(weeks)) {
      expect(new Date(`${label}, 2026 12:00`).getDay(), `week of ${label}`).toBe(1);
    }
  });
});

test('many accounts, last window: ranked table and a separate monthly section', async ({ page }) => {
  await openEfficiency(page);
  await expect(page.getByText('EFFICIENCY · 8 ACCOUNTS', { exact: true })).toBeVisible();
  const weekly = page.locator('.eff-ranked');
  await expect(weekly.getByRole('heading', { name: 'Ranked by allowance used' })).toBeVisible();
  const rows = weekly.locator('tbody tr');
  await expect(rows).toHaveCount(7);
  await expect(rows.nth(0)).toContainText('Charlie');
  await expect(rows.nth(0).locator('[data-col="used"]')).toHaveText('100%');
  await expect(rows.nth(1).locator('[data-col="redline"]')).toHaveText('+30%');
  await expect(rows.nth(1)).toContainText('early');
  const claude = weekly.locator('tr[data-account="claude-main"]');
  await expect(claude.locator('[data-col="used"]')).toHaveText('54%');
  await expect(claude.locator('[data-col="lost"]')).toHaveText('46%');
  await expect(rows.nth(0).locator('[data-col="redline"]')).toHaveText('—');
  await expect(rows.locator('.eff-fill')).toHaveCount(7);
  await expect(weekly).not.toContainText('Cursor');
  // Hero totals are weekly only: seven accounts, never the monthly Cursor.
  await expect(page.locator('.eff-hero .eff-stat').nth(0)).toContainText("across 7 accounts’ latest windows");
  const monthly = page.getByRole('region', { name: /^Monthly quotas/ });
  await expect(monthly).toContainText('kept out of the weekly totals above');
  await expect(monthly.locator('tbody tr')).toHaveCount(1);
  await expect(monthly.locator('tbody tr')).toContainText('Cursor');
  await expect(monthly).toContainText('22%');
  await expect(monthly).toContainText('0.78 mo');
});

// Only two of the seven weekly accounts are calibrated, so the recovery claim
// says what it was measured on and the dash is explained on screen, not only
// in a hover tooltip.
test('a partly measured Redline share says how many accounts it covers', async ({ page }) => {
  await openEfficiency(page, { efficiency: { accounts: 8 } });
  await expect(page.locator('.eff-callout')).toContainText('On the 2 accounts it can measure');
  await expect(page.locator('.eff-hero .eff-stat').nth(2)).toContainText('measured on 2 of 7 accounts');
  await expect(page.locator('.eff-ranked .eff-legend').first()).toContainText('— not measured');
});

// Recovered % compares Redline use with what was lost on the same accounts:
// lost allowance on unmeasured accounts would understate it.
test('recovered share only counts lost allowance on measured accounts', async ({ page }) => {
  const state = await openEfficiency(page, { efficiency: { accounts: 8 } });
  const report = await page.evaluate(() => fetch('/v1/metrics/efficiency?range=last').then(r => r.json()));
  const measured = report.groups.find(g => g.period === 'weekly').accounts.filter(a => a.redline !== null);
  const redline = measured.reduce((s, a) => s + a.redline, 0), lost = measured.reduce((s, a) => s + a.lost, 0);
  const share = Math.round(redline / (redline + lost) * 100);
  // The scope is part of the bold claim, so it never reads as all accounts.
  await expect(page.locator('.eff-callout b')).toHaveText(`On the ${measured.length} accounts it can measure, Redline recovered ${share}% of the allowance that was going to expire`);
  await expect(page.locator('.eff-callout')).toContainText(`Without queued jobs those accounts would have lost about ${(redline + lost).toFixed(2)} weeks, not ${lost.toFixed(2)}.`);
  await expect(page.locator('.eff-callout')).not.toContainText('the rest show');
  expect(state.efficiencyRequests.length).toBeGreaterThan(0);
});

test('a Redline share measured on one account is described in the singular', async ({ page }) => {
  // Two accounts, only the second (Claude) measured.
  const efficiency = params => {
    const report = efficiencyFixture({ accounts: 2, range: params.range });
    const [group] = report.groups;
    const codex = group.accounts.find(account => account.provider_account_id === 'codex-main');
    group.totals.redline -= codex.redline;
    codex.redline = null;
    return report;
  };
  await openEfficiency(page, { efficiency });
  await expect(page.locator('.eff-callout b')).toContainText('On the one account it can measure, Redline recovered');
  await expect(page.locator('.eff-callout')).toContainText('Without queued jobs that account would have lost about');
});

// Comparing all time with itself is always "▲ 0 pts"; show the account instead.
test('one account over all time does not compare with itself', async ({ page }) => {
  await openEfficiency(page, { query: 'range=all', efficiency: { accounts: 1 } });
  const fourth = page.locator('.eff-hero .eff-stat').nth(3);
  await expect(fourth).not.toContainText('all-time average');
  await expect(fourth).toContainText('Claude · main');
  await expect(fourth).toContainText('20 windows');
});

test('a fully measured Redline share needs no qualifier', async ({ page }) => {
  await openEfficiency(page, { efficiency: { accounts: 2 } });
  await expect(page.locator('.eff-callout')).toBeVisible();
  await expect(page.locator('#eff-body')).not.toContainText('measured on');
  await expect(page.locator('#eff-body')).not.toContainText('not measured');
});

// Screen readers hear a one-line status after each load, not the whole report.
test('announces a short status instead of the whole report', async ({ page }) => {
  await openEfficiency(page, { efficiency: { accounts: 8 } });
  await expect(page.locator('#eff-body')).not.toHaveAttribute('aria-live', /.+/);
  await expect(page.locator('#eff-status')).toHaveAttribute('aria-live', 'polite');
  await expect(page.locator('#eff-status')).toHaveText('Efficiency for the last window loaded: 8 accounts.');
});

test('unknown Redline share shows a dash and never claims a recovery', async ({ page }) => {
  await openEfficiency(page, { efficiency: { accounts: 8, redlineNull: true } });
  const stat = page.locator('.eff-hero .eff-stat').nth(2);
  await expect(stat).toContainText('Used by Redline jobs');
  await expect(stat.locator('b')).toHaveText('—');
  await expect(stat).toContainText('Not measured yet');
  await expect(page.locator('.eff-callout')).toHaveCount(0);
  await expect(page.locator('#eff-body')).not.toContainText('recovered');
  await expect(page.locator('.eff-ranked tbody [data-col="redline"]').filter({ hasText: /\d/ })).toHaveCount(0);
});

test('all time with many accounts: heatmap, then a leaderboard in weeks', async ({ page }) => {
  await openEfficiency(page, { query: 'range=all' });
  const heat = page.getByRole('table', { name: 'Allowance lost each calendar week, per account' });
  await expect(heat).toBeVisible();
  await expect(heat.getByRole('row')).toHaveCount(7);
  await expect(heat.getByRole('rowheader').first()).toHaveText('Codex · main');
  await expect(page.getByRole('heading', { name: 'Every week, every account' })).toBeVisible();
  const board = page.locator('.eff-ranked');
  await expect(board.getByRole('heading', { name: 'Leaderboard · all time' })).toBeVisible();
  const codex = board.locator('tr[data-account="codex-main"]');
  await expect(codex).toContainText('30');
  await expect(codex).toContainText('11 early');
  await expect(codex.locator('[data-col="lost"]')).toHaveText(/^\d+(\.\d)? wk$/);
  await expect(codex.locator('[data-col="redline"]')).toHaveText(/^\+\d+(\.\d)? wk$/);
  await expect(page.locator('.eff-hero .eff-stat').nth(0)).toContainText('ended by an early reset');
  // Monthly history stays its own section, as months.
  await expect(page.getByRole('region', { name: /^Monthly quotas/ })).toContainText('4 months');
});

test('ranges with one or two accounts show per-account history bars with early ticks', async ({ page }) => {
  const state = await openEfficiency(page, { query: 'range=all', efficiency: { accounts: 2 } });
  const histories = page.getByRole('img', { name: /windows, \d+% used on average/ });
  await expect(histories).toHaveCount(2);
  await expect(page.locator('.eff-timeline .early-tick').first()).toBeAttached();
  await expect(page.locator('.eff-legend').last()).toContainText('Reset came early');
  await page.getByRole('switch', { name: 'Include early resets' }).click();
  await expect.poll(() => state.efficiencyRequests.at(-1)).toEqual({ range: 'all', exclude_early: 'true' });
  await expect(page.locator('.eff-card').first()).not.toContainText('ended early');
  await expect(page.locator('.eff-timeline .early-tick')).toHaveCount(0);
});

test('no completed windows yet explains when they appear', async ({ page }) => {
  await openEfficiency(page, { efficiency: { empty: true } });
  const empty = page.getByRole('status').filter({ hasText: 'No completed windows yet' });
  await expect(empty).toContainText('after Redline observes an account’s first weekly reset');
  await expect(page.locator('.eff-hero')).toHaveCount(0);
});

test('shows a loading state while the report is computed', async ({ page }) => {
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  await openEfficiency(page, { efficiencyGate: gate });
  await expect(page.locator('#eff-body')).toHaveAttribute('aria-busy', 'true');
  await expect(page.getByText('this can take a few seconds')).toBeVisible();
  release();
  await expect(page.locator('.eff-hero .eff-stat').first()).toContainText('65%');
  await expect(page.locator('#eff-body')).toHaveAttribute('aria-busy', 'false');
});

test('a failed request offers a retry', async ({ page }) => {
  const state = await openEfficiency(page, { efficiencyStatus: 500 });
  const alert = page.getByRole('alert').filter({ hasText: 'Couldn’t load efficiency' });
  await expect(alert).toContainText('efficiency unavailable');
  state.efficiencyStatus = 0;
  await alert.getByRole('button', { name: 'Try again' }).click();
  await expect(page.locator('.eff-hero')).toBeVisible();
});

test('an older service without the endpoint asks for an update', async ({ page }) => {
  await openEfficiency(page, { efficiencyStatus: 404 });
  const alert = page.getByRole('alert');
  await expect(alert).toContainText('Efficiency needs a newer Redline service');
  await expect(alert.getByRole('button', { name: 'Try again' })).toHaveCount(0);
});

test.describe('narrow viewport', () => {
  test.use({ viewport: { width: 412, height: 915 } });

  test('many accounts fall back to the calm leaderboard without horizontal scroll', async ({ page }) => {
    await openEfficiency(page, { query: 'range=all' });
    await expect(page.locator('.eff-heat')).toHaveCount(0);
    const board = page.locator('.eff-ranked .eff-board li');
    await expect(board).toHaveCount(7);
    await expect(board.first()).toContainText('Codex · main');
    await expect(board.first()).toContainText(/wk lost · \+\d+(\.\d)? Redline/);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(412);
  });

  // As in the mobile mockup and the Android tab: one compact summary card
  // (used %, lost, Redline, count) so the ranking starts on the first screen.
  test('the summary collapses into one card and the ranking starts on the first screen', async ({ page }) => {
    await openEfficiency(page, { efficiency: { accounts: 8 } });
    const summary = page.locator('.eff-summary');
    await expect(summary).toHaveCount(1);
    await expect(page.locator('.eff-hero')).toHaveCount(0);
    await expect(summary).toContainText('Weekly allowance used');
    await expect(summary).toContainText('Lost');
    await expect(summary).toContainText('Redline');
    await expect(summary).toContainText('Accounts');
    await expect(summary).toContainText('measured on 2 of 7 accounts');
    const ranked = await page.getByRole('heading', { name: 'Ranked by allowance used' }).boundingBox();
    expect(ranked.y).toBeLessThan(915);
  });

  test('two accounts in the last window stack as cards', async ({ page }) => {
    await openEfficiency(page, { efficiency: { accounts: 2 } });
    const cards = page.locator('.eff-card');
    await expect(cards).toHaveCount(2);
    const [first, second] = [await cards.nth(0).boundingBox(), await cards.nth(1).boundingBox()];
    expect(second.y).toBeGreaterThan(first.y + first.height - 1);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(412);
  });
});

// ---------- account detail ----------
// Any multi-account list opens one account in the single-account design:
// hero stats, the last window's fill-up chart and the history timeline.

test('a ranked row opens the account detail with its fill-up chart and all-time history', async ({ page }) => {
  const state = await openEfficiency(page);
  const row = page.locator('.eff-ranked tr[data-account="codex-main"]');
  await expect(row.locator('.eff-chev')).toBeAttached();
  await row.locator('.bar-col').click();
  await expect(page).toHaveURL(/\/efficiency\?account=codex-main$/);
  await expect(page.getByRole('link', { name: 'All accounts' })).toBeVisible();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Codex · main');
  await expect(page.locator('.eff-table')).toHaveCount(0);
  const hero = page.locator('.eff-hero .eff-stat');
  await expect(hero.nth(0)).toContainText('96%');
  await expect(hero.nth(1)).toContainText('0.04wk');
  await expect(hero.nth(2)).toContainText('0.30wk');
  await expect(hero.nth(3)).toContainText('Vs. its all-time average');
  await expect(page.getByRole('img', { name: /Codex · main: 96% used/ })).toContainText('100% of weekly allowance');
  // The last window alone has no history, so the timeline is all time.
  await expect(page.getByRole('heading', { name: 'History · all time' })).toBeVisible();
  await expect(page.getByRole('img', { name: /Codex · main: 30 windows/ })).toBeVisible();
  await expect(page.locator('.eff-timeline .early-tick').first()).toBeAttached();
  expect(state.efficiencyRequests.map(request => request.range)).toEqual(['last', 'all']);
});

test('the detail lives in the URL: keyboard, back, forward and reload all work', async ({ page }) => {
  await openEfficiency(page, { query: 'range=4' });
  const link = page.locator('.eff-ranked').getByRole('link', { name: 'Alpha' });
  await link.focus();
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/\/efficiency\?range=4&account=claude-alpha$/);
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Alpha');
  await expect(page.getByRole('heading', { name: 'History · last 4 weeks' })).toBeVisible();
  await page.goBack();
  await expect(page).toHaveURL(/\/efficiency\?range=4$/);
  await expect(page.locator('.eff-ranked')).toBeVisible();
  await page.goForward();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Alpha');
  await page.reload();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Alpha');
  await expect(page.getByRole('img', { name: /Alpha: 4 windows/ })).toBeVisible();
});

test('the back link returns to the list and to the row that was opened', async ({ page }) => {
  await openEfficiency(page, { query: 'range=all' });
  await page.locator('.eff-ranked').getByRole('link', { name: 'Bravo' }).click();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Bravo');
  await page.getByRole('link', { name: 'All accounts' }).click();
  await expect(page).toHaveURL(/\/efficiency\?range=all$/);
  await expect(page.getByRole('heading', { name: 'How much allowance have you lost?' })).toBeVisible();
  await expect(page.locator('.eff-ranked').getByRole('link', { name: 'Bravo' })).toBeFocused();
});

test('range and early-reset controls keep the account selected', async ({ page }) => {
  const state = await openEfficiency(page, { query: 'account=claude-main' });
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Claude · main');
  await page.getByRole('radiogroup', { name: 'Range' }).getByRole('radio', { name: '4 wk' }).click();
  await expect(page).toHaveURL(/\/efficiency\?range=4&account=claude-main$/);
  await expect(page.getByRole('heading', { name: 'History · last 4 weeks' })).toBeVisible();
  await expect(page.getByRole('img', { name: /Claude · main: 4 windows/ })).toBeVisible();
  await page.getByRole('switch', { name: 'Include early resets' }).click();
  await expect(page).toHaveURL(/range=4&early=off&account=claude-main$/);
  await expect.poll(() => state.efficiencyRequests.at(-1)).toEqual({ range: 'all', exclude_early: 'true' });
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Claude · main');
});

test('a heatmap row opens that account', async ({ page }) => {
  await openEfficiency(page, { query: 'range=all' });
  const heat = page.getByRole('table', { name: 'Allowance lost each calendar week, per account' });
  await heat.getByRole('row').filter({ hasText: 'Delta' }).locator('svg').first().click();
  await expect(page).toHaveURL(/\/efficiency\?range=all&account=claude-delta$/);
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Delta');
  await expect(page.getByRole('heading', { name: 'History · all time' })).toBeVisible();
  // All time is its own average, as on the one-account page.
  await expect(page.locator('.eff-hero .eff-stat').nth(3)).not.toContainText('all-time average');
});

test('the monthly Cursor row opens a detail in months', async ({ page }) => {
  await openEfficiency(page);
  await page.getByRole('region', { name: /^Monthly quotas/ }).getByRole('link', { name: 'Cursor' }).click();
  await expect(page).toHaveURL(/\/efficiency\?account=cursor-main$/);
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Cursor');
  const hero = page.locator('.eff-hero .eff-stat');
  await expect(hero.nth(0)).toContainText('22%');
  await expect(hero.nth(1)).toContainText('0.78mo');
  await expect(hero.nth(1)).toContainText('months of paid allowance');
  await expect(hero.nth(2).locator('b')).toHaveText('—');
  await expect(page.getByRole('img', { name: /Cursor: 22% used/ })).toContainText('100% of monthly allowance');
  await expect(page.getByRole('img', { name: /Cursor: 4 windows, \d+% used on average, [\d.]+ mo lost/ })).toBeVisible();
  await expect(page.locator('#eff-body')).not.toContainText('wk');
});

test('a monthly history row opens its account over the range', async ({ page }) => {
  await openEfficiency(page, { query: 'range=12' });
  await page.getByRole('region', { name: /^Monthly quotas/ }).getByRole('link', { name: 'Cursor' }).click();
  await expect(page).toHaveURL(/\/efficiency\?range=12&account=cursor-main$/);
  await expect(page.getByRole('heading', { name: 'History · last 12 months' })).toBeVisible();
  await expect(page.getByRole('heading', { name: 'History · last 12 weeks' })).toHaveCount(0);
});

test('an account with no window in the range says so and offers the way back', async ({ page }) => {
  const { efficiencyFixture } = require('./harness');
  await openEfficiency(page, {
    query: 'range=4&account=claude-alpha',
    efficiency: params => {
      const report = efficiencyFixture({ range: params.range, excludeEarly: params.exclude_early === 'true' });
      if (params.range === '4') for (const group of report.groups) group.accounts = group.accounts.filter(account => account.provider_account_id !== 'claude-alpha');
      return report;
    },
  });
  const notice = page.getByRole('status').filter({ hasText: 'no completed window' });
  await expect(notice).toContainText('Alpha has no completed window in the last 4 weeks');
  await notice.getByRole('link', { name: 'All accounts' }).click();
  await expect(page).toHaveURL(/\/efficiency\?range=4$/);
  await expect(page.locator('.eff-ranked')).toBeVisible();
});

test.describe('narrow viewport detail', () => {
  test.use({ viewport: { width: 412, height: 915 } });

  test('a leaderboard row opens the detail without horizontal scroll', async ({ page }) => {
    await openEfficiency(page);
    const item = page.locator('.eff-board li[data-account="claude-main"]').getByRole('link');
    await expect(item.locator('.eff-chev')).toBeAttached();
    const box = await item.boundingBox();
    expect(box.height).toBeGreaterThanOrEqual(44);
    await item.click();
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Claude · main');
    await expect(page.getByRole('img', { name: /Claude · main: 54% used/ })).toBeVisible();
    await expect(page.getByRole('img', { name: /Claude · main: 20 windows/ })).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(412);
  });
});

// One or two weekly accounts render as cards, not a ranked list; their names
// must still open the account detail.
for (const [query, accounts] of [['', 1], ['', 2], ['range=all', 1], ['range=12', 2]]) {
  test(`card names open the account detail (${query || 'last'}, ${accounts} account${accounts === 1 ? '' : 's'})`, async ({ page }) => {
    await openEfficiency(page, { query, efficiency: { accounts } });
    await page.locator('.eff-card').getByRole('link', { name: 'Claude · main' }).click();
    await expect(page).toHaveURL(/account=claude-main/);
    await expect(page.getByRole('link', { name: 'All accounts' })).toBeVisible();
  });
}

// Without a calibrated allowance Redline's share is unknown, so the charts
// show total usage and never call it "used by you".
test('an unmeasured window shows total usage, not usage by you', async ({ page }) => {
  await openEfficiency(page, { efficiency: { accounts: 1, redlineNull: true } });
  const chart = page.getByRole('img', { name: /Claude · main: 54% used \(Redline's share not measured\), 46% expired at reset/ });
  await expect(chart).toContainText('used in total');
  await expect(chart).not.toContainText('used by you');
  await expect(chart).not.toContainText('Redline jobs');
  const key = page.locator('.eff-legend').first();
  await expect(key).toContainText('Used (not split)');
  await expect(key).not.toContainText('Used by you');
});

test('unmeasured history bars are not split into you and Redline', async ({ page }) => {
  await openEfficiency(page, { query: 'range=all', efficiency: { accounts: 1, redlineNull: true } });
  await expect(page.locator('.eff-timeline rect[data-part="you"]')).toHaveCount(0);
  await expect(page.locator('.eff-timeline rect[data-part="used"]').first()).toBeVisible();
  await expect(page.locator('.eff-legend').first()).toContainText('Used (not split)');
});

// Closing a detail before its all-time request finishes puts focus back on
// the row; the request finishing afterwards must not take it away.
test('focus stays on the account link when the background history arrives', async ({ page }) => {
  const state = await openEfficiency(page);
  let release;
  state.efficiencyGate = new Promise(resolve => { release = resolve; });
  await page.locator('tr[data-account="claude-main"] a[data-eff-account]').click();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Claude · main');
  await page.getByRole('link', { name: 'All accounts' }).first().click();
  const link = page.locator('tr[data-account="claude-main"] a[data-eff-account]');
  await expect(link).toBeFocused();
  // Mark the link on screen, so we can tell when the response re-renders it.
  await link.evaluate(element => { element.dataset.beforeHistory = '1'; });
  release();
  await expect(page.locator('a[data-before-history]')).toHaveCount(0);
  await expect(link).toBeFocused();
});

// Legends follow the bars actually drawn: an account whose total is unknown
// can still have measured windows, which keep their blue and green.
test('a timeline legend keeps the split keys while some windows are measured', async ({ page }) => {
  const mixed = params => {
    const report = efficiencyFixture({ accounts: 1, range: params.range });
    const account = report.groups[0].accounts[0];
    account.redline = null;
    account.history[0].redline = null;
    return report;
  };
  await openEfficiency(page, { query: 'range=all', efficiency: mixed });
  const key = page.locator('.eff-legend').first();
  await expect(key).toContainText('Used by you');
  await expect(key).toContainText('Used (not split)');
});

test('an unmeasured last window in the detail lists only what it draws', async ({ page }) => {
  await openEfficiency(page, { query: 'account=claude-main', efficiency: { accounts: 8, redlineNull: true } });
  const fill = page.locator('.eff-card').filter({ has: page.locator('.eff-fill') }).first();
  await expect(fill.locator('.eff-legend')).toContainText('Used (not split)');
  await expect(fill.locator('.eff-legend')).not.toContainText('Used by you');
});

// A brand-new account has completed one window; "1 windows" reads wrong on screen and aloud.
test('a single completed window is described in the singular', async ({ page }) => {
  await openEfficiency(page, {
    query: 'range=all',
    efficiency: params => {
      const report = efficiencyFixture({ accounts: 1, range: params.range });
      for (const group of report.groups) {
        const account = group.accounts[0];
        account.history = account.history.slice(-1);
        const [window] = account.history;
        Object.assign(account, { windows: 1, early_windows: window.kind === 'early' ? 1 : 0, used: 1 - window.lost, lost: window.lost, redline: window.redline });
        Object.assign(group.totals, { windows: 1, early_windows: account.early_windows, used: account.used, lost: account.lost, redline: account.redline });
      }
      return report;
    },
  });
  await expect(page.locator('.eff-hero .eff-stat').nth(0)).toContainText('across 1 window');
  await expect(page.locator('.eff-hero .eff-stat').nth(0)).not.toContainText('1 windows');
  await expect(page.locator('.eff-card-head').first()).not.toContainText('1 windows');
  await expect(page.getByRole('img', { name: /Claude · main: 1 window, \d+% used on average/ })).toBeVisible();
});
