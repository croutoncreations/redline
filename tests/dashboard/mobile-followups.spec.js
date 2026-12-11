// Mobile web Inbox: follow-ups proposed by finished runs (PLAN.md slice 18).
const { test, expect } = require('@playwright/test');
const fs = require('node:fs');
const path = require('node:path');
const { loadDashboard } = require('./harness');

const NOW = new Date('2026-07-20T19:00:00Z').getTime();
const ago = minutes => new Date(NOW - minutes * 60000).toISOString();
const ahead = days => new Date(NOW + days * 86400000).toISOString();

const CONFIRMATION_PROMPT = [
  '## Goal',
  'Find out why signup confirmation emails take 2-4 minutes (regressed from ~40s on Dec 1) and fix it if the cause is ours.',
  '',
  '## What was observed',
  '- 5 signups, 08:33-08:52 UTC: 2m12s, 2m48s, 3m41s, 1m05s, 2m30s',
  '- Sender: Supabase Auth, not SES',
  '',
  '## Where to look',
  '- backend/auth/*',
  '',
  '## Done means',
  '- Root cause with evidence, and a ready-for-review PR with a test.',
].join('\n');

function followup(id, fields) {
  return {
    id, run_id: 'run-tc-1', task_id: 'toneclone-onboarding', task_name: 'ToneClone onboarding audit',
    key: id, kind: 'fix', size: 'small', repository: '/Users/jfox/projects/toneclone',
    profile_id: 'toneclone-cc-katie', source_profile_id: 'toneclone-cc-katie', source_account_id: 'claude-katie',
    edited: false, report_url: 'https://agentlibrary.croutonhq.com/reports/toneclone-onboarding',
    state: 'proposed', read: false, seen_count: 1, created_at: ago(41), updated_at: ago(41),
    expires_at: ahead(29),
    ...fields,
    prompt: fields.prompt || fields.proposed_prompt,
  };
}

// ToneClone onboarding audit: five findings, one high, plus one item from a
// second run so the list groups by run. Synthetic data.
function inboxFixture() {
  return [
    followup('fu-confirm-email', {
      title: 'Confirmation email takes 3+ minutes', severity: 'high',
      finding: {
        summary: '4 of 5 attempts over 2 min; one at 3m41s.',
        evidence: ['5 signups 08:33-08:52 UTC: 2m12s, 2m48s, 3m41s, 1m05s, 2m30s', 'Sender is Supabase Auth, not SES'],
        impact: 'New users wait on a blank screen and abandon signup.',
      },
      proposed_prompt: CONFIRMATION_PROMPT,
    }),
    followup('fu-create-disabled', {
      title: '"Create account" stays disabled with no hint', severity: 'medium',
      finding: { summary: 'No inline error after an invalid email.', evidence: ['Seen on 3 of 3 attempts'], impact: 'First-run users stall at signup.' },
      proposed_prompt: 'Show an inline error when the email is invalid. Done = PR with a test.',
    }),
    followup('fu-quickstart', {
      title: 'CLI quickstart command was renamed', severity: 'medium', read: true,
      finding: { summary: 'Docs say `toneclone init`; the CLI now wants `toneclone setup`.', evidence: [], impact: '' },
      proposed_prompt: 'Update the quickstart docs to use `toneclone setup`.',
    }),
    followup('fu-tone-preview', {
      title: 'Tone preview spinner never stops on slow networks', severity: 'low',
      finding: { summary: 'At Slow 3G the preview spinner kept going after the preview loaded.', evidence: [], impact: '' },
      proposed_prompt: 'Stop the spinner when the preview resolves.',
    }),
    followup('fu-welcome-copy', {
      title: 'Welcome email copy mentions a retired plan', severity: 'low', read: true,
      finding: { summary: 'The welcome email still names the "Starter" plan.', evidence: [], impact: '' },
      proposed_prompt: 'Replace the retired plan name in the welcome email.',
    }),
    followup('fu-next16', {
      run_id: 'run-deps-1', task_id: 'dependency-audit', task_name: 'Dependency audit', title: 'Upgrade Next.js 15 → 16 (deferred major)',
      severity: 'medium', size: 'large', created_at: ago(180), updated_at: ago(180), expires_at: ahead(4),
      finding: { summary: 'Not needed for the advisories. Large job.', evidence: [], impact: '' },
      proposed_prompt: 'Upgrade Next.js to 16.',
    }),
  ];
}

