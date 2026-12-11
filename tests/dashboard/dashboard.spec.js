const { test, expect } = require('@playwright/test');
const fs = require('node:fs');
const path = require('node:path');
const { loadDashboard, dashboardFixture, profileFixture, profileOptionsFixture, taskTemplatesFixture } = require('./harness');

test('job account choices survive edits and can be explicitly cleared', async ({ page }) => {
  const state = await loadDashboard(page);
  await page.getByRole('button', { name: '+ New job' }).click();
  await page.locator('#task-name').fill('Work whenever quota is available');
  await page.locator('#task-fallback-profiles input[value="pi-custom"]').check();
  await page.getByRole('button', { name: 'Create enabled job' }).click();
  await expect(page.locator('#task-dialog')).not.toBeVisible();
  const created = state.requests.find(item => item.method === 'POST' && item.path === '/v1/tasks');
  expect(created.body.fallback_execution_profile_ids).toEqual(['pi-custom']);

  state.tasks['audit-auth'].fallback_execution_profile_ids = ['pi-custom'];
  await page.locator('[data-task-row="audit-auth"]').click();
  // The closed create dialog still has its checked input while openTask loads.
  // Wait for the edit form to finish rendering before reading or clearing it.
  await expect(page.getByRole('dialog', { name: 'Manage scheduled job', exact: true })).toBeVisible();
  await expect(page.locator('#task-fallback-profiles input[value="pi-custom"]')).toBeChecked();
  await page.locator('#task-fallback-profiles input[value="pi-custom"]').uncheck();
  await expect(page.locator('#task-fallback-profiles input[value="pi-custom"]')).not.toBeChecked();
  await page.getByRole('button', { name: 'Save changes', exact: true }).click();
  await expect(page.locator('#task-dialog')).not.toBeVisible();
  expect(state.requests.find(item => item.method === 'PATCH' && item.path === '/v1/tasks/audit-auth').body.fallback_execution_profile_ids).toEqual([]);
});

test('bulk profile selection adds only compatible alternatives and preserves the primary', async ({ page }) => {
  const profiles = profileFixture();
  profiles.push({ ...profiles[1], id: 'claude-second' });
  profiles.push({ ...profiles[1], id: 'different-repo', repository: '/repo/another-project' });
  profiles.push({ ...profiles[1], id: 'remote', agent_context_id: 'remote-context' });
  const state = await loadDashboard(page, { profiles });
  await page.getByRole('button', { name: '+ New job' }).click();
  await page.locator('#task-name').fill('Use any compatible account');
  const routing = page.locator('#task-fallback-field');
  const selectAll = routing.getByRole('button', { name: 'Select all compatible', exact: true });
  const clearAll = routing.getByRole('button', { name: 'Clear all', exact: true });
  await expect(clearAll).toBeDisabled();
  await selectAll.click();
  await expect(page.locator('#task-profile')).toHaveValue('codex-devx');
  await expect(routing.locator('input:checked')).toHaveCount(2);
  await expect(routing.locator('input[value="pi-custom"]')).toBeChecked();
  await expect(routing.locator('input[value="claude-second"]')).toBeChecked();
  await expect(routing.locator('input[value="different-repo"]')).not.toBeChecked();
  await expect(routing.locator('input[value="different-repo"]')).toBeDisabled();
  await expect(routing.locator('input[value="remote"]')).not.toBeChecked();
  await expect(selectAll).toBeDisabled();
  await expect(page.locator('#task-dialog')).toBeVisible();
  expect(state.requests.some(item => item.method === 'POST' && item.path === '/v1/tasks')).toBe(false);
  if (process.env.REDLINE_PROOF_DIR) {
    fs.mkdirSync(process.env.REDLINE_PROOF_DIR, { recursive: true });
    await page.locator('#task-dialog').screenshot({ path: path.join(process.env.REDLINE_PROOF_DIR, 'compatible-profiles-selected.png') });
  }
  await clearAll.click();
  await expect(routing.locator('input:checked')).toHaveCount(0);
  await expect(clearAll).toBeDisabled();
  await expect(selectAll).toBeEnabled();
  await expect(page.locator('#task-profile')).toHaveValue('codex-devx');
  await selectAll.click();
  await page.getByRole('button', { name: 'Create enabled job' }).click();
  await expect(page.locator('#task-dialog')).not.toBeVisible();
  const created = state.requests.find(item => item.method === 'POST' && item.path === '/v1/tasks');
  expect(created.body.execution_profile_id).toBe('codex-devx');
  expect(created.body.fallback_execution_profile_ids).toEqual(['pi-custom', 'claude-second']);
});

test('clear all removes stale selected routes without allowing bulk re-selection', async ({ page }) => {
  const profiles = profileFixture();
  profiles[1].repository = '/repo/another-project';
  profiles.push({ ...profiles[0], id: 'compatible-alternative' });
  const state = await loadDashboard(page, { profiles });
  state.tasks['audit-auth'].fallback_execution_profile_ids = ['pi-custom', 'missing-profile'];
  await page.locator('[data-task-row="audit-auth"]').click();
  const routing = page.locator('#task-fallback-field');
  await expect(routing.locator('input[value="pi-custom"]')).toBeChecked();
  await expect(routing.locator('input[value="missing-profile"]')).toBeChecked();
  // Existing incompatible selections remain enabled so the owner can remove them.
  await routing.locator('input[value="pi-custom"]').uncheck();
  await routing.getByRole('button', { name: 'Select all compatible', exact: true }).click();
  await expect(routing.locator('input[value="pi-custom"]')).not.toBeChecked();
  await expect(routing.locator('input[value="compatible-alternative"]')).toBeChecked();
  await routing.getByRole('button', { name: 'Clear all', exact: true }).click();
  await expect(routing.locator('input:checked')).toHaveCount(0);
  await expect(routing.locator('input[value="pi-custom"]')).toBeDisabled();
  await expect(routing.locator('input[value="missing-profile"]')).toHaveCount(0);
  await expect(page.locator('#task-profile')).toHaveValue('codex-devx');
  if (process.env.REDLINE_PROOF_DIR) {
    fs.mkdirSync(process.env.REDLINE_PROOF_DIR, { recursive: true });
    await page.locator('#task-dialog').screenshot({ path: path.join(process.env.REDLINE_PROOF_DIR, 'compatible-profiles-cleared.png') });
  }
  await page.getByRole('button', { name: 'Save changes', exact: true }).click();
  await expect(page.locator('#task-dialog')).not.toBeVisible();
  const saved = state.requests.find(item => item.method === 'PATCH' && item.path === '/v1/tasks/audit-auth');
  expect(saved.body.execution_profile_id).toBe('codex-devx');
  expect(saved.body.fallback_execution_profile_ids).toEqual([]);
});

test('changing the primary account removes it from the additional choices', async ({ page }) => {
  await loadDashboard(page);
  await page.getByRole('button', { name: '+ New job' }).click();
  await page.locator('#task-fallback-profiles input[value="pi-custom"]').check();
  await page.locator('#task-profile').selectOption('pi-custom');
  await expect(page.locator('#task-fallback-profiles input[value="pi-custom"]')).toHaveCount(0);
  await expect(page.locator('#task-fallback-profiles input[value="codex-devx"]')).not.toBeChecked();
});

test('unrelated workspaces cannot be added and existing invalid selections remain removable', async ({ page }) => {
  const profiles = profileFixture();
  profiles[1].repository = '/repo/another-project';
  const state = await loadDashboard(page, { profiles });
  await page.getByRole('button', { name: '+ New job' }).click();
  await expect(page.locator('#task-fallback-profiles input[value="pi-custom"]')).toBeDisabled();
  await expect(page.locator('#task-fallback-profiles')).toContainText('Different repository or workspace settings');
  await page.getByRole('button', { name: 'Cancel', exact: true }).click();
  state.tasks['audit-auth'].fallback_execution_profile_ids = ['pi-custom'];
  await page.locator('[data-task-row="audit-auth"]').click();
  const selected = page.locator('#task-fallback-profiles input[value="pi-custom"]');
  await expect(selected).toBeChecked();
  await expect(selected).toBeEnabled();
  await selected.uncheck();
});

test('queue explains that a preserved job can resume on any selected profile', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.scheduler.enabled = true;
  dashboard.tasks[0].fallback_execution_profile_ids = ['pi-custom'];
  dashboard.tasks[0].continuation_run_id = 'run-first-attempt';
  await loadDashboard(page, { dashboard });
  const row = page.locator('[data-task-row="audit-auth"]');
  await expect(row).toContainText('Any of 2 profiles');
  await expect(row).toContainText('Waiting to resume');
  await expect(row).not.toContainText('failed');
});

test('equivalent repository paths allow routing but remote profiles do not offer it', async ({ page }) => {
  const profiles = profileFixture();
  profiles[1].repository = '/repo/./redline/';
  profiles.push({ ...profiles[0], id: 'remote', harness_type: 'hermes', agent_context_id: 'remote-context' });
  await loadDashboard(page, { profiles });
  await page.getByRole('button', { name: '+ New job' }).click();
  await expect(page.locator('#task-fallback-profiles input[value="pi-custom"]')).toBeEnabled();
  await expect(page.locator('#task-fallback-profiles input[value="remote"]')).toBeDisabled();
  await page.locator('#task-profile').selectOption('remote');
  await expect(page.locator('#task-fallback-field')).not.toBeVisible();
});

test('renders operational state and applies live dashboard events', async ({ page }) => {
  const state = await loadDashboard(page);
  await expect(page.getByRole('button', { name: 'Recent errors' })).toBeVisible();
  await expect(page.locator('#health-explainer')).toContainText('temporary usage source timeout');
  await expect(page.getByRole('button', { name: 'Show Claude usage details' })).toContainText('53%');
  await expect(page.getByRole('button', { name: 'Show Claude usage details' })).toContainText('5h 62%');
  await expect(page.getByRole('button', { name: 'Show Claude usage details' })).toContainText('Likely eligible in 2 hrs');
  await expect(page.getByRole('button', { name: 'Show Codex usage details' })).toContainText('Likely eligible in 1 day');
  await page.getByRole('button', { name: 'Show Claude usage details' }).click();
  await expect(page.locator('[data-provider-id="claude-main"] .provider-detail')).toContainText('Native');
  await expect(page.locator('[data-provider-id="claude-main"] .provider-detail')).toContainText('OpenUsage unavailable');
  await expect(page.locator('[data-provider-id="claude-main"] .provider-detail')).toContainText('Fable · reset inferred');
  await expect(page.locator('#tasks-body')).toContainText('High surplus');
  await page.evaluate(next => window.__redlineEventSources[0].emit('dashboard', next), { ...state.dashboard, tasks: [], runs: [], attempts: [], health: { ...state.dashboard.health, status: 'ok', dispatch_errors: 0 } });
  await expect(page.getByText('No jobs are queued yet.')).toBeVisible();
  await expect(page.getByRole('button', { name: 'healthy' })).toBeVisible();
  await page.evaluate(() => window.__redlineEventSources[0].fail());
  await expect(page.getByText('reconnecting')).toBeVisible();
});

test('an OpenUsage card with no local login says dispatch is held and why', async ({ page }) => {
  const dashboard = dashboardFixture();
  const [claude] = dashboard.providers;
  claude.run_login_unknown = 'OpenUsage card claude@f48a43e1 is not tied to a Claude login on this Mac, so runs would spend the default login; usage is shown but work holds. Bind the account to its Claude Code profile with `redline account add-profile`';
  claude.latest_decision = { decision: 'RUN', mode: 'pace_threshold', reason: 'stale' };
  await loadDashboard(page, { dashboard });
  const card = page.locator('[data-provider-id="claude-main"]');
  await expect(card.locator('.provider-pressure')).toHaveText('Dispatch held · login unknown');
  await page.getByRole('button', { name: 'Show Claude usage details' }).click();
  await expect(card).toContainText('redline account add-profile');
});

test('an unreadable active five-hour window is unavailable, never unrestricted', async ({ page }) => {
  const dashboard = dashboardFixture();
  const [claude] = dashboard.providers;
  delete claude.snapshot.short;
  claude.snapshot.short_window_unavailable = true;
  claude.snapshot.allowances = (claude.snapshot.allowances || []).filter(a => a.key !== 'session');
  await loadDashboard(page, { dashboard });
  const card = page.locator('[data-provider-id="claude-main"]');
  await expect(card.locator('.provider-trigger')).toContainText('5h unavailable · dispatch held');
  await expect(card).not.toContainText('No 5h limit');
  await page.getByRole('button', { name: 'Show Claude usage details' }).click();
  await expect(card.locator('[data-testid="short-window-unavailable"]')).toContainText('dispatch holds until readable');
});

test('shows banked resets with their expiry, and nothing when the provider does not report them', async ({ page }) => {
  const dashboard = dashboardFixture();
  const [claude, codex] = dashboard.providers;
  claude.snapshot.banked_resets = 1;
  claude.snapshot.banked_resets_expire_at = '2026-10-22T23:59:59Z';
  codex.snapshot.banked_resets = 0;
  await loadDashboard(page, { dashboard });

  await page.getByRole('button', { name: 'Show Claude usage details' }).click();
  const claudeResets = page.locator('[data-provider-id="claude-main"] .banked-resets');
  await expect(claudeResets).toContainText('Banked resets');
  await expect(claudeResets).toContainText('1 available');
  await expect(claudeResets).toContainText(/Expires in 3 months · Oct 2[23]/);
  await expect(claudeResets).not.toHaveClass(/soon/);

  await page.getByRole('button', { name: 'Show Codex usage details' }).click();
  await expect(page.locator('[data-provider-id="codex-main"] .banked-resets')).toContainText('None available right now');

  delete claude.snapshot.banked_resets;
  delete claude.snapshot.banked_resets_expire_at;
  await loadDashboard(page, { dashboard });
  await page.getByRole('button', { name: 'Show Claude usage details' }).click();
  await expect(page.locator('[data-provider-id="claude-main"] .provider-detail')).toContainText('Fable');
  await expect(page.locator('[data-provider-id="claude-main"] .banked-resets')).toHaveCount(0);
});

