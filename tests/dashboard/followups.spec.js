// Follow-ups on the web dashboard: topbar inbox, inbox panel, review dialog,
// activity chips, job markers and settings. The API is faked statefully here
// (shapes from internal/api/followups.go) and plugged into the harness.
const { test, expect } = require('@playwright/test');
const fs = require('node:fs');
const path = require('node:path');
const { loadDashboard, dashboardFixture } = require('./harness');

const NOW = new Date('2026-07-20T19:00:00Z').getTime();
const ago = (minutes) => new Date(NOW - minutes * 60000).toISOString();
const ahead = (days) => new Date(NOW + days * 86400000).toISOString();
const TONE_RUN = 'run_7c1e93ab0f20', LIBRARY_RUN = 'run_a9d4410be3c7';
const TONE_REPORT = 'https://agentlibrary.croutonhq.com/reports/toneclone-onboarding-2026-07-20';

const CONFIRMATION_PROMPT = [
  '## Goal',
  'Find out why signup confirmation emails take 2-4 minutes to arrive, and fix it if the cause is in our code or config.',
  '',
  '## Where to look',
  '- backend/auth/*: signup handler and any queue in front of the email',
  '- Supabase Auth SMTP settings and rate limits (read-only)',
  '',
  '## Done means',
  '- Root cause identified with evidence, and either a ready-for-review PR with a test, or a written finding.',
].join('\n');

function followup(overrides) {
  const base = {
    run_id: TONE_RUN, task_id: 'tone-audit', task_name: 'ToneClone onboarding audit', kind: 'fix', size: 'small',
    repository: '/Users/jfox/projects/toneclone', profile_id: 'toneclone-cc-katie', source_profile_id: 'toneclone-cc-katie',
    source_account_id: 'katie', report_url: TONE_REPORT, state: 'proposed', read: false, seen_count: 1, edited: false,
    created_at: ago(41), updated_at: ago(41), expires_at: ahead(29),
  };
  const item = { ...base, ...overrides };
  item.finding = { evidence: [], impact: '', ...overrides.finding };
  item.proposed_prompt ||= `Fix: ${item.title}.`;
  item.prompt ||= item.proposed_prompt;
  return item;
}

function followupsFixture() {
  return [
    followup({ id: 'fu_01confirm', key: 'confirmation-email', title: 'Confirmation email takes 3+ minutes to arrive', severity: 'high', kind: 'investigate', size: 'medium',
      finding: { summary: '4 of 5 attempts over 2 min; one at 3m41s. Signup feels broken without a "check your inbox" hint.',
        evidence: ['Arrival times: 2m12s, 2m48s, 3m41s, 1m05s, 2m30s (5 runs, 08:33-08:52 UTC)', 'Sender: auth provider (Supabase), not SES; no retries logged on our side', 'Screenshot 06: the waiting screen with no resend link', 'Last audit (Jul 13) measured 40s average: regressed'],
        impact: 'Signup completion. Likely costs first-run conversions; hits every new user.' },
      proposed_prompt: CONFIRMATION_PROMPT, prompt: CONFIRMATION_PROMPT }),
    followup({ id: 'fu_02button', key: 'create-account-disabled', title: '"Create account" stays disabled with no hint after an invalid email', severity: 'medium',
      finding: { summary: 'No inline error; the button just greys out (screenshot 04).', evidence: ['Seen on 3 of 3 attempts, Chrome 131 at 1440x900'], impact: 'First-run users can stall at signup.' } }),
    followup({ id: 'fu_03quickstart', key: 'cli-quickstart', title: 'CLI quickstart still says `toneclone login` (now `auth login`)', severity: 'low', kind: 'docs', read: true, seen_count: 3,
      created_at: ago(60 * 24 * 26), updated_at: ago(60 * 24 * 26), expires_at: ahead(4),
      finding: { summary: 'Docs drift; the old command prints an error with no suggestion.' } }),
    followup({ id: 'fu_04pricing', key: 'pricing-anchor', title: 'Pricing link on the welcome screen opens a 404 anchor', severity: 'low', read: true,
      finding: { summary: 'The "See plans" link points at /pricing#plans, which no longer exists.' } }),
    followup({ id: 'fu_05tour', key: 'tour-overlap', title: 'Product tour tooltip covers the "Next" button at 1280px', severity: 'medium', read: true,
      finding: { summary: 'Tooltip 3 of 5 overlaps its own Next button; users have to press Escape to continue.' } }),
    followup({ id: 'fu_06library', run_id: LIBRARY_RUN, task_id: 'library-audit', task_name: 'Agent Library audit', key: 'search-empty', title: 'Search returns nothing for multi-word queries',
      severity: 'medium', repository: '/Users/jfox/projects/agent-library', profile_id: 'library-cc-jon', source_profile_id: 'library-cc-jon', source_account_id: 'jon',
      report_url: '', created_at: ago(180), updated_at: ago(180), finding: { summary: '"onboarding audit" returns 0 results; each word alone returns 12.' } }),
    followup({ id: 'fu_07libci', run_id: LIBRARY_RUN, task_id: 'library-audit', task_name: 'Agent Library audit', key: 'add-ci', title: 'Add CI for the Agent Library site', severity: 'low', read: true,
      repository: '/Users/jfox/projects/agent-library', profile_id: 'library-cc-jon', source_profile_id: 'library-cc-jon', source_account_id: 'jon',
      report_url: '', created_at: ago(180), updated_at: ago(180), finding: { summary: 'No workflows yet; typecheck and build would run in under 2 min.' } }),
  ];
}

function targetsFixture(item) {
  const repo = item.repository.split('/').pop();
  return {
    default_profile_id: `${repo}-cc-steve`, default_target: 'any',
    targets: [
      { profile_id: `${repo}-cc-steve`, account_id: 'claude-steve', account_label: 'steve', harness_type: 'claude-code', weekly_remaining: .97, known: true, available: true, source: false },
      { profile_id: `${repo}-cc-jon`, account_id: 'claude-jon', account_label: 'jon', harness_type: 'claude-code', weekly_remaining: .96, known: true, available: true, source: false },
      { profile_id: `${repo}-cc-katie`, account_id: 'claude-katie', account_label: 'katie', harness_type: 'claude-code', weekly_remaining: .78, known: true, available: true, source: item.source_profile_id === `${repo}-cc-katie` },
      { profile_id: `${repo}-cc-frank`, account_id: 'claude-frank', account_label: 'frank', harness_type: 'claude-code', weekly_remaining: 0, known: false, available: false, reason: 'signed out', source: false },
    ],
  };
}

