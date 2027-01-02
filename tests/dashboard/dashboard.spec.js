const { test, expect } = require('@playwright/test');
const fs = require('node:fs');
const path = require('node:path');
const { loadDashboard, dashboardFixture, profileFixture, profileOptionsFixture } = require('./harness');

for (const newLayout of [true, false]) {
  test(`a job permalink opens its exact management dialog without changing it (new layout: ${newLayout})`, async ({ page }) => {
    const state = await loadDashboard(page, { newLayout, hash: '#/jobs/audit-auth' });
    await expect(page.locator('#task-dialog')).toBeVisible();
    await expect(page.locator('#task-id')).toHaveValue('audit-auth');
    await expect(page.locator('#task-name')).toHaveValue('Audit authentication');
    await expect(page.locator('#task-prompt')).toHaveValue('Inspect one bounded area.');
    expect(state.requests).toEqual([]);
    await page.locator('#close-task').click();
    await page.evaluate(next => window.__redlineEventSources[0].emit('dashboard', next), state.dashboard);
    await expect(page.locator('#task-dialog')).not.toBeVisible();
    await page.reload();
    await expect(page.locator('#task-dialog')).toBeVisible();
  });

  test(`a run permalink fetches results outside recent history and shows its logs (new layout: ${newLayout})`, async ({ page }) => {
    const dashboard = dashboardFixture();
    const run = { ...dashboard.runs[0], id: 'older/run café?#%', summary: 'Archived run result with its delivery link.' };
    dashboard.runs = [];
    const state = await loadDashboard(page, {
      dashboard, newLayout,
      hash: '#/runs/' + encodeURIComponent(run.id),
      runDetails: { [run.id]: run },
    });
    await expect(page.locator('#logs-dialog')).toBeVisible();
    await expect(page.locator('#log-context')).toContainText(run.id);
    await expect(page.locator('#run-result')).toContainText(run.summary);
    await expect(page.locator('#run-result a')).toHaveAttribute('href', run.artifacts[0].url);
    await expect(page.locator('#log-content')).toContainText('ok');
    expect(state.requests).toEqual([]);
    await page.reload();
    await expect(page.locator('#log-content')).toContainText('ok');
    expect(state.requests).toEqual([]);
    const mark = page.getByRole('button', { name: 'Mark as Read', exact: true });
    await mark.click();
    await expect(mark).toBeHidden();
    expect(state.requests.map(item => [item.method, item.path])).toEqual([['POST', '/v1/runs/' + encodeURIComponent(run.id) + '/read']]);
  });
}

test('linked runs only offer acknowledgement for unread, finished activity', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.runs[0].activity_read_at = new Date().toISOString();
  dashboard.runs.push({ ...dashboard.runs[0], id: 'running', state: 'running', activity_read_at: null });
  const state = await loadDashboard(page, { dashboard, hash: '#/runs/run-1' });
  await expect(page.locator('#log-context')).toContainText('run-1');
  await expect(page.locator('#mark-run-read')).toBeHidden();
  await page.evaluate(() => { location.hash = '/runs/running'; });
  await expect(page.locator('#log-context')).toContainText('running');
  await expect(page.locator('#mark-run-read')).toBeHidden();
  expect(state.requests).toEqual([]);
});

test('dashboard tabs and record links can share the hash without showing route errors', async ({ page }) => {
  await loadDashboard(page, { newLayout: true, hash: '#Usage' });
  await expect(page.locator('#pageTitle')).toHaveText('Usage');
  await expect(page.locator('#error-banner')).toBeHidden();
  await page.evaluate(() => { location.hash = '/runs/run-1'; });
  await expect(page.locator('#logs-dialog')).toBeVisible();
  await page.evaluate(() => { location.hash = 'Activity'; });
  await expect(page.locator('#pageTitle')).toHaveText('Activity');
  await expect(page.locator('#logs-dialog')).toBeHidden();
  await expect(page.locator('#error-banner')).toBeHidden();
});

test('permalink hash navigation switches dialogs, supports Back, and closes on the dashboard URL', async ({ page }) => {
  await loadDashboard(page, { hash: '#/jobs/audit-auth' });
  await expect(page.locator('#task-dialog')).toBeVisible();
  await page.evaluate(() => { location.hash = '/runs/run-1'; });
  await expect(page.locator('#logs-dialog')).toBeVisible();
  await expect(page.locator('#task-dialog')).not.toBeVisible();
  await page.goBack();
  await expect(page.locator('#task-dialog')).toBeVisible();
  await expect(page.locator('#logs-dialog')).not.toBeVisible();
  await page.evaluate(() => { location.hash = ''; });
  await expect(page.locator('#task-dialog')).not.toBeVisible();
});

for (const [hash, error] of [
  ['#/jobs/deleted-job', 'Could not open job: task not found'],
  ['#/runs/missing-run', 'Could not open run: run not found'],
  ['#/jobs/%E0%A4%A', 'Could not open Redline link:'],
  ['#/jobs/', 'Invalid link'],
]) {
  test(`an unavailable or malformed permalink fails visibly: ${hash}`, async ({ page }) => {
    const state = await loadDashboard(page, { hash });
    await expect(page.locator('#error-banner')).toContainText(error);
    await expect(page.locator('#task-dialog')).not.toBeVisible();
    await expect(page.locator('#logs-dialog')).not.toBeVisible();
    expect(state.requests).toEqual([]);
    await page.evaluate(next => window.__redlineEventSources[0].emit('dashboard', next), state.dashboard);
    await expect(page.locator('#error-banner')).toContainText(error);
  });
}