test('an announced Codex reset is noted on the card and in its details, and a passed one is not', async ({ page }) => {
  const dashboard = dashboardFixture();
  const [claude, codex] = dashboard.providers;
  codex.pending_reset = { kind: 'PROMISED', expected_by: '2026-07-20T21:00:00Z', source: 'thsottiaux', url: 'https://x.com/thsottiaux/status/1', announcement_key: 'announcement:1', firesale: true };
  await loadDashboard(page, { dashboard });

  const note = page.locator('[data-provider-id="codex-main"] [data-testid="pending-reset"]');
  await expect(note).toBeVisible();
  // The deadline is when the reset is due by, not when it happens.
  await expect(note).toContainText(/^Announced reset by .* \(in 2 hrs\) · firesale running$/);
  await expect(page.locator('[data-provider-id="claude-main"] [data-testid="pending-reset"]')).toHaveCount(0);

  // Screen readers hear it too: the card's button label carries it.
  await page.getByRole('button', { name: /Show Codex usage details\. Announced reset by/ }).click();
  const detail = page.locator('[data-provider-id="codex-main"] [data-testid="pending-reset-detail"]');
  await expect(detail).toContainText('Announced reset');
  await expect(detail).toContainText('unconfirmed');
  await expect(detail).toContainText('Promised to land by');
  await expect(detail).toContainText('Announced by @thsottiaux');
  await expect(detail).toContainText('not confirmed for this account');
  await expect(detail.locator('a')).toHaveAttribute('href', 'https://x.com/thsottiaux/status/1');

  // Feed data is untrusted: a non-https link is never made clickable.
  codex.pending_reset.url = 'javascript:alert(1)';
  await loadDashboard(page, { dashboard });
  await page.getByRole('button', { name: /Show Codex usage details/ }).click();
  await expect(page.locator('[data-provider-id="codex-main"] [data-testid="pending-reset-detail"]')).toContainText('Announced by @thsottiaux');
  await expect(page.locator('[data-provider-id="codex-main"] [data-testid="pending-reset-detail"] a')).toHaveCount(0);

  codex.pending_reset.expected_by = '2026-07-20T18:00:00Z';
  await loadDashboard(page, { dashboard });
  await expect(page.locator('[data-provider-id="codex-main"] [data-testid="pending-reset"]')).toHaveCount(0);
  expect(claude.pending_reset).toBeUndefined();
});

test('an untouched five hour window reads as full and starting on first use', async ({ page }) => {
  const dashboard = dashboardFixture();
  const [claude] = dashboard.providers;
  // The provider starts the window's clock on first use, so an unused one has
  // no reset time. It is full -- not missing -- and no reset is invented.
  delete claude.snapshot.short;
  claude.snapshot.allowances = (claude.snapshot.allowances || []).filter(a => a.key !== 'session');
  claude.snapshot.short_window_not_started = true;
  await loadDashboard(page, { dashboard });

  const card = page.locator('[data-provider-id="claude-main"]');
  await expect(card).not.toContainText('No 5h limit');
  await expect(card).toContainText('5h 100% · starts on first use');
  await page.getByRole('button', { name: 'Show Claude usage details' }).click();
  const window = card.locator('[data-testid="short-window-not-started"]');
  await expect(window).toContainText('5-hour window');
  await expect(window).toContainText('100% left');
  await expect(window).toContainText('Starts on first use · resets 5h after');
});

test('splits banked resets by kind with each expiry, and falls back when details are incomplete', async ({ page }) => {
  const dashboard = dashboardFixture();
  const [claude] = dashboard.providers;
  // Two full resets with different expiries and three Fable resets sharing one,
  // as Claude reports them; the fixture clock is 2026-07-20.
  claude.snapshot.banked_resets = 5;
  claude.snapshot.banked_resets_expire_at = '2026-07-22T19:00:00Z';
  claude.snapshot.banked_reset_details = [
    { id: 'full-a', kind: 'full', expires_at: '2026-07-22T19:00:00Z', resets_left: 1 },
    { id: 'full-b', kind: 'full', expires_at: '2026-08-16T04:59:00Z', resets_left: 1 },
    { id: 'fable-a', kind: 'fable', expires_at: '2027-03-09T07:59:00Z', resets_left: 1 },
    { id: 'fable-b', kind: 'fable', expires_at: '2027-03-09T07:59:00Z', resets_left: 1 },
    { id: 'fable-c', kind: 'fable', expires_at: '2027-03-09T07:59:00Z', resets_left: 1 },
  ];
  await loadDashboard(page, { dashboard });
  await page.getByRole('button', { name: 'Show Claude usage details' }).click();
  const resets = page.locator('[data-provider-id="claude-main"] .banked-resets');
  await expect(resets).toContainText('5 available');
  const full = resets.locator('[data-reset-kind="full"]');
  await expect(full).toContainText('Full resets');
  await expect(full.locator('.reset')).toHaveCount(2);
  await expect(full.locator('.reset').nth(0)).toContainText(/Expires Jul 22, .* · in 2 days/);
  await expect(full.locator('.reset').nth(0)).toHaveClass(/soon/);
  await expect(full.locator('.reset').nth(1)).toContainText(/Expires Aug 1[56], .* · in 4 weeks/);
  await expect(full.locator('.reset').nth(1)).not.toHaveClass(/soon/);
  const fable = resets.locator('[data-reset-kind="fable"]');
  await expect(fable).toContainText('Fable resets');
  await expect(fable).toContainText(/All expire Mar [89], 2027/);
  await expect(fable.locator('.reset.soon')).toHaveCount(0);
  await expect(fable.locator('.help')).toHaveAttribute('data-help', /doesn't reset the whole week/);

  // Details that do not account for the whole count are not trusted.
  claude.snapshot.banked_reset_details = claude.snapshot.banked_reset_details.slice(0, 2);
  await loadDashboard(page, { dashboard });
  await page.getByRole('button', { name: 'Show Claude usage details' }).click();
  await expect(resets.locator('[data-reset-kind]')).toHaveCount(0);
  await expect(resets).toContainText('Next expires in 2 days');
});

test('banked resets show held resets apart from the count and say why a reset is unusable', async ({ page }) => {
  const dashboard = dashboardFixture();
  const [claude] = dashboard.providers;
  // Paused and not-yet-started grants are held but not in the count.
  claude.snapshot.banked_resets = 2;
  claude.snapshot.banked_reset_details = [
    { id: 'full-a', kind: 'full', expires_at: '2026-08-16T04:59:00Z', resets_left: 1 },
    { id: 'full-paused', kind: 'full', expires_at: '2026-08-20T04:59:00Z', resets_left: 1, paused: true, unavailable_reason: 'paused' },
    { id: 'fable-a', kind: 'fable', expires_at: '2027-03-09T07:59:00Z', resets_left: 1, unavailable_reason: 'blocked_seven_day' },
    { id: 'opus-later', kind: 'opus', starts_at: '2026-08-01T00:00:00Z', expires_at: '2026-09-01T00:00:00Z', resets_left: 1, unavailable_reason: 'not_started' },
  ];
  await loadDashboard(page, { dashboard });
  await page.getByRole('button', { name: 'Show Claude usage details' }).click();
  const resets = page.locator('[data-provider-id="claude-main"] .banked-resets');
  await expect(resets).toContainText('2 available');
  const full = resets.locator('[data-reset-kind="full"]');
  await expect(full.locator('.meter-head b')).toHaveText('1 +1 held');
  await expect(full.locator('.reset')).toHaveCount(2);
  await expect(full.locator('.reset.hint')).toHaveText('1 paused');
  await expect(resets.locator('[data-reset-kind="fable"] .reset.hint')).toHaveText("Can't be used while you're at your weekly limit");
  const opus = resets.locator('[data-reset-kind="opus"]');
  await expect(opus.locator('.meter-head span')).toHaveText(/^Opus reset \?/);
  await expect(opus.locator('.meter-head b')).toHaveText('0 +1 held');
  await expect(opus.locator('.reset.hint')).toHaveText("Isn't active yet");
});

test('labels synthetic demo data prominently without affecting production dashboards', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.demo = { scenario: 'overview', synthetic: true };
  await loadDashboard(page, { dashboard });
  await expect(page.locator('#demo-pill')).toContainText('DEMO · overview');
  await expect(page.locator('body')).toHaveClass(/demo-mode/);

  await page.evaluate(next => window.__redlineEventSources[0].emit('dashboard', next), { ...dashboard, demo: undefined });
  await expect(page.locator('#demo-pill')).toBeHidden();
  await expect(page.locator('body')).not.toHaveClass(/demo-mode/);
});

test('sizes weekly usage bars to the displayed remaining percentage', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.providers[0].snapshot.weekly.remaining = .98;
  dashboard.providers[1].snapshot.weekly.remaining = .37;
  await loadDashboard(page, { dashboard });

  for (const [provider, expected] of [['claude-main', .98], ['codex-main', .37]]) {
    const progress = page.locator(`[data-provider-id="${provider}"] .compact-progress`);
    await expect(progress).toHaveJSProperty('value', expected * 100);
  }
});

test('links the dashboard to product updates and the Crouton Creations tool family', async ({ page }) => {
  await loadDashboard(page);
  await expect(page.getByRole('link', { name: 'More tools from Crouton Creations' }))
    .toHaveAttribute('href', /utm_source=redline/);
  await expect(page.getByRole('link', { name: 'Get builder updates' }))
    .toHaveAttribute('href', /buttondown\.com\/croutoncreations\?utm_source=redline/);
});

test('describes high scheduling pressure without implying the subscription expires', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.providers[0].latest_decision = {
    decision: 'RUN',
    mode: 'window_slots',
    reason: 'weekly remaining is well behind pace',
    unlocked_tier: 'expiring',
  };
  await loadDashboard(page, { dashboard });
  const claude = page.getByRole('button', { name: 'Show Claude usage details' });
  await expect(claude).toContainText('Run now · high surplus');
  await expect(claude).not.toContainText('Redline · Expiring');
  await claude.click();
  await expect(page.locator('[data-provider-id="claude-main"] .provider-detail'))
    .toContainText('25% of the current 5-hour window is protected');
  await expect(page.locator('[data-provider-id="claude-main"] .provider-detail'))
    .not.toContainText('behind pace');
});

test('uses surplus-first wording for pace waits', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.providers[1].latest_decision = {
    decision: 'WAIT', mode: 'pace_threshold', reason: 'no pace threshold matched', pace_gap: .06,
  };
  await loadDashboard(page, { dashboard });
  const codex = page.getByRole('button', { name: 'Show Codex usage details' });
  await expect(codex).toContainText('6% capacity surplus');
  await expect(codex).not.toContainText('behind pace');
});

// "Stale" alone sent people looking in the wrong place. A provider that is
// stale because its CLI signed out says so, with the fix, without expanding.
test('a signed-out provider says so and names the fix', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.providers[0].snapshot_stale = true;
  dashboard.providers[0].error = 'Usage data is stale; scheduling is paused until a fresh snapshot is available. Claude Code is signed out on this Mac; run `claude auth login` to sign in again';
  dashboard.providers[0].usage_source = { active: 'openusage', reason: 'signed_out', last_error: 'native usage source: Claude Code is signed out on this Mac; run `claude auth login` to sign in again', consecutive_failures: 3 };
  await loadDashboard(page, { dashboard });
  const claude = page.getByRole('button', { name: 'Show Claude usage details' });
  await expect(claude).toContainText('Signed out');
  await expect(claude).toContainText('claude auth login');
  await expect(claude).not.toContainText('53% weekly');
});

test('does not present a stale usage percentage as current', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.providers[0].snapshot_stale = true;
  dashboard.providers[0].error = 'Usage data is stale; scheduling is paused until a fresh snapshot is available.';
  await loadDashboard(page, { dashboard });
  const claude = page.getByRole('button', { name: 'Show Claude usage details' });
  await expect(claude).toContainText('Usage unavailable');
  await expect(claude).toContainText('Last sample');
  await expect(claude).not.toContainText('53% weekly');
  await claude.click();
  await expect(page.locator('[data-provider-id="claude-main"] .provider-detail'))
    .toContainText('Last known usage');
  await expect(page.locator('[data-provider-id="claude-main"] .provider-detail'))
    .toContainText('scheduling is paused');
});

test('loads capacity attribution and model evidence on demand', async ({ page }) => {
	const state = await loadDashboard(page);
	const claude = page.getByRole('button', { name: 'Show Claude usage details' });
	const claudeCard = page.locator('[data-provider-id="claude-main"]');
	await claude.hover();
	await expect(claudeCard).toContainText('Empirical weekly capacity');
	await expect(claudeCard).toContainText('100M processed tokens');
	await expect(claudeCard).toContainText('50% attributed');
	await expect(claudeCard).toContainText('$120–$180 API-dollar equivalent');
	await expect(claudeCard).toContainText('gatepost-pi');
	await expect(claudeCard).toContainText('claude-opus-4-8');
	await claude.click();
	await page.evaluate(next => window.__redlineEventSources[0].emit('dashboard', next), state.dashboard);
	await expect(page.locator('[data-provider-id="claude-main"]')).toContainText('Empirical weekly capacity');
});

test('changes a provider policy and shows per-provider summary', async ({ page }) => {
  const state = await loadDashboard(page);
  const codex = page.getByRole('button', { name: 'Show Codex usage details' });
  await codex.click();
  const policy = page.getByLabel('Codex dispatch policy');
  await expect(policy).toHaveValue('');
  await expect(policy.locator('option[value=""]')).toContainText('Default · Standard');
  await expect(page.locator('[data-provider-id="codex-main"] .concurrency-status')).toContainText('1/2 active');
  await expect(page.locator('[data-provider-id="codex-main"] .concurrency-status')).toContainText('Weekly');
  await expect(page.locator('[data-provider-id="codex-main"] .concurrency-status')).toContainText('1/2');
  await policy.selectOption('late');
  await expect.poll(() => state.requests.some(item =>
    item.method === 'PATCH' && item.path === '/v1/providers/codex-main/policy' && item.body.policy === 'late'
  )).toBe(true);
  await expect(page.locator('#policy')).toHaveText('per provider');
  await expect(page.getByLabel('Codex dispatch policy')).toHaveValue('late');
  if (process.env.REDLINE_PROOF_DIR) {
    fs.mkdirSync(process.env.REDLINE_PROOF_DIR, { recursive: true });
    await page.screenshot({ path: path.join(process.env.REDLINE_PROOF_DIR, 'provider-policy-control.png'), fullPage: true });
  }
});

test('discovers harness versions and filters Pi models by provider', async ({ page }) => {
  await loadDashboard(page);
  await page.getByRole('button', { name: 'Profiles' }).click();
  const dialog = page.getByRole('dialog', { name: 'Harness & workspace setup' });
  await expect(dialog).toBeVisible();
  const harness = page.locator('#profile-harness'), provider = page.locator('#profile-provider'), model = page.locator('#profile-model-choice');
  await expect(harness.locator('option')).toContainText(['Codex CLI · v0.144.6', 'Claude Code · v2.1.211', 'Pi · v0.80.10']);
  await provider.selectOption('codex-main'); await harness.selectOption('pi');
  await expect(model.locator('option[value="openai-codex/gpt-5.6-sol"]')).toHaveCount(1);
  await provider.selectOption('claude-main');
  await expect(harness).toHaveValue('pi');
  await expect(model.locator('option[value="anthropic-cli/claude-opus-4-8"]')).toHaveCount(1);
  if (process.env.REDLINE_PROOF_DIR) {
    fs.mkdirSync(process.env.REDLINE_PROOF_DIR, { recursive: true });
    await page.screenshot({ path: path.join(process.env.REDLINE_PROOF_DIR, 'profile-discovery.png'), fullPage: true });
  }

  await page.locator('[data-profile="pi-custom"]').click();
  await expect(model).toHaveValue('anthropic-cli/private-preview');
  await expect(model.locator('option:checked')).toContainText('previously used');
  await model.selectOption('__other__');
  await expect(page.locator('#profile-model-custom')).toBeVisible();
  await harness.selectOption('command');
  await expect(page.locator('#profile-command-field')).toBeVisible();
  await expect(page.locator('#profile-model-field')).toBeHidden();
});

