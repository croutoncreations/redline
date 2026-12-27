// Settings > Accounts: list, add, rename, switch off and on, and remove.
const { test, expect } = require('@playwright/test');
const { loadDashboard, dashboardFixture } = require('./harness');

function accountsFixture() {
  return [
    { id: 'claude-main', provider: 'claude', label: 'Personal', origin: 'managed', disabled: false, running: true, status: 'ok', sign_in: 'Sign in with claude auth login.' },
    { id: 'claude-old', provider: 'claude', label: '', origin: 'managed', disabled: true, running: false, sign_in: 'Sign in.' },
    { id: 'codex-main', provider: 'codex', label: '', origin: 'config', disabled: false, running: true, status: 'signed_out', last_error: 'Codex is signed out', sign_in: 'Sign in with codex login.' },
  ];
}

async function openSettings(page, options = {}) {
  const state = await loadDashboard(page, { newLayout: test.info().project.name === 'queue', accounts: accountsFixture(), ...options });
  await page.locator('#settings').click();
  await expect(page.locator('[data-settings-account]')).toHaveCount(state.accounts.length);
  return state;
}
const row = (page, id) => page.locator(`[data-settings-account="${id}"]`);
const changes = state => state.requests.filter(request => request.path.startsWith('/v1/accounts'));

test('lists every account with its state', async ({ page }) => {
  await openSettings(page);
  await expect(row(page, 'claude-main')).toContainText('Personal');
  await expect(row(page, 'claude-main')).toContainText('claude-main');
  await expect(row(page, 'claude-main')).toContainText('On');
  await expect(row(page, 'claude-old')).toContainText('Off');
  await expect(row(page, 'codex-main')).toContainText('Signed out');
  await expect(page.locator('#account-settings-note')).toBeHidden();
  await expect(page.locator('#account-search')).toBeHidden();
});

test('renames an account and shows why a name was refused', async ({ page }) => {
  const state = await openSettings(page);
  const dialog = page.locator('#account-dialog');
  await row(page, 'claude-main').click();
  await dialog.getByLabel('Name').fill('me@example.invalid');
  await dialog.getByRole('button', { name: 'Save' }).click();
  await expect(dialog.locator('#account-form-error')).toContainText("must not contain '@'");
  await dialog.getByLabel('Name').fill('Home');
  await dialog.getByRole('button', { name: 'Save' }).click();
  await expect(dialog).toBeHidden();
  await expect(row(page, 'claude-main')).toContainText('Home');
  expect(changes(state).at(-1)).toEqual({ method: 'PATCH', path: '/v1/accounts/claude-main', body: { label: 'Home' } });
});

test('warns before switching off an account that uses resets automatically', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.providers.find(item => item.id === 'claude-main').banked_reset_settings = {
    on_expiry: 'redeem', redeem_lead: '1h', remind_before: [], source: 'config', automatic_available: true, reminders_enabled: true,
  };
  const state = await openSettings(page, { dashboard });
  const dialog = page.locator('#account-dialog');
  await row(page, 'claude-main').click();
  await dialog.getByRole('button', { name: 'Turn off…' }).click();
  await expect(dialog.locator('#account-confirm')).toContainText('will expire unused');
  await dialog.getByRole('button', { name: 'Keep it' }).click();
  await expect(dialog.locator('#account-confirm')).toBeHidden();
  await expect(dialog.getByRole('button', { name: 'Turn off…' })).toBeFocused();
  expect(changes(state)).toHaveLength(0);
  await dialog.getByRole('button', { name: 'Remove…' }).click();
  await expect(dialog.locator('#account-confirm')).toContainText('will expire unused');
  await dialog.getByRole('button', { name: 'Keep it' }).click();
  await dialog.getByRole('button', { name: 'Turn off…' }).click();
  await dialog.locator('#account-confirm-yes').click();
  await expect(row(page, 'claude-main')).toContainText('Off');
  await expect(row(page, 'claude-main')).toBeFocused();
  expect(changes(state).at(-1).body).toEqual({ disabled: true });

  await row(page, 'claude-main').click();
  await dialog.getByRole('button', { name: 'Turn on' }).click();
  await expect(row(page, 'claude-main')).toContainText('On');
  expect(changes(state).at(-1).body).toEqual({ disabled: false });
});

test('removes an account after confirming, and shows a refusal', async ({ page }) => {
  const state = await openSettings(page, { accountInUse: 'claude-main' });
  const dialog = page.locator('#account-dialog');
  await row(page, 'claude-main').click();
  await dialog.getByRole('button', { name: 'Remove…' }).click();
  await dialog.getByRole('button', { name: 'Remove account' }).click();
  await expect(dialog.locator('#account-form-error')).toContainText('used by execution profiles');
  await expect(dialog.getByRole('button', { name: 'Remove…' })).toBeFocused();
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await row(page, 'claude-old').click();
  await dialog.getByRole('button', { name: 'Remove…' }).click();
  await dialog.getByRole('button', { name: 'Remove account' }).click();
  await expect(row(page, 'claude-old')).toHaveCount(0);
  await expect(page.locator('#add-account')).toBeFocused();
  expect(changes(state).at(-1)).toEqual({ method: 'DELETE', path: '/v1/accounts/claude-old' });
});

