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
const resumeRetry = (account) => ({
  method: 'POST',
  path: '/v1/tasks/audit-auth/retry',
  body: { resume_account: account },
});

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

test('the account sheet counts a single job in the singular', async ({
  page,
}) => {
  const state = await open(page);
  await page.click('[data-account="codex-main"]');
  await expect(page.locator('#seeJobs')).toHaveText('View 1 job →');
  state.dashboard.tasks.push({ ...state.dashboard.tasks[0], id: 'second' });
  await emit(page, state.dashboard);
  await expect(page.locator('#seeJobs')).toHaveText('View 2 jobs →');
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
test('a paused provider resumes with the retry of a failed job', async ({
  page,
}) => {
  const dashboard = dashboardFixture();
  dashboard.runs[0].state = 'failed';
  dashboard.tasks[0].state = 'failed';
  dashboard.providers[1].paused = true;
  const state = await open(page, { dashboard });
  page.once('dialog', d => d.dismiss());
  await page.click('[data-failure-retry]');
  expect(state.requests).toHaveLength(0);
  page.once('dialog', d => d.accept());
  await page.click('[data-failure-retry]');
  await expect
    .poll(() =>
      state.requests.filter((r) => r.method === 'POST'),
    )
    .toEqual([resumeRetry('codex-main')]);
});
for (const from of ['banner', 'dialog'])
  test(`a job that moves before a ${from} retry resumes nothing until confirmed again`, async ({
    page,
  }) => {
    const dashboard = dashboardFixture();
    dashboard.runs[0].state = dashboard.tasks[0].state = 'failed';
    for (const provider of dashboard.providers) provider.paused = true;
    const state = await open(page, { dashboard });
    state.tasks['audit-auth'].state = 'failed';
    if (from === 'dialog') await page.click('[data-job="audit-auth"]');
    const button = from === 'dialog' ? '#retry-task' : '[data-failure-retry]';
    const error = from === 'dialog' ? '#task-form-error' : '#error-banner';
    const confirmations = [];
    page.on('dialog', (d) => {
      confirmations.push(d.message());
      return d.accept();
    });
    // Another client moves the job after this page loaded it.
    dashboard.tasks[0].provider_account_id = 'claude-main';
    await page.click(button);
    await expect(page.locator(error)).toContainText(
      'now uses account claude-main',
    );
    await expect(page.locator(error)).not.toContainText('may have resumed');
    expect(state.requests).toEqual([resumeRetry('codex-main')]);
    expect(dashboard.providers.map((p) => p.paused)).toEqual([true, true]);
    await page.click(button);
    await expect
      .poll(() => state.requests)
      .toEqual([resumeRetry('codex-main'), resumeRetry('claude-main')]);
    expect(confirmations[0]).toContain('all jobs on codex-main');
    expect(confirmations[1]).toContain('all jobs on claude-main');
    expect(dashboard.providers.map((p) => p.paused)).toEqual([false, true]);
  });
// A failed job stays failed when it is moved to another account's profile, so
// the run that failed can name an account the retry will not use.
for (const paused of ['claude-main', 'codex-main'])
  test(`retrying a moved job follows its current account when ${paused} is paused`, async ({
    page,
  }) => {
    const dashboard = dashboardFixture();
    dashboard.runs[0].state = 'failed';
    dashboard.runs[0].provider_account_id = 'claude-main';
    dashboard.tasks[0].state = 'failed';
    dashboard.providers.find((p) => p.id === paused).paused = true;
    const resumes = paused === 'codex-main';
    const state = await open(page, { dashboard });
    await expect(page.locator('[data-failure-retry]')).toHaveText(
      resumes ? 'Resume & retry' : 'Retry job',
    );
    page.on('dialog', (d) => d.accept());
    await page.click('[data-failure-retry]');
    await expect
      .poll(() =>
        state.requests.filter((r) => r.method === 'POST'),
      )
      .toEqual([
        resumes
          ? resumeRetry('codex-main')
          : { method: 'POST', path: '/v1/tasks/audit-auth/retry' },
      ]);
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
  await expect(account).toContainText('No 5h limit');
  dashboard.providers[1].snapshot.short_window_unavailable = true;
  await emit(page, dashboard);
  await expect(account).toContainText('Unavailable');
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

test('queued jobs distinguish continuing and restarting after a limit, including scheduler holds', async ({
  page,
}) => {
  const dashboard = dashboardFixture();
  const task = dashboard.tasks[0];
  task.retry_not_before = '2026-07-20T22:00:00Z';
  task.resume_run_id = 'run-limited';
  await open(page, { dashboard });
  const row = page.locator('.jobLive');
  await expect(row).toContainText('Resumes in 3 hrs');
  await expect(row).toContainText('continues after reset');
  dashboard.tasks.push({
    ...task,
    id: 'ready',
    name: 'Ready job',
    retry_not_before: null,
  });
  await emit(page, dashboard);
  await page.selectOption('#statusFilter', 'waiting_for_reset');
  await expect(row).toHaveCount(1);
  delete task.resume_run_id;
  await emit(page, dashboard);
  await expect(row).toContainText('Retry after');
  await expect(row).toContainText('restarts after reset');
  dashboard.scheduler.enabled = false;
  await emit(page, dashboard);
  await expect(row).toContainText('Scheduler off');
  await expect(row).not.toContainText('Retry after');
});

test('scheduling changes require confirmation from the new header and settings', async ({
  page,
}) => {
  const dashboard = dashboardFixture();
  dashboard.scheduler.enabled = false;
  const state = await open(page, { dashboard });
  await page.click('#scheduleState');
  await expect(page.locator('#primer-accounts')).toHaveCSS('display', 'grid');
  await page.click('#settingsEnable');
  expect(state.requests).toEqual([]);
  await page.click('#scheduler-enable');
  await expect(page.locator('#scheduleState')).toHaveText('Auto-run on');
  await page.click('#settings');
  await page.click('#scheduler-stop');
  await page.click('#scheduler-stop-dialog [value=cancel]');
  expect(dashboard.scheduler.enabled).toBe(true);
  await page.click('#settings');
  await page.click('#scheduler-stop');
  await page.click('#scheduler-stop-dialog [value=disable]');
  await expect(page.locator('#scheduleState')).toHaveText('Auto-run off');
});

for (const start of [true, false])
  test(
    'first job ' +
      (start ? 'starts only that job' : 'stays queued') +
      ' after explicit review',
    async ({ page }) => {
      const dashboard = dashboardFixture();
      dashboard.tasks = [];
      dashboard.runs = [];
      dashboard.scheduler.enabled = false;
      const state = await open(page, { dashboard, waitForReady: false });
      await page.waitForSelector('#quickProfile option:nth-child(2)', {
        state: 'attached',
      });
      await page.fill('#draftPrompt', 'First task');
      await page.click('#quickProfileSearch');
      await page.press('#quickProfileSearch', 'Enter');
      await page.click('#composeLive .primary-button');
      await expect(page.locator('#task-schedule')).toBeVisible();
      await page.locator('#task-schedule').setChecked(start);
      await page.click('#save-task');
      await expect(page.locator('#task-dialog')).toBeHidden();
      await expect.poll(() => dashboard.scheduler.enabled).toBe(start);
      expect(
        state.requests.find((r) => r.path === '/v1/tasks').body
          .require_scheduler_off,
      ).toBe(true);
      expect(
        state.requests
          .filter((r) => r.path === '/v1/scheduler/enable')
          .map((r) => r.onlyTask),
      ).toEqual(start ? ['created-task'] : []);
      await expect(page.locator('#draftPrompt')).toHaveValue('');
    },
  );

test('usage labels Antigravity model groups, active primers and fresh Duet balances', async ({
  page,
}) => {
  const dashboard = dashboardFixture();
  const base = dashboard.providers[0];
  const partner = {
    ...base,
    id: 'partner',
    label: 'Work',
    provider: 'antigravity',
    antigravity_pool: 'partner',
    primer: {
      supported: true,
      antigravity_partner: true,
      timezone: 'UTC',
      settings: {
        enabled: true,
        mode: 'reset',
        model: 'claude',
        times: [],
        days: [],
      },
    },
  };
  const duet = {
    ...base,
    id: 'duet',
    provider: 'duet',
    display_balance: '123 credits left',
  };
  dashboard.providers.push(
    partner,
    {
      ...base,
      id: 'gemini',
      label: 'Work',
      provider: 'antigravity',
      antigravity_pool: 'gemini',
    },
    duet,
  );
  await open(page, { dashboard });
  await page.click('a[data-view=Usage]');
  for (const style of ['rings', 'bars']) {
    await page.click('[data-style=' + style + ']');
    await expect(page.locator('[data-account=partner]')).toContainText(
      'Work · Claude & GPT',
    );
    await expect(page.locator('[data-account=gemini]')).toContainText(
      'Work · Gemini',
    );
    await expect(page.locator('[data-account=duet]')).toContainText(
      '123 credits left',
    );
    await expect(page.locator('[data-account=partner]')).toContainText(
      'Window primer on',
    );
  }
  duet.label = 'Duet ' + duet.display_balance;
  partner.primer.supported = false;
  await emit(page, dashboard);
  await expect(page.locator('[data-account=partner]')).toContainText(
    'Primer unavailable',
  );
  await expect(page.locator('[data-account=duet] .duetBalance')).toHaveCount(0);
  await page.click('[data-style=rings]');
  await expect(page.locator('[data-account=duet]')).toContainText(
    '123 credits left',
  );
  await expect(page.locator('[data-account=duet] .duetBalance')).toHaveCount(0);
  delete duet.label;
  dashboard.providers.find((p) => p.id === 'gemini').account_status =
    'signed_out';
  duet.snapshot_stale = true;
  await emit(page, dashboard);
  await expect(page.locator('[data-account=duet]')).not.toContainText(
    '123 credits left',
  );
  await expect(page.locator('[data-account=gemini]')).toContainText(
    'agy login',
  );
  await page.click('[data-account=partner]');
  await expect(page.locator('#accountName')).toContainText('Claude & GPT');
  await page.click('#sheetBody [data-primer-configure]');
  await expect(page.locator('#primer-intro')).toContainText(
    'shared Claude and GPT',
  );
});

test('banked reset preferences are accessible directly from the account on a phone', async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 820 });
  const dashboard = dashboardFixture();
  dashboard.providers[0].banked_reset_settings = {
    provider_account_id: 'claude-main',
    on_expiry: 'notify',
    redeem_lead: '1h',
    remind_before: [],
    source: 'default',
    automatic_available: true,
    reminders_enabled: true,
  };
  await open(page, { dashboard });
  await page.click('[data-account="claude-main"]');
  await expect(page.locator('#accountReset')).toContainText(
    'Remind me 1h before',
  );
  await page.click('#accountReset');
  await expect(
    page.locator('#reset-dialog').getByLabel('Remind me', { exact: true }),
  ).toBeChecked();
  await page.click('#cancel-reset');
  await expect(page.locator('#accountSheet')).toBeVisible();
});

test('account filters follow renames and keep historical jobs after removal', async ({ page }) => {
  const { dashboard } = await open(page);
  const filter = page.locator('#accountFilter');
  await filter.selectOption('codex-main');
  dashboard.providers.find(p => p.id === 'codex-main').label = 'Studio';
  await emit(page, dashboard);
  await expect(filter.locator('option:checked')).toHaveText('Studio · codex-main');
  dashboard.providers = dashboard.providers.filter(p => p.id !== 'codex-main');
  await emit(page, dashboard);
  await expect(filter).toHaveValue('codex-main');
  await expect(page.locator('.jobLive').first()).toBeVisible();
});

test('failed job actions fit narrow screens in both layouts', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 810 });
  const dashboard = dashboardFixture();
  dashboard.tasks[0].state = 'failed';
  dashboard.runs.unshift({
    id: 'failure', task_id: dashboard.tasks[0].id, state: 'failed',
    started_at: new Date().toISOString(), completed_at: new Date().toISOString(),
    provider_account_id: dashboard.tasks[0].provider_account_id,
  });
  await open(page, { dashboard });
  for (const layout of ['Switch to Classic', 'Use new dashboard']) {
    await expect(page.locator('#layout-switch')).toHaveText(layout);
    await expect(page.locator('[data-failure-retry]')).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(375);
    if (layout === 'Switch to Classic') await page.click('#layout-switch');
  }
});