test('creates a scheduled job with tier and recurrence settings', async ({ page }) => {
  const state = await loadDashboard(page);
  await page.getByRole('button', { name: '+ New job' }).click();
  const dialog = page.getByRole('dialog', { name: 'New scheduled job' });
  await expect(dialog).toBeVisible();
  await expect(page.locator('#task-enabled')).toBeChecked();
  await expect(page.getByRole('button', { name: 'Create enabled job' })).toBeVisible();
  await page.locator('#task-name').fill('Review cache invalidation');
  await page.locator('#task-profile').selectOption('codex-devx');
  await page.locator('#task-priority').fill('82');
  await page.locator('#task-tier').selectOption('expiring');
  await expect(page.locator('#task-interval-field')).toBeHidden();
  await page.locator('#task-type').selectOption('recurring');
  await expect(page.locator('#task-interval-field')).toBeVisible();
  await expect(page.locator('#task-interval')).toBeEnabled();
  await page.locator('#task-interval').fill('7d');
  await page.locator('#task-prompt').fill('Inspect one cache invalidation path and report findings.');
  await page.locator('#task-repo-change').check();
  await page.getByRole('button', { name: 'Create enabled job' }).click();
  await expect(dialog).toBeHidden();
  await expect.poll(() => state.requests.filter(item => item.path === '/v1/tasks').length).toBe(1);
  expect(state.requests.find(item => item.path === '/v1/tasks').body).toMatchObject({ priority: 82, dispatch_tier: 'expiring', type: 'recurring', min_interval: '7d', require_repo_change: true, enabled: true });
});

test('announces job scheduling help in the keyboard job-creation flow', async ({ page }) => {
  await loadDashboard(page);
  await page.getByRole('button', { name: '+ New job' }).click();
  await expect(page.locator('#task-dialog')).toBeVisible();

  await page.getByRole('button', { name: 'Close' }).focus();
  await page.keyboard.press('Tab');
  await page.keyboard.press('Tab');
  await page.keyboard.press('Tab');
  await page.keyboard.press('Tab');

  const help = page.getByRole('note', { name: /^Priority help:/ });
  await expect(help).toBeFocused();
  await expect(help).toHaveAccessibleName('Priority help: When several jobs are eligible at the same time, the one with the highest priority is dispatched first.');

  await page.keyboard.press('Tab');
  await expect(page.locator('#task-priority')).toBeFocused();
  await expect(page.locator('#task-priority')).toHaveAccessibleName('Priority');

  await page.keyboard.press('Tab');
  const runWhenHelp = page.getByRole('note', { name: /^Run when help:/ });
  await expect(runWhenHelp).toBeFocused();
  await expect(runWhenHelp).toHaveAccessibleName("Run when help: How much capacity surplus must build up before this job runs. Standard surplus runs earliest; Near expiry waits until allowance is close to resetting unused. Firesale runs only when the policy's firesale trigger fires (a large surplus about to expire).");

  await page.keyboard.press('Tab');
  await expect(page.locator('#task-tier')).toBeFocused();
  await expect(page.locator('#task-tier')).toHaveAccessibleName('Run when');
});

test('creates a firesale job with an optional faster interval', async ({ page }) => {
  const state = await loadDashboard(page);
  await page.getByRole('button', { name: '+ New job' }).click();
  await page.locator('#task-name').fill('Use expiring allowance');
  await page.locator('#task-profile').selectOption('codex-devx');
  await page.locator('#task-tier').selectOption('firesale');
  await page.locator('#task-type').selectOption('recurring');
  await page.locator('#task-interval').fill('7d');
  await page.locator('#task-firesale-interval').fill('10m');
  await page.locator('#task-prompt').fill('Find one useful improvement.');
  await page.getByRole('button', { name: 'Create enabled job' }).click();
  await expect(page.getByRole('dialog', { name: 'New scheduled job' })).toBeHidden();
  expect(state.requests.find(item => item.path === '/v1/tasks').body).toMatchObject({ dispatch_tier: 'firesale', min_interval: '7d', firesale_min_interval: '10m' });
});

test('shows the firesale badge and faster recurring interval in the queue', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks[0].dispatch_tier = 'firesale';
  dashboard.tasks[0].firesale_min_interval = 600000000000;
  dashboard.providers[1].latest_decision = { decision:'RUN', unlocked_tier:'firesale' };
  await loadDashboard(page, { dashboard });
  const badge = page.locator('[data-task-row="audit-auth"] .tier');
  await expect(badge).toHaveClass('tier tier-firesale');
  await expect(badge).toHaveText('Firesale (lots expiring)');
  await expect(badge).toHaveCSS('border-color', 'rgb(138, 58, 31)');
  await expect(page.locator('[data-task-row="audit-auth"]')).toContainText('1d minimum · 10m in firesale');
  await page.getByRole('button', { name: 'Show Codex usage details' }).click();
  await expect(page.locator('[data-provider-id="codex-main"] .provider-detail')).toContainText("All job tiers are eligible; firesale intervals and the provider's firesale concurrency limit are in effect.");
});

test('shows a recurring interval that is not a whole number of hours exactly', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks[0].min_interval = 90 * 60 * 1e9;
  dashboard.tasks[0].firesale_min_interval = 330 * 60 * 1e9;
  await loadDashboard(page, { dashboard });
  await expect(page.locator('[data-task-row="audit-auth"]')).toContainText('90m minimum · 330m in firesale');
});

test('warns when a firesale job uses a provider policy without a firesale trigger', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.policies.standard.firesale_trigger = .45;
  dashboard.providers[1].policy = 'late';
  dashboard.providers[1].policy_source = 'override';
  await loadDashboard(page, { dashboard });
  await page.getByRole('button', { name: '+ New job' }).click();
  const warning = page.locator('#task-firesale-warning');
  await expect(warning).toBeHidden();
  await page.locator('#task-tier').selectOption('firesale');
  await expect(warning).toBeVisible();
  await expect(warning).toContainText('no firesale trigger');
  await expect(page.locator('#task-tier')).toHaveAccessibleDescription(/no firesale trigger/);
  await expect(page.locator('#task-tier').locator('..').locator('.help')).toHaveAttribute('data-help', /Firesale runs only when the policy's firesale trigger fires \(a large surplus about to expire\)\./);
  await page.locator('#task-profile').selectOption('pi-custom');
  await expect(warning).toBeHidden();
  await page.locator('#task-profile').selectOption('codex-devx');
  await expect(warning).toBeVisible();
  await page.locator('#task-tier').selectOption('behind');
  await expect(warning).toBeHidden();
  await expect(page.locator('#task-tier')).not.toHaveAttribute('aria-describedby');
});

test('hides and clears the firesale interval for one-off jobs', async ({ page }) => {
  const state = await loadDashboard(page);
  await page.getByRole('button', { name: '+ New job' }).click();
  await page.locator('#task-name').fill('Run once');
  await expect(page.locator('#task-firesale-interval-field')).toBeHidden();
  await page.locator('#task-type').selectOption('recurring');
  await expect(page.locator('#task-firesale-interval-field')).toBeVisible();
  await expect(page.locator('#task-firesale-interval')).toHaveAttribute('aria-describedby', 'task-firesale-interval-note');
  await expect(page.locator('#task-firesale-interval-field .help')).toHaveText('?');
  await expect(page.locator('#task-firesale-interval-note')).toHaveText('Optional. Used instead of the minimum interval for recurring jobs while this provider is in a firesale (any tier). Leave blank to keep the normal interval.');
  await page.locator('#task-firesale-interval').fill('10m');
  await page.locator('#task-type').selectOption('one_off');
  await expect(page.locator('#task-firesale-interval-field')).toBeHidden();
  await page.getByRole('button', { name: 'Create enabled job' }).click();
  await expect(page.getByRole('dialog', { name: 'New scheduled job' })).toBeHidden();
  const body = state.requests.find(item => item.path === '/v1/tasks').body;
  expect(body).toMatchObject({ type:'one_off' });
  // Omitted so ordinary saves work against daemons that predate the field.
  expect(body).not.toHaveProperty('firesale_min_interval');
});

test('one-off jobs hide both interval fields and keep typed values for recurring', async ({ page }) => {
  const state = await loadDashboard(page);
  await page.getByRole('button', { name: '+ New job' }).click();
  await page.locator('#task-name').fill('Toggle type');
  await expect(page.locator('#task-interval-field')).toBeHidden();
  await expect(page.locator('#task-firesale-interval-field')).toBeHidden();
  await page.locator('#task-type').selectOption('recurring');
  await page.locator('#task-interval').fill('7d');
  await page.locator('#task-firesale-interval').fill('10m');
  await page.locator('#task-type').selectOption('one_off');
  await expect(page.locator('#task-interval-field')).toBeHidden();
  await expect(page.locator('#task-firesale-interval-field')).toBeHidden();
  await page.locator('#task-type').selectOption('recurring');
  await expect(page.locator('#task-interval')).toHaveValue('7d');
  await expect(page.locator('#task-firesale-interval')).toHaveValue('10m');
  await page.locator('#task-type').selectOption('one_off');
  await page.getByRole('button', { name: 'Create enabled job' }).click();
  await expect(page.getByRole('dialog', { name: 'New scheduled job' })).toBeHidden();
  const body = state.requests.find(item => item.path === '/v1/tasks').body;
  expect(body).toMatchObject({ type: 'one_off', min_interval: '' });
  expect(body).not.toHaveProperty('firesale_min_interval');
});

test('one-off jobs in the queue never show an interval', async ({ page }) => {
  const dashboard = dashboardFixture();
  Object.assign(dashboard.tasks[0], { type: 'one_off', min_interval: 7 * 86400e9, firesale_min_interval: 600e9 });
  await loadDashboard(page, { dashboard });
  const row = page.locator('[data-task-row="audit-auth"]');
  await expect(row).toContainText('One-off');
  await expect(row).not.toContainText('minimum');
  await expect(row).not.toContainText('in firesale');
});

test('aligns the minimum and firesale interval inputs on one row', async ({ page }) => {
  await loadDashboard(page);
  await page.getByRole('button', { name: '+ New job' }).click();
  await page.locator('#task-type').selectOption('recurring');
  const minimum = await page.locator('#task-interval').boundingBox();
  const firesale = await page.locator('#task-firesale-interval').boundingBox();
  expect(Math.abs(minimum.y - firesale.y)).toBeLessThanOrEqual(1);
  expect(Math.abs(minimum.height - firesale.height)).toBeLessThanOrEqual(1);
});

test('clears an interval error once the job no longer uses intervals', async ({ page }) => {
  await loadDashboard(page);
  await page.getByRole('button', { name: '+ New job' }).click();
  await page.locator('#task-name').fill('Validate then switch');
  await page.locator('#task-type').selectOption('recurring');
  await page.locator('#task-firesale-interval').fill('10x');
  await page.getByRole('button', { name: 'Create enabled job' }).click();
  await expect(page.locator('#task-form-error')).toBeVisible();
  await expect(page.locator('#task-firesale-interval')).toHaveAttribute('aria-invalid', 'true');
  await page.locator('#task-type').selectOption('one_off');
  await expect(page.locator('#task-form-error')).toBeHidden();
  await expect(page.locator('#task-firesale-interval')).not.toHaveAttribute('aria-invalid', 'true');
});

for (const [field, label] of [['task-interval', 'Minimum interval'], ['task-firesale-interval', 'Firesale interval']]) {
  test(`validates ${label.toLowerCase()} before saving`, async ({ page }) => {
    const state = await loadDashboard(page);
    await page.getByRole('button', { name: '+ New job' }).click();
    await page.locator('#task-name').fill('Validate duration');
    await page.locator('#task-type').selectOption('recurring');
    for (const invalid of ['soon', '-1h', '0', '1h garbage', '1h-2m', '999999999h', '0d']) {
      await page.locator(`#${field}`).fill(invalid);
      await page.getByRole('button', { name: 'Create enabled job' }).click();
      await expect(page.locator('#task-form-error')).toHaveText(`${label} must be a duration like 10m, 2h or 1d, or blank.`);
      await expect(page.locator(`#${field}`)).toBeFocused();
    }
    expect(state.requests.filter(item => item.path === '/v1/tasks')).toHaveLength(0);
    const valid = ['', '1h30m', '+.5h', '1.h', '1us', '1µs', '1μs', '9223372036854775807ns', '.5d', '1e-2d', '1_0d', '0x1p-1d'];
    for (const value of valid) {
      expect(await page.evaluate(value => validTaskDuration(value), value), value).toBe(true);
    }
    await page.locator('#task-interval').fill('1h30m');
    await page.locator('#task-firesale-interval').fill('.5d');
    await page.getByRole('button', { name: 'Create enabled job' }).click();
    await expect(page.getByRole('dialog', { name: 'New scheduled job' })).toBeHidden();
  });
}

test('edits and clears an existing firesale interval', async ({ page }) => {
  const state = await loadDashboard(page);
  state.tasks['audit-auth'].dispatch_tier = 'firesale';
  state.tasks['audit-auth'].firesale_min_interval = 600000000000;
  await page.locator('[data-task="audit-auth"]').click();
  await expect(page.locator('#task-tier')).toHaveValue('firesale');
  await expect(page.locator('#task-firesale-interval')).toHaveValue('10m');
  await page.locator('#task-firesale-interval').fill('');
  await page.getByRole('button', { name: 'Save changes' }).click();
  expect(state.requests.find(item => item.path === '/v1/tasks/audit-auth' && item.method === 'PATCH').body).toMatchObject({ dispatch_tier: 'firesale', firesale_min_interval: '' });
});

test('saving an ordinary job omits the firesale interval for older daemons', async ({ page }) => {
  const state = await loadDashboard(page);
  await page.locator('[data-task="audit-auth"]').click();
  await page.getByRole('button', { name: 'Save changes' }).click();
  const body = state.requests.find(item => item.path === '/v1/tasks/audit-auth' && item.method === 'PATCH').body;
  expect(body).not.toHaveProperty('firesale_min_interval');
});

test('allows a user to turn a new job off before creating it', async ({ page }) => {
  const state = await loadDashboard(page);
  await page.getByRole('button', { name: '+ New job' }).click();
  await page.locator('#task-name').fill('Draft later');
  await page.locator('#task-enabled').uncheck();
  await expect(page.getByRole('button', { name: 'Create disabled job' })).toBeVisible();
  await page.getByRole('button', { name: 'Create disabled job' }).click();
  await expect.poll(() => state.requests.some(item => item.method === 'POST' && item.path === '/v1/tasks')).toBe(true);
  expect(state.requests.find(item => item.method === 'POST' && item.path === '/v1/tasks').body.enabled).toBe(false);
});