function targetsFixture() {
  return {
    default_profile_id: 'toneclone-cc-steve', default_target: 'any',
    targets: [
      { profile_id: 'toneclone-cc-steve', account_id: 'claude-steve', account_label: 'steve', harness_type: 'claude-code', model: 'claude-opus-4-8', weekly_remaining: .97, known: true, available: true, source: false },
      { profile_id: 'toneclone-cc-jon', account_id: 'claude-jon', account_label: 'jon', harness_type: 'claude-code', weekly_remaining: .96, known: true, available: true, source: false },
      { profile_id: 'toneclone-cc-katie', account_id: 'claude-katie', account_label: 'katie', harness_type: 'claude-code', weekly_remaining: .78, known: true, available: true, source: true },
      { profile_id: 'toneclone-cc-frank', account_id: 'claude-frank', account_label: 'frank', harness_type: 'claude-code', weekly_remaining: 0, known: false, available: false, reason: 'paused', source: false },
    ],
  };
}

// A small in-memory follow-ups API that behaves like the real one.
function followupsRoute(inbox) {
  const summary = () => {
    const open = inbox.items.filter(i => i.state === 'proposed');
    return {
      open: open.length, unread: open.filter(i => !i.read).length,
      unread_high: open.filter(i => !i.read && ['high', 'critical'].includes(i.severity)).length,
      snoozed: inbox.items.filter(i => i.state === 'snoozed').length, by_severity: {},
    };
  };
  const rank = { critical: 0, high: 1, medium: 2, low: 3 };
  return async ({ url, method, request, json }) => {
    const p = url.pathname;
    if (p === '/v1/settings/followups') return json(200, inbox.settings), true;
    if (!p.startsWith('/v1/followups')) return false;
    const body = method === 'GET' ? null : (request.postData() ? request.postDataJSON() : {});
    inbox.requests.push({ method, path: p + url.search, body });
    if (await inbox.beforeRequest?.({path: p, method, body, json})) return true;
    if (p === '/v1/followups/summary') return json(200, summary()), true;
    if (p === '/v1/followups' && method === 'GET') {
      const param = url.searchParams.get('state') || 'open';
      const states = param === 'open' ? ['proposed', 'snoozed'] : param.split(',');
      const items = inbox.items.filter(i => states.includes(i.state))
        .sort((a, b) => rank[a.severity] - rank[b.severity] || b.created_at.localeCompare(a.created_at));
      return json(200, { items, summary: summary() }), true;
    }
    if (p === '/v1/followups/read' && method === 'POST') {
      for (const i of inbox.items) if (body.all || (body.ids || []).includes(i.id) || body.run === i.run_id) i.read = true;
      return json(200, summary()), true;
    }
    const m = p.match(/^\/v1\/followups\/([^/]+)(?:\/([a-z-]+))?$/);
    const item = m && inbox.items.find(i => i.id === decodeURIComponent(m[1]));
    if (!item) return json(404, { error: 'follow-up not found' }), true;
    const action = m[2];
    if (!action && method === 'GET') return json(200, item), true;
    if (!action && method === 'PATCH') {
      item.prompt = body.prompt; item.edited = body.prompt !== item.proposed_prompt;
      return json(200, item), true;
    }
    if (action === 'targets') return json(200, inbox.targets), true;
    if (action === 'reset-prompt') { item.prompt = item.proposed_prompt; item.edited = false; return json(200, item), true; }
    const open = ['proposed', 'snoozed'].includes(item.state);
    if (action === 'queue') {
      if (!open) return json(409, { error: 'follow-up is no longer open' }), true;
      if (inbox.settings.require_review && !body.reviewed) return json(409, { error: 'review required: open the follow-up and queue it from its review' }), true;
      Object.assign(item, { state: 'queued', read: true, queued_task_id: `followup-${item.id}`, queued_profile_id: body.profile_id || inbox.targets.default_profile_id });
      return json(200, { followup: item, task: { id: item.queued_task_id, name: `Follow-up: ${item.title}`, fallback_execution_profile_ids: inbox.queueFallbacks || [] } }), true;
    }
    if (action === 'undo') { Object.assign(item, { state: 'proposed', queued_task_id: undefined }); return json(200, item), true; }
    if (action === 'dismiss') { Object.assign(item, { state: 'dismissed', read: true }); return json(200, item), true; }
    if (action === 'restore') { Object.assign(item, { state: 'proposed', read: false }); return json(200, item), true; }
    if (action === 'snooze') { Object.assign(item, { state: 'snoozed', read: true, snoozed_until: ahead({ '1d': 1, '3d': 3, '7d': 7 }[body.for]) }); return json(200, item), true; }
    return false;
  };
}