test('a slow job link cannot reopen its dialog after navigating to another run', async ({ page }) => {
  const state = await loadDashboard(page, { pauseDashboard: true, waitForReady: false, hash: '#/jobs/audit-auth' });
  let releaseJob;
  const gate = new Promise(resolve => { releaseJob = resolve; });
  let requested = false;
  await page.route('**/v1/tasks/audit-auth', async route => {
    requested = true;
    await gate;
    await route.fulfill({ json: state.tasks['audit-auth'] });
  });
  state.releaseDashboard();
  await expect.poll(() => requested).toBe(true);
  await page.evaluate(() => { location.hash = '/runs/run-1'; });
  await expect(page.locator('#logs-dialog')).toBeVisible();
  releaseJob();
  await page.waitForResponse('**/v1/tasks/audit-auth');
  await expect(page.locator('#task-dialog')).not.toBeVisible();
  await expect(page.locator('#log-context')).toContainText('run-1');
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

test('an override naming a removed policy stays selected so Default can replace it', async ({ page }) => {
  const dashboard = dashboardFixture();
  const [claude] = dashboard.providers;
  claude.policy = 'removed';
  claude.policy_source = 'override';
  claude.error = 'Dispatch held: policy "removed" is not configured. Choose another dispatch policy.';
  await loadDashboard(page, { dashboard });
  await page.getByRole('button', { name: 'Show Claude usage details' }).click();
  const card = page.locator('[data-provider-id="claude-main"]');
  await expect(card.locator('.source-error').first()).toContainText('not configured');
  const select = card.locator('[data-provider-policy]');
  await expect(select).toHaveValue('removed');
  const patched = page.waitForRequest(request => request.method() === 'PATCH' && request.url().endsWith('/claude-main/policy'));
  await select.selectOption('');
  expect((await patched).postDataJSON()).toEqual({ policy: '' });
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
  await expect(detail.getByRole('link', { name: /^View the announcement/ })).toHaveAttribute('href', 'https://x.com/thsottiaux/status/1');
  await expect(detail.getByRole('link', { name: 'details' })).toHaveAttribute('href', '/#Resets/announcement%3A1');

  // Feed data is untrusted: a non-https link is never made clickable.
  codex.pending_reset.url = 'javascript:alert(1)';
  await loadDashboard(page, { dashboard });
  await page.getByRole('button', { name: /Show Codex usage details/ }).click();
  await expect(page.locator('[data-provider-id="codex-main"] [data-testid="pending-reset-detail"]')).toContainText('Announced by @thsottiaux');
  await expect(page.locator('[data-provider-id="codex-main"] [data-testid="pending-reset-detail"] a:not([href^="/#Resets/"])')).toHaveCount(0);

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

test('switching a new profile away from Muse restores the isolated workspace', async ({ page }) => {
  const dashboard = dashboardFixture(), profileOptions = profileOptionsFixture();
  // Sorted first, as an account named "assistant" would be, so the editor opens on it.
  dashboard.providers.unshift({ ...dashboard.providers[1], id: 'assistant', provider: 'muse' });
  profileOptions.harnesses.push({ id: 'muse', label: 'Muse personal assistant (beta)', installed: true });
  const state = await loadDashboard(page, { dashboard, profileOptions });
  await page.getByRole('button', { name: 'Profiles' }).click();
  const provider = page.locator('#profile-provider'), workspace = page.locator('#profile-workspace');
  await expect(provider).toHaveValue('assistant');
  await expect(workspace).toHaveValue('existing-directory');

  await provider.selectOption('codex-main');
  await expect(page.locator('#profile-harness')).toHaveValue('codex-cli');
  await expect(workspace).toHaveValue('git-worktree');

  // A workspace the user picked is theirs to keep, in either direction.
  await workspace.selectOption('devx');
  await provider.selectOption('assistant');
  await expect(workspace).toHaveValue('existing-directory');
  await provider.selectOption('claude-main');
  await expect(workspace).toHaveValue('devx');

  // A saved Muse profile's workspace must not leak into the next new profile.
  await provider.selectOption('assistant');
  await page.locator('[data-profile="codex-devx"]').click();
  await expect(workspace).toHaveValue('devx');
  await provider.selectOption('claude-main');
  await expect(workspace).toHaveValue('devx');
  expect(state.requests).toEqual([]);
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
  const patch = page.waitForRequest(request => request.method() === 'PATCH' && request.url().endsWith('/v1/tasks/audit-auth'));
  await page.getByRole('button', { name: 'Save changes' }).click();
  expect((await patch).postDataJSON()).toMatchObject({ dispatch_tier: 'firesale', firesale_min_interval: '' });
});

test('saving an ordinary job omits the firesale interval for older daemons', async ({ page }) => {
  await loadDashboard(page);
  await page.locator('[data-task="audit-auth"]').click();
  const patch = page.waitForRequest(request => request.method() === 'PATCH' && request.url().endsWith('/v1/tasks/audit-auth'));
  await page.getByRole('button', { name: 'Save changes' }).click();
  const body = (await patch).postDataJSON();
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
  await page.getByRole('button', { name: 'Queue job & review scheduling' }).click();

  await expect.poll(() => state.requests.some(item => item.method === 'POST' && item.path === '/v1/tasks')).toBe(true);
  expect(state.requests.find(item => item.path === '/v1/tasks').body).toMatchObject({
    name: 'Review one flaky test', execution_profile_id: 'claude-worktree', type: 'one_off', dispatch_tier: 'behind',
    enabled: true,
  });
  await expect(guide).toBeHidden();
  await expect(page.locator('#scheduler-job-queued')).toBeVisible();
  await expect(page.locator('#scheduler-setup-dialog')).toContainText('scheduler.enabled');
  await page.locator('#close-scheduler-setup').click();
  await page.locator('#scheduler-setup').click();
  await expect(page.locator('#scheduler-job-queued')).toBeHidden();
  expect(state.requests.some(item => item.method === 'POST' && item.path.includes('scheduler'))).toBe(false);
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
  await expect(page.locator('#scheduler-banner-primer')).toBeHidden();
  await expect(page.locator('#tasks-body')).toContainText('Ready · scheduler off');
  await expect(page.locator('#tasks-body')).not.toContainText('Always eligible');
});

test('says the window primer still runs when it is on and the scheduler is off', async ({ page }) => {
  const dashboard = withPrimer(dashboardFixture());
  dashboard.providers[0].primer.settings.enabled = true;
  dashboard.scheduler = { enabled: false };
  await loadDashboard(page, { dashboard });
  await expect(page.locator('#scheduler-banner')).toContainText('Automatic dispatch is off');
  await expect(page.locator('#scheduler-banner-primer')).toBeVisible();
  await expect(page.locator('#scheduler-banner')).toContainText('window primer is on and runs independently');
});

test('shows a usage-limited job as waiting to resume instead of needing attention', async ({ page }) => {
  const dashboard = dashboardFixture();
  // The harness clock is 2026-07-20T19:00:00Z.
  dashboard.tasks = [{ ...dashboard.tasks[0], retry_not_before: '2026-07-20T22:00:00Z', resume_run_id: 'run-limited', usage_limit_retries: 1 }];
  dashboard.runs = [{ id: 'run-limited', task_id: 'audit-auth', provider_account_id: 'codex-main', state: 'failed',
    started_at: '2026-07-20T18:00:00Z', completed_at: '2026-07-20T18:55:00Z',
    error: "Claude Code reached the account's usage limit (five hour).", outcome: 'usage_limit_waiting',
    summary: 'Stopped at the account\'s usage limit. Redline will continue this session in the same workspace.' }];
  await loadDashboard(page, { dashboard });

  await expect(page.locator('#tasks-body')).toContainText('Resumes in 3 hrs');
  await expect(page.locator('#tasks-body')).toContainText('Usage limit reached · continues after reset');
  await expect(page.locator('#failure-alert')).toBeHidden();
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
  await expect(page.locator('#onboarding-next')).toBeDisabled();
  await expect(page.locator('#onboarding-next')).toHaveCSS('cursor', 'not-allowed');
  await expect(page.locator('[data-onboarding-step="2"]')).toBeVisible();
  await expect(page.locator('#onboarding-install-hint')).toContainText('Refresh detection');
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

test('an unavailable account does not block a verified provider or carry errors into workspace setup', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [];
  dashboard.providers.find(item => item.id === 'claude-main').snapshot = null;
  await loadDashboard(page, { dashboard, profiles: [], waitForReady: false });
  await page.route('**/v1/providers/claude-main/refresh', route => route.fulfill({ status: 503, json: { error: 'signed out' } }));
  await page.locator('#onboarding-next').click();
  await page.locator('#onboarding-refresh-detection').click();
  await expect(page.locator('#onboarding-refresh-detection')).toBeEnabled();
  await expect(page.locator('#onboarding-error')).toBeHidden();
  await expect(page.locator('#onboarding-accounts')).toContainText('Usage check needed');
  await page.locator('#onboarding-next').click();
  await expect(page.locator('#onboarding-provider')).toHaveValue('codex-main');
  await expect(page.locator('#onboarding-error')).toBeHidden();
});

test('refresh detection reports a dashboard reload failure inside the setup dialog', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks = [];
  const state = await loadDashboard(page, { dashboard, profiles: [], waitForReady: false });
  await page.getByRole('button', { name: 'Continue' }).click();
  state.dashboardError = true;

  await page.getByRole('button', { name: 'Refresh detection' }).click();

  await expect(page.getByRole('dialog', { name: 'Set up Redline' }).getByRole('alert')).toHaveText('Detection refresh failed: dashboard unavailable');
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
  await expect(page.locator('#onboarding-install-hint')).toBeHidden();
  await page.locator('#onboarding-next').click();
  await expect(page.locator('[data-onboarding-step="3"]')).toBeVisible();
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

test('creates and edits a Grok Bot profile from its runtime connection', async ({ page }) => {
  const profileOptions = profileOptionsFixture();
  profileOptions.harnesses.push({ id: 'grok-bot', label: 'Grok Bot', installed: true, models: {} });
  const state = await loadDashboard(page, {
    profileOptions,
    runtimeConnections: [{ id: 'grok-main', runtime: 'grok-bot', transport: 'webhook', url: 'https://grok.example/webhook' }],
  });
  await page.getByRole('button', { name: 'Profiles' }).click();
  await page.locator('#profile-id').fill('grok-worktree');
  await page.locator('#profile-provider').selectOption('codex-main');
  await page.locator('#profile-harness').selectOption('grok-bot');
  await expect(page.locator('#profile-grok-fields')).toBeVisible();
  await expect(page.locator('#profile-hermes-fields')).toBeHidden();
  await expect(page.locator('#profile-workspace')).toBeDisabled();
  await expect(page.locator('#profile-workspace')).toHaveValue('runtime-owned');
  await expect(page.locator('#profile-grok-connection')).toHaveValue('grok-main');
  await expect(page.locator('#profile-on-usage-limit')).toBeDisabled();
  await page.locator('#profile-repository').fill('/home/tester/projects/sample-app');
  await page.getByRole('button', { name: 'Save profile' }).click();

  await expect.poll(() => state.requests.some(item => item.path === '/v1/agent-contexts')).toBe(true);
  await expect.poll(() => state.requests.some(item => item.path === '/v1/profiles')).toBe(true);
  expect(state.requests.find(item => item.path === '/v1/agent-contexts').body).toMatchObject({
    id: 'grok-worktree-context', runtime_connection_id: 'grok-main',
    working_directory: '/home/tester/projects/sample-app', session_mode: 'isolated',
  });
  expect(state.requests.find(item => item.path === '/v1/profiles').body).toMatchObject({
    id: 'grok-worktree', provider_account_id: 'codex-main',
    agent_context_id: 'grok-worktree-context', harness_type: 'grok-bot',
    workspace_provider: 'runtime-owned', repository: '/home/tester/projects/sample-app',
  });

  await expect(page.locator('#profile-id')).toHaveValue('grok-worktree');
  await expect(page.locator('#profile-grok-connection')).toHaveValue('grok-main');
  await page.locator('#profile-repository').fill('/home/tester/projects/other-app');
  await page.getByRole('button', { name: 'Save profile' }).click();
  await expect.poll(() => state.requests.some(item => item.path === '/v1/agent-contexts/grok-worktree-context')).toBe(true);
  const contextUpdate = state.requests.find(item => item.path === '/v1/agent-contexts/grok-worktree-context').body;
  expect(contextUpdate).toMatchObject({
    runtime_connection_id: 'grok-main', working_directory: '/home/tester/projects/other-app',
  });
  expect(contextUpdate).not.toHaveProperty('id');
  await expect(page.locator('#profile-workspace')).toHaveValue('runtime-owned');
});

for (const late of ['success', 'failure']) {
  test(`Hermes ignores a late connection discovery ${late} on the same form`, async ({page}) => {
    const runtimeConnections = ['slow','fast'].map(id => ({id, runtime:'hermes', transport:'gateway', url:`http://${id}.test`}));
    await loadDashboard(page, {runtimeConnections});
    let release;
    const gate = new Promise(resolve => { release = resolve; });
    await page.route('**/v1/runtime-connections/slow/discover', async route => {
      await gate;
      if (late === 'failure') return route.fulfill({status:502,json:{error:'slow host failed'}});
      await route.fulfill({json:{profiles:[{name:'wrong-host'}],profile_options:[{profile:{name:'wrong-host',path:'/wrong'}}]}});
    });
    await page.getByRole('button',{name:'Profiles'}).click();
    await page.locator('#profile-harness').selectOption('hermes');
    const requested = page.waitForRequest('**/slow/discover');
    await page.getByRole('button',{name:'Refresh Hermes'}).click();
    await requested;
    await page.locator('#profile-runtime-connection').selectOption('fast');
    await expect(page.locator('#profile-runtime-profile')).toHaveValue('default');
    await page.locator('#profile-runtime-project').selectOption('sample-app');
    const answered = page.waitForResponse('**/slow/discover');
    release();
    await (await answered).finished();
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    await expect(page.locator('#profile-form-error')).toBeHidden();
    await expect(page.locator('#profile-runtime-profile')).toHaveValue('default');
    await expect(page.locator('#profile-runtime-project')).toHaveValue('sample-app');
  });
}

test('Hermes completes the displayed profile when a later profile switch fails', async ({page}) => {
  const profiles = [
    {id:'local',provider_account_id:'codex-main',harness_type:'codex-cli',workspace_provider:'git-worktree',base_branch:'local-branch'},
    {id:'remote',provider_account_id:'codex-main',harness_type:'hermes',agent_context_id:'remote-context',workspace_provider:'runtime-owned',base_branch:'remote-branch',repository:'/home/tester/.hermes'},
    {id:'broken',provider_account_id:'codex-main',harness_type:'codex-cli',workspace_provider:'git-worktree'},
  ];
  const state = await loadDashboard(page, {profiles,
    runtimeConnections:[{id:'host',runtime:'hermes',transport:'gateway',url:'http://host.test'}],
    agentContexts:[{id:'remote-context',runtime_connection_id:'host',profile:'default',session_mode:'isolated'}],
  });
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  await page.route('**/host/discover',async route => { await gate; await route.fallback(); });
  await page.route('**/v1/profiles/broken',route => route.fulfill({status:500,json:{error:'profile unavailable'}}));
  await page.getByRole('button',{name:'Profiles'}).click();
  await page.locator('[data-profile="local"]').click();
  await expect(page.locator('#profile-base-branch')).toHaveValue('local-branch');
  const requested = page.waitForRequest('**/host/discover');
  await page.locator('[data-profile="remote"]').click();
  await requested;
  await page.locator('[data-profile="broken"]').click();
  await expect(page.locator('#profile-form-error')).toContainText('profile unavailable');
  release();
  await expect(page.locator('#profile-id')).toHaveValue('remote');
  await expect(page.locator('#profile-base-branch')).toHaveValue('remote-branch');
  await expect(page.locator('#profile-workspace')).toHaveValue('runtime-owned');
  await expect(page.locator('#profile-workspace')).toBeDisabled();
  await expect(page.locator('#profile-runtime-profile')).toHaveValue('default');
  await page.locator('#save-profile').click();
  await expect.poll(() => state.requests.find(r => r.method === 'PATCH' && r.path === '/v1/profiles/remote')?.body)
    .toMatchObject({base_branch:'remote-branch',repository:'/home/tester/.hermes'});
});

function testBothLayouts(name, run) {
  for (const newLayout of [false, true]) {
    test(`${name} (${newLayout ? 'Queue' : 'Classic'})`, async ({ page }) => run(page, newLayout));
  }
}

testBothLayouts('saving a Hermes profile keeps its context session mode', async (page, newLayout) => {
  const profiles = ['persistent', 'isolated'].map(mode => ({
    id: `hermes-${mode}`, provider_account_id: 'codex-main', agent_context_id: `${mode}-context`,
    harness_type: 'hermes', workspace_provider: 'runtime-owned', repository: '/home/tester/.hermes',
  }));
  const state = await loadDashboard(page, {
    newLayout, profiles,
    runtimeConnections: [{ id: 'hermes-desktop', runtime: 'hermes', transport: 'gateway', url: 'http://hermes.test:9119' }],
    agentContexts: ['persistent', 'isolated'].map(mode => (
      { id: `${mode}-context`, runtime_connection_id: 'hermes-desktop', profile: 'default', session_mode: mode })),
  });

  await page.locator(newLayout ? '#profilesLink' : '#manage-profiles').click();
  for (const mode of ['persistent', 'isolated']) {
    await page.locator(`[data-profile="hermes-${mode}"]`).click();
    await expect(page.locator('#profile-id')).toHaveValue(`hermes-${mode}`);
    await expect(page.locator('#profile-session-mode')).toHaveValue(mode);
    await page.getByRole('button', { name: 'Save profile' }).click();
    await expect.poll(() => state.requests.find(item => item.method === 'PATCH' && item.path === `/v1/agent-contexts/${mode}-context`)?.body)
      .toMatchObject({ session_mode: mode });
  }
  // A mode this form cannot set up is shown only on the context that already has it.
  await expect(page.locator('#profile-session-mode option')).toHaveCount(1);
});

testBothLayouts('a slow Hermes discovery does not overwrite a profile opened after it', async (page, newLayout) => {
  const profiles = [
    { id: 'hermes-remote', provider_account_id: 'codex-main', agent_context_id: 'hermes-remote-context', harness_type: 'hermes', model: 'openai-codex/gpt-5.6-sol', workspace_provider: 'runtime-owned', repository: '/srv/hermes-repo', base_branch: 'hermes-branch' },
    { id: 'codex-local', provider_account_id: 'codex-main', harness_type: 'codex-cli', model: 'gpt-5.5', workspace_provider: 'git-worktree', repository: '/home/tester/local-repo', base_branch: 'main' },
  ];
  const state = await loadDashboard(page, {
    newLayout, profiles,
    runtimeConnections: [{ id: 'hermes-desktop', runtime: 'hermes', transport: 'gateway', url: 'http://hermes.test:9119' }],
    agentContexts: [{ id: 'hermes-remote-context', runtime_connection_id: 'hermes-desktop', profile: 'default', session_mode: 'isolated' }],
  });
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  await page.route('**/v1/runtime-connections/*/discover', async route => { await gate; await route.fallback(); });

  await page.locator(newLayout ? '#profilesLink' : '#manage-profiles').click();
  const discovery = page.waitForRequest('**/discover');
  await page.locator('[data-profile="hermes-remote"]').click();
  await discovery;
  await page.locator('[data-profile="codex-local"]').click();
  await expect(page.locator('#profile-repository')).toHaveValue('/home/tester/local-repo');

  const answered = page.waitForResponse('**/discover');
  release();
  await (await answered).finished();
  await page.evaluate(() => new Promise(resolve => setTimeout(resolve, 0)));

  await expect(page.locator('#profile-id')).toHaveValue('codex-local');
  await expect(page.locator('#profile-repository')).toHaveValue('/home/tester/local-repo');
  await expect(page.locator('#profile-base-branch')).toHaveValue('main');
  await expect(page.locator('#profile-workspace')).toHaveValue('git-worktree');
  await expect(page.locator('#profile-model-choice')).toHaveValue('gpt-5.5');
  await page.getByRole('button', { name: 'Save profile' }).click();
  await expect.poll(() => state.requests.find(item => item.method === 'PATCH' && item.path === '/v1/profiles/codex-local')?.body)
    .toMatchObject({ repository: '/home/tester/local-repo', base_branch: 'main', workspace_provider: 'git-worktree', model: 'gpt-5.5' });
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

test('reports a Hermes discovery failure after saving a connection in the profile form', async ({ page }) => {
  await loadDashboard(page);
  await page.route('http://redline.test/v1/runtime-connections/*/discover', route => route.fulfill({
    status: 502, contentType: 'application/json', body: JSON.stringify({ error: 'gateway unreachable' }),
  }));
  await page.getByRole('button', { name: 'Profiles' }).click();
  await page.locator('#profile-harness').selectOption('hermes');
  await page.getByRole('button', { name: '+ Connection' }).click();
  await page.locator('#runtime-id').fill('hermes-remote');
  await page.locator('#runtime-url').fill('https://hermes.example');
  await page.getByRole('button', { name: 'Save connection' }).click();

  await expect(page.getByRole('dialog', { name: 'New Hermes connection' })).toBeHidden();
  await expect(page.getByRole('dialog', { name: 'Harness & workspace setup' }).getByRole('alert')).toHaveText('gateway unreachable');
});

test('clears a Hermes discovery failure once Refresh Hermes succeeds', async ({ page }) => {
  await loadDashboard(page);
  let failDiscovery = true;
  await page.route('http://redline.test/v1/runtime-connections/*/discover', route => failDiscovery ? route.fulfill({
    status: 502, contentType: 'application/json', body: JSON.stringify({ error: 'gateway unreachable' }),
  }) : route.fallback());
  await page.getByRole('button', { name: 'Profiles' }).click();
  await page.locator('#profile-harness').selectOption('hermes');
  await page.getByRole('button', { name: '+ Connection' }).click();
  await page.locator('#runtime-id').fill('hermes-remote');
  await page.locator('#runtime-url').fill('https://hermes.example');
  await page.getByRole('button', { name: 'Save connection' }).click();
  const profileDialog = page.getByRole('dialog', { name: 'Harness & workspace setup' });
  await expect(profileDialog.getByRole('alert')).toHaveText('gateway unreachable');

  failDiscovery = false;
  await page.getByRole('button', { name: 'Refresh Hermes' }).click();

  await expect(page.locator('#profile-hermes-status')).toContainText('discovered');
  await expect(page.locator('#profile-form-error')).toBeHidden();
});

test('keeps an unrelated profile error when a Hermes import discovery failure is cleared', async ({ page }) => {
  await loadDashboard(page);
  await page.route(url => url.pathname === '/v1/profile-options' && url.searchParams.has('refresh'), route => route.fulfill({
    status: 500, contentType: 'application/json', body: JSON.stringify({ error: 'scan failed' }),
  }));
  let failDiscovery = true;
  await page.route('http://redline.test/v1/runtime-connections/*/discover', route => failDiscovery ? route.fulfill({
    status: 502, contentType: 'application/json', body: JSON.stringify({ error: 'gateway unreachable' }),
  }) : route.fallback());
  await page.getByRole('button', { name: 'Profiles' }).click();
  await page.locator('#profile-harness').selectOption('hermes');
  await page.getByRole('button', { name: 'Refresh discovery' }).click();
  const alert = page.locator('#profile-form-error');
  await expect(alert).toHaveText('Discovery failed: scan failed');
  await page.getByRole('button', { name: 'Import Desktop' }).click();
  await expect(alert).toHaveText('Discovery failed: scan failed Hermes import failed: gateway unreachable');

  failDiscovery = false;
  await page.getByRole('button', { name: 'Refresh Hermes' }).click();

  await expect(page.locator('#profile-hermes-status')).toContainText('discovered');
  await expect(alert).toHaveText('Discovery failed: scan failed');
});

test('loads both run log streams and controls an existing task', async ({ page }) => {
  const state = await loadDashboard(page);
  await page.getByRole('button', { name: 'View details →' }).click();
  await expect(page.locator('#log-content')).toContainText('RESULT');
  await expect(page.locator('#log-content')).toContainText('ok');
  await expect(page.locator('#log-content')).toContainText('9,346 input · 7,040 cached · 28 output');
  await expect(page.getByRole('button', { name: 'stdout' })).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByRole('button', { name: 'Formatted' })).toHaveAttribute('aria-pressed', 'true');
  await page.getByRole('button', { name: 'Raw' }).click();
  await expect(page.getByRole('button', { name: 'Raw' })).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByRole('button', { name: 'Formatted' })).toHaveAttribute('aria-pressed', 'false');
  await expect(page.locator('#log-content')).toContainText('"result":"ok"');
  await page.getByRole('button', { name: 'Formatted' }).click();
  await page.getByRole('button', { name: 'stderr' }).click();
  await expect(page.getByRole('button', { name: 'stderr' })).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByRole('button', { name: 'stdout' })).toHaveAttribute('aria-pressed', 'false');
  await expect(page.locator('#log-content')).toContainText('warning from stderr');
  await page.getByRole('button', { name: 'Close' }).click();

  await expect(page.getByRole('button', { name: 'Manage Audit authentication' })).toBeVisible();
  await page.getByRole('row').filter({ hasText: 'Audit authentication' }).click();
  await expect(page.getByRole('dialog', { name: 'Manage scheduled job' })).toBeVisible();
	await page.locator('#task-priority').fill('75');
	await page.getByRole('button', { name: 'Save changes' }).click();
	await expect.poll(() => state.requests.some(item => item.method === 'PATCH' && item.path === '/v1/tasks/audit-auth')).toBe(true);
	await page.getByRole('button', { name: 'Manage' }).click();
	page.once('dialog', confirmation => confirmation.accept());
	await page.getByRole('button', { name: 'Delete' }).click();
	await expect(page.locator('#task-form-error')).toContainText('task has run history');
  await page.getByRole('button', { name: 'Disable', exact: true }).click();
  await expect.poll(() => state.requests.some(item => item.path === '/v1/tasks/audit-auth/disable')).toBe(true);
});

test('keeps the selected log stream when an older stream request resolves later', async ({ page }) => {
  await loadDashboard(page);
  let releaseStdout;
  const stdoutHeld = new Promise(resolve => { releaseStdout = resolve; });
  let stdoutStarted = false;
  await page.route(/\/v1\/runs\/[^/]+\/logs\?/, async route => {
    const stream = new URL(route.request().url()).searchParams.get('stream');
    if (stream !== 'stdout') return route.fallback();
    stdoutStarted = true;
    await stdoutHeld;
    await route.fulfill({ status: 500, contentType: 'application/json', body: JSON.stringify({ error: 'stale stdout failure' }) });
  });
  await page.getByRole('button', { name: 'View details →' }).click();
  await expect.poll(() => stdoutStarted).toBe(true);
  await page.getByRole('button', { name: 'stderr' }).click();
  await expect(page.locator('#log-content')).toContainText('warning from stderr');
  releaseStdout();
  await page.waitForResponse(response => response.url().includes('stream=stdout'));
  await page.evaluate(() => new Promise(resolve => setTimeout(resolve, 50)));
  await expect(page.getByRole('button', { name: 'stderr' })).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('#log-content')).toContainText('warning from stderr');
  await expect(page.locator('#log-content')).not.toContainText('stale stdout failure');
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

function withPrimer(dashboard, overrides = {}) {
  dashboard.providers[0].primer = {
    settings: { provider_account_id: 'claude-main', enabled: false, mode: 'schedule', times: ['06:00'], days: [],
      timezone: 'UTC', prompt: 'Reply with only: ok', model: 'haiku', catch_up_seconds: 2700 },
    configured: false, supported: true, timezone: 'UTC', forecast: [], recent: [], ...overrides,
  };
  return dashboard;
}

test('summarizes the window primer on the Claude card only', async ({ page }) => {
  const dashboard = withPrimer(dashboardFixture(), {
    configured: true, next_ping_at: '2026-07-21T06:01:00Z',
    forecast: [{ start: '2026-07-21T06:00:00Z', end: '2026-07-21T11:00:00Z' }, { start: '2026-07-21T11:00:00Z', end: '2026-07-21T16:00:00Z' }],
    last_attempt: { outcome: 'fired', verification: 'verified', trigger: 'schedule', reason: 'Window opened; it resets at 2026-07-20T11:00:00Z.', started_at: '2026-07-20T06:01:00Z' },
  });
  dashboard.providers[0].primer.settings = { ...dashboard.providers[0].primer.settings, enabled: true, times: ['06:00', '11:00'], days: ['mon', 'tue', 'wed', 'thu', 'fri'] };
  await loadDashboard(page, { dashboard });
  await page.getByRole('button', { name: 'Show Claude usage details' }).click();
  const summary = page.locator('[data-provider-id="claude-main"] .primer-summary');
  await expect(summary).toHaveClass(/on/);
  await expect(summary).toContainText('At 06:00, 11:00 · Mon Tue Wed Thu Fri');
  await expect(summary).toContainText('Next ping');
  await expect(summary).toContainText('✓ opened a window');
  await page.getByRole('button', { name: 'Show Codex usage details' }).click();
  await expect(page.locator('[data-provider-id="codex-main"] .primer-summary')).toHaveCount(0);
});

test('does not let a primer dialog save until its settings have loaded', async ({ page }) => {
  const state = await loadDashboard(page, { dashboard: withPrimer(dashboardFixture()) });
  let release;
  state.primerGate = new Promise(resolve => { release = resolve; });
  await page.getByRole('button', { name: 'Show Claude usage details' }).click();
  await page.locator('[data-primer-configure="claude-main"]').click();
  const dialog = page.locator('#primer-dialog');
  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole('button', { name: 'Save' })).toBeDisabled();
  await expect(dialog.getByRole('button', { name: 'Ping now' })).toBeDisabled();
  release();
  await expect(dialog.getByRole('button', { name: 'Save' })).toBeEnabled();
  await expect(dialog.locator('[data-primer-time]')).toHaveValue('06:00');

  // A ping still running when the dialog is closed and reopened must not
  // unlock or redraw the reopened dialog before its own load finishes.
  let releaseRun;
  state.primerRunGate = new Promise(resolve => { releaseRun = resolve; });
  await dialog.getByRole('button', { name: 'Ping now' }).click();
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  state.primerGate = new Promise(resolve => { release = resolve; });
  // Cancel's click reaches the document handler that closes the usage card,
  // which then fades out and still counts as visible for a moment. Always
  // reopen it; checking isVisible() first can skip the click and hang.
  const configure = page.locator('[data-primer-configure="claude-main"]');
  const reopen = async () => {
    await page.getByRole('button', { name: 'Show Claude usage details' }).click();
    await configure.click();
  };
  await reopen();
  releaseRun();
  await page.waitForTimeout(50);
  await expect(dialog.getByRole('button', { name: 'Ping now' })).toBeDisabled();
  await expect(dialog.locator('#primer-history')).not.toContainText('confirming');
  release();
  await expect(dialog.getByRole('button', { name: 'Ping now' })).toBeEnabled();

  // A failed load keeps the form locked rather than offering stale fields.
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  state.primerError = true;
  await reopen();
  await expect(dialog.locator('#primer-form-error')).toContainText('Could not load primer settings');
  await expect(dialog.getByRole('button', { name: 'Save' })).toBeDisabled();
});

test('announces window primer errors from a keyboard save and ping', async ({ page }) => {
  await loadDashboard(page, { dashboard: withPrimer(dashboardFixture()) });
  await page.getByRole('button', { name: 'Show Claude usage details' }).click();
  await page.locator('[data-primer-configure="claude-main"]').click();
  const dialog = page.locator('#primer-dialog');
  const save = dialog.getByRole('button', { name: 'Save' });
  await expect(save).toBeEnabled();
  await expect(dialog.getByRole('alert')).toHaveCount(0);

  for (const day of ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun']) {
    await dialog.getByRole('checkbox', { name: day }).press('Space');
  }
  await save.press('Enter');
  await expect(dialog.getByRole('alert')).toHaveText('Choose at least one day.');
  await expect(save).toBeFocused();

  await page.route('**/v1/providers/claude-main/primer/run', route => route.fulfill({
    status: 500, contentType: 'application/json', body: JSON.stringify({ error: 'ping unavailable' }),
  }));
  await dialog.getByRole('button', { name: 'Ping now' }).press('Enter');
  await expect(dialog.getByRole('alert')).toContainText('ping unavailable');
});

test('explains when the window primer is unsupported or unavailable', async ({ page }) => {
  const dashboard = withPrimer(dashboardFixture(), {
    supported: false, unsupported_reason: 'several Claude accounts share this machine\'s one Claude Code login',
  });
  await loadDashboard(page, { dashboard });
  await page.getByRole('button', { name: 'Show Claude usage details' }).click();
  await expect(page.locator('[data-provider-id="claude-main"] .primer-summary')).toContainText('share this machine');
  await page.locator('[data-primer-configure="claude-main"]').click();
  const dialog = page.locator('#primer-dialog');
  await expect(dialog.locator('#primer-form-error')).toContainText('share this machine');
  await expect(dialog.getByRole('button', { name: 'Ping now' })).toBeDisabled();
  await dialog.getByRole('button', { name: 'Cancel' }).click();

  const broken = dashboardFixture();
  broken.providers[0].primer_error = 'primer status: database is locked';
  await loadDashboard(page, { dashboard: broken });
  await page.getByRole('button', { name: 'Show Claude usage details' }).click();
  await expect(page.locator('[data-provider-id="claude-main"] .primer-summary')).toContainText('Unavailable');
  await expect(page.locator('[data-provider-id="claude-main"] .primer-summary')).toContainText('database is locked');
});

test('configures the window primer through its dialog', async ({ page }) => {
  const state = await loadDashboard(page, { dashboard: withPrimer(dashboardFixture()) });
  await page.getByRole('button', { name: 'Show Claude usage details' }).click();
  await page.locator('[data-primer-configure="claude-main"]').click();
  const dialog = page.locator('#primer-dialog');
  await expect(dialog).toBeVisible();
  await expect(dialog.locator('[data-primer-time]')).toHaveCount(1);
  await expect(dialog.locator('[data-primer-time]')).toHaveValue('06:00');

  await dialog.getByLabel('Enable the window primer').check();
  await dialog.getByRole('button', { name: '+ Add time' }).click();
  await dialog.locator('[data-primer-time]').nth(1).fill('11:00');
  await dialog.locator('[data-primer-day][value="sat"]').uncheck();
  await dialog.locator('[data-primer-day][value="sun"]').uncheck();
  await dialog.getByRole('button', { name: 'Save' }).click();
  await expect(dialog).toBeHidden();
  const saved = state.requests.find(request => request.method === 'PATCH' && request.path.endsWith('/primer'));
  expect(saved.body).toMatchObject({ enabled: true, mode: 'schedule', times: ['06:00', '11:00'], days: ['mon', 'tue', 'wed', 'thu', 'fri'], model: 'haiku' });

  await page.getByRole('button', { name: 'Show Claude usage details' }).click();
  await expect(page.locator('[data-provider-id="claude-main"] .primer-summary')).toContainText('At 06:00, 11:00');
  await page.locator('[data-primer-configure="claude-main"]').click();
  await dialog.getByLabel('After every reset (24/7)').check();
  await expect(dialog.locator('#primer-schedule-fields')).toBeHidden();
  await expect(dialog.locator('#primer-mode-note')).toContainText('one minute after each reset, including overnight');
  await dialog.getByRole('button', { name: 'Ping now' }).click();
  await expect(dialog.locator('#primer-history')).toContainText('sent, confirming…');
  expect(state.requests.some(request => request.method === 'POST' && request.path.endsWith('/primer/run'))).toBe(true);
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

test('profile repository controls have accessible names', async ({ page }) => {
  await loadDashboard(page);
  await page.getByRole('button', { name: 'Profiles' }).click();
  await expect(page.getByRole('dialog', { name: 'Harness & workspace setup' })).toBeVisible();
  await expect(page.locator('#profile-repository-recent')).toHaveAccessibleName('Recently used repositories');
  await expect(page.locator('#profile-repository')).toHaveAccessibleName('Repository path');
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
  await dialog.getByText('Manual configuration', { exact: true }).click();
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
  await page.getByText('Manual configuration', { exact: true }).click();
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
test('focusable help icons expose their help text to assistive technology', async ({ page }) => {
  await loadDashboard(page);
  await page.getByRole('button', { name: '+ New job' }).click();
  const icons = page.locator('#task-dialog .help[data-help]');
  expect(await icons.count()).toBeGreaterThan(0);
  for (const icon of await icons.all()) {
    const help = await icon.getAttribute('data-help');
    await expect(icon).toHaveAttribute('role', 'note');
    expect(await icon.getAttribute('aria-label')).toContain(help);
  }
});

test('expanded usage meters name their window so screen readers can tell them apart', async ({ page }) => {
  await loadDashboard(page);
  await page.getByRole('button', { name: 'Show Claude usage details' }).click();
  const detail = page.locator('[data-provider-id="claude-main"] .provider-detail');
  await expect(detail.getByRole('progressbar', { name: /^5-hour window: \d+% remaining$/ })).toHaveCount(1);
  await expect(detail.getByRole('progressbar', { name: /^weekly allowance: \d+% remaining$/ })).toHaveCount(1);
  await expect(detail.locator('.meter-head span', { hasText: /^Fable · reset inferred$/ })).toHaveCount(1);
  await expect(detail.getByRole('progressbar', { name: /^Fable weekly allowance · reset inferred: \d+% remaining$/ })).toHaveCount(1);
  await expect(detail.getByRole('progressbar', { name: /^\d+% remaining$/ })).toHaveCount(0);
});

test('a Duet balance meter still names its weekly window for screen readers', async ({ page }) => {
  const dashboard = dashboardFixture();
  const claude = dashboard.providers.find(item => item.id === 'claude-main');
  claude.display_balance = '$5.00 left';
  await loadDashboard(page, { dashboard });
  await page.getByRole('button', { name: 'Show Claude usage details' }).click();
  const detail = page.locator('[data-provider-id="claude-main"] .provider-detail');
  await expect(detail.locator('.meter-head span', { hasText: '$5.00 left' })).toHaveCount(1);
  await expect(detail.getByRole('progressbar', { name: /^weekly allowance \(\$5\.00 left\): \d+% remaining$/ })).toHaveCount(1);
});

test('help icon text stays out of the names of the controls they label', async ({ page }) => {
  await loadDashboard(page);
  await page.getByRole('button', { name: 'Profiles' }).click();
  await expect(page.getByRole('dialog', { name: 'Harness & workspace setup' })).toBeVisible();
  await expect(page.locator('#profile-provider')).toHaveAccessibleName('Provider account');
  await expect(page.locator('#profile-harness')).toHaveAccessibleName('Harness');
  await expect(page.locator('#profile-model-choice')).toHaveAccessibleName('Model');
  await expect(page.getByRole('note', { name: /^Provider account help: The subscription allowance/ })).toHaveCount(1);
  await page.locator('#close-profiles').click();
  await page.getByRole('button', { name: '+ New job' }).click();
  await expect(page.locator('#task-firesale-interval')).toHaveAttribute('aria-label', 'Firesale interval');
  await expect(page.locator('#task-runtime-job')).toHaveAttribute('aria-label', 'Existing Hermes job');
  await expect(page.locator('#task-priority')).toHaveAccessibleName('Priority');
});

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

test('background tabs release live connections and ignore late events until resumed', async ({ page }) => {
  const state = await loadDashboard(page, { hash: '#/jobs/audit-auth' });
  await expect(page.locator('#task-dialog')).toBeVisible();
  const original = await page.locator('#active-runs').textContent();
  const next = { ...state.dashboard, health: { ...state.dashboard.health, active_runs: 987 } };
  const lifecycle = await page.evaluate(next => {
    const sources = window.__redlineEventSources;
    let hidden = true;
    Object.defineProperty(document, 'hidden', { get: () => hidden });
    document.dispatchEvent(new Event('visibilitychange'));
    hidden = false;
    document.dispatchEvent(new Event('visibilitychange'));
    window.dispatchEvent(new Event('pageshow'));
    sources[0].emit('dashboard', next);
    return [sources[0].closed, sources.length];
  }, next);
  expect(lifecycle).toEqual([true, 2]);
  await expect(page.locator('#active-runs')).toHaveText(original);
  await page.evaluate(next => window.__redlineEventSources[1].emit('dashboard', next), next);
  await expect(page.locator('#active-runs')).toHaveText('987');
  await expect(page.locator('#task-dialog')).toBeVisible();
});

test('concurrent windows poll while the live stream is occupied and take it over when free', async ({ page }) => {
  await page.addInitScript(() => {
    window.__lockAvailable = false;
    Object.defineProperty(navigator, 'locks', {value: {
      async request(name, options, run) {
        if (name !== 'redline-dashboard-live' || !options.ifAvailable) throw new Error('unexpected lock');
        await run(window.__lockAvailable ? {} : null);
        if (window.__lockAvailable) window.__released = true;
      },
    }});
  });
  const state = await loadDashboard(page);
  await expect(page.locator('#live-pill')).toHaveText('polling');
  expect(await page.evaluate(() => window.__redlineEventSources.length)).toBe(0);
  state.dashboard.health.active_runs = 123;
  await page.evaluate(() => { window.__lockAvailable = true; });
  await page.clock.fastForward(10001);
  await expect(page.locator('#active-runs')).toHaveText('123');
  await expect(page.locator('#live-pill')).toHaveText('live');
  await page.evaluate(() => window.dispatchEvent(new Event('pagehide')));
  expect(await page.evaluate(() => window.__released && window.__redlineEventSources[0].closed)).toBe(true);
});

for (const status of [200, 503]) {
  test(`a stale poll cannot replace the new stream or show an error (HTTP ${status})`, async ({ page }) => {
    await page.addInitScript(() => {
      Object.defineProperty(navigator, 'locks', {value: {
        async request(name, options, run) { await run(window.__lockAvailable ? {} : null); },
      }});
    });
    const state = await loadDashboard(page);
    await expect(page.locator('#live-pill')).toHaveText('polling');
    await page.evaluate(() => {
      const original = window.fetch;
      window.fetch = (url, options) => url !== '/v1/dashboard' ? original(url, options)
        : new Promise(resolve => { window.__finishPoll = resolve; });
    });
    await page.clock.fastForward(10001);
    await page.evaluate(async ({ dashboard, status }) => {
      window.dispatchEvent(new Event('pagehide'));
      window.__lockAvailable = true;
      window.dispatchEvent(new Event('pageshow'));
      window.__redlineEventSources[0].emit('dashboard', {
        ...dashboard, health: { ...dashboard.health, active_runs: 987 },
      });
      window.__finishPoll({ ok: status === 200, status, json: async () => dashboard });
      // Wait one task for the poll and reconnect callbacks to settle.
      await new Promise(resolve => {
        const channel = new MessageChannel();
        channel.port1.onmessage = resolve;
        channel.port2.postMessage(null);
      });
    }, {dashboard: state.dashboard, status});
    await expect(page.locator('#active-runs')).toHaveText('987');
    await expect(page.locator('#error-banner')).toBeHidden();
    await expect(page.locator('#live-pill')).toHaveText('live');
  });
}

test('launcher exchange strips the one-use code before redeeming and preserves the encoded target', async ({ page }) => {
  const code = 'a'.repeat(43);
  const target = '/runs/old%2Frun%20%23';
  const requests = [];
  await page.addInitScript(() => {
    const request = navigator.locks.request.bind(navigator.locks);
    window.__launchLocks = [];
    navigator.locks.request = (name, fn) => {
      window.__launchLocks.push(name);
      return request(name, fn);
    };
  });
  await page.route('http://127.0.0.1:7436/**', async route => {
    const req = route.request();
    const {pathname} = new URL(req.url());
    requests.push(req.url());
    if (pathname === '/launch' || pathname === '/launch.js') {
      const file = pathname === '/launch' ? 'launch.html' : 'launch.js';
      return route.fulfill({path:path.join(__dirname, '../../internal/api/dashboard', file)});
    }
    if (pathname === '/v1/dashboard/launch/redeem') {
      expect(page.url()).toBe('http://127.0.0.1:7436/launch');
      expect(req.method()).toBe('POST');
      expect(req.headers()['x-redline-launch']).toBe(code);
      expect(await page.evaluate(() => window.__launchLocks)).toEqual(['redline-dashboard-launch']);
      return route.fulfill({status:204});
    }
    return route.fulfill({body:'dashboard', contentType:'text/html'});
  });
  await page.goto('http://127.0.0.1:7436/launch#' + code + target);
  await expect(page).toHaveURL('http://127.0.0.1:7436/#' + target);
  expect(requests.every(url => !url.includes(code))).toBe(true);
});

test('a terminal SSE failure releases the stream lock and retries without a second stream', async ({ page }) => {
  await page.addInitScript(() => {
    window.__released = 0;
    Object.defineProperty(navigator, 'locks', {value: {
      async request(name, options, run) {
        await run({});
        window.__released++;
      },
    }});
  });
  await loadDashboard(page);
  await expect(page.locator('#live-pill')).toHaveText('live');
  await page.evaluate(() => {
    const stream = window.__redlineEventSources[0];
    stream.readyState = 2;
    stream.fail();
  });
  expect(await page.evaluate(() => window.__released)).toBe(1);
  await page.clock.fastForward(10001);
  await expect(page.locator('#live-pill')).toHaveText('live');
  expect(await page.evaluate(() => window.__redlineEventSources.length)).toBe(2);
});

test('provider usage tiles expose whether their details are expanded', async ({ page }) => {
  await loadDashboard(page);
  const claude = page.getByRole('button', { name: 'Show Claude usage details' });
  const codex = page.getByRole('button', { name: 'Show Codex usage details' });
  await expect(claude).toHaveAttribute('aria-expanded', 'false');
  await expect(codex).toHaveAttribute('aria-expanded', 'false');
  await claude.click();
  await expect(claude).toHaveAttribute('aria-expanded', 'true');
  await expect(codex).toHaveAttribute('aria-expanded', 'false');
  await page.keyboard.press('Escape');
  // The pointer is still over the tile, so hover keeps its details showing.
  await expect(claude.locator('xpath=..').locator('.provider-detail')).toBeVisible();
  await expect(claude).toHaveAttribute('aria-expanded', 'true');
  await page.mouse.move(5, 5);
  await expect(claude).toHaveAttribute('aria-expanded', 'false');
  await page.mouse.click(5, 5);
  await codex.focus();
  await expect(codex).toHaveAttribute('aria-expanded', 'true');
});

test('provider usage tiles report hover-revealed details as expanded', async ({ page }) => {
  await loadDashboard(page);
  const claude = page.getByRole('button', { name: 'Show Claude usage details' });
  await page.mouse.move(5, 5);
  await expect(claude).toHaveAttribute('aria-expanded', 'false');
  await claude.hover();
  await expect(claude.locator('xpath=..').locator('.provider-detail')).toBeVisible();
  await expect(claude).toHaveAttribute('aria-expanded', 'true');
  await page.mouse.move(5, 5);
  await expect(claude).toHaveAttribute('aria-expanded', 'false');
});

for (const choice of ['enable','queue','conflict','stale','lost','unknown']) {
  test('first job scheduling choice: ' + choice, async ({page}) => {
    const dashboard = dashboardFixture();
    dashboard.tasks = []; dashboard.runs = []; dashboard.scheduler.enabled = false;
    const state = await loadDashboard(page,{dashboard,waitForReady:false,schedulerError:choice === 'conflict' ? 'Queue changed' : ''});
    await page.locator('#resume-onboarding').click();
    await page.locator('#onboarding-job-name').fill('First job');
    await page.locator('#onboarding-job-prompt').fill('Review one test');
    await expect(page.locator('#onboarding-next')).toHaveText('Create job & enable scheduling');
    if (choice === 'stale') state.dashboard.scheduler.enabled = true;
    if (choice === 'lost' || choice === 'unknown') {
      await page.route('**/v1/scheduler/enable?*', route => {
        state.dashboard.scheduler.enabled = true;
        state.dashboardError = choice === 'unknown';
        return route.abort();
      });
    }
    await page.locator(['queue','stale'].includes(choice) ? '#queue-only' : '#onboarding-next').click();
    if (choice === 'stale') {
      await expect(page.locator('#onboarding-error')).toContainText('Scheduling was turned on');
      await expect(page.locator('#onboarding-job-prompt')).toHaveValue('Review one test');
      await expect(page.locator('#queue-only')).toBeHidden();
      expect(state.tasks['created-task']).toBeUndefined();
      return;
    }
    if (choice === 'lost' || choice === 'unknown') {
      if (choice === 'lost') await expect(page.locator('#scheduler-banner')).toBeHidden();
      else await expect(page.locator('#error-banner')).toContainText('Scheduling status is unknown');
      await expect(page.locator('#scheduler-setup-dialog')).toBeHidden();
      expect(state.tasks['created-task']).toBeTruthy();
      return;
    }
    await expect(page.locator('#onboarding-dialog')).toBeHidden();
    if (choice === 'enable') await expect(page.locator('#scheduler-banner')).toBeHidden();
    if (choice === 'conflict') await expect(page.locator('#scheduler-error')).toContainText('Queue changed');
    expect(state.requests.filter(r => r.path === '/v1/tasks' && r.method === 'POST')).toHaveLength(1);
    expect(state.requests.filter(r => r.path === '/v1/scheduler/enable').map(r => r.onlyTask)).toEqual(choice === 'queue' ? [] : ['created-task']);
  });
}

test('scheduler controls enable and disable only after confirmation', async ({page}) => {
  const dashboard = dashboardFixture(); dashboard.scheduler.enabled = false;
  await loadDashboard(page,{dashboard});
  await page.locator('#scheduler-setup').click();
  await page.locator('#scheduler-enable').click();
  await expect(page.locator('#scheduler-banner')).toBeHidden();
  await expect(page.locator('#scheduler-stop')).toBeHidden();
  await page.locator('#settings').click();
  await page.locator('#scheduler-stop').click();
  await page.locator('#scheduler-stop-dialog button[value="disable"]').click();
  await expect(page.locator('#scheduler-banner')).toBeVisible();
});

test('Settings offers a per-account primer for the Antigravity partner pool', async ({ page }) => {
  const dashboard = withPrimer(dashboardFixture(), { antigravity_partner: true });
  const account = dashboard.providers[0];
  account.provider = 'antigravity';
  account.id = account.primer.settings.provider_account_id = 'partner';
  account.antigravity_pool = 'partner';
  account.primer.settings.model = 'claude-sonnet-5-5-medium';
  await loadDashboard(page, { dashboard });
  await page.locator('#settings').click();
  await page.click('[aria-controls="primer-settings"]');
  await expect(page.locator('[data-primer-account]')).toHaveCount(1);
  await page.locator('[data-primer-account="partner"]').click();
  await expect(page.locator('#primer-intro')).toContainText('shared Claude and GPT');
  await expect(page.locator('#primer-enabled')).not.toBeChecked();
  await expect(page.locator('#primer-prompt')).toHaveJSProperty('readOnly', true);
  await page.locator('#primer-enabled').check();
  await page.locator('#primer-mode-reset').check();
  await expect(page.locator('#primer-schedule-fields')).toBeHidden();
  await page.locator('#save-primer').click();
  await expect(page.locator('[data-primer-account="partner"]')).toContainText('After every reset');
});

function withResetSettings(dashboard, overrides = {}) {
  dashboard.providers[0].banked_reset_settings = {
    provider_account_id: 'claude-main', on_expiry: 'notify', redeem_lead: '1h', remind_before: ['24h'], source: 'default',
    configured: { on_expiry: 'notify', redeem_lead: '1h', remind_before: ['24h'], source: 'default' },
    automatic_available: true, reminders_enabled: true, ...overrides,
  };
  return dashboard;
}

test('Settings changes and clears what happens to an expiring banked reset', async ({ page }) => {
  const state = await loadDashboard(page, { dashboard: withResetSettings(dashboardFixture()) });
  await page.locator('#settings').click();
  await page.click('[aria-controls="reset-settings"]');
  await expect(page.locator('[data-reset-account]')).toHaveCount(1);
  const account = page.locator('[data-reset-account="claude-main"]'), dialog = page.locator('#reset-dialog');
  await expect(account).toContainText('Remind me 1h before');
  await account.click();
  await expect(dialog.getByLabel('Remind me', { exact: true })).toBeChecked();
  await expect(dialog.locator('#reset-source')).toHaveText('Using the default.');
  await expect(dialog.locator('#clear-reset')).toBeHidden();
  await dialog.getByLabel('Use it automatically').check();
  await expect(dialog.locator('#reset-action-note')).toContainText('even if you have plenty of allowance left');
  await expect(dialog.locator('#reset-action-note')).toContainText('jobs may run sooner');

  await dialog.locator('#reset-lead').fill('soon');
  await dialog.getByRole('button', { name: 'Save' }).click();
  await expect(dialog.locator('#reset-form-error')).toContainText('not a valid duration');
  await dialog.locator('#reset-lead').fill('2h');
  await dialog.locator('#reset-remind').fill('3d, 24h,');
  await dialog.getByRole('button', { name: 'Save' }).click();
  await expect(dialog).toBeHidden();
  expect(state.requests.filter(request => request.method === 'PUT').at(-1).body)
    .toEqual({ on_expiry: 'redeem', redeem_lead: '2h', remind_before: ['3d', '24h'] });
  await expect(account).toContainText('Use automatically 2h before');

  await account.click();
  await expect(dialog.locator('#reset-source')).toContainText('Saved here');
  await dialog.getByRole('button', { name: 'Go back to default (Remind me 1h before)' }).click();
  await expect(dialog).toBeHidden();
  await expect(account).toContainText('Remind me 1h before');

  await account.click();
  await dialog.locator('#reset-lead').fill('');
  await dialog.getByLabel('Do nothing').check();
  await expect(dialog.locator('#reset-lead-field')).toBeHidden();
  await dialog.locator('#reset-remind').fill('');
  let release;
  state.resetSaveGate = new Promise(resolve => { release = resolve; });
  await dialog.getByRole('button', { name: 'Save' }).click();
  await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeDisabled();
  await page.keyboard.press('Escape');
  await expect(dialog).toBeVisible();
  release();
  await expect(dialog).toBeHidden();
  expect(state.requests.at(-1).body).toEqual({ on_expiry: 'off', redeem_lead: '1h', remind_before: [] });
});

test('explains why automatic use of a banked reset is unavailable', async ({ page }) => {
  await loadDashboard(page, { dashboard: withResetSettings(dashboardFixture(), {
    automatic_available: false, automatic_unavailable_reason: 'The usage monitor is off.', reminders_enabled: false,
  }) });
  await page.locator('#settings').click();
  await page.click('[aria-controls="reset-settings"]');
  await page.locator('[data-reset-account="claude-main"]').click();
  const dialog = page.locator('#reset-dialog');
  await expect(dialog.locator('#reset-unavailable')).toContainText('The usage monitor is off.');
  await expect(dialog.getByLabel('Use it automatically')).toBeDisabled();
  await expect(dialog.getByLabel('Do nothing')).toBeEnabled();
  await expect(dialog.locator('#reset-notifications-note')).toBeVisible();
});

test('locks banked reset settings while loading, after a failed load, and for a paired browser', async ({ page }) => {
  const state = await loadDashboard(page, { dashboard: withResetSettings(dashboardFixture()) });
  let release;
  state.resetSettingsGate = new Promise(resolve => { release = resolve; });
  await page.locator('#settings').click();
  await page.click('[aria-controls="reset-settings"]');
  const account = page.locator('[data-reset-account="claude-main"]'), dialog = page.locator('#reset-dialog');
  await account.click();
  await expect(dialog.getByRole('button', { name: 'Save' })).toBeDisabled();
  release();
  await expect(dialog.getByRole('button', { name: 'Save' })).toBeEnabled();
  await dialog.getByRole('button', { name: 'Cancel' }).click();

  state.resetSettingsError = true;
  await account.click();
  await expect(dialog.locator('#reset-form-error')).toContainText('Could not load banked reset settings');
  await expect(dialog.getByRole('button', { name: 'Save' })).toBeDisabled();
  await dialog.getByRole('button', { name: 'Cancel' }).click();

  state.resetSettingsError = false; state.resetSettingsEditable = false;
  await account.click();
  await expect(dialog.locator('#reset-form-error')).toContainText('View only');
  await expect(dialog.getByLabel('Use it automatically')).toBeDisabled();
  await expect(dialog.getByRole('button', { name: 'Save' })).toBeDisabled();
});

for (const [outcome, late] of [
  ['job list', { status: 200, body: JSON.stringify([{ id: 'job-slow', name: 'Slow host job', enabled: true }]) }],
  ['failure', { status: 502, body: JSON.stringify({ error: 'slow host unreachable' }) }],
]) {
  testBothLayouts(`a late Hermes ${outcome} from a previously selected profile leaves the current job list alone`, async (page, newLayout) => {
    const hermes = name => ({
      profile: { id: `hermes-${name}`, provider_account_id: 'claude-main', agent_context_id: `${name}-context`, harness_type: 'hermes', workspace_provider: 'runtime-owned', repository: '/home/tester/site' },
      context: { id: `${name}-context`, runtime_connection_id: `${name}-host`, session_mode: 'isolated' },
    });
    const slow = hermes('slow'), fast = hermes('fast');
    await loadDashboard(page, {
      newLayout, profiles: [...profileFixture(), slow.profile, fast.profile],
      agentContexts: [slow.context, fast.context],
      runtimeJobs: { 'fast-host': [{ id: 'job-fast', name: 'Fast host job', enabled: true }] },
    });
    let release;
    const released = new Promise(resolve => { release = resolve; });
    await page.route('**/v1/runtime-connections/slow-host/jobs', async route => {
      await released;
      await route.fulfill({ contentType: 'application/json', ...late });
    });
    await page.locator(newLayout ? '#composeLive .primary-button' : '#new-task').click();
    async function selectProfile(id) {
      if (!newLayout) return page.locator('#task-profile').selectOption(id);
      await page.fill('#task-profileSearch', id);
      await page.press('#task-profileSearch', 'Enter');
    }
    const requested = page.waitForRequest('**/v1/runtime-connections/slow-host/jobs');
    await selectProfile('hermes-slow');
    await requested;
    await selectProfile('hermes-fast');
    await expect(page.locator('#task-runtime-job')).toContainText('Fast host job');
    await page.locator('#task-runtime-job').selectOption('job-fast');

    const answered = page.waitForResponse('**/v1/runtime-connections/slow-host/jobs');
    release();
    await (await answered).finished();
    // Give the page's continuation of that response a turn before asserting.
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));

    await expect(page.locator('#task-runtime-job')).toHaveValue('job-fast');
    await expect(page.locator('#task-runtime-job-status')).toHaveText('1 existing job available from fast-host.');
  });
}

testBothLayouts('editing a job keeps its existing Hermes binding when discovery fails', async (page, newLayout) => {
  const state = await loadDashboard(page, {
    newLayout,
    profiles: [{ id: 'remote', harness_type: 'hermes', provider_account_id: 'codex-main', agent_context_id: 'context' }],
    agentContexts: [{ id: 'context', runtime_connection_id: 'remote-host' }],
  });
  Object.assign(state.tasks['audit-auth'], { execution_profile_id: 'remote', runtime_job_id: 'weekly' });
  await page.route('**/remote-host/jobs', route => route.fulfill({ status: 502, json: { error: 'Host offline' } }));
  await page.click(newLayout ? '[data-job="audit-auth"]' : '[data-task-row="audit-auth"]');
  await expect(page.locator('#task-runtime-job-status')).toContainText('Host offline');
  await expect(page.locator('#task-runtime-job')).toHaveValue('weekly');
  await page.fill('#task-priority', '81');
  await page.click('#save-task');
  await expect(page.locator('#task-dialog')).toBeHidden();
  expect(state.tasks['audit-auth']).toMatchObject({ priority: 81, runtime_job_id: 'weekly' });
});

// The live stream re-sends the dashboard every few seconds. Redrawing a list
// must not drop a keyboard user back to the top of the page.
for (const newLayout of [true, false]) {
  const emit = (page, data) => page.evaluate(next => window.__redlineEventSources[0].emit('dashboard', next), data);

  test(`live updates keep keyboard focus on the focused run (new layout: ${newLayout})`, async ({ page }) => {
    const state = await loadDashboard(page, { newLayout, hash: newLayout ? '#Activity' : '' });
    const run = page.locator('button[data-run="run-1"]');
    await run.focus();
    await emit(page, state.dashboard);
    await expect(run).toBeFocused();

    const changed = structuredClone(state.dashboard);
    changed.runs[0].summary = 'A newer summary.';
    await emit(page, changed);
    await expect(run).toContainText('A newer summary.');
    await expect(run).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(page.locator('#logs-dialog')).toBeVisible();
  });

  test(`closing a run returns focus to it after the list was redrawn (new layout: ${newLayout})`, async ({ page }) => {
    const state = await loadDashboard(page, { newLayout, hash: newLayout ? '#Activity' : '' });
    const run = page.locator('button[data-run="run-1"]');
    await run.focus();
    await page.keyboard.press('Enter');
    await expect(page.locator('#logs-dialog')).toBeVisible();
    const changed = structuredClone(state.dashboard);
    changed.runs[0].summary = 'A newer summary.';
    await emit(page, changed);
    await page.keyboard.press('Escape');
    await expect(page.locator('#logs-dialog')).toBeHidden();
    await expect(run).toBeFocused();
  });

  test(`live updates keep keyboard focus in the job list (new layout: ${newLayout})`, async ({ page }) => {
    const state = await loadDashboard(page, { newLayout });
    const job = page.locator(newLayout ? '[data-job="audit-auth"]' : 'button[data-task="audit-auth"]');
    await job.focus();
    const changed = structuredClone(state.dashboard);
    changed.tasks[0].name = 'Audit sign-in';
    await emit(page, changed);
    await expect(page.getByText('Audit sign-in').first()).toBeVisible();
    await expect(job).toBeFocused();
  });
}

test('redraws keep keyboard focus on failure actions, result links, usage tiles and Show all', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.tasks[0].state = 'failed';
  dashboard.runs[0].state = 'failed';
  for (let i = 2; i <= 12; i++) dashboard.runs.push({ ...dashboard.runs[0], id: `run-${i}`, state: 'completed', artifacts: [] });
  await loadDashboard(page, { dashboard });
  const redraw = () => page.evaluate(next => window.__redlineEventSources[0].emit('dashboard', next), dashboard);
  for (const control of [
    page.locator('[data-failure-logs="run-1"]'),
    page.locator('[data-failure-retry="audit-auth"]'),
    page.locator('#runs-list .activity-artifacts a'),
    page.getByRole('button', { name: 'Show Claude usage details' }),
  ]) {
    await control.focus();
    await redraw();
    await expect(control).toBeFocused();
  }
  const more = page.locator('[data-show-more="runs"]');
  await more.focus();
  await page.keyboard.press('Enter');
  await expect(more).toHaveText(/Show latest/);
  await expect(more).toBeFocused();
});

test('a result link keeps focus in its own run when another run links the same URL', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.runs.push({ ...dashboard.runs[0], id: 'run-2' });
  await loadDashboard(page, { dashboard });
  const link = page.locator('[data-artifacts-run="run-2"] a').first();
  await link.focus();
  await page.evaluate(next => window.__redlineEventSources[0].emit('dashboard', next), dashboard);
  await expect(link).toBeFocused();
});

test('the new layout keeps focus on Show all accounts after it redraws the account list', async ({ page }) => {
  const dashboard = dashboardFixture();
  for (const id of ['claude-b', 'claude-c', 'claude-d']) dashboard.providers.push({ ...dashboard.providers[0], id });
  await loadDashboard(page, { dashboard, newLayout: true });
  const more = page.locator('[data-more="claude"]');
  await more.focus();
  await page.keyboard.press('Enter');
  await expect(more).toHaveText(/Show fewer/);
  await expect(more).toBeFocused();
});