test('status icons distinguish job state from unread activity', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.mac_alerts = true;
  dashboard.scheduler.enabled = true;
  const states = ['queued', 'running', 'completed', 'failed', 'disabled'];
  dashboard.tasks = states.map(state => ({ ...dashboard.tasks[0], id: state, state, enabled: state !== 'disabled' }));
  dashboard.runs = ['completed', 'failed', 'running', 'usage_limit_waiting'].map(outcome => ({
    ...dashboard.runs[0], id: outcome, outcome, state: outcome === 'usage_limit_waiting' ? 'failed' : outcome,
    activity_read_at: outcome === 'failed' ? dashboard.runs[0].started_at : null,
  }));
  dashboard.unread_runs = 100;
  await open(page, { dashboard });
  for (const state of states) {
    const badge = page.locator(`[data-job="${state}"] .job-badge.${state}`);
    await expect(badge).toHaveText(new RegExp(state, 'i'));
    await expect(badge.locator('svg')).toBeVisible();
  }
  await page.click('a[data-view=Activity]');
  await expect(page.locator('#run-count')).toHaveText('100 new');
  await expect(page.locator('[data-run=completed] .new-label')).toBeVisible();
  await expect(page.locator('[data-run=completed] .job-badge')).toHaveText('Completed');
  await expect(page.locator('[data-run=failed] .new-label')).toHaveCount(0);
  await expect(page.locator('[data-run=failed] .job-badge')).toHaveText('Failed');
  await expect(page.locator('[data-run=usage_limit_waiting] .job-badge')).toHaveText('Usage limit');
  await expect(page.locator('.activity-shell.unread').first()).toHaveCSS('background-image', 'none');
  await page.setViewportSize({ width: 375, height: 800 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(375);
  await page.click('#settings');
  await expect(page.locator('[aria-controls=notification-settings]')).toBeVisible();
});

test('Queue exposes IDs, status search, pagination keys and compact unread activity', async ({page}) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = Array.from({length: 27}, (_, i) => ({
    ...dashboard.tasks[0], id: 'check-' + i, state: i === 26 ? 'failed' : 'queued',
  }));
  dashboard.unread_runs = 8;
  await page.setViewportSize({width: 390, height: 820});
  await open(page,{dashboard});
  await page.keyboard.press(']');
  await expect(page.locator('.jobLive').first()).toContainText('check-25');
  await page.keyboard.press('[');
  await expect(page.locator('.jobLive').first()).toContainText('check-0');
  const activity = page.locator('a[data-view=Activity]');
  await expect(activity).toHaveAccessibleName('Activity, 8 unread');
  expect(await activity.evaluate(el => getComputedStyle(el, '::after').width)).toBe('7px');
  await activity.click();
  await expect(page.locator('body')).toHaveAttribute('data-view', 'Activity');
  await page.keyboard.press('/');
  await expect(page.locator('#query')).toBeFocused();
  await page.fill('#query','failed');
  await expect(page.locator('.jobLive')).toHaveCount(1);
  await expect(page.locator('.jobLive')).toContainText('check-26');
});

