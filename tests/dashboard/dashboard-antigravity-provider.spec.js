const { test, expect } = require('@playwright/test');
const { loadDashboard, dashboardFixture, profileOptionsFixture } = require('./harness');

// Antigravity accounts run jobs through the agy CLI, one account per model
// group. The profile form offers agy, and only the models from the selected
// account's group, never "harness decides". Synthetic fixtures.

function antigravityAccount(id, pool) {
  return {
    id, provider: 'antigravity', antigravity_pool: pool, policy: 'standard', policy_source: 'global',
    default_policy: 'standard', max_concurrent_runs: 1, active_runs: 0, usage_source: { active: 'native' },
    latest_decision: { decision: 'WAIT', policy: 'standard', mode: 'pace_threshold', reason: 'no pace threshold matched' },
  };
}

function withAgyHarness() {
  const options = profileOptionsFixture();
  options.harnesses.splice(3, 0, {
    id: 'antigravity', label: 'Antigravity CLI', installed: true, version: '1.5.30', authentication: 'authenticated',
    models: { antigravity: [
      { id: 'gemini-4-neon-medium', label: 'Gemini 4 Neon (Medium)', source: 'agy_cli' },
      { id: 'gemini-4-hydrogen-low', label: 'Gemini 4 Hydrogen (Low)', source: 'agy_cli' },
      { id: 'claude-opus-5-5-high', label: 'Claude Opus 5.5 (High)', source: 'agy_cli' },
    ] },
  });
  return options;
}

test.describe('Antigravity profiles (desktop)', () => {
  test.skip(({ isMobile }) => isMobile, 'desktop dashboard');

  test('offers agy and only the models from the account\'s group', async ({ page }) => {
    const dashboard = dashboardFixture();
    dashboard.providers.push(antigravityAccount('antigravity-gemini', 'gemini'), antigravityAccount('antigravity-partner', 'partner'));
    await loadDashboard(page, { dashboard, profileOptions: withAgyHarness() });
    await page.getByRole('button', { name: 'Profiles' }).click();

    await page.locator('#profile-provider').selectOption('antigravity-gemini');
    await expect(page.locator('#profile-harness')).toHaveValue('antigravity');
    const gemini = await page.locator('#profile-model-choice option').evaluateAll(options => options.map(option => option.value));
    expect(gemini).toEqual(expect.arrayContaining(['gemini-4-neon-medium', 'gemini-4-hydrogen-low']));
    expect(gemini).not.toContain('claude-opus-5-5-high');
    expect(gemini).not.toContain('default');

    await page.locator('#profile-provider').selectOption('antigravity-partner');
    await page.locator('#profile-harness').selectOption('antigravity');
    const partner = await page.locator('#profile-model-choice option').evaluateAll(options => options.map(option => option.value));
    expect(partner).toContain('claude-opus-5-5-high');
    expect(partner).not.toContain('gemini-4-neon-medium');
    expect(partner).not.toContain('default');
  });

  test('never labels a runnable Antigravity account as monitoring only', async ({ page }) => {
    const dashboard = dashboardFixture();
    dashboard.providers.push(antigravityAccount('antigravity-gemini', 'gemini'));
    await loadDashboard(page, { dashboard, profileOptions: withAgyHarness() });
    await expect(page.locator('body')).not.toContainText('Monitoring only');
  });
});