function dashboardWithRuns() {
  const dashboard = dashboardFixture();
  dashboard.tasks.push(
    { id: 'tone-audit', name: 'ToneClone onboarding audit', priority: 60, type: 'recurring', state: 'queued', enabled: true, execution_profile_id: 'toneclone-cc-katie', provider_account_id: 'claude-main', harness_type: 'claude-code', min_interval: 604800000000000, dispatch_tier: 'behind' },
    { id: 'library-audit', name: 'Agent Library audit', priority: 50, type: 'recurring', state: 'queued', enabled: true, execution_profile_id: 'library-cc-jon', provider_account_id: 'claude-main', harness_type: 'claude-code', min_interval: 604800000000000, dispatch_tier: 'behind' },
  );
  dashboard.runs.unshift(
    { id: TONE_RUN, task_id: 'tone-audit', provider_account_id: 'claude-main', state: 'completed', started_at: ago(47), completed_at: ago(41), summary: 'Signup reached in 6m; 5 friction points. Report published to Agent Library.', outcome: 'completed', artifacts: [{ type: 'report', label: 'Report', url: TONE_REPORT }] },
    { id: LIBRARY_RUN, task_id: 'library-audit', provider_account_id: 'claude-main', state: 'completed', started_at: ago(190), completed_at: ago(180), activity_read_at: ago(100), summary: 'Search and navigation checked; 2 findings.', outcome: 'completed' },
  );
  dashboard.unread_runs = 2;
  return dashboard;
}