async function openInbox(page, options = {}) {
  const inbox = {
    items: options.items || inboxFixture(), targets: targetsFixture(), requests: [],
    settings: { default_target: 'any', ttl_days: 30, ttl_days_by_severity: {}, push: 'high', require_review: false, task_ttl_days: {}, ...options.settings },
  };
  const state = await loadDashboard(page, { path: '/m', waitForReady: false, extraRoutes: [followupsRoute(inbox)] });
  await expect(page.locator('[data-testid="provider-card"]').first()).toBeVisible();
  if (options.open !== false) await page.getByRole('tab', { name: /Inbox/ }).click();
  return { inbox, state };
}

const card = (page, title) => page.locator('.m-fu-card').filter({ hasText: title });
const posts = (inbox, suffix) => inbox.requests.filter(r => r.method === 'POST' && r.path.endsWith(suffix));

test('the Inbox tab shows the unread count as a badge', async ({ page }) => {
  await openInbox(page, { open: false });
  const tab = page.getByRole('tab', { name: /Inbox/ });
  await expect(tab).toBeVisible();
  // 4 open in the ToneClone audit + 1 from the dependency audit; 2 are read.
  await expect(page.locator('#m-inbox-badge')).toHaveText('4');
  await expect(page.locator('#m-inbox-badge')).toHaveAttribute('aria-label', '4 unread follow-ups');
});

test('cards are grouped by run with severity, title, finding, job and age', async ({ page }) => {
  await openInbox(page);
  const groups = page.locator('.m-fu-group');
  await expect(groups).toHaveCount(2);
  await expect(groups.first().locator('.m-fu-group-head')).toContainText('ToneClone onboarding audit');
  await expect(groups.first().locator('.m-fu-card')).toHaveCount(5);
  await expect(groups.nth(1).locator('.m-fu-group-head')).toContainText('Dependency audit');

  const high = card(page, 'Confirmation email takes 3+ minutes');
  await expect(high.locator('.m-fu-sev')).toHaveText('High');
  await expect(high).toContainText('4 of 5 attempts over 2 min; one at 3m41s.');
  // The group header names the run and its age; cards inside don't repeat it.
  await expect(groups.first().locator('.m-fu-group-head')).toContainText('41 mins ago');
  await expect(high).not.toContainText('ToneClone onboarding audit');
  await expect(high).toHaveClass(/unread/);
  await expect(card(page, 'CLI quickstart command was renamed')).not.toHaveClass(/unread/);
  // Close to expiry: the last 20% of its time to live.
  await expect(card(page, 'Upgrade Next.js 15')).toContainText('expires in 4 days');
  // Opening the inbox doesn't clear the badge.
  await expect(page.locator('#m-inbox-badge')).toHaveText('4');
});

test('Mark all as read clears the badge and highlight but keeps the items', async ({ page }) => {
  const { inbox } = await openInbox(page);
  await page.getByRole('button', { name: 'Mark all as read' }).click();
  await expect(page.locator('#m-inbox-badge')).toBeHidden();
  expect(posts(inbox, '/v1/followups/read')[0].body).toEqual({ all: true });
  await expect(page.locator('.m-fu-card')).toHaveCount(6);
  await expect(page.locator('.m-fu-card.unread')).toHaveCount(0);
});

test('Queue queues on the default and Undo takes it back', async ({ page }) => {
  const { inbox } = await openInbox(page);
  await card(page, 'Confirmation email').getByRole('button', { name: 'Queue', exact: true }).click();
  const snack = page.locator('#m-snackbar');
  await expect(page.locator('#m-snackbar-text')).toHaveText('Queued on steve');
  await expect(card(page, 'Confirmation email')).toHaveCount(0);
  expect(posts(inbox, '/fu-confirm-email/queue')[0].body).toEqual({});
  await expect(page.locator('#m-inbox-badge')).toHaveText('3');

  await snack.getByRole('button', { name: 'Undo' }).click();
  await expect(card(page, 'Confirmation email')).toHaveCount(1);
  expect(posts(inbox, '/fu-confirm-email/undo')).toHaveLength(1);
});