test('guides a first-time user with detected accounts and capability-aware defaults', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [];
  const state = await loadDashboard(page, { dashboard, profiles: [], waitForReady: false });

  const guide = page.getByRole('dialog', { name: 'Set up Redline' });
  await expect(guide).toBeVisible();
  await expect(guide).toContainText('Redline starts with scheduling off');
  await page.getByRole('button', { name: 'Continue' }).click();

  await expect(guide).toContainText('Claude Code');
  await expect(guide).toContainText('Installed · v2.1.211');
  await expect(guide).toContainText('Subscription usage verified');
  await expect(guide).toContainText('Native');
  await page.getByRole('button', { name: 'Continue' }).click();

  await expect(page.locator('#onboarding-provider')).toHaveValue('claude-main');
  await expect(page.locator('#onboarding-harness')).toHaveValue('claude-code');
  await expect(page.locator('#onboarding-model')).toHaveValue('claude-opus-4-8');
  await expect(page.locator('#onboarding-workspace')).toHaveValue('git-worktree');
  await expect(page.locator('#onboarding-profile-id')).toHaveValue('claude-worktree');
  expect(state.requests).toEqual([]);
});

test('routes New Job into setup when no execution profile exists', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [];
  await loadDashboard(page, { dashboard, profiles: [], waitForReady: false });
  await page.getByRole('button', { name: 'Skip for now' }).click();

  await page.getByRole('button', { name: '+ New job' }).click();
  const guide = page.getByRole('dialog', { name: 'Set up Redline' });
  await expect(guide).toBeVisible();
  await expect(guide).toContainText('Choose where jobs run');
  await expect(page.getByRole('dialog', { name: 'New scheduled job' })).toBeHidden();
});

test('keeps an actionable setup checklist until profile and first job exist', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [];
  await loadDashboard(page, { dashboard, profiles: [], waitForReady: false });
  await page.getByRole('button', { name: 'Skip for now' }).click();

  const checklist = page.getByRole('region', { name: 'Getting started' });
  await expect(checklist).toBeVisible();
  await expect(checklist).toContainText('Provider capacity detected');
  await expect(checklist).toContainText('Create an execution profile');
  await expect(checklist).toContainText('Create your first job');
  await expect(checklist.getByRole('button', { name: 'Resume setup' })).toBeVisible();
});

test('resumes first-job setup with the existing execution profile', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [];
  const state = await loadDashboard(page, { dashboard, waitForReady: false });

  await page.getByRole('region', { name: 'Getting started' }).getByRole('button', { name: 'Resume setup' }).click();
  const guide = page.getByRole('dialog', { name: 'Set up Redline' });
  await expect(page.locator('[data-onboarding-step="4"]')).toBeVisible();
  await expect(guide).toContainText('Codex · Codex CLI · GPT-5.5');
  await expect(guide).toContainText('Devx · /repo/redline');

  await page.locator('#onboarding-job-name').fill('Review one flaky test');
  await page.locator('#onboarding-job-prompt').fill('Find one reproducible flaky test and report the evidence.');
  await page.getByRole('button', { name: 'Create enabled job' }).click();

  await expect.poll(() => state.requests.some(item => item.method === 'POST' && item.path === '/v1/tasks')).toBe(true);
  expect(state.requests.find(item => item.path === '/v1/tasks').body).toMatchObject({
    execution_profile_id: 'codex-devx', enabled: true,
  });
});

test('creates a capability-aware profile and an explicitly enabled first job', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [];
  dashboard.scheduler = { enabled: false };
  const state = await loadDashboard(page, { dashboard, profiles: [], waitForReady: false });
  const guide = page.getByRole('dialog', { name: 'Set up Redline' });

  await page.getByRole('button', { name: 'Continue' }).click();
  await page.getByRole('button', { name: 'Continue' }).click();
  await page.locator('#onboarding-repository').fill('/repo/redline');
  await page.getByRole('button', { name: 'Continue' }).click();

  await expect.poll(() => state.requests.some(item => item.method === 'POST' && item.path === '/v1/profiles')).toBe(true);
  expect(state.requests.find(item => item.path === '/v1/profiles').body).toMatchObject({
    id: 'claude-worktree', provider_account_id: 'claude-main', harness_type: 'claude-code',
    model: 'claude-opus-4-8', workspace_provider: 'git-worktree', repository: '/repo/redline', base_branch: '',
  });
  await expect(guide).toContainText('will be saved enabled');
  await expect(guide).toContainText('Scheduler is off');
  await page.locator('#onboarding-job-name').fill('Review one flaky test');
  await page.locator('#onboarding-job-prompt').fill('Find one reproducible flaky test and report the evidence.');
  await page.getByRole('button', { name: 'Create enabled job' }).click();

  await expect.poll(() => state.requests.some(item => item.method === 'POST' && item.path === '/v1/tasks')).toBe(true);
  expect(state.requests.find(item => item.path === '/v1/tasks').body).toMatchObject({
    name: 'Review one flaky test', execution_profile_id: 'claude-worktree', type: 'one_off', dispatch_tier: 'behind',
    enabled: true,
  });
  await expect(guide).toBeHidden();
  await expect.poll(() => page.evaluate(() => localStorage.getItem('redline.onboarding.completed'))).toBe('true');
});

test('keeps profile creation on the workspace step until required fields are valid', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [];
  const state = await loadDashboard(page, { dashboard, profiles: [], waitForReady: false });
  await page.getByRole('button', { name: 'Continue' }).click();
  await page.getByRole('button', { name: 'Continue' }).click();
  await page.getByRole('button', { name: 'Continue' }).click();

  await expect(page.getByRole('dialog', { name: 'Set up Redline' })).toContainText('Choose a repository path');
  await expect(page.locator('[data-onboarding-step="3"]')).toBeVisible();
  expect(state.requests.some(item => item.path === '/v1/profiles')).toBe(false);
});

test('describes enabled jobs as waiting when the global scheduler is off', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.scheduler = { enabled: false };
  await loadDashboard(page, { dashboard });

  await expect(page.locator('#scheduler-banner')).toContainText('Automatic dispatch is off');
  await expect(page.locator('#tasks-body')).toContainText('Ready · scheduler off');
  await expect(page.locator('#tasks-body')).not.toContainText('Always eligible');
});

test('shows a usage-limited job waiting for its reset', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks[0] = { ...dashboard.tasks[0], state: 'queued', retry_not_before: new Date(Date.now() + 3 * 3600 * 1000).toISOString() };
  await loadDashboard(page, { dashboard });

  await expect(page.getByTestId('usage-limit-hold')).toContainText('Retry after');
});

test('gives actionable install and sign-in guidance when account readiness is missing', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [];
  dashboard.providers = dashboard.providers.map(provider => ({
    ...provider, snapshot: undefined, error: provider.provider === 'claude'
      ? 'read Claude credentials: keychain item does not exist'
      : 'read Codex credentials: file does not exist',
  }));
  const profileOptions = {
    generated_at: dashboard.generated_at,
    harnesses: [
      { id: 'claude-code', label: 'Claude Code', installed: false },
      { id: 'codex-cli', label: 'Codex CLI', installed: false },
      { id: 'pi', label: 'Pi', installed: false },
      { id: 'hermes', label: 'Hermes', installed: false },
      { id: 'command', label: 'Custom command', installed: true },
    ],
  };
  await loadDashboard(page, { dashboard, profiles: [], profileOptions, waitForReady: false });
  await page.getByRole('button', { name: 'Continue' }).click();

  const guide = page.getByRole('dialog', { name: 'Set up Redline' });
  await expect(guide).toContainText('Install Claude Code');
  await expect(guide).toContainText('claude auth login');
  await expect(guide).toContainText('Install Codex CLI');
  await expect(guide).toContainText('codex login');
});

test('does not offer Hermes in simple onboarding without a runtime context', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [];
  const profileOptions = profileOptionsFixture();
  profileOptions.harnesses = profileOptions.harnesses.map(harness => ({
    ...harness,
    installed: harness.id === 'hermes' || harness.id === 'command',
  }));
  await loadDashboard(page, { dashboard, profiles: [], profileOptions, waitForReady: false });
  await page.getByRole('button', { name: 'Continue' }).click();
  await page.getByRole('button', { name: 'Continue' }).click();

  await expect(page.locator('#onboarding-harness')).toHaveValue('');
  await expect(page.locator('#onboarding-harness')).toContainText('No supported agent CLI found');
  await expect(page.locator('#onboarding-harness')).not.toContainText('Hermes');
});

test('does not fall back to a harness for a different subscription provider', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [];
  const profileOptions = profileOptionsFixture();
  profileOptions.harnesses = profileOptions.harnesses.map(harness => ({
    ...harness,
    installed: harness.id === 'codex-cli' || harness.id === 'command',
  }));
  await loadDashboard(page, { dashboard, profiles: [], profileOptions, waitForReady: false });
  await page.getByRole('button', { name: 'Continue' }).click();
  await page.getByRole('button', { name: 'Continue' }).click();

  await page.locator('#onboarding-provider').selectOption('claude-main');
  await expect(page.locator('#onboarding-provider')).toHaveValue('claude-main');
  await expect(page.locator('#onboarding-harness')).toHaveValue('');
  await expect(page.locator('#onboarding-harness')).not.toContainText('Codex CLI');
});

test('offers Pi only when it has a route for the selected subscription provider', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [];
  const profileOptions = profileOptionsFixture();
  profileOptions.harnesses = profileOptions.harnesses.map(harness => harness.id === 'pi'
    ? { ...harness, models: { codex: harness.models.codex } }
    : { ...harness, installed: harness.id === 'pi' || harness.id === 'command' });
  await loadDashboard(page, { dashboard, profiles: [], profileOptions, waitForReady: false });
  await page.getByRole('button', { name: 'Continue' }).click();
  await page.getByRole('button', { name: 'Continue' }).click();

  await expect(page.locator('#onboarding-provider')).toHaveValue('codex-main');
  await expect(page.locator('#onboarding-harness')).toContainText('Pi');
  await page.locator('#onboarding-provider').selectOption('claude-main');
  await expect(page.locator('#onboarding-harness')).toHaveValue('');
  await expect(page.locator('#onboarding-harness')).not.toContainText('Pi');
});

test('prefers Pi over a direct harness known to be signed out', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [];
  dashboard.providers = [dashboard.providers[0]];
  const profileOptions = profileOptionsFixture();
  profileOptions.harnesses = profileOptions.harnesses.map(harness => harness.id === 'claude-code'
    ? { ...harness, authentication: 'signed_out' }
    : harness);
  await loadDashboard(page, { dashboard, profiles: [], profileOptions, waitForReady: false });

  await expect(page.locator('#onboarding-provider')).toHaveValue('claude-main');
  await expect(page.locator('#onboarding-harness')).toHaveValue('pi');
});

test('refresh detection rechecks subscription usage and reloads account readiness', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [];
  dashboard.providers = dashboard.providers.map(provider => ({ ...provider, snapshot: undefined, error: 'usage unavailable' }));
  const refreshed = dashboardFixture().providers;
  const state = await loadDashboard(page, {
    dashboard, profiles: [], waitForReady: false,
    providerRefreshSnapshots: Object.fromEntries(refreshed.map(provider => [provider.id, provider.snapshot])),
  });
  await page.getByRole('button', { name: 'Continue' }).click();
  await expect(page.getByRole('dialog', { name: 'Set up Redline' })).toContainText('Usage check needed');

  await page.getByRole('button', { name: 'Refresh detection' }).click();

  await expect(page.getByRole('dialog', { name: 'Set up Redline' })).toContainText('Subscription usage verified');
  expect(state.requests.filter(item => item.method === 'POST' && /\/v1\/providers\/[^/]+\/refresh/.test(item.path)).map(item => item.path).sort()).toEqual([
    '/v1/providers/claude-main/refresh', '/v1/providers/codex-main/refresh',
  ]);
});

test('refresh detection recomputes defaults from newly available capabilities', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [];
  const profileOptions = profileOptionsFixture();
  profileOptions.harnesses = profileOptions.harnesses.map(harness => ({
    ...harness,
    installed: harness.id === 'claude-code' || harness.id === 'command',
    authentication: harness.id === 'claude-code' ? 'signed_out' : harness.authentication,
  }));
  const state = await loadDashboard(page, { dashboard, profiles: [], profileOptions, waitForReady: false });
  await page.getByRole('button', { name: 'Continue' }).click();

  state.profileOptions = profileOptionsFixture();
  state.profileOptions.harnesses = state.profileOptions.harnesses.map(harness => ({
    ...harness, installed: harness.id === 'codex-cli' || harness.id === 'command',
  }));
  await page.getByRole('button', { name: 'Refresh detection' }).click();
  await page.getByRole('button', { name: 'Continue' }).click();

  await expect(page.locator('#onboarding-provider')).toHaveValue('codex-main');
  await expect(page.locator('#onboarding-harness')).toHaveValue('codex-cli');
});

test('refresh detection can be used again after a harness is installed', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [];
  const pageErrors = [];
  const forcedDetections = [];
  page.on('pageerror', error => pageErrors.push(error.message));
  page.on('request', request => {
    const url = new URL(request.url());
    if (url.pathname === '/v1/profile-options' && url.searchParams.get('refresh') === 'true') forcedDetections.push(url.pathname);
  });
  const notInstalled = () => profileOptionsFixture().harnesses.map(harness => ({
    ...harness, installed: harness.id === 'command',
  }));
  const state = await loadDashboard(page, {
    dashboard, profiles: [], waitForReady: false,
    profileOptions: { ...profileOptionsFixture(), harnesses: notInstalled() },
  });
  await page.getByRole('button', { name: 'Continue' }).click();
  const dialog = page.getByRole('dialog', { name: 'Set up Redline' });
  const refreshButton = page.getByRole('button', { name: 'Refresh detection' });
  await expect(dialog).toContainText('Install Claude Code');

  await refreshButton.click();
  await expect(refreshButton).toBeEnabled();

  state.profileOptions = profileOptionsFixture();
  await refreshButton.click();

  await expect(dialog).toContainText('Claude Code · Installed');
  await expect(refreshButton).toBeEnabled();
  expect(forcedDetections).toHaveLength(2);
  expect(pageErrors).toEqual([]);
});

test('prefers the provider whose compatible harness is installed', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [];
  const profileOptions = profileOptionsFixture();
  profileOptions.harnesses = profileOptions.harnesses.map(harness => ({
    ...harness,
    installed: harness.id === 'codex-cli' || harness.id === 'command',
  }));
  await loadDashboard(page, { dashboard, profiles: [], profileOptions, waitForReady: false });
  await page.getByRole('button', { name: 'Continue' }).click();
  await page.getByRole('button', { name: 'Continue' }).click();

  await expect(page.locator('#onboarding-provider')).toHaveValue('codex-main');
  await expect(page.locator('#onboarding-harness')).toHaveValue('codex-cli');
});