// A stateful stand-in for the follow-ups API.
function followupsAPI(fu) {
  const open = (item) => item.state === 'proposed' || item.state === 'snoozed';
  const summary = () => {
    const live = fu.items.filter(item => item.state === 'proposed');
    const bySeverity = { critical: 0, high: 0, medium: 0, low: 0 };
    live.forEach(item => { bySeverity[item.severity] += 1; });
    const unread = live.filter(item => !item.read);
    return { open: live.length, unread: unread.length, unread_high: unread.filter(item => item.severity === 'high' || item.severity === 'critical').length, snoozed: fu.items.filter(item => item.state === 'snoozed').length, by_severity: bySeverity };
  };
  const rank = { critical: 0, high: 1, medium: 2, low: 3 };
  const queue = (item, body, dashboard) => {
    const profile = body.profile_id || targetsFixture(item).default_profile_id;
    if (body.prompt) { item.prompt = body.prompt; item.edited = body.prompt !== item.proposed_prompt; }
    Object.assign(item, { state: 'queued', read: true, queued_profile_id: profile, queued_task_id: `followup-${item.id.slice(3)}` });
    const task = { id: item.queued_task_id, name: `Follow-up: ${item.title}`, priority: 80, type: 'one_off', state: 'queued', enabled: true, execution_profile_id: profile, provider_account_id: 'claude-main', harness_type: 'claude-code', dispatch_tier: 'behind' };
    if (!body.profile_id && fu.fallbackProfiles) task.fallback_execution_profile_ids = fu.fallbackProfiles;
    dashboard.tasks.unshift(task);
    return task;
  };
  return async ({ url, method, request, json, state }) => {
    const p = url.pathname;
    if (!p.startsWith('/v1/followups') && !p.startsWith('/v1/settings/followups') && !/^\/v1\/runs\/[^/]+\/followups\//.test(p)) return false;
    const body = method === 'GET' ? null : (request.postDataJSON() || {});
    fu.requests.push({ method, path: p, query: url.search, body });
    if (fu.unavailable) { await json(404, { error: 'not found' }); return true; }
    const failure = (fu.failures || []).find(entry => entry.method === method && entry.path.test(p));
    if (failure) { if (failure.once) fu.failures.splice(fu.failures.indexOf(failure), 1); await json(failure.status || 500, { error: failure.error || 'boom' }); return true; }
    if (p === '/v1/followups' && method === 'GET') {
      const states = (url.searchParams.get('state') || 'open').split(',').flatMap(value => value === 'open' ? ['proposed', 'snoozed'] : [value]);
      const run = url.searchParams.get('run');
      const items = fu.items.filter(item => states.includes(item.state) && (!run || item.run_id === run))
        .sort((a, b) => rank[a.severity] - rank[b.severity] || new Date(b.created_at) - new Date(a.created_at));
      await json(200, { items, summary: summary() }); return true;
    }
    if (p === '/v1/followups/summary') { await json(200, summary()); return true; }
    if (p === '/v1/followups/read' && method === 'POST') {
      fu.items.filter(item => open(item) && (body.all || item.run_id === body.run || (body.ids || []).includes(item.id))).forEach(item => { item.read = true; });
      await json(200, summary()); return true;
    }
    if (p === '/v1/settings/followups') {
      if (method === 'PATCH') {
        const { task_ttl_days: perTask, ...rest } = body;
        Object.assign(fu.settings, rest);
        for (const [task, days] of Object.entries(perTask || {})) {
          if (days === null) delete fu.settings.task_ttl_days[task]; else fu.settings.task_ttl_days[task] = days;
        }
      }
      await json(200, fu.settings); return true;
    }
    const runMatch = p.match(/^\/v1\/runs\/([^/]+)\/followups\/(queue-all|dismiss-all)$/);
    if (runMatch) {
      const items = fu.items.filter(item => item.run_id === runMatch[1] && item.state === 'proposed' && (!body.ids || body.ids.includes(item.id)));
      if (runMatch[2] === 'queue-all' && fu.settings.require_review) { await json(409, { error: 'review required: queue follow-ups one at a time from their review' }); return true; }
      if (runMatch[2] === 'queue-all') { items.forEach(item => queue(item, {}, state.dashboard)); await json(200, { queued: items.map(item => item.id), failed: [] }); }
      else { items.forEach(item => { item.state = 'dismissed'; item.read = true; }); await json(200, { dismissed: items.length, dismissed_ids: items.map(item => item.id), failed: [] }); }
      return true;
    }
    const match = p.match(/^\/v1\/followups\/([^/]+)(?:\/([a-z-]+))?$/);
    const item = match && fu.items.find(entry => entry.id === match[1]);
    if (!item) { await json(404, { error: 'follow-up not found' }); return true; }
    const action = match[2];
    if (!action && method === 'GET') { await json(200, item); return true; }
    if (!action && method === 'PATCH') { item.prompt = body.prompt; item.edited = body.prompt !== item.proposed_prompt; await json(200, item); return true; }
    if (action === 'targets') { await json(200, { ...targetsFixture(item), fallback_profile_ids: fu.fallbackProfiles || [] }); return true; }
    if (action === 'reset-prompt') { item.prompt = item.proposed_prompt; item.edited = false; await json(200, item); return true; }
    if (action === 'queue') {
      if (!open(item)) { await json(409, { error: 'follow-up is no longer open' }); return true; }
      if ((fu.serverRequireReview || fu.settings.require_review) && !body.reviewed) { await json(409, { error: 'review required: open the follow-up and queue it from its review' }); return true; }
      const task = queue(item, body, state.dashboard);
      state.tasks[task.id] = task;
      await json(200, { followup: item, task }); return true;
    }
    if (action === 'undo') {
      state.dashboard.tasks = state.dashboard.tasks.filter(task => task.id !== item.queued_task_id);
      Object.assign(item, { state: 'proposed', queued_task_id: undefined, queued_profile_id: undefined });
      await json(200, item); return true;
    }
    if (action === 'dismiss') { Object.assign(item, { state: 'dismissed', read: true, dismissed_reason: body.reason || '', acted_at: new Date(NOW).toISOString() }); await json(200, item); return true; }
    if (action === 'restore') {
      if (item.state !== 'dismissed' && item.state !== 'expired') { await json(409, { error: 'only dismissed or expired follow-ups can be restored' }); return true; }
      Object.assign(item, { state: 'proposed', read: false, dismissed_reason: '' }); await json(200, item); return true;
    }
    if (action === 'snooze') { Object.assign(item, { state: 'snoozed', read: true, snoozed_until: ahead(Number(String(body.for).replace('d', '')) || 1) }); await json(200, item); return true; }
    await json(404, { error: `unhandled ${method} ${p}` }); return true;
  };
}

async function loadWithFollowups(page, options = {}) {
  const fu = { items: followupsFixture(), requests: [], settings: { default_target: 'any', ttl_days: 30, ttl_days_by_severity: { critical: 0, high: 0 }, push: 'high', require_review: false, task_ttl_days: {} }, ...options.fu };
  const state = await loadDashboard(page, { dashboard: dashboardWithRuns(), extraRoutes: [followupsAPI(fu)], ...options.dashboard });
  return { state, fu };
}
const inbox = (page) => page.locator('#inbox-panel');
const row = (page, title) => inbox(page).locator('.fu-row', { hasText: title });

test('the topbar inbox shows the unread count, lists the newest items and marks all as read', async ({ page }) => {
  const { fu } = await loadWithFollowups(page);
  const button = page.getByRole('button', { name: 'Inbox, 3 unread follow-ups' });
  await expect(button).toBeVisible();
  await expect(page.locator('#inbox-badge')).toHaveText('3');
  await button.click();
  const popover = page.getByRole('dialog', { name: 'Follow-ups' });
  await expect(popover).toBeVisible();
  await expect(popover).toContainText('3 unread · 7 open');
  await expect(popover.locator('.pop-item').first()).toContainText('Confirmation email takes 3+ minutes to arrive');
  await expect(popover.locator('.pop-item.unread')).toHaveCount(3);
  await popover.getByRole('button', { name: 'Mark all as read' }).click();
  await expect(page.getByRole('button', { name: 'Inbox, no unread follow-ups' })).toBeVisible();
  await expect(page.locator('#inbox-badge')).toBeHidden();
  expect(fu.requests.find(request => request.path === '/v1/followups/read').body).toEqual({ all: true });
  // Marking read keeps every item open in the inbox.
  await expect(inbox(page).locator('.fu-row')).toHaveCount(7);
  await page.keyboard.press('Escape');
  await expect(popover).toBeHidden();
  await expect(page.locator('#inbox-button')).toBeFocused();
});

test('the inbox panel groups open follow-ups by source run with severity, finding and tags', async ({ page }) => {
  await loadWithFollowups(page);
  await expect(inbox(page)).toBeVisible();
  await expect(inbox(page).getByRole('heading', { name: 'Inbox' })).toBeVisible();
  await expect(page.locator('#inbox-count')).toHaveText('3 unread · 7 open');
  const groups = inbox(page).locator('.fu-group');
  await expect(groups).toHaveCount(2);
  await expect(groups.nth(0).locator('.group-head')).toContainText('ToneClone onboarding audit');
  await expect(groups.nth(0).locator('.group-head')).toContainText('katie · 41 mins ago');
  await expect(groups.nth(0).getByRole('link', { name: 'Open report ↗' })).toHaveAttribute('href', TONE_REPORT);
  await expect(groups.nth(0).getByRole('button', { name: 'Queue all 5' })).toBeVisible();
  await expect(groups.nth(1).locator('.group-head')).toContainText('Agent Library audit');
  const high = row(page, 'Confirmation email');
  await expect(high.locator('.sev')).toHaveText('High');
  await expect(high).toHaveClass(/unread/);
  await expect(high).toContainText('4 of 5 attempts over 2 min');
  await expect(high.locator('.tag')).toHaveText(['toneclone', 'investigate', 'medium job']);
  const quickstart = row(page, 'CLI quickstart');
  await expect(quickstart).toHaveClass(/read/);
  await expect(quickstart).toContainText('seen 3×');
  await expect(quickstart).toContainText('expires in 4 days');
  // Severity first within the run.
  await expect(groups.nth(0).locator('.sev')).toHaveText(['High', 'Medium', 'Medium', 'Low', 'Low']);
});

test('Queue queues on the default account, marks the job row as a follow-up and can be undone', async ({ page }) => {
  const { fu } = await loadWithFollowups(page);
  const high = row(page, 'Confirmation email');
  await high.getByRole('button', { name: /^Queue “Confirmation email/ }).click();
  await expect(high.locator('.acted-chip')).toHaveText('Queued · steve');
  const queueRequest = fu.requests.find(request => request.path === '/v1/followups/fu_01confirm/queue');
  expect(queueRequest.body).toEqual({});
  const toast = page.locator('#fu-toast');
  await expect(toast.locator('span').first()).toHaveText('Queued on steve');
  const jobRow = page.locator('#tasks-body tr', { hasText: 'Confirmation email takes 3+ minutes to arrive' });
  await expect(jobRow.locator('.from-chip')).toHaveText('↳ follow-up');
  await expect(jobRow).not.toContainText('Follow-up:');
  // The marker names the job that proposed it, not the raw task id.
  await expect(jobRow).toContainText('from ToneClone onboarding audit · one-off');
  await expect(jobRow).not.toContainText('followup-01confirm');
  await expect(page.locator('#inbox-badge')).toHaveText('2');
  // The run's activity chip stays and updates instead of disappearing.
  await expect(page.locator('#runs-list .fu-chip').first()).toHaveText('5 follow-ups · 1 new');
  await toast.getByRole('button', { name: 'Undo' }).click();
  await expect.poll(() => fu.requests.some(request => request.path === '/v1/followups/fu_01confirm/undo')).toBe(true);
  await expect(high.getByRole('button', { name: /^Queue “Confirmation email/ })).toBeVisible();
  await expect(page.locator('#tasks-body')).not.toContainText('Confirmation email');
});

test('the Queue caret opens an account picker with weekly allowance, reasons and the source run', async ({ page }) => {
  const { fu } = await loadWithFollowups(page);
  const high = row(page, 'Confirmation email');
  await high.getByRole('button', { name: /Choose an account for “Confirmation email/ }).click();
  const menu = page.getByRole('menu', { name: /Queue “Confirmation email/ });
  await expect(menu).toBeVisible();
  await expect(menu).toContainText('RUN ON (TONECLONE)');
  // Picks queue right away, so they are plain menu items named for what they do.
  await expect(menu.getByRole('menuitemradio')).toHaveCount(0);
  const options = menu.getByRole('menuitem', { name: /^Queue on/ });
  await expect(options).toHaveCount(5);
  await expect(options.nth(0)).toContainText('Any account with surplus');
  await expect(options.nth(0)).toContainText('steve');
  await expect(options.nth(0)).not.toContainText('right now');
  await expect(options.nth(0)).toBeFocused();
  await expect(options.nth(1)).toHaveAccessibleName('Queue on steve · 97% left');
  await expect(options.nth(1)).toContainText('97% left');
  await expect(options.nth(3)).toContainText('source run');
  await expect(menu).not.toContainText('toneclone-cc-katie');
  await expect(options.nth(4)).toContainText('signed out');
  await expect(options.nth(4)).toHaveAttribute('aria-disabled', 'true');
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('ArrowDown');
  await expect(options.nth(2)).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(high.locator('.acted-chip')).toHaveText('Queued · jon');
  await expect(page.locator('#fu-toast')).toContainText('Queued on jon');
  expect(fu.requests.find(request => request.path === '/v1/followups/fu_01confirm/queue').body).toEqual({ profile_id: 'toneclone-cc-jon' });
});

test('Snooze, Dismiss with undo, and run-level Queue all / Dismiss all', async ({ page }) => {
  const { fu } = await loadWithFollowups(page);
  await row(page, 'Create account').getByRole('button', { name: 'Snooze' }).click();
  await page.getByRole('menuitem', { name: '3 days' }).click();
  expect(fu.requests.find(request => request.path === '/v1/followups/fu_02button/snooze').body).toEqual({ for: '3d' });
  await expect(row(page, 'Create account').locator('.acted-chip')).toHaveText('Snoozed');
  await expect(page.locator('#fu-toast span').first()).toHaveText('Snoozed for 3 days');

  await row(page, 'Pricing link').getByRole('button', { name: 'Dismiss' }).click();
  await expect(row(page, 'Pricing link').locator('.acted-chip')).toHaveText('Dismissed');
  await expect(page.locator('#fu-toast span').first()).toHaveText('Dismissed');
  await page.locator('#fu-toast').getByRole('button', { name: 'Undo' }).click();
  await expect.poll(() => fu.requests.some(request => request.path === '/v1/followups/fu_04pricing/restore')).toBe(true);
  await expect(row(page, 'Pricing link').getByRole('button', { name: 'Dismiss' })).toBeVisible();

  const library = inbox(page).locator('.fu-group', { hasText: 'Agent Library audit' });
  await library.getByRole('button', { name: 'Queue all 2' }).click();
  await expect(library.locator('.acted-chip')).toHaveText(['Queued', 'Queued']);
  await expect(page.locator('#fu-toast')).toContainText('Queued 2 follow-ups.');
  const tone = inbox(page).locator('.fu-group', { hasText: 'ToneClone onboarding audit' });
  await tone.getByRole('button', { name: 'Dismiss all' }).click();
  await expect.poll(() => fu.requests.some(request => request.path === `/v1/runs/${TONE_RUN}/followups/dismiss-all`)).toBe(true);
});

test('collapsing the inbox is remembered across reloads', async ({ page }) => {
  await loadWithFollowups(page);
  await page.getByRole('button', { name: 'Collapse the inbox' }).click();
  await expect(page.locator('#inbox-body')).toBeHidden();
  await expect(page.getByRole('button', { name: 'Show 7 open follow-ups' })).toHaveAttribute('aria-expanded', 'false');
  await page.reload();
  await expect(page.getByRole('button', { name: 'Show 7 open follow-ups' })).toBeVisible();
  await expect(page.locator('#inbox-body')).toBeHidden();
  await page.getByRole('button', { name: 'Show 7 open follow-ups' }).click();
  await expect(row(page, 'Confirmation email')).toBeVisible();
});

test('the review dialog shows the finding beside an editable prompt, saves drafts and queues with a note', async ({ page }) => {
  const { fu } = await loadWithFollowups(page);
  await row(page, 'Confirmation email').getByRole('button', { name: 'Review' }).click();
  const dialog = page.getByRole('dialog', { name: 'Confirmation email takes 3+ minutes to arrive' });
  await expect(dialog).toBeVisible();
  await expect(dialog).toContainText('FOLLOW-UP · 1 OF 5 FROM TONECLONE ONBOARDING AUDIT');
  // Focus starts on the title, so the finding is read before the editable prompt.
  await expect(dialog.locator('#fu-dialog-title')).toBeFocused();
  await expect(dialog).toContainText('Redline adds the source job, run and report link below your prompt.');
  await expect(dialog.locator('.fu-finding')).toContainText('Sender: auth provider (Supabase)');
  await expect(dialog.locator('.fu-finding')).toContainText('Signup completion. Likely costs first-run conversions');
  await expect(dialog.getByRole('link', { name: 'Full report ↗' })).toHaveAttribute('href', TONE_REPORT);
  const prompt = dialog.getByRole('textbox', { name: /AGENT PROMPT/ });
  await expect(prompt).toHaveValue(CONFIRMATION_PROMPT);
  await expect(dialog.locator('#fu-edited')).toBeHidden();
  await expect(dialog.locator('#fu-provenance')).toContainText(`Proposed by Redline job "ToneClone onboarding audit" (run ${TONE_RUN}).`);
  await expect(dialog.locator('#fu-provenance')).toContainText(`Report: ${TONE_REPORT}`);

  const edited = CONFIRMATION_PROMPT.replace('(read-only)', "(read-only)\n- Check SES sandbox limits first; don't change the sender domain.");
  await prompt.fill(edited);
  await expect(dialog.locator('#fu-edited')).toContainText('Edited');
  await dialog.getByRole('button', { name: 'view diff' }).click();
  await expect(dialog.locator('.diff-add')).toHaveText(/Check SES sandbox limits first/);
  await dialog.getByLabel('Note for this job').fill('Prioritise the resend link.');
  await expect.poll(() => fu.requests.find(request => request.method === 'PATCH')?.body).toEqual({ prompt: edited });
  await expect(dialog.locator('#fu-provenance')).toContainText('## Note from the owner\nPrioritise the resend link.');

  await dialog.getByRole('button', { name: 'reset to proposed' }).click();
  await expect(prompt).toHaveValue(CONFIRMATION_PROMPT);
  await expect(dialog.locator('#fu-edited')).toBeHidden();
  await prompt.fill(edited);

  await expect(dialog.getByLabel('Run on').locator('option')).toHaveCount(5);
  await expect(dialog.getByLabel('Run on').locator('option').nth(4)).toHaveAttribute('disabled', '');
  await expect(dialog.getByLabel('Run on').locator('option').nth(1)).toHaveText('steve · 97% left');
  await dialog.getByLabel('Run on').selectOption('toneclone-cc-jon');
  await dialog.getByRole('button', { name: 'Queue now' }).click();
  await expect(dialog).toBeHidden();
  expect(fu.requests.find(request => request.path === '/v1/followups/fu_01confirm/queue').body).toEqual({ prompt: edited, note: 'Prioritise the resend link.', reviewed: true, profile_id: 'toneclone-cc-jon', now: true });
  await expect(row(page, 'Confirmation email').locator('.acted-chip')).toHaveText('Queued · jon');
});

test('closing the review dialog saves the draft and next steps through the run', async ({ page }) => {
  const { fu } = await loadWithFollowups(page);
  await row(page, 'Confirmation email').getByRole('button', { name: 'Review' }).click();
  const dialog = page.locator('#followup-dialog');
  await dialog.getByRole('textbox', { name: /AGENT PROMPT/ }).fill('Just look at the SMTP queue.');
  await dialog.getByRole('button', { name: 'next ›' }).click();
  await expect(dialog.locator('#fu-dialog-title')).toHaveText('"Create account" stays disabled with no hint after an invalid email');
  expect(fu.requests.filter(request => request.method === 'PATCH').map(request => request.body)).toEqual([{ prompt: 'Just look at the SMTP queue.' }]);
  await page.keyboard.press('Escape');
  await expect(dialog).toBeHidden();
});

test('activity rows show a follow-ups chip that filters the inbox to that run', async ({ page }) => {
  const { fu } = await loadWithFollowups(page);
  const chip = page.getByRole('button', { name: '5 follow-ups, 2 new. Show them in the inbox' });
  await expect(chip).toBeVisible();
  await expect(chip).toHaveText('5 follow-ups · 2 new');
  await expect(page.locator('#runs-list')).toContainText('2 follow-ups · 1 new');
  expect(fu.requests.some(request => request.query.includes('state=proposed,snoozed,queued,dismissed,expired') && request.query.includes(`run=${TONE_RUN}`))).toBe(true);
  await chip.click();
  await expect(page.locator('#inbox-filter')).toContainText('Showing follow-ups from ToneClone onboarding audit');
  await expect(inbox(page).locator('.fu-group')).toHaveCount(1);
  await page.getByRole('button', { name: 'Show all' }).click();
  await expect(inbox(page).locator('.fu-group')).toHaveCount(2);
});

test('follow-ups refresh on live dashboard events without a request storm', async ({ page }) => {
  const { state, fu } = await loadWithFollowups(page);
  // Dashboard readiness precedes the async first inbox load. Measure only
  // requests caused by the event burst, after that initial response renders.
  await expect(page.locator('#inbox-badge')).toHaveText('3');
  await expect(inbox(page).locator('.fu-row')).toHaveCount(7);
  const lists = () => fu.requests.filter(request => request.path === '/v1/followups' && !request.query.includes('run=')).length;
  const before = lists();
  fu.items.push(followup({ id: 'fu_08new', key: 'new', title: 'Onboarding email has a broken logo', severity: 'high', finding: { summary: 'The logo URL 404s.' } }));
  for (let i = 0; i < 5; i++) await page.evaluate(next => window.__redlineEventSources[0].emit('dashboard', next), state.dashboard);
  await page.clock.runFor(11000);
  await expect(page.locator('#inbox-badge')).toHaveText('4');
  expect(lists() - before).toBe(1);
});

test('Settings has a Follow-ups section that saves the default account, expiry, push and review', async ({ page }) => {
  const { fu } = await loadWithFollowups(page);
  await page.getByRole('button', { name: 'Settings' }).click();
  const dialog = page.getByRole('dialog', { name: 'Settings' });
  await expect(dialog.getByRole('heading', { name: 'Follow-ups' })).toBeVisible();
  const target = dialog.getByLabel('Default account');
  await expect(target).toHaveValue('any');
  await expect(target.locator('option')).toHaveText(['Any account with surplus', 'Same account as the source run', 'claude-main', 'codex-main']);
  await expect(dialog.getByLabel('Expire untouched follow-ups after')).toHaveValue('30');
  await expect(dialog.locator('#fu-set-ttl-critical')).toHaveValue('0');
  await expect(dialog.locator('#fu-set-ttl-medium')).toHaveValue('');
  await expect(dialog.locator('#fu-set-ttl-medium').locator('option').first()).toHaveText('Default (30d)');
  await expect(dialog.getByLabel('Push notifications')).toHaveValue('high');
  await target.selectOption('source');
  await dialog.getByLabel('Expire untouched follow-ups after').selectOption('14');
  await dialog.locator('#fu-set-ttl-low').selectOption('7');
  await dialog.getByLabel('Push notifications').selectOption('all');
  await dialog.getByLabel(/Require review before queueing/).check();
  await dialog.getByRole('button', { name: 'Save settings' }).click();
  await expect(dialog).toBeHidden();
  expect(fu.requests.find(request => request.method === 'PATCH' && request.path === '/v1/settings/followups').body).toEqual({
    default_target: 'source', ttl_days: 14, ttl_days_by_severity: { critical: 0, high: 0, low: 7 }, push: 'all', require_review: true,
  });
  // Require review turns every list Queue into Review.
  await expect(row(page, 'Confirmation email').getByRole('button', { name: /^Queue/ })).toHaveCount(0);
  await expect(row(page, 'Confirmation email').getByRole('button', { name: 'Review' })).toHaveCount(1);
});

test('without the follow-ups API the dashboard looks as before', async ({ page }) => {
  await loadWithFollowups(page, { fu: { unavailable: true } });
  await expect(page.locator('#inbox-button')).toBeHidden();
  await expect(inbox(page)).toBeHidden();
  await expect(page.locator('.fu-chip')).toHaveCount(0);
});

test('Done lists queued, dismissed and expired follow-ups, and Restore brings one back', async ({ page }) => {
  const extra = [
    followup({ id: 'fu_09queued', key: 'q', title: 'Add a resend link to the waiting screen', severity: 'medium', state: 'queued', read: true, queued_profile_id: 'toneclone-cc-steve', queued_task_id: 'followup-09queued', acted_at: ago(30), finding: { summary: 'Queued earlier.' } }),
    followup({ id: 'fu_10dismissed', key: 'd', title: 'Footer year is out of date', severity: 'low', state: 'dismissed', read: true, dismissed_reason: 'not worth a job', acted_at: ago(60), finding: { summary: 'Says 2025.' } }),
    followup({ id: 'fu_11expired', key: 'e', title: 'Favicon is blurry on retina', severity: 'low', state: 'expired', read: true, acted_at: ago(90), finding: { summary: 'Only a 16px icon.' } }),
  ];
  const { fu } = await loadWithFollowups(page, { fu: { items: [...followupsFixture(), ...extra] } });
  const done = inbox(page).getByRole('button', { name: 'Done', exact: true });
  await expect(done).toHaveAttribute('aria-pressed', 'false');
  await done.click();
  await expect(done).toHaveAttribute('aria-pressed', 'true');
  await expect.poll(() => fu.requests.some(request => request.path === '/v1/followups' && request.query === '?state=queued,dismissed,expired')).toBe(true);
  await expect(inbox(page).locator('.fu-row')).toHaveCount(3);
  const queued = row(page, 'Add a resend link');
  await expect(queued).toContainText('Queued');
  await expect(queued).not.toContainText('Queued on');
  await expect(queued.getByRole('button', { name: 'View job' })).toBeVisible();
  await expect(queued.getByRole('button', { name: 'Restore' })).toHaveCount(0);
  await expect(row(page, 'Footer year')).toContainText('Dismissed · not worth a job');
  await expect(row(page, 'Favicon')).toContainText('Expired');
  await row(page, 'Footer year').getByRole('button', { name: /^Restore/ }).click();
  await expect.poll(() => fu.requests.some(request => request.path === '/v1/followups/fu_10dismissed/restore')).toBe(true);
  await expect(page.locator('#fu-toast span').first()).toHaveText('Restored to the inbox');
  await expect(row(page, 'Footer year')).toHaveCount(0);
  await inbox(page).getByRole('button', { name: 'Open', exact: true }).click();
  await expect(row(page, 'Footer year')).toBeVisible();
  await expect(page.locator('#inbox-badge')).toHaveText('4');
});

test('the ⋯ menu marks one follow-up read and dismisses with a reason', async ({ page }) => {
  const { fu } = await loadWithFollowups(page);
  const high = row(page, 'Confirmation email');
  await high.getByRole('button', { name: /More actions for “Confirmation email/ }).click();
  const menu = page.getByRole('menu', { name: /More actions/ });
  await menu.getByRole('menuitem', { name: 'Mark read' }).click();
  await expect.poll(() => fu.requests.find(request => request.path === '/v1/followups/read')?.body).toEqual({ ids: ['fu_01confirm'] });
  await expect(high).toHaveClass(/\bread\b/);
  await expect(page.locator('#inbox-badge')).toHaveText('2');
  // Read items don't offer Mark read again.
  await high.getByRole('button', { name: /More actions/ }).click();
  await expect(menu.getByRole('menuitem', { name: 'Mark read' })).toHaveCount(0);
  await menu.getByRole('menuitem', { name: 'Dismiss with reason…' }).click();
  const form = high.getByRole('group', { name: 'Dismiss with a reason' });
  await expect(form.getByRole('textbox', { name: 'Reason' })).toBeFocused();
  await form.getByRole('textbox', { name: 'Reason' }).fill('fixed upstream');
  await form.getByRole('button', { name: 'Dismiss' }).click();
  await expect.poll(() => fu.requests.find(request => request.path === '/v1/followups/fu_01confirm/dismiss')?.body).toEqual({ reason: 'fixed upstream' });
  await expect(high.locator('.acted-chip')).toHaveText('Dismissed');
});

test('follow-up errors show inside the Inbox panel, and a failed refresh offers Retry', async ({ page }) => {
  const { fu } = await loadWithFollowups(page);
  fu.failures = [{ method: 'POST', path: /\/queue$/, status: 500, error: 'database is locked', once: true }];
  await row(page, 'Confirmation email').getByRole('button', { name: /^Queue “Confirmation email/ }).click();
  const alert = inbox(page).getByRole('alert');
  await expect(alert).toContainText('Could not queue follow-up: database is locked');
  await expect(page.locator('#error-banner')).toBeHidden();
  await alert.getByRole('button', { name: 'Dismiss message' }).click();
  await expect(alert).toBeHidden();

  fu.failures = [{ method: 'GET', path: /^\/v1\/followups$/, status: 503, error: 'unavailable' }];
  await page.clock.runFor(61000);
  await expect(alert).toContainText("Couldn't refresh follow-ups");
  // The list keeps showing the last good data.
  await expect(inbox(page).locator('.fu-row')).toHaveCount(7);
  fu.failures = [];
  await alert.getByRole('button', { name: 'Retry' }).click();
  await expect(alert).toBeHidden();
});

test('the undo toast stays while the pointer or focus is on it', async ({ page }) => {
  await loadWithFollowups(page);
  await row(page, 'Pricing link').getByRole('button', { name: 'Dismiss' }).click();
  const toast = page.locator('#fu-toast');
  await expect(toast).toBeVisible();
  await toast.hover();
  await page.clock.runFor(15000);
  await expect(toast).toBeVisible();
  await toast.getByRole('button', { name: 'Undo' }).focus();
  await page.mouse.move(0, 0);
  await page.clock.runFor(15000);
  await expect(toast).toBeVisible();
  await page.locator('#inbox-title').evaluate(el => { el.setAttribute('tabindex', '-1'); el.focus(); });
  await page.clock.runFor(11000);
  await expect(toast).toBeHidden();
});

test('with require review on, one-tap paths become Review and a stale 409 opens the review', async ({ page }) => {
  const { fu } = await loadWithFollowups(page);
  // Review was switched on elsewhere after this page loaded its settings: the button still says Queue.
  fu.settings.require_review = true;
  await row(page, 'Confirmation email').getByRole('button', { name: /^Queue “Confirmation email/ }).click();
  const dialog = page.getByRole('dialog', { name: 'Confirmation email takes 3+ minutes to arrive' });
  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole('alert')).toContainText('Review is required before queueing');
  await expect(page.locator('#error-banner')).toBeHidden();
  await dialog.getByRole('button', { name: 'Queue job' }).click();
  await expect(dialog).toBeHidden();
  expect(fu.requests.filter(request => request.path === '/v1/followups/fu_01confirm/queue').pop().body).toMatchObject({ reviewed: true });
  // The fresh settings now hide one-tap Queue and Queue all.
  await expect(inbox(page).getByRole('button', { name: /^Queue all/ })).toHaveCount(0);
  await expect(row(page, 'Create account').getByRole('button', { name: /^Queue/ })).toHaveCount(0);
});

