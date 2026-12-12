const { test, expect } = require('@playwright/test');
const assert = require('node:assert/strict');
const {
  profileFixture,
  loadDashboard,
  dashboardFixture,
  cursorUsageFixture,
  apiCreditsProviderFixture,
  claudeCreditsProviderFixture,
} = require('./harness');

const open = (page, options) =>
  loadDashboard(page, { newLayout: true, ...options });
const emit = (page, data) =>
  page.evaluate(
    (data) => window.__redlineEventSources[0].emit('dashboard', data),
    data,
  );

test('defaults to Queue, protects the draft and remembers both layouts at phone width', async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 850 });
  await open(page);
  const button = page.locator('#layout-switch');
  await expect(button).toHaveText('Switch to Classic');
  await page.fill('#draftPrompt', 'Keep this');
  page.once('dialog', (d) => d.dismiss());
  await button.click();
  await expect(page.locator('#draftPrompt')).toHaveValue('Keep this');
  await page.fill('#draftPrompt', '');
  await button.click();
  await expect(page.locator('#new-task')).toBeVisible();
  await page.reload();
  await expect(button).toHaveText('Use new dashboard');
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth),
  ).toBeLessThanOrEqual(390);
  await button.click();
  await expect(page.locator('#composeLive')).toBeVisible();
  await page.reload();
  await expect(page.locator('#composeLive')).toBeVisible();
});

test('editable template and profile selection survive validation and save exactly once', async ({
  page,
}) => {
  const state = await open(page, { taskCreateError: 'Try again' });
  await page.fill('#draftPrompt', 'Keep this');
  await page.click('#useTemplate');
  await page.fill('#templateSearch', 'bug');
  await page.press('#templateSearch', 'Enter');
  await expect(page.locator('#draftPrompt')).toHaveValue(
    state.taskTemplates[0].prompt + '\n\nKeep this',
  );
  const prompt = 'Customized\nKeep this';
  await page.fill('#draftPrompt', prompt);
  await page.fill('#quickProfileSearch', 'pi-custom');
  await page.press('#quickProfileSearch', 'Enter');
  await page.click('#composeLive .primary-button');
  await expect(page.locator('#task-prompt')).toHaveValue(prompt);
  await page.uncheck('#task-enabled');
  await page.click('#save-task');
  await expect(page.locator('#task-form-error')).toHaveText(/Try again/);
  await expect(page.locator('#draftPrompt')).toHaveValue(prompt);
  state.taskCreateError = '';
  await page.click('#save-task');
  await expect(page.locator('#task-dialog')).toBeHidden();
  expect(state.tasks['created-task']).toMatchObject({
    prompt,
    execution_profile_id: 'pi-custom',
    priority: 80,
    type: 'recurring',
    enabled: false,
    require_repo_change: true,
  });
  await expect(page.locator('#draftPrompt')).toHaveValue('');
  await expect(page.locator('#starter')).toBeHidden();
});

test('account controls stay connected through live refresh and address the right provider', async ({
  page,
}) => {
  const state = await open(page);
  await page.click('[data-account="codex-main"]');
  const policy = page.locator('#sheetBody [data-provider-policy]');
  await policy.focus();
  await emit(page, state.dashboard);
  await expect(policy).toBeFocused();
  await policy.selectOption('late');
  await expect.poll(() => state.dashboard.providers[1].policy).toBe('late');
  expect(state.requests.filter((r) => r.method === 'PATCH')).toHaveLength(1);
  await page.click('#seeJobs');
  await expect(page.locator('#accountFilter')).toHaveValue('codex-main');
  await page.click('.jobLive');
  await expect(page.locator('#task-profileSearch')).toHaveValue('codex-devx');
  await expect(page.locator('#task-interval')).toBeVisible();
  await page.fill('#task-priority', '92');
  await page.click('#save-task');
  await expect(page.locator('#task-dialog')).toBeHidden();
  expect(state.tasks['audit-auth'].priority).toBe(92);
});