test('prefers an authenticated provider over an installed signed-out provider', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [];
  const profileOptions = profileOptionsFixture();
  profileOptions.harnesses = profileOptions.harnesses.map(harness => harness.id === 'claude-code'
    ? { ...harness, authentication: 'signed_out' }
    : harness);
  await loadDashboard(page, { dashboard, profiles: [], profileOptions, waitForReady: false });
  await page.getByRole('button', { name: 'Continue' }).click();
  await page.getByRole('button', { name: 'Continue' }).click();

  await expect(page.locator('#onboarding-provider')).toHaveValue('codex-main');
  await expect(page.locator('#onboarding-harness')).toHaveValue('codex-cli');
  await expect(page.locator('#onboarding-base-branch')).toHaveValue('');
  await expect(page.locator('#onboarding-base-branch')).toHaveAttribute('placeholder', 'Repository HEAD · recommended');
});

test('prefers fresh usage when multiple authenticated providers are available', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [];
  dashboard.providers[0] = { ...dashboard.providers[0], snapshot_stale: true };
  await loadDashboard(page, { dashboard, profiles: [], waitForReady: false });

  await expect(page.locator('#onboarding-provider')).toHaveValue('codex-main');
  await expect(page.locator('#onboarding-harness')).toHaveValue('codex-cli');
});

test('recomputes the resume step after refreshing profiles', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [];
  const state = await loadDashboard(page, { dashboard, waitForReady: false });
  const checklist = page.getByRole('region', { name: 'Getting started' });
  await expect(checklist).toContainText('Execution profile created');
  state.profiles = [];

  await checklist.getByRole('button', { name: 'Resume setup' }).click();
  await expect(page.locator('[data-onboarding-step="1"]')).toBeVisible();
  await expect(page.locator('[data-onboarding-step="4"]')).toBeHidden();
});

test('resumes at account readiness when provider usage is unavailable', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [];
  dashboard.providers = dashboard.providers.map(provider => ({ ...provider, snapshot: undefined, error: 'usage unavailable' }));
  await loadDashboard(page, { dashboard, waitForReady: false });

  await page.getByRole('region', { name: 'Getting started' }).getByRole('button', { name: 'Resume setup' }).click();
  await expect(page.locator('[data-onboarding-step="2"]')).toBeVisible();
  await expect(page.getByRole('dialog', { name: 'Set up Redline' })).toContainText('Usage check needed');
  await page.getByRole('button', { name: 'Refresh detection' }).click();
  await page.getByRole('button', { name: 'Continue' }).click();
  await expect(page.locator('#onboarding-profile-id')).toHaveValue('codex-devx');
  await expect(page.locator('#onboarding-provider')).toHaveValue('codex-main');
  await expect(page.locator('#onboarding-harness')).toHaveValue('codex-cli');
  await expect(page.locator('#onboarding-model')).toHaveValue('gpt-5.5');
  await expect(page.locator('#onboarding-repository')).toHaveValue('/repo/redline');
  await expect(page.locator('#onboarding-workspace')).toHaveValue('devx');
});

test('finishes resumed setup after usage recovers when a first job already exists', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.providers = dashboard.providers.map(provider => ({ ...provider, snapshot_stale: true }));
  const state = await loadDashboard(page, { dashboard, waitForReady: false });
  await page.getByRole('region', { name: 'Getting started' }).getByRole('button', { name: 'Resume setup' }).click();
  await expect(page.locator('[data-onboarding-step="2"]')).toBeVisible();

  state.providerRefreshSnapshots['claude-main'] = dashboard.providers[0].snapshot;
  await page.getByRole('button', { name: 'Refresh detection' }).click();

  await expect(page.getByRole('dialog', { name: 'Set up Redline' })).toBeHidden();
  await expect(page.getByRole('region', { name: 'Getting started' })).toBeHidden();
  expect(state.requests.filter(item => item.method === 'POST' && item.path === '/v1/tasks')).toHaveLength(0);
});

test('keeps advanced workspace setup out of simple onboarding', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [];
  await loadDashboard(page, { dashboard, profiles: [], waitForReady: false });
  await page.getByRole('button', { name: 'Continue' }).click();
  await page.getByRole('button', { name: 'Continue' }).click();

  await expect(page.locator('#onboarding-workspace')).not.toContainText('Custom setup command');
  await expect(page.locator('#onboarding-workspace')).not.toContainText('DevX');
});

test('preserves advanced fields when revisiting a resumed profile', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [];
  const advancedProfile = {
    id: 'advanced-command', provider_account_id: 'codex-main', agent_context_id: 'context-1',
    harness_type: 'command', model: 'private-model', budget_model_group: 'premium',
    workspace_provider: 'command', repository: '/repo/advanced', base_branch: 'develop',
    harness_command: 'agent-run', harness_args: ['--json'], workspace_args: ['--isolated'],
    prepare_command: './prepare.sh', finalize_command: './finalize.sh', on_usage_limit_command: './overflow.sh', require_clean: true, cleanup_policy: 'always',
  };
  const state = await loadDashboard(page, { dashboard, profiles: [advancedProfile], waitForReady: false });
  await page.getByRole('region', { name: 'Getting started' }).getByRole('button', { name: 'Resume setup' }).click();
  await page.getByRole('button', { name: 'Back' }).click();
  await page.getByRole('button', { name: 'Continue' }).click();

  await expect.poll(() => state.requests.some(item => item.method === 'PATCH' && item.path === '/v1/profiles/advanced-command')).toBe(true);
  expect(state.requests.find(item => item.path === '/v1/profiles/advanced-command').body).toMatchObject({
    agent_context_id: 'context-1', harness_type: 'command', model: 'private-model', budget_model_group: 'premium',
    workspace_provider: 'command', harness_command: 'agent-run', harness_args: ['--json'], workspace_args: ['--isolated'],
    prepare_command: './prepare.sh', finalize_command: './finalize.sh', on_usage_limit_command: './overflow.sh', require_clean: true, cleanup_policy: 'always',
  });
});

test('preserves a resumed harness-default model when revisiting workspace setup', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [];
  const profile = { ...profileFixture()[0], model: '' };
  const state = await loadDashboard(page, { dashboard, profiles: [profile], waitForReady: false });
  await page.getByRole('region', { name: 'Getting started' }).getByRole('button', { name: 'Resume setup' }).click();
  await page.getByRole('button', { name: 'Back' }).click();

  await expect(page.locator('#onboarding-model')).toHaveValue('default');
  await page.getByRole('button', { name: 'Continue' }).click();
  await expect.poll(() => state.requests.some(item => item.method === 'PATCH' && item.path === '/v1/profiles/codex-devx')).toBe(true);
  expect(state.requests.find(item => item.path === '/v1/profiles/codex-devx').body.model).toBe('default');
});

test('locks a persisted onboarding profile name when revisiting workspace setup', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [];
  const state = await loadDashboard(page, { dashboard, profiles: [], waitForReady: false });
  await page.getByRole('button', { name: 'Continue' }).click();
  await page.getByRole('button', { name: 'Continue' }).click();
  await page.locator('#onboarding-repository').fill('/repo/redline');
  await page.getByRole('button', { name: 'Continue' }).click();
  await expect(page.locator('[data-onboarding-step="4"]')).toBeVisible();
  await page.getByRole('button', { name: 'Back' }).click();

  await expect(page.locator('#onboarding-profile-id')).toBeDisabled();
  await expect(page.locator('#onboarding-profile-id')).toHaveValue('claude-worktree');
  await page.getByRole('button', { name: 'Continue' }).click();
  await expect.poll(() => state.requests.some(item => item.method === 'PATCH' && item.path === '/v1/profiles/claude-worktree')).toBe(true);
  expect(state.requests.filter(item => item.method === 'POST' && item.path === '/v1/profiles')).toHaveLength(1);
});

test('does not overwrite a profile created while new-job setup is opening', async ({ page }) => {
  const state = await loadDashboard(page, { profiles: [] });
  const collision = { ...profileFixture()[0], id: 'claude-worktree', provider_account_id: 'claude-main', harness_type: 'claude-code' };
  state.profileResponses = [[], [collision]];
  await page.getByRole('button', { name: '+ New job' }).click();
  await page.locator('#onboarding-repository').fill('/repo/redline');
  await page.getByRole('button', { name: 'Continue' }).click();

  await expect(page.locator('#onboarding-error')).toContainText('already exists');
  expect(state.requests.filter(item => item.method === 'PATCH' && item.path === '/v1/profiles/claude-worktree')).toHaveLength(0);
});

test('keeps the persisted profile identity when changing providers during resume', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [];
  const state = await loadDashboard(page, { dashboard, waitForReady: false });
  await page.getByRole('region', { name: 'Getting started' }).getByRole('button', { name: 'Resume setup' }).click();
  await page.getByRole('button', { name: 'Back' }).click();
  await page.locator('#onboarding-provider').selectOption('claude-main');

  await expect(page.locator('#onboarding-profile-id')).toBeDisabled();
  await expect(page.locator('#onboarding-profile-id')).toHaveValue('codex-devx');
  await expect(page.locator('#onboarding-workspace')).toHaveValue('devx');
  await page.locator('#onboarding-profile-id').evaluate(input => { input.value = 'unexpected-renamed-profile'; });
  await page.getByRole('button', { name: 'Continue' }).click();
  await expect.poll(() => state.requests.some(item => item.method === 'PATCH' && item.path === '/v1/profiles/codex-devx')).toBe(true);
  expect(state.requests.filter(item => item.method === 'POST' && item.path === '/v1/profiles')).toHaveLength(0);
  expect(state.requests.find(item => item.path === '/v1/profiles/codex-devx').body.provider_account_id).toBe('claude-main');
});

test('clears harness-specific configuration when changing harnesses during resume', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [];
  const profile = {
    ...profileFixture()[0],
    harness_type: 'codex-cli',
    harness_command: 'codex',
    harness_args: ['--search'],
  };
  const state = await loadDashboard(page, { dashboard, profiles: [profile], waitForReady: false });
  await page.getByRole('region', { name: 'Getting started' }).getByRole('button', { name: 'Resume setup' }).click();
  await page.getByRole('button', { name: 'Back' }).click();
  await page.locator('#onboarding-provider').selectOption('claude-main');
  await expect(page.locator('#onboarding-harness')).toHaveValue('claude-code');
  await page.getByRole('button', { name: 'Continue' }).click();

  await expect.poll(() => state.requests.some(item => item.method === 'PATCH' && item.path === '/v1/profiles/codex-devx')).toBe(true);
  expect(state.requests.find(item => item.path === '/v1/profiles/codex-devx').body).toMatchObject({
    harness_type: 'claude-code', harness_command: '', harness_args: [],
  });
});

test('clears Hermes runtime state when changing to a local harness during resume', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [];
  const profile = {
    ...profileFixture()[0],
    harness_type: 'hermes',
    agent_context_id: 'remote-context',
    workspace_provider: 'runtime-owned',
    workspace_args: ['--remote-workspace'],
  };
  const state = await loadDashboard(page, { dashboard, profiles: [profile], waitForReady: false });
  await page.getByRole('region', { name: 'Getting started' }).getByRole('button', { name: 'Resume setup' }).click();
  await page.getByRole('button', { name: 'Back' }).click();
  await page.locator('#onboarding-provider').selectOption('claude-main');

  await expect(page.locator('#onboarding-harness')).toHaveValue('claude-code');
  await expect(page.locator('#onboarding-workspace')).toHaveValue('git-worktree');
  await page.getByRole('button', { name: 'Continue' }).click();
  await expect.poll(() => state.requests.some(item => item.method === 'PATCH' && item.path === '/v1/profiles/codex-devx')).toBe(true);
  expect(state.requests.find(item => item.path === '/v1/profiles/codex-devx').body).toMatchObject({
    harness_type: 'claude-code', agent_context_id: '', workspace_provider: 'git-worktree', workspace_args: [],
  });
});

test('uses stock-Mac-safe defaults and provider-specific examples in the profile editor', async ({ page }) => {
  await loadDashboard(page);
  await page.getByRole('button', { name: 'Profiles' }).click();

  await expect(page.locator('#profile-workspace')).toHaveValue('git-worktree');
  await expect(page.locator('#profile-id')).toHaveAttribute('placeholder', 'claude-worktree');
  await expect(page.locator('#profile-model-choice')).toHaveValue('claude-opus-4-8');
  await page.locator('#profile-provider').selectOption('codex-main');
  await expect(page.locator('#profile-id')).toHaveAttribute('placeholder', 'codex-worktree');
  await expect(page.locator('#profile-model-choice')).toHaveValue('gpt-5.5');
});

test('uses in-product validation instead of native required-field bubbles', async ({ page }) => {
  await loadDashboard(page);
  await page.getByRole('button', { name: '+ New job' }).click();
  await page.getByRole('button', { name: 'Create enabled job' }).click();
  await expect(page.locator('#task-form-error')).toContainText('Name the job');
  await expect(page.locator('#task-name')).toBeFocused();
});

test('validates job priority in-product before saving', async ({ page }) => {
  const state = await loadDashboard(page);
  await page.getByRole('button', { name: '+ New job' }).click();
  await page.locator('#task-name').fill('Invalid priority');
  await page.locator('#task-priority').fill('101');
  await page.getByRole('button', { name: 'Create enabled job' }).click();

  await expect(page.locator('#task-form-error')).toContainText('whole number between 0 and 100');
  await expect(page.locator('#task-priority')).toBeFocused();
  await page.locator('#task-priority').fill('');
  await page.getByRole('button', { name: 'Create enabled job' }).click();
  await expect(page.locator('#task-form-error')).toContainText('whole number between 0 and 100');
  expect(state.requests.some(item => item.method === 'POST' && item.path === '/v1/tasks')).toBe(false);
});