test('the job dialog sets how long its follow-ups last', async ({ page }) => {
  const { state, fu } = await loadWithFollowups(page, { fu: { settings: { default_target: 'any', ttl_days: 30, ttl_days_by_severity: { critical: 0, high: 0 }, push: 'high', require_review: false, task_ttl_days: { 'tone-audit': 14 } } } });
  // The harness only knows its own profiles; give the job one so the form validates.
  state.tasks['tone-audit'] = { ...state.dashboard.tasks.find(task => task.id === 'tone-audit'), execution_profile_id: 'codex-devx', type: 'one_off', min_interval: 0 };
  await page.locator('#tasks-body tr', { hasText: 'ToneClone onboarding audit' }).getByRole('button', { name: 'Manage' }).click();
  const dialog = page.getByRole('dialog', { name: 'Manage scheduled job' });
  const ttl = dialog.getByLabel('Expire follow-ups after');
  await expect(ttl).toHaveValue('14');
  await expect(ttl.locator('option')).toHaveText(['Default (30 days)', '7 days', '14 days', '30 days', '90 days', 'Never']);
  await ttl.selectOption('7');
  await dialog.locator('#save-task').click();
  await expect(dialog).toBeHidden();
  const patches = () => fu.requests.filter(request => request.method === 'PATCH' && request.path === '/v1/settings/followups');
  await expect.poll(() => patches().pop()?.body).toEqual({ task_ttl_days: { 'tone-audit': 7 } });
  // Back to Default clears the override; leaving it alone sends nothing.
  await page.locator('#tasks-body tr', { hasText: 'ToneClone onboarding audit' }).getByRole('button', { name: 'Manage' }).click();
  await expect(ttl).toHaveValue('7');
  await ttl.selectOption({ index: 0 });
  await expect(ttl).toHaveValue('');
  await dialog.locator('#save-task').click();
  await expect.poll(() => patches().pop()?.body).toEqual({ task_ttl_days: { 'tone-audit': null } });
  const count = patches().length;
  await page.locator('#tasks-body tr', { hasText: 'Audit authentication' }).getByRole('button', { name: 'Manage' }).click();
  await expect(ttl).toHaveValue('');
  await dialog.locator('#save-task').click();
  await expect(dialog).toBeHidden();
  expect(patches().length).toBe(count);
});