test('the Queue caret opens an account sheet with state, reasons and the source account', async ({ page }) => {
  const { inbox } = await openInbox(page);
  await card(page, 'Confirmation email').getByRole('button', { name: 'Choose account' }).click();
  const sheet = page.getByRole('dialog', { name: 'Queue on…' });
  await expect(sheet).toBeVisible();
  await expect(sheet).toContainText('Confirmation email takes 3+ minutes');
  const options = sheet.getByRole('radio');
  await expect(options).toHaveCount(5);
  await expect(options.first()).toBeChecked();
  await expect(sheet.locator('label').first()).toContainText('Any account with surplus');
  await expect(sheet.locator('label').first().locator('small')).toHaveText('steve');
  await expect(sheet.locator('label').first()).not.toContainText('right now');
  await expect(sheet.locator('label').first()).not.toContainText('default ·');
  // Account labels only, never profile ids.
  await expect(sheet).not.toContainText('toneclone-cc-');
  await expect(sheet.locator('label', { hasText: 'steve' }).nth(1)).toContainText('97% left');
  await expect(sheet.locator('label', { hasText: 'katie' })).toContainText('source');
  await expect(sheet.locator('label', { hasText: 'frank' })).toContainText('paused');
  await expect(sheet.getByRole('radio', { name: /frank/ })).toBeDisabled();

  await sheet.getByRole('radio', { name: /jon/ }).check();
  await sheet.getByRole('button', { name: 'Queue job' }).click();
  await expect(sheet).toBeHidden();
  await expect(page.locator('#m-snackbar')).toContainText('Queued on jon');
  expect(posts(inbox, '/fu-confirm-email/queue')[0].body).toEqual({ profile_id: 'toneclone-cc-jon' });
});

test('Snooze offers 1 day, 3 days and 1 week', async ({ page }) => {
  const { inbox } = await openInbox(page);
  await card(page, '"Create account"').getByRole('button', { name: 'Snooze' }).click();
  const sheet = page.locator('#m-action-sheet');
  await expect(sheet.getByRole('button', { name: '1 day' })).toBeVisible();
  await expect(sheet.getByRole('button', { name: '1 week' })).toBeVisible();
  await sheet.getByRole('button', { name: '3 days' }).click();
  expect(posts(inbox, '/fu-create-disabled/snooze')[0].body).toEqual({ for: '3d' });
  await expect(page.locator('#m-snackbar')).toContainText('Snoozed for 3 days');
  // Snoozed items move to the Snoozed filter.
  await expect(page.locator('#m-inbox-list .m-fu-card').filter({ hasText: '"Create account"' })).toHaveCount(0);
  await page.getByRole('button', { name: /Snoozed · 1/ }).click();
  await expect(card(page, '"Create account"')).toContainText('Snoozed until');
});

test('Dismiss removes the card and Undo restores it', async ({ page }) => {
  const { inbox } = await openInbox(page);
  await card(page, 'Tone preview spinner').getByRole('button', { name: 'Dismiss' }).click();
  await expect(card(page, 'Tone preview spinner')).toHaveCount(0);
  expect(posts(inbox, '/fu-tone-preview/dismiss')).toHaveLength(1);
  await page.locator('#m-snackbar').getByRole('button', { name: 'Undo' }).click();
  await expect(card(page, 'Tone preview spinner')).toHaveCount(1);
  expect(posts(inbox, '/fu-tone-preview/restore')).toHaveLength(1);
});

test('the empty inbox says there is nothing to decide', async ({ page }) => {
  await openInbox(page, { items: [] });
  await expect(page.locator('#m-inbox-empty')).toContainText('Nothing to decide');
  await expect(page.locator('#m-inbox-empty')).toContainText('Follow-ups from your audit jobs show up here.');
  await expect(page.locator('#m-inbox-badge')).toBeHidden();
});

test('Review shows the finding, and the agent prompt can be edited, reset and queued with a note', async ({ page }) => {
  const { inbox } = await openInbox(page);
  await card(page, 'Confirmation email').getByRole('button', { name: /Review/ }).click();
  const review = page.locator('#m-fu-review');
  await expect(review).toBeVisible();
  await expect(review.getByRole('heading', { name: 'Confirmation email takes 3+ minutes' })).toBeVisible();
  await expect(review).toContainText('1 of 6');
  await expect(review.getByRole('tab', { name: 'Finding' })).toHaveAttribute('aria-selected', 'true');
  await expect(review).toContainText('Sender is Supabase Auth, not SES');
  await expect(review).toContainText('New users wait on a blank screen');

  await review.getByRole('tab', { name: 'Agent prompt' }).click();
  await expect(review).toContainText('Redline adds the source job, run and report link below your prompt.');
  const editor = review.getByRole('textbox', { name: 'Agent prompt' });
  await expect(editor).toHaveValue(CONFIRMATION_PROMPT);
  await expect(review.locator('.m-fu-edited')).toBeHidden();
  const edited = CONFIRMATION_PROMPT + "\n- Check SES sandbox limits first; don't change the sender domain.";
  await editor.fill(edited);
  await expect(review.locator('.m-fu-edited')).toBeVisible();
  await expect.poll(() => inbox.requests.filter(r => r.method === 'PATCH').map(r => r.body.prompt).pop()).toBe(edited);

  await review.getByRole('button', { name: 'Reset to proposed' }).click();
  await expect(editor).toHaveValue(CONFIRMATION_PROMPT);
  await expect(review.locator('.m-fu-edited')).toBeHidden();
  expect(posts(inbox, '/fu-confirm-email/reset-prompt')).toHaveLength(1);

  await editor.fill(edited);
  await review.getByRole('textbox', { name: 'Note' }).fill('Check SES first.');
  await expect(review.getByRole('button', { name: 'Queue job · steve' })).toBeVisible();
  await review.getByRole('button', { name: 'Account' }).click();
  await page.getByRole('dialog', { name: 'Queue on…' }).getByRole('radio', { name: /katie/ }).check();
  await page.getByRole('dialog', { name: 'Queue on…' }).getByRole('button', { name: 'Use this account' }).click();
  await review.getByRole('button', { name: 'Queue job · katie' }).click();
  await expect(review).toBeHidden();
  expect(posts(inbox, '/fu-confirm-email/queue')[0].body).toEqual({ profile_id: 'toneclone-cc-katie', prompt: edited, note: 'Check SES first.', reviewed: true });
  await expect(page.locator('#m-snackbar')).toContainText('Queued on katie');
});