test('a Queue shortcut wins over a pending Activity navigation', async ({page}) => {
  await open(page, {dashboard: dashboardFixture()});
  await page.evaluate(() => {
    location.hash = 'Activity';
    document.body.dispatchEvent(new KeyboardEvent('keydown', {key: '/', bubbles: true}));
  });
  await expect(page).toHaveURL(/#Queue$/);
  await expect(page.locator('#query')).toBeFocused();
  await page.fill('#query', 'failed');
});

test('a saved failed job can be retried even if another run owns the banner', async ({page}) => {
  const dashboard = dashboardFixture();
  dashboard.tasks[0].state = 'failed';
  dashboard.providers.find(p => p.id === dashboard.tasks[0].provider_account_id).paused = true;
  const state = await open(page, {dashboard});
  state.tasks['audit-auth'].state = 'failed';
  await page.click('.jobLive');
  page.once('dialog', d => d.dismiss());
  await page.click('#retry-task');
  expect(state.requests).toHaveLength(0);
  page.once('dialog', d => d.accept());
  await page.click('#retry-task');
  await expect(page.locator('#task-dialog')).toBeHidden();
  expect(state.requests).toEqual([resumeRetry('codex-main')]);
});

test('Review opens during Hermes discovery and explains a saved prompt override', async ({page}) => {
  const profiles = [{id:'remote',provider_account_id:'codex-main',agent_context_id:'ctx',harness_type:'hermes'}];
  await open(page,{profiles, agentContexts:[{id:'ctx',runtime_connection_id:'host'}]});
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  await page.route('**/runtime-connections/host/jobs', async route => {
    await gate;
    await route.fulfill({json:[{id:'existing',name:'Existing job',enabled:true}]});
  });
  await page.fill('#draftPrompt','Custom text');
  await page.fill('#quickProfileSearch','remote');
  await page.press('#quickProfileSearch','Enter');
  await page.click('#composeLive .primary-button');
  try {
    await expect(page.locator('#task-runtime-job-status')).toBeVisible();
    await expect(page.locator('#task-runtime-job-status')).toContainText('Discovering');
  } finally {
    release();
  }
  await page.selectOption('#task-runtime-job','existing');
  await expect(page.locator('#runtime-prompt-note')).toBeVisible();
  await page.selectOption('#task-runtime-job','');
  await expect(page.locator('#runtime-prompt-note')).toBeHidden();
  await expect(page.locator('#task-prompt')).toHaveValue('Custom text');
});

test('clearing a saved Hermes binding during discovery survives save', async ({page}) => {
  const state = await open(page, {
    profiles: [{id:'remote', provider_account_id:'codex-main', harness_type:'hermes', agent_context_id:'ctx'}],
    agentContexts: [{id:'ctx', runtime_connection_id:'host'}],
  });
  Object.assign(state.tasks['audit-auth'], {execution_profile_id:'remote', runtime_job_id:'weekly'});
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  await page.route('**/runtime-connections/host/jobs', async route => {
    await gate;
    await route.fulfill({json:[{id:'weekly', enabled:true}]});
  });
  await page.click('[data-job="audit-auth"]');
  const select = page.locator('#task-runtime-job');
  try {
    await expect(select).toHaveValue('weekly');
    await select.selectOption('');
  } finally { release(); }
  await expect(page.locator('#task-runtime-job-status')).toContainText('1 existing job');
  await expect(select).toHaveValue('');
  await page.click('#save-task');
  await expect(page.locator('#task-dialog')).toBeHidden();
  expect(state.tasks['audit-auth'].runtime_job_id).toBe('');
});

test('a refused retry says so when the dashboard cannot refresh', async ({page}) => {
  const dashboard = dashboardFixture();
  dashboard.runs[0].state = dashboard.tasks[0].state = 'failed';
  dashboard.providers[1].paused = true;
  const state = await open(page, {dashboard});
  dashboard.tasks[0].provider_account_id = 'claude-main';
  state.dashboardError = true;
  page.once('dialog', d => d.accept());
  await page.click('[data-failure-retry]');
  await expect(page.locator('#error-banner')).toContainText('now uses account claude-main');
  await expect(page.locator('#error-banner')).toContainText('may be out of date');
});

test('a lost retry response is reported as uncertain and refreshes provider state', async ({page}) => {
  const dashboard = dashboardFixture();
  dashboard.runs[0].state = dashboard.tasks[0].state = 'failed';
  dashboard.providers[1].paused = true;
  const state = await open(page, {dashboard});
  state.tasks['audit-auth'].state = 'failed';
  await page.route('**/tasks/audit-auth/retry', route => {
    dashboard.providers[1].paused = false;
    return route.abort();
  });
  await page.click('[data-job="audit-auth"]');
  page.once('dialog', d => d.accept());
  await page.click('#retry-task');
  await expect(page.locator('#task-form-error')).toContainText('Could not confirm the retry. Scheduling may have resumed for all jobs on codex-main');
  await expect(page.locator('[data-failure-retry]')).toHaveText('Retry job');
});

test('a job name cut from a long prompt never ends in half a character', async ({
  page,
}) => {
  await open(page);
  // The rocket is one character in two UTF-16 units, straddling the limit.
  const start = 'a'.repeat(71) + '🚀';
  await page.fill('#draftPrompt', start + ' then verify it');
  await page.click('#composeLive .primary-button');
  await expect(page.locator('#task-dialog')).toBeVisible();
  expect(await page.locator('#task-name').inputValue()).toBe(start);
});

// Live updates arrive every few seconds and rebuild the account panel.
test('live updates keep keyboard focus on account panel controls', async ({ page }) => {
  const dashboard = dashboardFixture();
  const codex = dashboard.providers.find((p) => p.id === 'codex-main');
  codex.banked_reset_settings = {
    provider_account_id: 'codex-main', on_expiry: 'notify', redeem_lead: '1h', remind_before: [],
    source: 'default', automatic_available: true, reminders_enabled: true,
  };
  dashboard.providers.push({ ...codex, id: 'codex-second', label: 'Second' });
  await open(page, { dashboard });
  await page.click('[data-account="codex-main"]');
  const update = () => emit(page, { ...dashboard, generated_at: new Date(Date.parse(dashboard.generated_at) + 5000).toISOString() });
  const controls = [
    '#seeJobs', '#manageAccount', '#accountReset',
    '#sheetBody [aria-label="Next account"]',
    '#sheetBody .policy-control .help', '#sheetBody .concurrency-status .help',
  ];
  for (const selector of controls) {
    const control = page.locator(selector).first();
    await control.focus();
    await expect(control).toBeFocused();
    await update();
    await expect.soft(control, selector).toBeFocused();
  }
  // A dialog opened from the panel returns focus to its opener, even if an
  // update replaced that opener in the meantime.
  await page.locator('#accountReset').focus();
  await page.keyboard.press('Enter');
  await expect(page.locator('#reset-dialog')).toBeVisible();
  await update();
  await page.keyboard.press('Escape');
  await expect(page.locator('#reset-dialog')).toBeHidden();
  await expect(page.locator('#accountReset')).toBeFocused();
});