test('suggestion discovery scopes profiles to a repository and saves each schedule', async ({ page }) => {
  const profiles = [...profileFixture(), {...profileFixture()[0], id:'other-repo', repository:'/repo/other'}, {...profileFixture()[0], id:'remote', repository:'/repo/remote', harness_type:'hermes'}];
  const state = await loadDashboard(page, {profiles});
  await page.getByRole('button', {name:'+ New job'}).click();
  await page.locator('#task-fallback-select-all').click();
  await page.locator('#task-template').selectOption('suggest-jobs');
  await expect(page.locator('#task-repository')).toHaveValue('/repo/redline');
  await expect(page.locator('#task-repository option')).toHaveCount(2);
  await expect(page.locator('#task-profile option')).toHaveCount(2);
  await expect(page.locator('#task-type-field')).toBeHidden();
  await page.locator('#task-fallback-select-all').click();
  await page.locator('#task-repository').selectOption('/repo/other');
  await expect(page.locator('#task-profile')).toHaveValue('other-repo');
  await expect(page.locator('#task-profile option')).toHaveCount(1);
  await expect(page.locator('#task-fallback-profiles input:checked')).toHaveCount(0);
  await page.locator('#task-suggestion-schedule').selectOption('after_resolved');
  await expect(page.locator('#task-interval')).toHaveValue('24h');
  await expect(page.locator('#task-interval-label')).toHaveText('Check again no sooner than');
  await expect(page.locator('#task-suggestion-resolution')).toHaveValue('completed');
  await expect(page.locator('#task-firesale-interval-field')).toBeHidden();
  if (process.env.REDLINE_PROOF_DIR) {
    fs.mkdirSync(process.env.REDLINE_PROOF_DIR, {recursive:true});
    await page.locator('#task-dialog').screenshot({path:path.join(process.env.REDLINE_PROOF_DIR, 'suggestion-discovery-schedule.png')});
  }
  await page.locator('#task-interval').fill('');
  await page.getByRole('button', {name:'Create enabled job'}).click();
  await expect(page.locator('#task-form-error')).toContainText('positive minimum interval');
  await page.locator('#task-interval').fill('12h');
  await page.locator('#task-suggestion-resolution').selectOption('queued');
  await page.getByRole('button', {name:'Create enabled job'}).click();
  await expect(page.locator('#task-dialog')).toBeHidden();
  const created = state.requests.find(request => request.method === 'POST' && request.path === '/v1/tasks').body;
  expect(created).toMatchObject({execution_profile_id:'other-repo', suggestion_schedule:'after_resolved', suggestion_resolution:'queued', type:'recurring', min_interval:'12h', fallback_execution_profile_ids:[]});

  Object.assign(state.tasks['audit-auth'], created, {min_interval:43200000000000});
  Object.assign(state.dashboard.tasks[0], {suggestion_schedule:'after_resolved', repository:'/repo/other'});
  await page.locator('[data-task-row="audit-auth"]').click();
  await expect(page.locator('#task-repository')).toHaveValue('/repo/other');
  await expect(page.locator('#task-suggestion-schedule')).toHaveValue('after_resolved');
  await expect(page.locator('#task-suggestion-resolution')).toHaveValue('queued');
  await page.locator('#task-suggestion-schedule').selectOption('interval');
  await expect(page.locator('#task-suggestion-resolution-field')).toBeHidden();
  await page.getByRole('button', {name:'Save changes', exact:true}).click();
  await expect(page.locator('#task-dialog')).toBeHidden();
  expect(state.requests.filter(request => request.method === 'PATCH' && request.path === '/v1/tasks/audit-auth').at(-1).body).toMatchObject({suggestion_schedule:'interval', suggestion_resolution:'', type:'recurring', min_interval:'12h'});
  await expect(page.locator('[data-task-row="audit-auth"]')).toContainText('Suggestions · after previous suggestions resolved · /repo/other');
  await page.locator('[data-task-row="audit-auth"]').click();
  await page.locator('#task-suggestion-schedule').selectOption('once');
  await expect(page.locator('#task-interval-field')).toBeHidden();
  await page.getByRole('button', {name:'Save changes', exact:true}).click();
  await expect(page.locator('#task-dialog')).toBeHidden();
  expect(state.requests.filter(request => request.method === 'PATCH' && request.path === '/v1/tasks/audit-auth').at(-1).body).toMatchObject({suggestion_schedule:'once', suggestion_resolution:'', type:'one_off', min_interval:''});
  await page.locator('[data-task-row="audit-auth"]').click();
  await expect(page.locator('#task-repository')).toHaveValue('/repo/other');
  await expect(page.locator('#task-suggestion-schedule')).toHaveValue('once');
});

test('suggestion discovery uses template metadata instead of its name', async ({ page }) => {
  const marked = {...taskTemplatesFixture()[1], id:'weekly-research', name:'Find useful research', suggestion_schedule:'after_resolved', suggestion_resolution:'queued'};
  const unmarked = {...taskTemplatesFixture()[1], suggestion_schedule:''};
  await loadDashboard(page, {taskTemplates:[marked, unmarked]});
  await page.getByRole('button', {name:'+ New job'}).click();
  await page.locator('#task-template').selectOption('weekly-research');
  await expect(page.locator('#task-repository-field')).toBeVisible();
  await expect(page.locator('#task-suggestion-schedule')).toHaveValue('after_resolved');
  await expect(page.locator('#task-suggestion-resolution')).toHaveValue('queued');
  await expect(page.locator('#task-interval')).toHaveValue('24h');
  await page.locator('#task-template').selectOption('suggest-jobs');
  await expect(page.locator('#task-repository-field')).toBeHidden();
  await expect(page.locator('#task-suggestion-schedule-field')).toBeHidden();
});

test('suggestion discovery shows its waiting reason as escaped visible text', async ({ page }) => {
  const dashboard = dashboardFixture();
  const reason = 'Waiting for 2 suggestions; queued job <repair> failed. Retry it or count queued suggestions.';
  Object.assign(dashboard.tasks[0], {suggestion_schedule:'after_resolved', suggestion_wait_reason:reason, repository:'/repo/redline'});
  const state = await loadDashboard(page, {dashboard});
  const row = page.locator('[data-task-row="audit-auth"]');
  await expect(row.getByTestId('suggestion-wait-reason')).toBeVisible();
  await expect(row.getByTestId('suggestion-wait-reason')).toHaveText(reason);
  await expect(row.locator('repair')).toHaveCount(0);
  state.dashboard.tasks[0].suggestion_wait_reason = '';
  await page.getByRole('button', {name:'Refresh dashboard', exact:true}).click();
  await expect(row.getByTestId('suggestion-wait-reason')).toHaveCount(0);
});

test('suggestion discovery does not silently replace a saved profile that gained lifecycle commands', async ({ page }) => {
  const profiles = profileFixture();
  profiles[0].prepare_command = './prepare.sh';
  const state = await loadDashboard(page, {profiles});
  state.tasks['audit-auth'].suggestion_schedule = 'interval';
  await page.locator('[data-task-row="audit-auth"]').click();
  await expect(page.locator('#task-profile')).toHaveValue('');
  await expect(page.locator('#task-repository-note')).toContainText('saved profile is no longer suitable');
  await expect(page.locator('#task-profile option[value="codex-devx"]')).toHaveCount(0);
  await page.locator('#task-profile').selectOption('pi-custom');
  await page.getByRole('button', {name:'Save changes', exact:true}).click();
  await expect(page.locator('#task-dialog')).toBeHidden();
  expect(state.requests.find(request => request.method === 'PATCH' && request.path === '/v1/tasks/audit-auth').body).toMatchObject({execution_profile_id:'pi-custom', suggestion_schedule:'interval'});
});

test('suggestion discovery explains missing local repositories and resets for ordinary templates', async ({ page }) => {
  await loadDashboard(page, {profiles:[{...profileFixture()[0], repository:'', id:'no-repo'}]});
  await page.getByRole('button', {name:'+ New job'}).click();
  await page.locator('#task-template').selectOption('suggest-jobs');
  await expect(page.locator('#task-repository-note')).toContainText('Add an execution profile with a repository in Profiles');
  await expect(page.locator('#task-profile option')).toHaveCount(0);
  await page.locator('#task-template').selectOption('bug-hunt');
  await expect(page.locator('#task-repository-field')).toBeHidden();
  await expect(page.locator('#task-suggestion-schedule-field')).toBeHidden();
  await expect(page.locator('#task-type-field')).toBeVisible();
  await expect(page.locator('#task-profile')).toHaveValue('no-repo');
});

test('starts a job from an editable prompt template', async ({ page }) => {
  const state = await loadDashboard(page);
  await page.getByRole('button', { name: '+ New job' }).click();
  await page.locator('#task-template').selectOption('bug-hunt');
  await expect(page.locator('#task-name')).toHaveValue('Find and fix one reproducible bug');
  await expect(page.locator('#task-prompt')).toHaveValue(/Find ONE real/);
  await expect(page.locator('#task-template-description')).toContainText('Requires: Repository access');
  await page.locator('#task-name').fill('Find one bug in parsing');
  await page.locator('#task-prompt').fill('Inspect parsing only. Reproduce one bug before fixing it.');
  await page.locator('#task-profile').selectOption('codex-devx');
  await page.getByRole('button', { name: 'Create enabled job' }).click();
  await expect.poll(() => state.requests.some(item =>
    item.path === '/v1/tasks' && item.body.name === 'Find one bug in parsing' &&
    item.body.prompt === 'Inspect parsing only. Reproduce one bug before fixing it.'
  )).toBe(true);
});

test('creates a Pi profile and surfaces blocked deletion errors', async ({ page }) => {
  const state = await loadDashboard(page);
  await page.getByRole('button', { name: 'Profiles' }).click();
  await expect(page.getByRole('dialog', { name: 'Harness & workspace setup' })).toBeVisible();
  await page.locator('#profile-id').fill('pi-codex');
  await page.locator('#profile-provider').selectOption('codex-main');
  await page.locator('#profile-harness').selectOption('pi');
  await page.locator('#profile-model-choice').selectOption('openai-codex/gpt-5.6-sol');
  await page.locator('#profile-repository').fill('/repo/redline');
  await page.locator('#profile-advanced-config summary, details:has(#profile-on-usage-limit) > summary').first().click();
  await page.locator('#profile-on-usage-limit').fill('./overflow.sh');
  await page.locator('#profile-retry-usage-limit').check();
  await page.getByRole('button', { name: 'Save profile' }).click();
  await expect.poll(() => state.requests.filter(item => item.path === '/v1/profiles').length).toBe(1);
  expect(state.requests.find(item => item.path === '/v1/profiles').body).toMatchObject({ id: 'pi-codex', provider_account_id: 'codex-main', harness_type: 'pi', model: 'openai-codex/gpt-5.6-sol', on_usage_limit_command: './overflow.sh', retry_after_usage_limit: true });
	await page.locator('#profile-base-branch').fill('main');
	await page.getByRole('button', { name: 'Save profile' }).click();
	await expect.poll(() => state.requests.some(item => item.method === 'PATCH' && item.path === '/v1/profiles/pi-codex')).toBe(true);
  // saveProfile() re-enables #save-profile only after its full chain (loadProfiles -> editProfile ->
  // refresh) resolves; editProfile() clears #profile-form-error as part of that chain, so waiting for
  // the PATCH request alone races the delete click below against that clear.
  await expect(page.getByRole('button', { name: 'Save profile' })).toBeEnabled();

  state.blockProfileDelete = true;
  page.once('dialog', confirmation => confirmation.accept());
  await page.getByRole('button', { name: 'Delete' }).click();
  await expect(page.locator('#profile-form-error')).toContainText('profile is assigned to a task');
});

test('top-aligns harness and model controls in the profile editor', async ({ page }) => {
  await loadDashboard(page);
  await page.getByRole('button', { name: 'Profiles' }).click();
  await page.locator('[data-profile="codex-devx"]').click();

  const harness = await page.locator('#profile-harness').boundingBox();
  const model = await page.locator('#profile-model-choice').boundingBox();
  expect(harness).not.toBeNull();
  expect(model).not.toBeNull();
  expect(Math.abs(harness.y - model.y)).toBeLessThanOrEqual(1);
  expect(Math.abs(harness.height - model.height)).toBeLessThanOrEqual(1);
});

test('imports Hermes Desktop and creates a remote profile from discovered context', async ({ page }) => {
  const state = await loadDashboard(page);
  await page.getByRole('button', { name: 'Profiles' }).click();
  await page.locator('#profile-id').fill('hermes-sample-app');
  await page.locator('#profile-provider').selectOption('codex-main');
  await page.locator('#profile-harness').selectOption('hermes');
  await expect(page.locator('#profile-hermes-fields')).toBeVisible();
  await expect(page.locator('#profile-on-usage-limit')).toBeDisabled();
  await expect(page.locator('#profile-retry-usage-limit')).toBeDisabled();
  await expect(page.locator('#profile-usage-limit-note')).toContainText('Hermes runs do not support');
  await page.getByRole('button', { name: 'Import Desktop' }).click();
  await expect(page.locator('#profile-hermes-status')).toContainText('1 profile discovered');
  await expect(page.locator('#profile-runtime-profile')).toHaveValue('default');
  await page.locator('#profile-runtime-project').selectOption('sample-app');
  await expect(page.locator('#profile-model-choice')).toHaveValue('default');
  await page.locator('#profile-model-choice').selectOption('openai-codex/gpt-5.6-sol');
  await page.getByRole('button', { name: 'Save profile' }).click();

  await expect.poll(() => state.requests.some(item => item.path === '/v1/agent-contexts')).toBe(true);
  await expect.poll(() => state.requests.some(item => item.path === '/v1/profiles')).toBe(true);
  expect(state.requests.find(item => item.path === '/v1/agent-contexts').body).toMatchObject({
    id: 'hermes-sample-app-context', runtime_connection_id: 'hermes-desktop',
    profile: 'default', project: 'sample-app', working_directory: '/home/tester/projects/sample-app',
    session_mode: 'isolated',
  });
  expect(state.requests.find(item => item.path === '/v1/profiles').body).toMatchObject({
    id: 'hermes-sample-app', provider_account_id: 'codex-main',
    agent_context_id: 'hermes-sample-app-context', harness_type: 'hermes',
    model: 'openai-codex/gpt-5.6-sol', workspace_provider: 'runtime-owned',
    repository: '/home/tester/projects/sample-app',
  });
});

test('selects a discovered existing Hermes job for a scheduled task', async ({ page }) => {
  const state = await loadDashboard(page, {
    profiles: [...profileFixture(), {
      id: 'hermes-content', provider_account_id: 'claude-main',
      agent_context_id: 'hermes-content-context', harness_type: 'hermes',
      model: 'custom:cliproxyapi-plus/claude-fable-5-medium',
      budget_model_group: 'fable', workspace_provider: 'runtime-owned',
      repository: '/home/tester/worktrees/content-site',
    }],
    runtimeConnections: [{
      id: 'hermes-desktop', runtime: 'hermes', transport: 'gateway',
      url: 'http://hermes.test:9119', max_concurrent_runs: 1,
    }],
    agentContexts: [{
      id: 'hermes-content-context', runtime_connection_id: 'hermes-desktop',
      profile: 'default', project: 'content-site', working_directory: '/home/tester/worktrees/content-site',
      session_mode: 'isolated', max_concurrent_runs: 1,
    }],
    runtimeJobs: {
      'hermes-desktop': [{
        id: 'job-seo-planner', name: 'Weekly SEO content planner',
        provider: 'custom:cliproxyapi-plus', model: 'claude-fable-5-medium', enabled: true,
      }],
    },
  });
  await page.getByRole('button', { name: 'New job' }).click();
  await page.locator('#task-name').fill('Content planner');
  await page.locator('#task-profile').selectOption('hermes-content');
  await expect(page.locator('#task-runtime-job-field')).toBeVisible();
  await expect(page.locator('#task-runtime-job')).toContainText('Weekly SEO content planner');
  await page.locator('#task-runtime-job').selectOption('job-seo-planner');
  await page.getByRole('button', { name: 'Create enabled job' }).click();

  await expect.poll(() => state.requests.some(item => item.method === 'POST' && item.path === '/v1/tasks')).toBe(true);
  expect(state.requests.find(item => item.method === 'POST' && item.path === '/v1/tasks').body).toMatchObject({
    execution_profile_id: 'hermes-content', runtime_job_id: 'job-seo-planner',
  });
});