test('a new job saves its follow-up expiry once it has an id', async ({ page }) => {
  const { fu } = await loadWithFollowups(page);
  await page.getByRole('button', { name: '+ New job' }).click();
  const dialog = page.getByRole('dialog', { name: 'New scheduled job' });
  await dialog.getByLabel(/^Name/).fill('Nightly smoke');
  await dialog.getByLabel('Expire follow-ups after').selectOption('0');
  await dialog.locator('#save-task').click();
  await expect(dialog).toBeHidden();
  await expect.poll(() => fu.requests.find(request => request.method === 'PATCH' && request.path === '/v1/settings/followups')?.body).toEqual({ task_ttl_days: { 'created-task': 0 } });
});

test('the Activity panel button says Mark runs read, apart from the inbox one', async ({ page }) => {
  await loadWithFollowups(page);
  await expect(page.locator('#mark-runs-read')).toHaveText('Mark runs read');
  await expect(page.getByRole('button', { name: 'Mark all read' })).toHaveCount(0);
});

test('a periodic refresh with no changes leaves the inbox DOM alone', async ({ page }) => {
  const { fu } = await loadWithFollowups(page);
  await row(page, 'Confirmation email').evaluate(el => { el.dataset.marker = 'kept'; });
  const lists = () => fu.requests.filter(request => request.path === '/v1/followups' && !request.query.includes('run=')).length;
  const before = lists();
  await page.clock.runFor(61000);
  await expect.poll(lists).toBeGreaterThan(before);
  await expect(row(page, 'Confirmation email')).toHaveAttribute('data-marker', 'kept');
});