test('Usage keeps credit issuers separate and suppresses stale telemetry', async ({
  page,
}) => {
  const dashboard = dashboardFixture();
  const a = apiCreditsProviderFixture(),
    b = claudeCreditsProviderFixture();
  dashboard.providers.push(a, b);
  dashboard.cursor_usage = cursorUsageFixture();
  await open(page, { dashboard });
  await page.click('a[data-view="Usage"]');
  for (const [issuer, account] of [
    ['codex', a],
    ['claude', b],
  ])
    await expect(
      page.locator(
        '[data-family="' + issuer + '"] [data-account="' + account.id + '"]',
      ),
    ).toBeVisible();
  await page.click('[data-cursor="weekly"]');
  await expect(page.locator('#sheetBody')).toContainText('Grok Bot');
  await page.click('#closeSheet');
  const card = page.locator('[data-account="claude-main"]');
  await expect(card).toContainText('53%');
  dashboard.providers[0].snapshot_stale = true;
  await emit(page, dashboard);
  await expect(card).not.toContainText('53%');
  await expect(card).not.toContainText('62%');
});

test('new users can reach setup with no execution profiles', async ({
  page,
}) => {
  await open(page, { profiles: [] });
  await page.click('#composeLive .primary-button');
  await expect(page.locator('#onboarding-dialog')).toBeVisible();
});

test('keyboard shortcuts and navigation preserve the draft through live updates', async ({
  page,
}) => {
  const state = await open(page);
  await page.keyboard.press('n');
  await expect(page.locator('#draftPrompt')).toBeFocused();
  await page.keyboard.type('Test');
  for (const name of ['Activity', 'Decisions', 'Queue']) {
    await page.click('a[data-view="' + name + '"]');
    await expect(page.locator('#pageTitle')).toHaveText(name);
    await emit(page, state.dashboard);
  }
  await expect(page.locator('#draftPrompt')).toHaveValue('Test');
  await page.keyboard.press('/');
  await expect(page.locator('#query')).toBeFocused();
});

test('profile search handles keyboard selection and large lists on desktop and phone', async ({
  page: p,
}) => {
  const [base] = profileFixture();
  const profiles = Array.from({ length: 36 }, (_, i) => ({
    ...base,
    id: 'build-' + i,
    repository: '/projects/' + (i === 12 ? 'orchard' : 'atlas'),
    model: 'test-model-' + i,
  }));

  await open(p, { profiles });
  await p.waitForSelector('#quickProfile option:nth-child(37)', {
    state: 'attached',
  });
  for (const width of [1280, 390]) {
    await p.setViewportSize({ width, height: 850 });
    await p.click('#quickProfileSearch');
    await p.fill('#quickProfileSearch', 'orchard model');
    assert.equal(
      await p.locator('#quickProfileSearchList [role=option]').count(),
      1,
    );
    await p.press('#quickProfileSearch', 'Enter');
    assert.equal(await p.inputValue('#quickProfile'), 'build-12');
    await p.fill('#quickProfileSearch', 'nonexistent');
    await p.press('#quickProfileSearch', 'Enter');
    assert.equal(await p.locator('#task-dialog[open]').count(), 0);
    await p.press('#quickProfileSearch', 'Escape');
    assert.equal(await p.inputValue('#quickProfileSearch'), 'build-12');
    await p.fill('#quickProfileSearch', 'build-2');
    await p.press('#quickProfileSearch', 'ArrowDown');
    await p.press('#quickProfileSearch', 'Enter');
    assert.equal(await p.inputValue('#quickProfile'), 'build-20');
    await p.click('#composeLive .primary-button');
    await p.waitForSelector('#task-dialog[open]');
    assert.equal(await p.inputValue('#task-profileSearch'), 'build-20');
    await p.click('#task-profileSearch');
    await p.fill('#task-profileSearch', 'orchard');
    await p.press('#task-profileSearch', 'Escape');
    assert(await p.locator('#task-dialog').isVisible());
    await p.fill('#task-profileSearch', 'test-model-35');
    await p.click('#task-profileSearchList [role=option]');
    assert.equal(await p.inputValue('#task-profile'), 'build-35');
    assert(await p.locator('#task-profileSearchList').isHidden());
    await p.click('#cancel-task');
    await p.click('#profilesLink');
    await p.fill('#filterProfiles', 'orchard');
    assert.equal(await p.locator('.profile-card:visible').count(), 1);
    await p.fill('#filterProfiles', '');
    assert.equal(await p.locator('.profile-card:visible').count(), 36);
    await p.click('#close-profiles');
  }
});
test('a paused provider resumes before retrying a failed job', async ({
  page,
}) => {
  const dashboard = dashboardFixture();
  dashboard.runs[0].state = 'failed';
  dashboard.tasks[0].state = 'failed';
  dashboard.providers[1].paused = true;
  const state = await open(page, { dashboard });
  await page.click('[data-failure-retry]');
  await expect
    .poll(() =>
      state.requests.filter((r) => r.method === 'POST').map((r) => r.path),
    )
    .toEqual(['/v1/providers/codex-main/resume', '/v1/tasks/audit-auth/retry']);
});