for (const status of [400, 409, 503]) {
  test(`failed review queue (${status}) keeps the edited prompt and note for retry`, async ({ page }) => {
    const { inbox } = await openInbox(page);
    let release;
    const pending = new Promise(resolve => { release = resolve; });
    inbox.beforeRequest = async ({path, json}) => {
      if (!path.endsWith('/queue')) return false;
      await pending;
      await json(status, {error: 'The selected account is unavailable'});
      return true;
    };
    await card(page, 'Confirmation email').getByRole('button', { name: /Review/ }).click();
    const review = page.locator('#m-fu-review');
    await review.getByRole('tab', { name: 'Agent prompt' }).click();
    const editor = review.getByRole('textbox', { name: 'Agent prompt' });
    const note = review.getByRole('textbox', { name: 'Note' });
    await editor.fill('Keep my revised execution instructions.');
    await note.fill('Keep my note as well.');
    await review.getByRole('button', { name: /Queue job/ }).click();
    await expect.poll(() => posts(inbox, '/fu-confirm-email/queue').length).toBe(1);
    await expect(review.getByRole('button', { name: /Queue job/ })).toBeDisabled();
    await expect(review.getByRole('button', { name: 'Back to inbox' })).toBeDisabled();
    await expect(review.getByRole('button', { name: 'Account' })).toBeDisabled();
    await expect(review.getByRole('button', { name: 'Reset to proposed' })).toBeDisabled();
    await expect(editor).toHaveAttribute('readonly', '');
    await expect(note).toHaveAttribute('readonly', '');
    await page.keyboard.press('Escape');
    await expect(review).toBeVisible();
    release();
    await expect(review.getByRole('alert')).toContainText('The selected account is unavailable');
    await expect(editor).toHaveValue('Keep my revised execution instructions.');
    await expect(note).toHaveValue('Keep my note as well.');
    await expect(review.getByRole('button', { name: /Queue job/ })).toBeEnabled();
    inbox.beforeRequest = undefined;
    await review.getByRole('button', { name: /Queue job/ }).click();
    await expect(review).toBeHidden();
    expect(posts(inbox, '/fu-confirm-email/queue').at(-1).body).toEqual({
      prompt: 'Keep my revised execution instructions.', note: 'Keep my note as well.', reviewed: true,
    });
  });
}

test('review queues the displayed original prompt after an earlier autosave finishes', async ({ page }) => {
  const { inbox } = await openInbox(page);
  let release;
  const saving = new Promise(resolve => { release = resolve; });
  inbox.beforeRequest = async ({method}) => {
    if (method === 'PATCH') await saving;
    return false;
  };
  await card(page, 'Confirmation email').getByRole('button', { name: /Review/ }).click();
  const review = page.locator('#m-fu-review');
  await review.getByRole('tab', { name: 'Agent prompt' }).click();
  const editor = review.getByRole('textbox', { name: 'Agent prompt' });
  await editor.fill('An older saved draft that must not run.');
  await expect.poll(() => inbox.requests.filter(r => r.method === 'PATCH').length).toBe(1);
  await editor.fill(CONFIRMATION_PROMPT);
  await review.getByRole('button', { name: /Queue job/ }).click();
  await expect(review.getByRole('button', { name: /Queue job/ })).toBeDisabled();
  expect(posts(inbox, '/fu-confirm-email/queue')).toHaveLength(0);
  release();
  await expect(review).toBeHidden();
  expect(posts(inbox, '/fu-confirm-email/queue')[0].body).toEqual({prompt: CONFIRMATION_PROMPT, reviewed: true});
  const queueIndex = inbox.requests.findIndex(r => r.path.endsWith('/queue'));
  expect(inbox.requests.slice(queueIndex + 1).filter(r => r.method === 'PATCH')).toHaveLength(0);
});