test('adds an account from an OpenUsage card', async ({ page }) => {
  const state = await openSettings(page, { accountCards: [
    { id: 'claude', plan: 'Max', linked_account: 'claude-main' },
    { id: 'claude@ab12cd34', plan: 'Team' }, { id: 'claude@00ff00ff', linked_account: 'claude-old' },
  ] });
  const dialog = page.locator('#account-dialog');
  await page.getByRole('button', { name: 'Add account…' }).click();
  await expect(dialog.locator('#account-card option')).toHaveCount(3);
  await expect(dialog.locator('#account-card option[value="claude@00ff00ff"]')).toHaveJSProperty('disabled', true);
  await expect(dialog.getByRole('button', { name: 'Remove…' })).toBeHidden();
  await dialog.getByRole('button', { name: 'Add account' }).click();
  await expect(dialog.locator('#account-form-error')).toContainText('Enter an ID');
  await dialog.locator('#account-card').selectOption('claude@ab12cd34');
  await dialog.locator('#account-label').fill('Work');
  await dialog.locator('#account-id').fill('claude-work');
  await dialog.getByRole('button', { name: 'Add account' }).click();
  await expect(row(page, 'claude-work')).toContainText('Work');
  expect(changes(state).at(-1).body).toEqual({
    id: 'claude-work', provider: 'claude', label: 'Work', openusage_card: 'claude@ab12cd34', usage_source: 'openusage',
  });
});

test('an account still in the config file is view only', async ({ page }) => {
  await openSettings(page);
  const dialog = page.locator('#account-dialog');
  await row(page, 'codex-main').click();
  await expect(dialog.locator('#account-form-error')).toContainText('View only');
  await expect(dialog.getByLabel('Name')).toBeDisabled();
  for (const name of ['Save', 'Turn off…', 'Remove…']) await expect(dialog.getByRole('button', { name })).toBeHidden();
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await row(page, 'claude-main').click();
  await expect(dialog.getByLabel('Name')).toBeEnabled();
});

test('fits a phone-width window', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 700 });
  await openSettings(page);
  await page.getByRole('button', { name: 'Add account…' }).click();
  const overflow = await page.locator('#account-dialog').evaluate(node => node.scrollWidth - node.clientWidth);
  expect(overflow).toBeLessThanOrEqual(0);
});

test('Usage opens searchable settings and the selected account directly', async ({ page }) => {
  test.skip(test.info().project.name !== 'queue');
  const accounts = accountsFixture();
  for (let i = 0; i < 8; i++) accounts.push({ ...accounts[1], id: 'work-' + i });
  await loadDashboard(page, { newLayout: true, accounts });
  await page.click('#manageAccounts');
  const search = page.getByRole('searchbox', { name: 'Search accounts' });
  await expect(search).toBeFocused();
  for (const query of ['PERSONAL', 'claude-main', 'codex']) {
    await search.fill(query);
    await expect(page.locator('[data-settings-account]:visible')).toHaveCount(1);
  }
  await search.fill('missing');
  await expect(page.locator('#accounts-empty')).toBeVisible();
  await search.fill('work-7');
  await search.press('Enter');
  await expect(row(page, 'work-7')).toBeFocused();
  await page.keyboard.press('Enter');
  await page.fill('#account-label', 'Business');
  await page.click('#save-account');
  await expect(search).toHaveValue('work-7');
  await expect(row(page, 'work-7')).toContainText('Business');
  await page.keyboard.press('Escape');
  await page.click('[data-account="claude-main"]');
  await page.click('#manageAccount');
  await expect(page.locator('#account-label')).toHaveValue('Personal');
  await page.fill('#account-label', 'Home');
  await page.locator('#account-dialog').getByRole('button', { name: 'Save' }).click();
  await expect(row(page, 'claude-main')).toBeFocused();
  await expect(row(page, 'claude-main')).toContainText('Home');
  await page.keyboard.press('Escape');
  await expect(page.locator('[data-account="claude-main"]')).toBeFocused();
});

test('Mac alerts save per switch, revert on error and stay separate from account search', async ({ page }) => {
  const dashboard = dashboardFixture();
  dashboard.mac_alerts = true;
  await page.setViewportSize({ width: 375, height: 740 });
  const state = await openSettings(page, { dashboard });
  const tab = page.locator('[aria-controls=notification-settings]');
  await tab.click();
  await expect(page.locator('#account-settings')).toBeHidden();
  await expect(page.getByRole('switch')).toHaveCount(8);
  const failed = page.getByRole('switch', { name: 'Job failures' });
  await expect(failed).toBeChecked();
  await failed.click();
  await expect.poll(() => state.alerts.job_failed).toBe(false);
  await page.click('[aria-controls=account-settings]');
  await tab.click();
  await expect(failed).not.toBeChecked();
  state.alertError = 'Local session required';
  await failed.click();
  await expect(page.locator('#alert-feedback')).toHaveText(state.alertError);
  await expect(failed).not.toBeChecked();
  expect(await page.locator('#settings-dialog').evaluate(d => d.scrollWidth - d.clientWidth)).toBe(0);
  await expect(page.locator('link[rel=icon]')).toHaveAttribute('href','/assets/speedometer.svg');
});

test('Mac alerts reconcile lost responses and hide unknown values until reloaded', async ({page}) => {
  const dashboard = dashboardFixture();
  dashboard.mac_alerts = true;
  const state = await openSettings(page, {dashboard});
  await page.click('[aria-controls=notification-settings]');
  const failed = page.getByRole('switch', {name:'Job failures'});
  await expect(failed).toBeChecked();
  await page.route('**/notifications/mac', route => {
    state.alerts.job_failed = route.request().postDataJSON().enabled;
    return route.abort();
  }, {times:1});
  await failed.click();
  await expect(page.locator('#alert-feedback')).toContainText('Your change is in effect');
  await expect(failed).not.toBeChecked();
  await page.route('**/notifications/mac', route => route.abort(), {times:2});
  await failed.click();
  await expect(page.getByRole('switch')).toHaveCount(0);
  await page.getByRole('button', {name:'Reload preferences'}).click();
  await expect(failed).not.toBeChecked();
});
