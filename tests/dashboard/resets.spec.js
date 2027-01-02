const { test, expect } = require('@playwright/test');
const { loadDashboard, loadMobileDashboard } = require('./harness');

const KEY = 'announcement:104';
function resetsFixture() {
  return {
    generated_at: '2026-07-20T19:00:00Z', monitoring: true, last_checked_at: '2026-07-20T18:56:00Z',
    announced: {
      pending: [{ key: KEY, product: 'Codex', provider: 'codex', status: 'promised', quote: 'Limits reset <b>soon</b>', quote_original: true, author: 'sample',
        url: 'https://example.com/104', feeds: ['tracker'], source_urls: ['javascript:alert(1)'], expected_by: '2026-07-22T19:00:00Z', first_seen_at: '2026-07-20T18:00:00Z',
        effect: { affects_schedule: false, detail: 'Start a firesale to use the remaining allowance before the reset.' }, can_start_firesale: true }],
      recent: [{ key: 'announcement:101', product: 'Codex', provider: 'codex', status: 'unconfirmed', quote: 'By end of day', quote_feed: 'tracker', feeds: ['tracker'], source_urls: [],
        url: 'javascript:alert(1)', expected_by: '2026-07-10T19:00:00Z', first_seen_at: '2026-07-09T19:00:00Z', effect: { affects_schedule: false }, can_start_firesale: false }],
    },
    banked: {
      available: [{ account: 'claude-main', provider: 'claude', title: '1 full reset', count: 1, stale: false, resets: [{ count: 1, kind: 'full', expires_at: '2026-07-21T19:00:00Z' }],
        effect: { affects_schedule: true, at: '2026-07-21T18:00:00Z', detail: 'Jobs are paced to that time.' } }],
      recent: [{ id: 'reset:x', account: 'codex-main', provider: 'codex', status: 'expired', at: '2026-07-15T19:00:00Z', detail: 'It expired.' }],
    },
    notices: [{ id: `announced:${KEY}:2026-07-22T19:00:00Z`, section: 'announced', text: 'Codex reset expected by', at: '2026-07-22T19:00:00Z' }],
  };
}
// Registered after the harness's catch-all, so it answers first.
async function serveResets(page, resets) {
  const posts = [];
  await page.route('http://redline.test/v1/resets', route => route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(resets) }));
  await page.route('http://redline.test/v1/reset-signals/firesale', route => {
    posts.push(route.request().postDataJSON());
    return route.fulfill({ status: 200, contentType: 'application/json', body: '{}' });
  });
  return posts;
}
const go = (page, hash) => page.evaluate(value => { location.hash = value; }, hash);

for (const newLayout of [true, false]) {
  test(`desktop resets page opens the named announcement (${newLayout ? 'new' : 'classic'} layout)`, async ({ page }) => {
    await loadDashboard(page, { newLayout });
    const posts = await serveResets(page, resetsFixture());
    await go(page, '#Resets/announcement%3A101');
    await expect(page.locator('#control-view')).toBeHidden();
    await expect(page.getByRole('heading', { name: 'Resets', exact: true })).toHaveCount(1);
    const past = page.locator('[data-reset="announcement:101"]');
    await expect(past).toHaveAttribute('open', '');
    await expect(past).toContainText('The deadline passed without a completion report.');
    const card = page.locator(`[data-reset="${KEY}"]`);
    await expect(card).toContainText('Limits reset <b>soon</b>');
    await expect(card.getByRole('link')).toHaveCount(1);
    await expect(past.getByRole('link')).toHaveCount(0);
    await expect(page.locator('[data-banked="claude-main"]')).toContainText('Changing the schedule');
    page.on('dialog', dialog => dialog.accept());
    await card.getByRole('button', { name: 'Start firesale' }).click();
    await expect.poll(() => posts).toEqual([{ announcement_key: KEY, action: 'start' }]);
    await go(page, newLayout ? '#Queue' : '');
    await expect(page.locator('#resets-view')).toBeHidden();
    await expect(page.locator('#control-view')).toBeVisible();
  });
}

test('an alert opens a reset the loaded page has not seen yet', async ({ page }) => {
  await loadDashboard(page, { newLayout: true });
  const resets = resetsFixture();
  await serveResets(page, resets);
  await go(page, '#Resets');
  await expect(page.locator(`[data-reset="${KEY}"]`)).toBeVisible();
  await go(page, '#Queue');
  resets.announced.recent.unshift({ ...resets.announced.recent[0], key: 'announcement:105', status: 'completed', resolved_at: '2026-07-20T18:59:00Z' });
  await go(page, '#Resets/announcement%3A105');
  await expect(page.locator('[data-reset="announcement:105"]')).toHaveAttribute('open', '');
});

test('an alert is not covered by an open dialog, and keeps its highlight through a redraw', async ({ page }) => {
  await loadDashboard(page, { newLayout: true });
  const resets = resetsFixture();
  await serveResets(page, resets);
  await page.evaluate(() => document.querySelector('#logs-dialog').showModal());
  await go(page, '#Resets/' + encodeURIComponent(KEY));
  const card = page.locator(`[data-reset="${KEY}"]`);
  await expect(card).toHaveClass(/rs-target/);
  await expect(page.locator('dialog[open]')).toHaveCount(0);
  // The deadline passes while the page is open: it must not look current.
  await page.clock.fastForward('49:00:00');
  await expect(card).toContainText('Deadline passed');
  await expect(card).toHaveClass(/rs-target/);
  await expect(card).not.toContainText('complete');
});

test('a failed check is not reported as nothing pending', async ({ page }) => {
  const resets = resetsFixture();
  resets.announced.pending = []; resets.check_failed = true;
  await loadDashboard(page);
  await serveResets(page, resets);
  await go(page, '#Resets');
  await expect(page.locator('#resets')).toContainText('Could not check for announcements');
  await expect(page.locator('#resets')).not.toContainText('No announced resets pending');
});

test('mobile banner stays dismissed until the deadline changes', async ({ page }) => {
  const resets = resetsFixture();
  await loadMobileDashboard(page);
  await serveResets(page, resets);
  await page.reload();
  const banner = page.locator('#m-resets-banner');
  await expect(banner).toContainText('Codex reset expected by');
  await banner.getByRole('button').click();
  await expect(banner).toBeHidden();
  await expect(page.locator('#m-resets-link')).toBeFocused();
  await page.reload();
  await expect(page.locator('[data-testid="provider-card"]').first()).toBeVisible();
  await expect(banner).toBeHidden();
  resets.notices[0].id += ':moved';
  await page.reload();
  await expect(banner).toBeVisible();
});

test('mobile resets page switches sections and returns to usage', async ({ page }) => {
  await loadMobileDashboard(page);
  await serveResets(page, resetsFixture());
  await go(page, '#Resets/banked');
  await expect(page.getByRole('heading', { name: 'Resets', exact: true })).toBeInViewport();
  await go(page, '#Resets/announced');
  await expect(page.locator(`[data-reset="${KEY}"]`)).toBeVisible();
  await expect(page.locator('#m-tab-usage')).toHaveAttribute('aria-selected', 'true');
  await page.getByRole('button', { name: /^Banked/ }).click();
  await expect(page.locator('[data-banked="claude-main"]')).toBeVisible();
  await expect(page.locator(`[data-reset="${KEY}"]`)).toBeHidden();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.getByRole('link', { name: 'Back to usage' }).click();
  await expect(page.locator('#m-usage-panel')).toBeVisible();
  await expect(page.locator('#m-resets-panel')).toBeHidden();
});