test('an empty review prompt never queues the earlier saved draft', async ({ page }) => {
  const { inbox } = await openInbox(page);
  await card(page, 'Confirmation email').getByRole('button', { name: /Review/ }).click();
  const review = page.locator('#m-fu-review');
  await review.getByRole('tab', { name: 'Agent prompt' }).click();
  const editor = review.getByRole('textbox', { name: 'Agent prompt' });
  await editor.fill('An earlier saved draft that must not run.');
  await expect.poll(() => inbox.items.find(item => item.id === 'fu-confirm-email').prompt).toBe('An earlier saved draft that must not run.');
  for (const blank of ['', '   \n  ']) {
    await editor.fill(blank);
    await review.getByRole('button', { name: /Queue job/ }).click();
    await expect(review.getByRole('alert')).toHaveText('Enter an agent prompt before queueing.');
    await expect(review).toBeVisible();
    await expect(editor).toHaveValue(blank);
    await expect(editor).toBeFocused();
    await expect(review.getByRole('button', { name: /Queue job/ })).toBeEnabled();
    expect(posts(inbox, '/fu-confirm-email/queue')).toHaveLength(0);
  }
});

test('review queue label distinguishes default multi-profile routing from an explicit account', async ({ page }) => {
  const { inbox } = await openInbox(page);
  inbox.targets.fallback_profile_ids = ['toneclone-cc-jon', 'toneclone-cc-katie'];
  await card(page, 'Confirmation email').getByRole('button', { name: /Review/ }).click();
  const review = page.locator('#m-fu-review');
  await expect(review.getByRole('button', { name: 'Queue job · any of 3 profiles', exact: true })).toBeVisible();
  await review.getByRole('button', { name: 'Account', exact: true }).click();
  const accounts = page.getByRole('dialog', { name: 'Queue on…' });
  await expect(accounts.locator('label').first().locator('small')).toHaveText('any of 3 profiles');
  await expect(accounts.locator('label').first()).not.toContainText('steve');
  await expect(accounts.locator('label').first()).not.toContainText('right now');
  await accounts.getByRole('radio', { name: /katie/ }).check();
  await accounts.getByRole('button', { name: 'Use this account' }).click();
  await expect(review.getByRole('button', { name: 'Queue job · katie', exact: true })).toBeVisible();
  await review.getByRole('button', { name: 'Account', exact: true }).click();
  await accounts.getByRole('radio', { name: /Any account with surplus/ }).check();
  await accounts.getByRole('button', { name: 'Use this account' }).click();
  await expect(review.getByRole('button', { name: 'Queue job · any of 3 profiles', exact: true })).toBeVisible();
});

test('default route errors take precedence over preferred and fallback account labels', async ({ page }) => {
  const { inbox } = await openInbox(page);
  inbox.targets.default_error = 'The default routing policy needs attention';
  inbox.targets.fallback_profile_ids = ['toneclone-cc-jon'];
  await card(page, 'Confirmation email').getByRole('button', { name: /Review/ }).click();
  const review = page.locator('#m-fu-review');
  await expect(review.getByRole('button', { name: 'Queue job · The default routing policy needs attention', exact: true })).toBeVisible();
  await review.getByRole('button', { name: 'Account', exact: true }).click();
  const account = page.getByRole('dialog', { name: 'Queue on…' }).locator('label').first();
  await expect(account.locator('small')).toHaveText('The default routing policy needs attention');
  await expect(account).not.toContainText('any of 2 profiles');
  await expect(account).not.toContainText('steve');
});

test('multi-profile queue feedback does not promise a pinned account', async ({ page }) => {
  const { inbox } = await openInbox(page);
  inbox.queueFallbacks = ['toneclone-cc-jon', 'toneclone-cc-katie'];
  await card(page, 'Confirmation email').getByRole('button', { name: 'Queue', exact: true }).click();
  await expect(page.locator('#m-snackbar-text')).toHaveText('Queued · any of 3 profiles');
  await page.getByRole('button', { name: 'Done', exact: true }).click();
  const done = card(page, 'Confirmation email');
  await expect(done.locator('.m-fu-status')).toHaveText('Queued');
  await expect(done).not.toContainText('Queued on');
});