// Visual proof for review against docs/design/followups/screenshots. Runs only
// when REDLINE_PROOF_DIR is set.
test('follow-up screenshots', async ({ page }) => {
  const dir = process.env.REDLINE_PROOF_DIR;
  test.skip(!dir, 'REDLINE_PROOF_DIR is not set');
  fs.mkdirSync(dir, { recursive: true });
  await page.setViewportSize({ width: 1440, height: 1000 });
  await loadWithFollowups(page);
  await page.screenshot({ path: path.join(dir, 'followups-01-inbox-panel.png'), fullPage: true });
  await page.locator('#inbox-button').click();
  await page.screenshot({ path: path.join(dir, 'followups-02-popover.png') });
  await page.keyboard.press('Escape');
  await row(page, 'Confirmation email').getByRole('button', { name: /Choose an account/ }).click();
  await expect(page.getByRole('menu', { name: /Queue “Confirmation email/ })).toBeVisible();
  await page.screenshot({ path: path.join(dir, 'followups-03-account-picker.png') });
  await page.keyboard.press('Escape');
  await row(page, 'Confirmation email').getByRole('button', { name: 'Review' }).click();
  const dialog = page.locator('#followup-dialog');
  await dialog.getByRole('textbox', { name: /AGENT PROMPT/ }).fill(CONFIRMATION_PROMPT.replace('(read-only)', "(read-only)\n- Check SES sandbox limits first; don't change the sender domain."));
  await dialog.getByLabel('Note for this job').fill('Prioritise the resend link if the root cause is on Supabase\'s side.');
  await dialog.getByRole('button', { name: 'view diff' }).click();
  await page.screenshot({ path: path.join(dir, 'followups-04-review-dialog.png') });
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: 'Settings' }).click();
  await page.screenshot({ path: path.join(dir, 'followups-05-settings.png') });
  await page.keyboard.press('Escape');
  await row(page, 'Confirmation email').getByRole('button', { name: /^Queue “/ }).click();
  await page.screenshot({ path: path.join(dir, 'followups-06-queued-job-marker.png'), fullPage: true });
  await page.setViewportSize({ width: 412, height: 915 });
  await page.screenshot({ path: path.join(dir, 'followups-07-narrow.png'), fullPage: true });
});