test('review requires a deliberate profile and exposes template timing and requirements', async ({
  page,
}) => {
  const state = await open(page);
  await page.click('#useTemplate');
  await page.click('[data-choice="bug-hunt"]');
  await page.click('#composeLive .primary-button');
  await expect(page.locator('#task-profileSearch')).toHaveValue('');
  await expect(page.locator('#task-interval')).toBeVisible();
  await expect(page.locator('.moreJob summary')).toContainText('3d');
  await expect(page.locator('#task-dialog')).toContainText('Repository access');
  await page.click('#save-task');
  await expect(page.locator('#task-profileSearch')).toBeFocused();
  expect(state.requests.filter((r) => r.method === 'POST')).toEqual([]);
});

test('mobile health, job tier, and zero-result filters survive a live change', async ({
  page,
}) => {
  await page.setViewportSize({ width: 320, height: 820 });
  const state = await open(page);
  await expect(page.locator('#health-pill')).toBeVisible();
  await expect(page.locator('#scheduleState')).toBeVisible();
  await expect(page.locator('.compactRule')).toBeVisible();
  await expect(page.locator('.compactRule')).toContainText('P70');
  await page.selectOption('#statusFilter', 'queued');
  state.dashboard.tasks[0].state = 'running';
  await emit(page, state.dashboard);
  await expect(page.locator('#statusFilter')).toHaveValue('queued');
  await expect(page.locator('#jobsLive')).toContainText('No matching jobs');
  await page.selectOption('#statusFilter', '');
  await page.fill('#query', 'well_behind');
  await expect(page.locator('.jobLive')).toBeVisible();
});

test('switching between accounts stays live and missing session data is not labeled unlimited', async ({
  page,
}) => {
  const dashboard = dashboardFixture();
  dashboard.providers.push({ ...dashboard.providers[1], id: 'codex-extra' });
  await open(page, { dashboard });
  const account = page.locator('[data-account="codex-main"]');
  await expect(account).toContainText('Not reported');
  await page.click('[data-style="bars"]');
  await expect(account).not.toContainText('No 5h limit');
  await account.click();
  const select = page.locator('.switchAccount select');
  await select.focus();
  dashboard.providers[1].snapshot.weekly.remaining = 0.31;
  await emit(page, dashboard);
  await expect(page.locator('.heroRing')).toContainText('31%');
  await expect(select).toBeFocused();
});

for (const newLayout of [true, false])
  test(
    'parallel run limits and task saves in ' +
      (newLayout ? 'Queue' : 'Classic'),
    async ({ page }) => {
      const state = await loadDashboard(page, { newLayout });
      const calls = [];
      await page.route('**/providers/codex-main/concurrency', async (route) => {
        calls.push(route.request().postDataJSON());
        await route.fulfill({ json: {} });
      });
      const root = newLayout ? '#sheetBody' : '[data-provider-id="codex-main"]';
      await page.click(
        newLayout ? '[data-account="codex-main"]' : root + ' .provider-trigger',
      );
      const control = page.locator(root + ' [data-provider-concurrency]');
      await control.fill('4');
      await control.blur();
      await expect.poll(() => calls).toEqual([{ max_concurrent_runs: 4 }]);
      if (newLayout) await page.click('#closeSheet');
      else await page.click('.queue-panel h1');
      await page.click(newLayout ? '.jobLive' : '[data-task-row="audit-auth"]');
      await page.fill('#task-name', 'Renamed job');
      await page.click('#save-task');
      await expect
        .poll(() => state.tasks['audit-auth'].name)
        .toBe('Renamed job');
    },
  );

test('refreshing profiles preserves a chosen account or clears a removed one', async ({
  page,
}) => {
  const state = await open(page);
  await page.click('.jobLive');
  const picker = page.locator('#task-profileSearch');
  await expect(picker).toHaveValue('codex-devx');
  state.profiles.unshift({ ...state.profiles[1], id: 'another-profile' });
  await page.evaluate(() => loadProfiles(true));
  await expect(page.locator('#task-profile')).toHaveValue('codex-devx');
  await picker.fill('another-profile');
  await picker.press('Enter');
  await expect(page.locator('#task-profile')).toHaveValue('another-profile');
  state.profiles.shift();
  await page.evaluate(() => loadProfiles(true));
  await expect(picker).toHaveValue('');
  await expect(page.locator('#task-profile')).toHaveValue('');
});