test('a swipe right queues and a swipe left dismisses', async ({ page }) => {
  const { inbox } = await openInbox(page);
  const swipe = async (title, dx) => {
    const target = card(page, title);
    await expect(target).toBeVisible();
    await target.scrollIntoViewIfNeeded();
    // A queue response refreshes the cards. Resolve the live locator and read
    // its bounds in the same browser callback that dispatches the gesture,
    // rather than carrying a stale/null bounding box across that refresh.
    await target.evaluate((el, dx) => {
      const box = el.getBoundingClientRect();
      const y = box.y + 20, x0 = box.x + box.width / 2;
      const touch = x => new Touch({ identifier: 1, target: el, clientX: x, clientY: y });
      el.dispatchEvent(new TouchEvent('touchstart', { bubbles: true, touches: [touch(x0)], changedTouches: [touch(x0)] }));
      for (let i = 1; i <= 5; i++) el.dispatchEvent(new TouchEvent('touchmove', { bubbles: true, cancelable: true, touches: [touch(x0 + dx * i / 5)], changedTouches: [touch(x0 + dx * i / 5)] }));
      el.dispatchEvent(new TouchEvent('touchend', { bubbles: true, touches: [], changedTouches: [touch(x0 + dx)] }));
    }, dx);
  };
  await swipe('Tone preview spinner', 160);
  await expect.poll(() => posts(inbox, '/fu-tone-preview/queue').length).toBe(1);
  await expect(card(page, 'Tone preview spinner')).toHaveCount(0);
  await swipe('Welcome email copy', -160);
  await expect.poll(() => posts(inbox, '/fu-welcome-copy/dismiss').length).toBe(1);
});

test('the tab bar keeps Runs last and arrow keys reach Inbox', async ({ page }) => {
  await openInbox(page, { open: false });
  await page.locator('#m-tab-queue').focus();
  await page.keyboard.press('ArrowRight');
  await expect(page.locator('#m-tab-inbox')).toBeFocused();
  await expect(page.locator('#m-inbox-panel')).toBeVisible();
  await page.keyboard.press('End');
  await expect(page.locator('#m-tab-runs')).toBeFocused();
});

test('Mark read in the review header marks just that follow-up read', async ({ page }) => {
  const { inbox } = await openInbox(page);
  await card(page, 'Confirmation email').getByRole('button', { name: /Review/ }).click();
  const review = page.locator('#m-fu-review');
  await review.getByRole('button', { name: 'Mark read' }).click();
  await expect.poll(() => posts(inbox, '/v1/followups/read').pop()?.body).toEqual({ ids: ['fu-confirm-email'] });
  await expect(review.getByRole('button', { name: 'Mark read' })).toBeHidden();
  await expect(page.locator('#m-inbox-badge')).toHaveText('3');
  await review.getByRole('button', { name: 'Back to inbox' }).click();
  await expect(card(page, 'Confirmation email')).not.toHaveClass(/unread/);
  // Already-read items don't offer it.
  await card(page, 'CLI quickstart').getByRole('button', { name: /Review/ }).click();
  await expect(review.getByRole('button', { name: 'Mark read' })).toBeHidden();
});

test('the unread bar takes the severity colour', async ({ page }) => {
  await openInbox(page);
  const bar = title => card(page, title).evaluate(el => getComputedStyle(el, '::before').backgroundColor);
  const high = await bar('Confirmation email'), medium = await bar('"Create account"'), low = await bar('Tone preview spinner');
  expect(new Set([high, medium, low]).size).toBe(3);
});

test('the undo snackbar stays while touched or focused', async ({ page }) => {
  await openInbox(page);
  await card(page, 'Tone preview spinner').getByRole('button', { name: 'Dismiss' }).click();
  const snack = page.locator('#m-snackbar');
  await expect(snack).toBeVisible();
  await snack.getByRole('button', { name: 'Undo' }).focus();
  await page.clock.runFor(12000);
  await expect(snack).toBeVisible();
  await page.locator('#m-inbox-heading').focus();
  await page.clock.runFor(9000);
  await expect(snack).toBeHidden();
});

test('when review became required elsewhere, a one-tap Queue opens the review instead', async ({ page }) => {
  const { inbox } = await openInbox(page);
  inbox.settings.require_review = true;
  await card(page, 'Confirmation email').getByRole('button', { name: 'Queue', exact: true }).click();
  const review = page.locator('#m-fu-review');
  await expect(review).toBeVisible();
  await expect(review.getByRole('alert')).toContainText('Review is required before queueing');
  await review.getByRole('button', { name: /Queue job/ }).click();
  await expect(review).toBeHidden();
  expect(posts(inbox, '/fu-confirm-email/queue').pop().body).toMatchObject({ reviewed: true });
  await expect(page.locator('#m-snackbar-text')).toHaveText('Queued on steve');
  await expect(card(page, '"Create account"').getByRole('button', { name: 'Queue', exact: true })).toHaveCount(0);
});