test('routed follow-ups show eligibility rather than a promised account and link the queued job', async ({ page }) => {
  await loadWithFollowups(page, { fu: { fallbackProfiles: ['toneclone-cc-jon'] } });
  await row(page, 'Confirmation email').getByRole('button', { name: /^Queue “/ }).click();
  await expect(page.locator('#fu-toast')).toContainText('Queued · eligible on 2 profiles');
  await expect(page.locator('#fu-toast')).not.toContainText('Queued on steve');
  await inbox(page).getByRole('button', { name: 'Done', exact: true }).click();
  const queued = row(page, 'Confirmation email');
  await expect(queued).not.toContainText('Queued on');
  await queued.getByRole('button', { name: 'View job' }).click();
  await expect(page.locator('#task-dialog')).toBeVisible();
  await expect(page.locator('#task-name')).toHaveValue('Follow-up: Confirmation email takes 3+ minutes to arrive');
});

for (const action of ['queue-all', 'dismiss-all']) {
  test(`${action} submits only visible proposed IDs and undo uses the successful response`, async ({ page }) => {
    const hidden = followup({ id: 'fu_hidden', key: 'hidden', title: 'Hidden snoozed issue', severity: 'low', state: 'snoozed', snoozed_until: ahead(7), finding: { summary: 'Not ready yet.' } });
    const visible = followupsFixture().filter(item => item.run_id === TONE_RUN);
    const { fu } = await loadWithFollowups(page, { fu: { items: [...visible, hidden] } });
    // This arrives on the server after the displayed list was rendered.
    const unseen = followup({ id: 'fu_unseen', key: 'unseen', title: 'New unrendered issue', severity: 'low', finding: { summary: 'Arrived later.' } });
    const target = visible[0].id;
    await page.route(`**/v1/runs/${TONE_RUN}/followups/${action}`, async route => {
      fu.items.push(unseen);
      fu.requests.push({ method: 'POST', path: new URL(route.request().url()).pathname, body: route.request().postDataJSON() });
      visible[0].state = action === 'queue-all' ? 'queued' : 'dismissed';
      await route.fulfill({ json: action === 'queue-all' ? { queued: [target], failed: [] } : { dismissed: 1, dismissed_ids: [target], failed: [] } });
    });
    const group = inbox(page).locator('.fu-group', { hasText: 'ToneClone onboarding audit' });
    await group.getByRole('button', { name: action === 'queue-all' ? 'Queue all 5' : 'Dismiss all', exact: true }).click();
    await expect(page.locator('#fu-toast')).toContainText(`${action === 'queue-all' ? 'Queued' : 'Dismissed'} 1 follow-up.`);
    expect(fu.requests.find(request => request.path.endsWith(`/followups/${action}`)).body.ids.sort()).toEqual(visible.map(item => item.id).sort());
    await page.locator('#fu-toast').getByRole('button', { name: 'Undo' }).click();
    await expect.poll(() => fu.requests.some(request => request.path === `/v1/followups/${target}/${action === 'queue-all' ? 'undo' : 'restore'}`)).toBe(true);
    expect(fu.requests.filter(request => /\/(undo|restore)$/.test(request.path)).map(request => request.path)).toEqual([`/v1/followups/${target}/${action === 'queue-all' ? 'undo' : 'restore'}`]);
    expect(hidden.state).toBe('snoozed');
    expect(unseen.state).toBe('proposed');
  });
}