test('creates edits and deletes a standalone Hermes runtime connection', async ({ page }) => {
  const state = await loadDashboard(page);
  await page.getByRole('button', { name: 'Profiles' }).click();
  await page.locator('#profile-harness').selectOption('hermes');
  await page.getByRole('button', { name: '+ Connection' }).click();
  await expect(page.getByRole('dialog', { name: 'New Hermes connection' })).toBeVisible();
  await page.locator('#runtime-id').fill('hermes-remote');
  await page.locator('#runtime-url').fill('https://hermes.example');
  await page.locator('#runtime-credential-source').selectOption('environment');
  await page.locator('#runtime-credential-ref').fill('HERMES_GATEWAY_CREDENTIAL');
  await page.getByRole('button', { name: 'Save connection' }).click();

  await expect.poll(() => state.requests.some(item => item.method === 'POST' && item.path === '/v1/runtime-connections')).toBe(true);
  expect(state.requests.find(item => item.method === 'POST' && item.path === '/v1/runtime-connections').body).toMatchObject({
    id:'hermes-remote',runtime:'hermes',transport:'gateway',url:'https://hermes.example',
    credential_source:'environment',credential_ref:'HERMES_GATEWAY_CREDENTIAL',
  });
  await expect(page.locator('#profile-runtime-connection')).toHaveValue('hermes-remote');

  await page.getByRole('button', { name: 'Edit', exact: true }).click();
  await page.locator('#runtime-concurrency').fill('3');
  await page.getByRole('button', { name: 'Save connection' }).click();
  await expect.poll(() => state.requests.some(item => item.method === 'PATCH' && item.path === '/v1/runtime-connections/hermes-remote')).toBe(true);

  await page.getByRole('button', { name: 'Edit', exact: true }).click();
  page.once('dialog', confirmation => confirmation.accept());
  await page.getByRole('button', { name: 'Delete connection' }).click();
  await expect.poll(() => state.requests.some(item => item.method === 'DELETE' && item.path === '/v1/runtime-connections/hermes-remote')).toBe(true);
});

test('loads both run log streams and controls an existing task', async ({ page }) => {
  const state = await loadDashboard(page);
  await page.getByRole('button', { name: 'View details →' }).click();
  await expect(page.locator('#log-content')).toContainText('RESULT');
  await expect(page.locator('#log-content')).toContainText('ok');
  await expect(page.locator('#log-content')).toContainText('9,346 input · 7,040 cached · 28 output');
  await page.getByRole('button', { name: 'Raw' }).click();
  await expect(page.locator('#log-content')).toContainText('"result":"ok"');
  await page.getByRole('button', { name: 'Formatted' }).click();
  await page.getByRole('button', { name: 'stderr' }).click();
  await expect(page.locator('#log-content')).toContainText('warning from stderr');
  await page.getByRole('button', { name: 'Close' }).click();

  await page.getByRole('row').filter({ hasText: 'Audit authentication' }).click();
  await expect(page.getByRole('dialog', { name: 'Manage scheduled job' })).toBeVisible();
	await page.locator('#task-priority').fill('75');
	await page.getByRole('button', { name: 'Save changes' }).click();
	await expect.poll(() => state.requests.some(item => item.method === 'PATCH' && item.path === '/v1/tasks/audit-auth')).toBe(true);
	await page.getByRole('button', { name: 'Manage' }).click();
	page.once('dialog', confirmation => confirmation.accept());
	await page.getByRole('button', { name: 'Delete' }).click();
	await expect(page.locator('#task-form-error')).toContainText('task has run history');
  await page.getByRole('button', { name: 'Disable' }).click();
  await expect.poll(() => state.requests.some(item => item.path === '/v1/tasks/audit-auth/disable')).toBe(true);
});

test('summarizes queue states, previews long run history, and keeps log context', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [
    dashboard.tasks[0],
    { ...dashboard.tasks[0], id: 'flaky-tests', name: 'Fix flaky tests', state: 'failed' },
  ];
  dashboard.runs = Array.from({ length: 12 }, (_, index) => ({
    id: `run-${index + 1}`, task_id: index % 2 ? 'flaky-tests' : 'audit-auth',
    provider_account_id: 'codex-main', state: 'completed', started_at: dashboard.generated_at,
  }));
  await loadDashboard(page, { dashboard, waitForReady: false });
  await expect(page.locator('#task-count')).toHaveText('2 jobs · 1 failed');
  await expect(page.locator('#runs-list .activity')).toHaveCount(8);
  await page.getByRole('button', { name: 'Show all 12 runs' }).click();
  await expect(page.locator('#runs-list .activity')).toHaveCount(12);
  await page.getByRole('button', { name: 'Show latest 8' }).click();
  await expect(page.locator('#runs-list .activity')).toHaveCount(8);
  await page.locator('[data-run="run-1"]').click();
  await expect(page.locator('#log-title')).toHaveText('Audit authentication');
  await expect(page.locator('#log-context')).toContainText('run-1 · Completed · codex-main');
});