// Pixel 9-sized captures for comparison with docs/design/followups/screenshots/04-mobile-push-macos.png.
test('captures the Inbox, account sheet and review screen', async ({ page }, testInfo) => {
  const dir = process.env.REDLINE_MOBILE_PROOF_DIR;
  test.skip(!dir || testInfo.project.name !== 'mobile', 'REDLINE_MOBILE_PROOF_DIR is not set');
  fs.mkdirSync(dir, { recursive: true });
  await page.emulateMedia({ reducedMotion: 'reduce', colorScheme: 'dark' });
  await openInbox(page);
  await page.screenshot({ path: path.join(dir, 'mobile-inbox.png') });
  await card(page, 'Confirmation email').getByRole('button', { name: 'Choose account' }).click();
  await expect(page.getByRole('dialog', { name: 'Queue on…' })).toBeVisible();
  await page.screenshot({ path: path.join(dir, 'mobile-inbox-account-sheet.png') });
  await page.getByRole('dialog', { name: 'Queue on…' }).getByRole('button', { name: 'Cancel' }).click();
  await card(page, 'Confirmation email').getByRole('button', { name: /Review/ }).click();
  await page.screenshot({ path: path.join(dir, 'mobile-inbox-review-finding.png') });
  await page.locator('#m-fu-review').getByRole('tab', { name: 'Agent prompt' }).click();
  await page.locator('#m-fu-review').getByRole('textbox', { name: 'Agent prompt' }).fill(CONFIRMATION_PROMPT + "\n- Check SES sandbox limits first; don't change the sender domain.");
  await page.screenshot({ path: path.join(dir, 'mobile-inbox-review-prompt.png') });
  await page.locator('#m-fu-review').getByRole('button', { name: /Queue job/ }).click();
  await page.screenshot({ path: path.join(dir, 'mobile-inbox-undo.png') });
});

test('touch-only snackbar expires after a tap ends without focus inside it', async ({ page }, testInfo) => {
  test.skip(!testInfo.project.use.hasTouch, 'Requires a touch-only viewport');
  await openInbox(page);
  await card(page, 'Tone preview spinner').getByRole('button', { name: 'Dismiss' }).tap();
  const snack = page.locator('#m-snackbar');
  await expect(snack).toBeVisible();
  await page.locator('#m-snackbar-text').tap();
  await expect.poll(() => snack.evaluate(el => el.contains(document.activeElement))).toBe(false);
  await page.clock.runFor(9000);
  await expect(snack).toBeHidden();
});

test('snackbar stays during a held touch and expires after cancellation', async ({ page }, testInfo) => {
  test.skip(!testInfo.project.use.hasTouch, 'Requires a touch-only viewport');
  await openInbox(page);
  await card(page, 'Tone preview spinner').getByRole('button', { name: 'Dismiss' }).tap();
  const snack=page.locator('#m-snackbar');
  await expect(snack).toBeVisible();
  const box=await page.locator('#m-snackbar-text').boundingBox();
  const cdp=await page.context().newCDPSession(page);
  await cdp.send('Input.dispatchTouchEvent',{type:'touchStart',touchPoints:[{x:box.x+10,y:box.y+10}]});
  // A focus transition during the touch must not restart the timeout.
  await snack.getByRole('button',{name:'Undo'}).focus();
  await page.locator('#m-inbox-heading').focus();
  await page.clock.runFor(12000);
  await expect(snack).toBeVisible();
  await cdp.send('Input.dispatchTouchEvent',{type:'touchCancel',touchPoints:[]});
  await page.clock.runFor(9000);
  await expect(snack).toBeHidden();
});

test('mouse hover still keeps the snackbar available', async ({ page }, testInfo) => {
  test.skip(testInfo.project.use.hasTouch, 'Requires a hover-capable viewport');
  await openInbox(page);
  await card(page, 'Tone preview spinner').getByRole('button', { name: 'Dismiss' }).click();
  const snack=page.locator('#m-snackbar');
  await snack.hover();
  await page.clock.runFor(12000);
  await expect(snack).toBeVisible();
  await page.mouse.move(0,0);
  await page.clock.runFor(9000);
  await expect(snack).toBeHidden();
});