test('failed review queue preserves drafts and notes while blocking conflicting actions', async ({ page }) => {
  const { fu } = await loadWithFollowups(page);
  await row(page, 'Confirmation email').getByRole('button', { name: 'Review' }).click();
  const dialog = page.locator('#followup-dialog');
  const edited = 'Keep this reviewed draft after a queue failure.';
  await dialog.locator('#fu-note').fill('Keep this note too.');
  await dialog.locator('#fu-prompt').fill(edited);
  // Simulate offline autosave too, so a failed queue must not mark this text saved.
  fu.failures = [{ method: 'PATCH', path: /\/followups\/fu_01confirm$/, error: 'offline', once: true }];
  let releaseQueue;
  const pending = new Promise(resolve => { releaseQueue = resolve; });
  let queueStarted = false;
  await page.route('**/v1/followups/fu_01confirm/queue', async route => {
    queueStarted = true;
    await pending;
    await route.fulfill({ status: 400, json: { error: 'profile unavailable' } });
  });
  await dialog.getByRole('button', { name: 'Queue job', exact: true }).click();
  await expect.poll(() => queueStarted).toBe(true);
  for (const id of ['fu-queue', 'fu-queue-now', 'fu-dismiss', 'fu-snooze', 'fu-save', 'fu-next', 'close-followup', 'fu-target', 'fu-prompt', 'fu-note']) await expect(dialog.locator(`#${id}`)).toBeDisabled();
  await page.keyboard.press('Escape');
  await expect(dialog).toBeVisible();
  releaseQueue();
  await expect(dialog.locator('#fu-dialog-error')).toContainText('profile unavailable');
  await expect(dialog.locator('#fu-prompt')).toHaveValue(edited);
  await expect(dialog.locator('#fu-note')).toHaveValue('Keep this note too.');
  await expect(dialog.locator('#fu-queue')).toBeEnabled();
  await dialog.getByRole('button', { name: 'Close', exact: true }).click();
  await expect(dialog).toBeHidden();
  expect(fu.items.find(item => item.id === 'fu_01confirm').prompt).toBe(edited);
});

test('review rejects an empty prompt instead of running a saved draft', async ({ page }) => {
  const { fu } = await loadWithFollowups(page);
  await row(page, 'Confirmation email').getByRole('button', { name: 'Review' }).click();
  const dialog = page.locator('#followup-dialog');
  await dialog.locator('#fu-prompt').fill('   ');
  await dialog.getByRole('button', { name: 'Queue job', exact: true }).click();
  await expect(dialog.locator('#fu-dialog-error')).toContainText('Enter a prompt');
  expect(fu.requests.some(request => request.path.endsWith('/queue'))).toBe(false);
  await expect(dialog).toBeVisible();
});


test('bulk dismiss with no successful IDs never offers to restore unmodified items', async ({ page }) => {
  const { fu } = await loadWithFollowups(page);
  await page.route(`**/v1/runs/${TONE_RUN}/followups/dismiss-all`, route => route.fulfill({ json: { dismissed: 0, dismissed_ids: null, failed: [] } }));
  const group = inbox(page).locator('.fu-group', { hasText: 'ToneClone onboarding audit' });
  await group.getByRole('button', { name: 'Dismiss all', exact: true }).click();
  await expect(page.locator('#fu-toast')).toContainText('Dismissed 0 follow-ups.');
  await expect(group.locator('.acted-chip')).toHaveCount(0);
  await page.locator('#fu-toast').getByRole('button', { name: 'Undo' }).click();
  await expect.poll(() => fu.requests.filter(request => request.path === '/v1/followups').length).toBeGreaterThan(1);
  expect(fu.requests.some(request => request.path.endsWith('/restore'))).toBe(false);
});


test('default multi-profile routing is explained in account picker and review while explicit picks stay pinned', async ({ page }) => {
  const { fu } = await loadWithFollowups(page, { fu: { fallbackProfiles: ['toneclone-cc-jon'] } });
  await row(page, 'Confirmation email').getByRole('button', { name: /^Choose an account/ }).click();
  const defaultChoice = page.getByRole('menuitem', { name: /^Queue on Any account with surplus/ });
  await expect(defaultChoice).toContainText('any of 2 profiles');
  await expect(defaultChoice).not.toContainText('steve right now');
  await page.keyboard.press('Escape');
  await row(page, 'Confirmation email').getByRole('button', { name: 'Review' }).click();
  const dialog = page.locator('#followup-dialog');
  await expect(dialog.locator('#fu-target option').first()).toHaveText('Any account with surplus (any of 2 profiles)');
  await dialog.locator('#fu-target').selectOption('toneclone-cc-jon');
  await dialog.getByRole('button', { name: 'Queue job', exact: true }).click();
  await expect(dialog).toBeHidden();
  expect(fu.requests.find(request => request.path.endsWith('/queue')).body.profile_id).toBe('toneclone-cc-jon');
  await expect(page.locator('#fu-toast')).toContainText('Queued on jon');
  await expect(page.locator('#fu-toast')).not.toContainText('eligible on');
});