test('shows durable activity results, artifacts, and marks opened work read', async ({ page }) => {
  const state = await loadDashboard(page);
  await expect(page.getByRole('heading', { name: 'Activity' })).toBeVisible();
  await expect(page.locator('#run-count')).toHaveText('1 new · 1 total');
  await expect(page.locator('#runs-list')).toContainText('Opened a focused authentication fix.');
  await expect(page.locator('#runs-list')).toContainText('openai-codex · gpt-5.6-sol');
  await page.locator('[data-run="run-1"]').click();
  await expect(page.locator('#run-result')).toContainText('Opened a focused authentication fix.');
  await expect(page.locator('#run-result').getByRole('link', { name: /PR #42/ })).toHaveAttribute('href', 'https://github.com/acme/redline/pull/42');
  await expect.poll(() => state.requests.some(item => item.path === '/v1/runs/run-1/read')).toBe(true);
});

test('shows dashboard API errors and preserves the responsive queue layout', async ({ page }) => {
  await page.setViewportSize({ width: 680, height: 800 });
  const state = await loadDashboard(page);
  await expect(page.getByRole('columnheader', { name: 'Route' })).toBeHidden();
  state.dashboardError = true;
  await page.getByRole('button', { name: 'Refresh dashboard' }).click();
  await expect(page.locator('#error-banner')).toContainText('dashboard unavailable');
});

test('shows loading state and task save errors without closing the form', async ({ page }) => {
	const state = await loadDashboard(page, { pauseDashboard: true, waitForReady: false, taskCreateError: 'minimum interval is invalid' });
	await expect(page.getByText('Loading queue…')).toBeVisible();
	state.releaseDashboard();
	await expect(page.locator('#tasks-body').getByText('Audit authentication')).toBeVisible();
	await page.getByRole('button', { name: '+ New job' }).click();
	await page.locator('#task-name').fill('Invalid scheduled job');
	await page.locator('#task-profile').selectOption('codex-devx');
	await page.locator('#task-prompt').fill('Do a small thing.');
	await page.getByRole('button', { name: 'Create enabled job' }).click();
	await expect(page.locator('#task-form-error')).toContainText('minimum interval is invalid');
	await expect(page.getByRole('dialog', { name: 'New scheduled job' })).toBeVisible();
});

test('shows profile load failures when starting a new job', async ({ page }) => {
  await loadDashboard(page, { profileError: true });
  await page.getByRole('button', { name: '+ New job' }).click();

  await expect(page.locator('#error-banner')).toContainText('Could not open job: profiles unavailable');
});

test('renders form dropdowns at the same height as text fields', async ({ page }) => {
  await loadDashboard(page);
  const heights = async (dialogSelector, ids) => page.evaluate(([dialog, list]) => Object.fromEntries(
    list.map(id => [id, Math.round(document.querySelector(`${dialog} #${id}`).getBoundingClientRect().height)])
  ), [dialogSelector, ids]);

  await page.getByRole('button', { name: '+ New job' }).click();
  await expect(page.getByRole('dialog', { name: 'New scheduled job' })).toBeVisible();
  const task = await heights('#task-dialog', ['task-name', 'task-priority', 'task-profile', 'task-tier', 'task-type']);
  expect(new Set(Object.values(task)).size, JSON.stringify(task)).toBe(1);
  await page.locator('#cancel-task').click();

  await page.getByRole('button', { name: 'Profiles' }).click();
  await expect(page.getByRole('dialog', { name: 'Harness & workspace setup' })).toBeVisible();
  const profile = await heights('#profiles-dialog', ['profile-id', 'profile-provider', 'profile-harness', 'profile-workspace', 'profile-base-branch', 'profile-cleanup', 'profile-repository-recent', 'profile-repository']);
  expect(new Set(Object.values(profile)).size, JSON.stringify(profile)).toBe(1);
});

test('a Team seat with no weekly limit renders "not reported" instead of failing', async ({ page }) => {
  const dashboard = dashboardFixture();
  const [claude] = dashboard.providers;
  // OpenUsage Team seats report no account-wide weekly window.
  delete claude.snapshot.weekly;
  claude.snapshot.allowances = (claude.snapshot.allowances || []).filter(a => a.key !== 'weekly');
  claude.snapshot.weekly_unavailable = true;
  await loadDashboard(page, { dashboard });
  const card = page.locator('[data-provider-id="claude-main"]');
  await page.getByRole('button', { name: 'Show Claude usage details' }).click();
  await expect(card.locator('[data-testid="weekly-not-reported"]')).toContainText('not reported');
  await expect(card).not.toContainText('NaN');
  // The compact row: no weekly bar or weekly percent. The number it has is
  // the 5-hour window, shown and labelled as such, and it says why dispatch holds.
  await expect(card).not.toContainText(/\d+% weekly/);
  await expect(card.getByRole('progressbar', { name: /weekly remaining/ })).toHaveCount(0);
  await expect(card.locator('.provider-copy-line b')).toHaveText('62% 5h');
  await expect(card.getByRole('progressbar', { name: '62% 5-hour remaining' })).toHaveCount(1);
  await expect(card.locator('.provider-trigger')).toContainText('5h 62% · resets');
  await expect(card.locator('.provider-trigger')).toContainText('Weekly not reported');
  await expect(card.locator('.provider-pressure')).toHaveText('Dispatch held · weekly not reported');
});



test('repository validation feedback keeps onboarding on the workspace step and allows correction', async ({ page }) => {
  const dashboard = dashboardFixture(); dashboard.tasks = [];
  const state = await loadDashboard(page, { dashboard, profiles: [], waitForReady: false,
    profileSaveError: 'repository must be an existing directory on this Redline host; choose a local Git repository: /missing/repo',
  });
  const guide = page.getByRole('dialog', { name: 'Set up Redline' });
  await guide.getByRole('button', { name: 'Continue', exact: true }).click();
  await guide.getByRole('button', { name: 'Continue', exact: true }).click();
  await page.locator('#onboarding-repository').fill('/missing/repo');
  await guide.getByRole('button', { name: 'Continue', exact: true }).click();
  await expect(page.locator('#onboarding-error')).toContainText('existing directory');
  await expect(page.locator('[data-onboarding-step="3"]')).toBeVisible();
  await expect(page.locator('#onboarding-repository')).toHaveValue('/missing/repo');
  expect(state.profiles).toHaveLength(0);
  state.profileSaveError = '';
  await page.locator('#onboarding-repository').fill('/repo/valid');
  await guide.getByRole('button', { name: 'Continue', exact: true }).click();
  await expect(page.locator('[data-onboarding-step="4"]')).toBeVisible();
  expect(state.profiles[0].repository).toBe('/repo/valid');
});

test('scheduler setup shows the actual config and local listener without activating scheduling', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.scheduler = { enabled: false };
  dashboard.config_path = "/Users/tester/My Projects/redline's config.yaml";
  dashboard.listen_address = '127.0.0.1:17436';
  dashboard.host_os = 'darwin';
  const state = await loadDashboard(page, { dashboard });
  await page.getByRole('button', { name: 'Enable scheduling…' }).click();
  const dialog = page.getByRole('dialog', { name: 'Enable automatic scheduling' });
  await expect(dialog).toBeVisible();
  await expect(page.locator('#scheduler-config-path')).toHaveText(dashboard.config_path);
  await expect(page.locator('#scheduler-restart-command')).toContainText('--listen \'127.0.0.1:17436\'');
  await expect(dialog).toContainText('subscription allowance');
  await expect(dialog).toContainText('Ctrl+C');
  await expect(dialog.getByRole('link', { name: 'Read the scheduling setup guide' })).toHaveAttribute('href', /docs\/getting-started/);
  expect(state.requests.filter(item => item.method !== 'GET')).toHaveLength(0);
  await dialog.getByRole('button', { name: 'Close', exact: true }).click();
  await expect(dialog).toBeHidden();
});

test('scheduler instructions safely render unknown paths and support Windows hosts', async ({ page }) => {
  const dashboard = dashboardFixture(); dashboard.scheduler = { enabled: false };
  await loadDashboard(page, { dashboard });
  await page.getByRole('button', { name: 'Enable scheduling…' }).click();
  await expect(page.locator('#scheduler-config-fallback')).toBeVisible();
  await page.getByRole('dialog', { name: 'Enable automatic scheduling' }).getByRole('button', { name: 'Close', exact: true }).click();
  dashboard.config_path = "C:\\Users\\tester's <img src=x onerror=alert(1)>\\redline.yaml";
  dashboard.host_os = 'windows'; dashboard.listen_address = '127.0.0.1:18436';
  await page.evaluate(next => window.__redlineEventSources[0].emit('dashboard', next), dashboard);
  await page.getByRole('button', { name: 'Enable scheduling…' }).click();
  await expect(page.locator('#scheduler-config-path')).toHaveText(dashboard.config_path);
  await expect(page.locator('#scheduler-config-path img')).toHaveCount(0);
  await expect(page.locator('#scheduler-restart-command')).toContainText("tester's".replace("'", "''"));
  await expect(page.locator('#scheduler-config-fallback')).toBeHidden();
});

// A meter shows how much allowance is left: green while healthy, amber below
// 35% and red below 15%. Red is for trouble, so a healthy bar is never red.
test('allowance bars are green when healthy, amber when low and red when nearly gone', async ({ page }) => {
  await loadDashboard(page);
  const fill = await page.evaluate(() => Object.fromEntries([...document.styleSheets].flatMap(sheet => [...sheet.cssRules])
    .filter(rule => rule.selectorText && /progress-value/.test(rule.selectorText))
    .flatMap(rule => rule.selectorText.split(',').map(selector => [selector.trim(), rule.style.background || rule.style.backgroundColor]))));
  for (const bar of ['.compact-progress', '.meter-progress']) {
    expect(fill[`${bar}::-webkit-progress-value`]).toBe('var(--green)');
    expect(fill[`${bar}.warn::-webkit-progress-value`]).toBe('var(--amber)');
  }
  expect(fill['.meter-progress.danger::-webkit-progress-value']).toBe('rgb(255, 123, 114)');
});

function briefingFixture() {
  const run = dashboardFixture().runs.find(run => run.state === 'completed');
  const job = {task_id:run.task_id, task_name:'Document retry behavior', run_id:run.id, status:'completed', attempts:3, summary:'Verified retry examples.', artifacts:[{label:'Review PR',url:'https://example.com/pull/42'}, {label:'Unsafe',url:'javascript:alert(1)'}]};
  return {cache_scope:'test-server', generated_at:'2026-07-20T19:00:00Z', checked_through:0, through_sequence:20, total:3, runs:[{...run,summary:job.summary}], briefing:{headline:'One job completed',summary:['Job reports: verified retry examples.'],summary_sources:[{run_id:run.id,task_id:run.task_id}],total_jobs:1,counts:{completed:1,needs_you:0,waiting:1},needs_you:[],outcomes:[job],background:{in_progress:2,open_followups:2},omitted_counts:{}}};
}

test('briefing groups job evidence and acknowledges only the visible snapshot', async ({ page }) => {
  const state = await loadDashboard(page, {digest:briefingFixture()});
  await page.locator('#digest-panel').scrollIntoViewIfNeeded();
  await expect(page.locator('#digest-runs')).toContainText('One job completed');
  await expect(page.locator('#digest-runs')).toContainText('Nothing needs your attention');
  await expect(page.locator('.briefing-evidence')).not.toHaveAttribute('open', '');
  await page.locator('.briefing-evidence > summary').click();
  await page.locator('.briefing-job > summary').click();
  await expect(page.getByRole('link', {name:'Review PR'})).toHaveAttribute('href','https://example.com/pull/42');
  await expect(page.getByRole('link', {name:'Unsafe'})).toHaveCount(0);
  await expect(page.locator('.briefing-job')).toContainText('3 attempts');
  await expect(page.locator('.briefing-attention')).not.toContainText('capacity');
  // The newer completion arrives before acknowledgement, but must not be swallowed.
  state.digest = {...briefingFixture(), through_sequence:21, briefing:{...briefingFixture().briefing, headline:'A newer result'}};
  state.onDigestCheck = () => {};
  await page.evaluate(next => window.__redlineEventSources[0].emit('dashboard',next),state.dashboard);
  await expect.poll(() => state.checkedDigestSequences).toEqual([20]);
  expect(state.requests.find(r => r.path === '/v1/digest/check').body.cache_scope).toBe('test-server');
  await expect(page.locator('#digest-runs')).toContainText('One job completed');
  await page.locator('#digest-refresh').click();
  await expect(page.locator('#digest-runs')).toContainText('A newer result');
  await expect.poll(() => state.checkedDigestSequences).toEqual([20,21]);
});

test('briefing remains stable on reload and refresh with no newer results updates attention', async ({ page }) => {
  const digest = briefingFixture();
  digest.briefing.needs_you = [{task_id:'failed',task_name:'Fix this',run_id:'failed-run',status:'needs_you',attempts:0,reason:'Tests failed'}];
  digest.briefing.counts.needs_you = 1;
  digest.briefing.headline = '1 job result ready. 1 job needs your attention.';
  const state = await loadDashboard(page, {digest});
  await page.locator('#digest-panel').scrollIntoViewIfNeeded();
  await expect.poll(() => state.checkedDigestSequences).toEqual([20]);
  state.digest = {...briefingFixture(), checked_through:20, through_sequence:21, briefing:{...briefingFixture().briefing,headline:'Newer work'}};
  await page.reload();
  await expect(page.locator('#digest-runs')).toContainText('1 job result ready.');
  await expect(page.locator('.briefing-overview h3')).not.toContainText('needs your attention');
  await expect(page.locator('#digest-runs')).not.toContainText('Fix this');
  await expect(page.locator('#digest-meta')).toContainText('New results available');
  expect(state.checkedDigestSequences).toEqual([20]);
  state.digest = {...state.digest,through_sequence:20,briefing:{...state.digest.briefing,total_jobs:0,headline:'No new outcomes',outcomes:[],summary:[],counts:{needs_you:0,waiting:0,running:0},background:{in_progress:0}}};
  await page.locator('#digest-refresh').click();
  await expect(page.locator('#digest-meta')).toContainText('No newer results');
  await expect(page.locator('#digest-runs')).toContainText('1 job result ready.');
  await expect(page.locator('#digest-runs')).toContainText('Job reports: verified retry examples.');
  await expect(page.locator('.briefing-attention')).toContainText('Nothing needs your attention');
  await expect(page.locator('.briefing-background')).not.toContainText('waiting for capacity');
  await expect(page.locator('.briefing-background')).not.toContainText('in progress');
});

test('briefing saves only while visible and retries failed acknowledgements explicitly', async ({ page }) => {
  await page.addInitScript(() => { window.briefingHidden=true; Object.defineProperty(document,'visibilityState',{get:() => window.briefingHidden ? 'hidden' : 'visible'}); });
  const state = await loadDashboard(page,{digest:briefingFixture(),digestCheckError:true});
  await page.locator('#digest-panel').scrollIntoViewIfNeeded();
  await page.clock.runFor(1200);
  expect(state.checkedDigestSequences).toBeUndefined();
  await page.evaluate(() => { window.briefingHidden=false; document.dispatchEvent(new Event('visibilitychange')); });
  await expect.poll(() => state.checkedDigestSequences).toEqual([20]);
  await expect(page.locator('#digest-error')).toContainText('Refresh briefing to retry');
  await page.clock.runFor(4000);
  expect(state.checkedDigestSequences).toEqual([20]);
  expect(await page.evaluate(() => Object.keys(sessionStorage).filter(key => key.startsWith('redline.briefing.')))).toEqual([]);
  state.digestCheckError=false;
  await page.locator('#digest-refresh').click();
  await expect.poll(() => state.checkedDigestSequences).toEqual([20,20]);
  await expect(page.locator('#digest-runs')).toContainText('One job completed');
  state.digestError=true;
  await page.locator('#digest-refresh').click();
  await expect(page.locator('#digest-error')).toContainText('Try Refresh briefing');
  state.digestError=false;
  await page.locator('#digest-refresh').click();
  await expect(page.locator('#digest-error')).toBeHidden();
});

test('briefing waits until an obscuring dialog closes before acknowledging', async ({ page }) => {
  const state = await loadDashboard(page,{digest:briefingFixture()});
  await page.locator('#digest-panel').scrollIntoViewIfNeeded();
  await page.evaluate(() => document.querySelector('#logs-dialog').showModal());
  await page.clock.runFor(1300);
  expect(state.checkedDigestSequences).toBeUndefined();
  await page.evaluate(() => document.querySelector('#logs-dialog').close());
  await expect.poll(() => state.checkedDigestSequences).toEqual([20]);
});

test('briefing requires the overview to be visible and disables refresh during acknowledgement', async ({ page }) => {
  // Keep the initial load from acknowledging before this test positions the panel.
  await page.addInitScript(() => { window.briefingHidden=true; Object.defineProperty(document,'visibilityState',{get:() => window.briefingHidden ? 'hidden' : 'visible'}); });
  let releaseAck, ackStarted = false;
  const heldAck = new Promise(resolve => { releaseAck=resolve; });
  const state = await loadDashboard(page,{digest:briefingFixture(),extraRoutes:[async ({url,method,json}) => {
    if (url.pathname !== '/v1/digest/check' || method !== 'POST') return false;
    ackStarted=true;
    await heldAck;
    await json(200,{checked:true});
    return true;
  }]});
  await expect(page.locator('.briefing-overview')).toBeVisible();
  await page.evaluate(() => {
    const panel=document.querySelector('#digest-panel');
    panel.style.marginTop='1200px';
    const overview=panel.querySelector('.briefing-overview');
    scrollTo(0, scrollY + overview.getBoundingClientRect().top - innerHeight + 3);
    window.briefingHidden=false;
    document.dispatchEvent(new Event('visibilitychange'));
  });
  await page.clock.runFor(1500);
  expect(ackStarted).toBe(false);
  await page.locator('.briefing-overview').scrollIntoViewIfNeeded();
  await expect.poll(() => ackStarted).toBe(true);
  await expect(page.locator('#digest-refresh')).toBeDisabled();
  releaseAck();
  await expect(page.locator('#digest-refresh')).toBeEnabled();
  await expect(page.locator('#digest-runs')).toContainText('One job completed');
});

test('briefing renders empty state and safely escapes attention and overflow', async ({ page }) => {
  const digest = briefingFixture();
  digest.briefing.needs_you = [{task_id:'bad',task_name:'<img src=x onerror=alert(1)>',run_id:'failed-run',status:'needs_you',attempts:0,reason:'<script>unsafe</script>',warnings:['<b>Warning</b>']}];
  digest.briefing.counts.needs_you=2;
  digest.briefing.omitted_counts={needs_you:1,completed:3};
  const state = await loadDashboard(page,{digest});
  await expect(page.locator('.briefing-attention')).toContainText('<script>unsafe</script>');
  await expect(page.locator('.briefing-attention script, .briefing-attention img')).toHaveCount(0);
  await expect(page.locator('.briefing-attention')).not.toContainText('0 attempts');
  await expect(page.locator('#digest-runs')).toContainText('1 needs you, 3 completed');
  state.digest = {cache_scope:'different-server',through_sequence:0,checked_through:0,briefing:{total_jobs:0,counts:{},background:{},needs_you:[],outcomes:[]}};
  await page.locator('#digest-refresh').click();
  await expect(page.locator('#digest-runs')).toContainText('No new outcomes yet');
  await expect(page.locator('#digest-runs')).not.toContainText('verified retry examples');
});

test('quota-paused attempts stay neutral in activity and run details', async ({ page }) => {
  const dashboard=dashboardFixture();
  const run=dashboard.runs[0];
  Object.assign(run,{state:'failed',outcome:'waiting_for_capacity',summary:'Progress saved; waiting for spare quota.'});
  dashboard.runs=[run];
  await loadDashboard(page,{dashboard});
  await expect(page.locator('#runs-list .activity-dot')).toHaveClass(/wait/);
  await expect(page.locator('#runs-list')).toContainText('Paused for quota');
  await expect(page.locator('#failure-alert')).toBeHidden();
  await page.locator(`#runs-list [data-run="${run.id}"]`).click();
  await expect(page.locator('#log-context')).toContainText('Paused for quota');
});


test('usage-limit commands are excluded from automatic profile routing even when identical', async ({ page }) => {
  const profiles = profileFixture();
  profiles[0].on_usage_limit_command = 'finish-elsewhere';
  profiles[1].on_usage_limit_command = 'finish-elsewhere';
  await loadDashboard(page, { profiles });
  await page.getByRole('button', { name: '+ New job' }).click();
  const routing = page.locator('#task-fallback-field');
  await expect(routing.locator('input[value="pi-custom"]')).toBeDisabled();
  await expect(routing).toContainText('Usage-limit commands cannot be combined with automatic routing');
  await expect(routing.getByRole('button', { name: 'Select all compatible' })).toBeDisabled();
});

test('changing the primary profile flags incompatible saved choices and blocks submission until removed', async ({ page }) => {
  const profiles = profileFixture();
  profiles.push({ ...profiles[0], id: 'other-repo', repository: '/repo/another-project' });
  const state = await loadDashboard(page, { profiles });
  await page.getByRole('button', { name: '+ New job' }).click();
  await page.locator('#task-name').fill('Switch repository');
  await page.locator('#task-fallback-profiles input[value="pi-custom"]').check();
  await page.locator('#task-profile').selectOption('other-repo');
  await expect(page.locator('#task-fallback-profiles')).toContainText('Incompatible — remove before saving');
  await page.getByRole('button', { name: 'Create enabled job' }).click();
  await expect(page.locator('#task-form-error')).toContainText('Remove incompatible additional profiles');
  expect(state.requests.some(item => item.method === 'POST' && item.path === '/v1/tasks')).toBe(false);
  await page.locator('#task-fallback-clear-all').click();
  await page.getByRole('button', { name: 'Create enabled job' }).click();
  await expect(page.locator('#task-dialog')).not.toBeVisible();
});


test('briefing rechecks current geometry when its visibility observer is delayed', async ({ page }) => {
  await page.addInitScript(() => {
    window.briefingHidden = true;
    Object.defineProperty(document, 'visibilityState', { get: () => window.briefingHidden ? 'hidden' : 'visible' });
    const nativeFetch = window.fetch;
    window.fetch = (...args) => {
      if (String(args[0]).endsWith('/v1/digest/check')) window.briefingAckRequested = true;
      return nativeFetch(...args);
    };
    const NativeObserver = window.IntersectionObserver;
    window.IntersectionObserver = class extends NativeObserver {
      constructor(callback, options) {
        super((entries, observer) => {
          const overview = entries.find(entry => entry.target.matches('.briefing-overview'));
          if (overview) window.briefingIntersection = overview.intersectionRatio;
          if (!window.holdBriefingObserver) callback(entries, observer);
        }, options);
      }
    };
  });
  const state = await loadDashboard(page, { digest: briefingFixture() });
  await page.locator('.briefing-overview').scrollIntoViewIfNeeded();
  await expect.poll(() => page.evaluate(() => window.briefingIntersection >= .5)).toBe(true);
  await page.evaluate(() => {
    window.holdBriefingObserver = true;
    window.briefingHidden = false;
    document.dispatchEvent(new Event('visibilitychange'));
  });
  await page.clock.runFor(500);
  await page.evaluate(() => {
    const panel = document.querySelector('#digest-panel');
    panel.style.marginTop = '1200px';
    const overview = panel.querySelector('.briefing-overview');
    scrollTo(0, scrollY + overview.getBoundingClientRect().top - innerHeight + 3);
  });
  await page.clock.runFor(600);
  expect(await page.evaluate(() => Boolean(window.briefingAckRequested))).toBe(false);
  expect(state.checkedDigestSequences).toBeUndefined();
  await page.evaluate(() => { window.holdBriefingObserver = false; });
  await page.locator('.briefing-overview').scrollIntoViewIfNeeded();
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await expect.poll(() => state.checkedDigestSequences).toEqual([20]);
});
