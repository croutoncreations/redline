const { expect } = require("@playwright/test");
const fs = require('node:fs');
const path = require('node:path');

const dashboardRoot = path.join(__dirname, '..', '..', 'internal', 'api', 'dashboard');
const assets = {
  '/assets/blend.js': [fs.readFileSync(path.join(dashboardRoot, 'blend.js')), 'text/javascript'],
  '/assets/capacity.js': [fs.readFileSync(path.join(dashboardRoot, 'capacity.js')), 'text/javascript'],
  '/assets/resets.js': [fs.readFileSync(path.join(dashboardRoot, 'resets.js')), 'text/javascript'],
  '/assets/resets.css': [fs.readFileSync(path.join(dashboardRoot, 'resets.css')), 'text/css'],
  '/assets/blend.css': [fs.readFileSync(path.join(dashboardRoot, 'blend.css')), 'text/css'],
  '/': [fs.readFileSync(path.join(dashboardRoot, 'index.html')), 'text/html'],
  '/efficiency': [fs.readFileSync(path.join(dashboardRoot, 'index.html')), 'text/html'],
  '/assets/efficiency.js': [fs.readFileSync(path.join(dashboardRoot, 'efficiency.js')), 'text/javascript'],
  '/assets/efficiency.css': [fs.readFileSync(path.join(dashboardRoot, 'efficiency.css')), 'text/css'],
  '/assets/dashboard.js': [fs.readFileSync(path.join(dashboardRoot, 'dashboard.js')), 'text/javascript'],
  '/assets/dashboard.css': [fs.readFileSync(path.join(dashboardRoot, 'dashboard.css')), 'text/css'],
  '/assets/claude.svg': [fs.readFileSync(path.join(dashboardRoot, 'claude.svg')), 'image/svg+xml'],
  '/assets/speedometer.svg': [fs.readFileSync(path.join(dashboardRoot, 'speedometer.svg')), 'image/svg+xml'],
  '/assets/codex.svg': [fs.readFileSync(path.join(dashboardRoot, 'codex.svg')), 'image/svg+xml'],
  '/m': [fs.readFileSync(path.join(dashboardRoot, 'mobile.html')), 'text/html'],
  '/pair': [fs.readFileSync(path.join(dashboardRoot, 'pair.html')), 'text/html'],
  '/assets/mobile/mobile.css': [fs.readFileSync(path.join(dashboardRoot, 'mobile.css')), 'text/css'],
  '/assets/mobile/mobile.js': [fs.readFileSync(path.join(dashboardRoot, 'mobile.js')), 'text/javascript'],
  '/assets/mobile/pair.js': [fs.readFileSync(path.join(dashboardRoot, 'pair.js')), 'text/javascript'],
  '/assets/mobile/manifest.webmanifest': [fs.readFileSync(path.join(dashboardRoot, 'manifest.webmanifest')), 'application/manifest+json'],
  '/sw.js': [fs.readFileSync(path.join(dashboardRoot, 'sw.js')), 'text/javascript'],
  '/assets/mobile/icon-192.png': [fs.readFileSync(path.join(dashboardRoot, 'icon-192.png')), 'image/png'],
  '/assets/mobile/icon-512.png': [fs.readFileSync(path.join(dashboardRoot, 'icon-512.png')), 'image/png'],
};

const FIXTURE_NOW = '2026-07-20T19:00:00Z';

function dashboardFixture() {
  const observed = FIXTURE_NOW;
  const observedMs = new Date(observed).getTime();
  const claudeTrigger = new Date(observedMs + 2 * 60 * 60 * 1000).toISOString();
  const codexTrigger = new Date(observedMs + 24 * 60 * 60 * 1000).toISOString();
  return {
    generated_at: observed,
    active_policy: 'standard',
    policies: {
      late: { trigger_margin: .04, rolling_reserve: .40, pace_thresholds: [{ time_remaining: '24h', min_weekly_remaining: .80 }] },
      standard: { trigger_margin: .02, rolling_reserve: .25, pace_thresholds: [{ time_remaining: '72h', min_weekly_remaining: .50 }] },
    },
    health: { status: 'degraded', window: '24h', active_runs: 0, dispatch_attempts: 8, dispatch_errors: 1 },
    scheduler: { enabled: true, next_cycle_at: '2026-07-20T19:05:00Z' },
    usage_monitor: { enabled: true, next_cycle_at: '2026-07-20T19:05:00Z' },
    providers: [
      { id: 'claude-main', provider: 'claude', policy: 'standard', policy_source: 'global', default_policy: 'standard', max_concurrent_runs: 1, active_runs: 0, usage_source: { active: 'native', last_error: 'OpenUsage unavailable; using native collection' }, latest_decision: { decision: 'WAIT', policy: 'standard', mode: 'window_slots', reason: 'no actionable weekly overflow', overflow: .01, rolling_dispatchable: .37, pace_gap: .08, projected_trigger_at: claudeTrigger, projection_basis: 'Assumes weekly usage stays unchanged.' }, snapshot: { provider: 'claude', observed_at: observed, short: { remaining: 0.62, resets_at: '2026-07-20T23:00:00Z' }, weekly: { remaining: 0.53, resets_at: '2026-07-24T19:00:00Z' }, allowances: [{ key: 'model:fable:weekly', source_label: 'Fable', scope: 'model', role: 'weekly', remaining: 1, resets_at: '2026-07-24T19:00:00Z', period_duration_seconds: 604800, reset_inferred: true }] } },
      { id: 'codex-main', provider: 'codex', policy: 'standard', policy_source: 'global', default_policy: 'standard', max_concurrent_runs: 2, active_runs: 1, pool_concurrency: { weekly: 2 }, active_pool_claims: { weekly: 1 }, usage_source: { active: 'openusage' }, latest_decision: { decision: 'WAIT', policy: 'standard', mode: 'pace_threshold', reason: 'no pace threshold matched', pace_gap: .08, projected_trigger_at: codexTrigger, projection_basis: 'Assumes weekly usage stays unchanged.' }, snapshot: { provider: 'codex', observed_at: observed, weekly: { remaining: 0.47, resets_at: '2026-07-25T19:00:00Z' }, allowances: [] } },
    ],
    tasks: [{ id: 'audit-auth', name: 'Audit authentication', priority: 70, type: 'recurring', state: 'queued', enabled: true, execution_profile_id: 'codex-devx', provider_account_id: 'codex-main', harness_type: 'codex-cli', model: 'gpt-5.5', workspace_provider: 'devx', min_interval: 86400000000000, require_repo_change: true, dispatch_tier: 'well_behind' }],
    unread_runs: 1,
    runs: [{ id: 'run-1', task_id: 'audit-auth', provider_account_id: 'codex-main', state: 'completed', started_at: observed, completed_at: observed, summary: 'Opened a focused authentication fix.', outcome: 'changes_proposed', actual_provider: 'openai-codex', actual_model: 'gpt-5.6-sol', artifacts: [{ type: 'pull_request', label: 'PR #42', url: 'https://github.com/acme/redline/pull/42' }] }],
    attempts: [{ id: 1, provider_account_id: 'codex-main', outcome: 'error', error: 'temporary usage source timeout', completed_at: observed }],
  };
}

// Shape served by GET /v1/dashboard as cursor_usage. Values mirror the
// sanitized OpenUsage snapshot used by the Go tests; times are shifted so the
// report is fresh at FIXTURE_NOW. Synthetic, not live quota.
function cursorUsageFixture() {
  return {
    id: 'cursor', label: 'Cursor', plan: 'Pro', source: 'openusage',
    fetched_at: '2026-07-20T18:58:00Z', expires_at: '2026-07-20T19:03:00Z', stale: false,
    meters: [
      { key: 'autoUsage', label: 'Cursor Models', group: 'monthly', unit: 'percent', used: 0, limit: 100, resets_at: '2026-08-02T04:16:45Z', window_seconds: 2592000 },
      { key: 'apiUsage', label: 'Other Models', group: 'monthly', unit: 'percent', used: 100, limit: 100, resets_at: '2026-08-02T04:16:45Z', window_seconds: 2592000 },
      { key: 'grokBot', label: 'Grok Bot', group: 'weekly', unit: 'percent', used: 58.008217, limit: 100, resets_at: '2026-07-23T04:22:34.248Z', window_seconds: 604800 },
    ],
    balances: [{ key: 'credits', label: 'Credits', unit: 'usd', available: 22.23 }],
  };
}

// A provider: cursor account as /v1/dashboard serves it: the account window is
// the monthly subscription (period_seconds a month) and each pool is a
// model-scoped monthly allowance. Synthetic values.
function cursorProviderFixture() {
  const reset = '2026-08-02T04:16:45Z';
  return {
    id: 'cursor-main', provider: 'cursor', policy: 'standard', policy_source: 'global', default_policy: 'standard',
    max_concurrent_runs: 1, active_runs: 0, usage_source: { active: 'openusage' },
    latest_decision: { decision: 'WAIT', policy: 'standard', mode: 'pace_threshold', reason: 'no pace threshold matched', pace_gap: .04 },
    snapshot: {
      provider: 'cursor', observed_at: FIXTURE_NOW, source: 'openusage',
      weekly: { remaining: 0.95, resets_at: reset, period_seconds: 2592000 },
      allowances: [
        { key: 'model:cursor_models:monthly', source_label: 'Cursor Models', scope: 'model', role: 'monthly', remaining: 1, resets_at: reset, period_duration_seconds: 2592000 },
        { key: 'model:other_models:monthly', source_label: 'Other Models', scope: 'model', role: 'monthly', remaining: 0, resets_at: reset, period_duration_seconds: 2592000 },
      ],
    },
  };
}

// A provider: openai-api-credits account as /v1/dashboard serves it: the
// promotional balance mirrored as the account window, and the dollar detail
// under snapshot.credits. $62.40 of a $100 grant left, expiring in 2d5h,
// plus $7.25 of paid credit. Synthetic values; no real org, key or email.
function apiCreditsProviderFixture() {
  const observedMs = new Date(FIXTURE_NOW).getTime();
  const expiry = new Date(observedMs + (2 * 24 + 5) * 3600 * 1000).toISOString();
  const start = new Date(observedMs + (2 * 24 + 5 - 30 * 24) * 3600 * 1000).toISOString();
  const rechargeStart = new Date(observedMs - 40 * 86400 * 1000).toISOString();
  const rechargeExpiry = new Date(observedMs + 325 * 86400 * 1000).toISOString();
  // Sampled a minute before the frozen clock, so it reads "1 min ago", never
  // a sample from the future.
  const creditsObservedAt = new Date(observedMs - 60 * 1000).toISOString();
  return {
    id: 'credits-main', provider: 'openai-api-credits', label: 'Linked org', account_status: 'ok',
    policy: 'standard', policy_source: 'global', default_policy: 'standard',
    max_concurrent_runs: 1, active_runs: 0, usage_source: { active: 'native' },
    latest_decision: { decision: 'RUN', policy: 'standard', mode: 'api_credits', unlocked_tier: 'firesale', pace_gap: .55,
      reason: '$62.40 of promotional credit expires in 2 days; running queued work before it lapses' },
    snapshot: {
      provider: 'openai-api-credits', observed_at: creditsObservedAt, source: 'native',
      weekly: { remaining: 0.624, resets_at: expiry, period_seconds: 2592000 },
      allowances: [{ key: 'weekly', source_label: 'Weekly', scope: 'account', role: 'weekly', remaining: 0.624, resets_at: expiry, period_duration_seconds: 2592000 }],
      credits: {
        promo_remaining: 62.4, promo_granted: 100, next_expiring: 62.4, effective_at: start, expires_at: expiry,
        paid_available: 7.25, min_promo_balance: 5, pacing: 'firesale', firesale_window_seconds: 259200,
        grants: [
          { kind: 'promo', amount: 100, remaining: 62.4, effective_at: start, expires_at: expiry },
          { kind: 'auto_recharge', amount: 10, remaining: 7.25, effective_at: rechargeStart, expires_at: rechargeExpiry },
        ],
      },
    },
  };
}

// The same account once every promotional grant is spent: no account window,
// only the paid credit that is never scheduled.
function apiCreditsNoPromoFixture() {
  const item = apiCreditsProviderFixture();
  const paid = item.snapshot.credits.grants[1];
  item.latest_decision = { decision: 'WAIT', policy: 'standard', mode: 'api_credits', reason: 'no promotional API credit is available' };
  item.snapshot = {
    provider: 'openai-api-credits', observed_at: item.snapshot.observed_at, source: 'native', weekly_unavailable: true,
    credits: { promo_remaining: 0, promo_granted: 0, next_expiring: 0, paid_available: 7.25, min_promo_balance: 5,
      pacing: 'firesale', firesale_window_seconds: 259200, grants: [paid] },
  };
  return item;
}

// A provider: anthropic-api-credits account (Claude subscription API credit
// in a linked Claude Console organization), shaped exactly like the OpenAI
// one: $62.40 of a $100 subscription credit left, plus $7.25 purchased.
// Synthetic values; no real org, key or email.
function claudeCreditsProviderFixture() {
  const item = apiCreditsProviderFixture();
  item.id = 'claude-credits'; item.provider = 'anthropic-api-credits'; item.label = 'Console org';
  item.snapshot.provider = 'anthropic-api-credits';
  item.snapshot.credits.grants[1] = { ...item.snapshot.credits.grants[1], kind: 'purchase', amount: 10, expires_at: undefined };
  return item;
}

// GET /v1/metrics/efficiency, built the way internal/efficiency builds it:
// windows are filtered by range and the early-reset setting, then summed per
// account and per group. Synthetic labels and values; deterministic.
//   accounts: 1 | 2 | 8 (8 = seven weekly accounts plus one monthly Cursor)
//   redlineNull: every Redline share unknown (uncalibrated)
//   empty: no completed windows yet
const EFFICIENCY_ACCOUNTS = [
  // Invented values. Claude · main's last window is used 54%, lost 46%, Redline 5%.
  { id: 'claude-main', label: 'Claude · main', provider: 'claude', count: 20, mean: .7, last: { used: .54, redline: .05 }, redline: true, end: '2026-07-17T15:00:00Z' },
  { id: 'codex-main', label: 'Codex · main', provider: 'codex', count: 30, mean: .74, earlyEvery: 3, last: { used: .96, redline: .3, early: true }, redline: true, end: '2026-07-18T09:20:00Z' },
  { id: 'claude-alpha', label: 'Alpha', provider: 'claude', count: 6, mean: .72, last: { used: .71 }, end: '2026-07-16T20:00:00Z' },
  { id: 'claude-bravo', label: 'Bravo', provider: 'claude', count: 5, mean: .6, last: { used: .62 }, end: '2026-07-13T06:00:00Z' },
  { id: 'claude-charlie', label: 'Charlie', provider: 'claude', count: 8, mean: .5, last: { used: 1 }, end: '2026-07-15T02:00:00Z' },
  { id: 'claude-delta', label: 'Delta', provider: 'claude', count: 5, mean: .4, last: { used: .45 }, end: '2026-07-15T06:00:00Z' },
  { id: 'claude-echo', label: 'Echo', provider: 'claude', count: 6, mean: .55, last: { used: .3 }, end: '2026-07-18T11:00:00Z' },
  { id: 'cursor-main', label: 'Cursor', provider: 'cursor', monthly: true, count: 4, mean: .2, last: { used: .22 }, end: '2026-07-02T08:00:00Z' },
];

function efficiencyFixture(options = {}) {
  const { accounts = 8, range = 'last', excludeEarly = false, redlineNull = false, empty = false, end: endOverride } = options;
  const report = { range: range || 'last', exclude_early: excludeEarly, groups: [] };
  if (empty) return report;
  const day = 864e5, now = new Date(FIXTURE_NOW).getTime();
  // "4" and "12" count each account's own windows: weeks, or months for monthly accounts.
  const count = { 4: 4, 12: 12 }[range] || 0;
  const sinceFor = monthly => !count ? 0 : monthly ? new Date(now).setUTCMonth(new Date(now).getUTCMonth() - count) : now - count * 7 * day;
  const chosen = accounts === 1 ? EFFICIENCY_ACCOUNTS.slice(0, 1) : accounts === 2 ? EFFICIENCY_ACCOUNTS.slice(0, 2) : EFFICIENCY_ACCOUNTS;
  const round = (value) => Math.round(value * 1000) / 1000;
  const groups = { weekly: [], monthly: [] };
  for (const [index, spec] of chosen.entries()) {
    let seed = 7 + index * 101;
    const random = () => { seed = (seed * 16807) % 2147483647; return seed / 2147483647; };
    const windows = [];
    // `end` moves the first account's last window (time-zone tests).
    let end = new Date(index === 0 && endOverride ? endOverride : spec.end).getTime();
    for (let i = 0; i < spec.count; i++) {
      const last = i === 0;
      const early = last ? Boolean(spec.last.early) : Boolean(spec.earlyEvery && i % spec.earlyEvery === 1);
      const length = spec.monthly ? 30 * day : early ? (1 + Math.floor(random() * 4)) * day : 7 * day;
      const used = last ? spec.last.used : round(Math.min(1, Math.max(.05, spec.mean + (random() - .5) * .6)));
      const redline = redlineNull || !spec.redline ? null : last ? spec.last.redline : round(Math.min(used, random() * .15));
      windows.unshift({ started_at: new Date(end - length).toISOString(), ended_at: new Date(end).toISOString(), kind: early ? 'early' : 'scheduled',
        used, lost: round(1 - used), redline, redline_runs: redline ? Math.round(redline * 200) : 0 });
      end -= length + (early ? 0 : 3600e3);
      // A gap in tracking, like a machine that was off for a couple of weeks.
      if (i === Math.floor(spec.count * .7)) end -= 14 * day;
    }
    let kept = windows.filter(window => !(excludeEarly && window.kind === 'early') && new Date(window.ended_at).getTime() >= sinceFor(spec.monthly));
    if (!kept.length) continue;
    if ((range || 'last') === 'last') kept = kept.slice(-1);
    const lastWindow = { ...kept[kept.length - 1] };
    const start = new Date(lastWindow.started_at).getTime(), stop = new Date(lastWindow.ended_at).getTime();
    lastWindow.curve = Array.from({ length: 48 }, (_, i) => {
      const t = i / 47, used = round(lastWindow.used * (i === 47 ? 1 : Math.pow(t, 1.4)));
      const redline = lastWindow.redline ? round(Math.min(used, lastWindow.redline * Math.max(0, (t - .6) / .4))) : 0;
      return { at: new Date(start + t * (stop - start)).toISOString(), used, redline };
    });
    const lost = kept.reduce((sum, window) => sum + window.lost, 0);
    const known = kept.filter(window => window.redline !== null);
    groups[spec.monthly ? 'monthly' : 'weekly'].push({
      provider_account_id: spec.id, label: spec.label, provider: spec.provider,
      windows: kept.length, early_windows: kept.filter(window => window.kind === 'early').length,
      used: 1 - lost / kept.length, lost, redline: known.length ? known.reduce((sum, window) => sum + window.redline, 0) : null,
      history: kept, last_window: lastWindow,
    });
  }
  for (const [period, list] of Object.entries(groups)) {
    if (!list.length) continue;
    list.sort((a, b) => b.used - a.used);
    const windows = list.reduce((sum, account) => sum + account.windows, 0), lost = list.reduce((sum, account) => sum + account.lost, 0);
    const known = list.filter(account => account.redline !== null);
    report.groups.push({ period, unit: period === 'weekly' ? 'wk' : 'mo', accounts: list, totals: {
      windows, early_windows: list.reduce((sum, account) => sum + account.early_windows, 0), used: 1 - lost / windows, lost,
      redline: known.length ? known.reduce((sum, account) => sum + account.redline, 0) : null } });
  }
  return report;
}

function profileFixture() {
  return [
    { id: 'codex-devx', provider_account_id: 'codex-main', harness_type: 'codex-cli', model: 'gpt-5.5', workspace_provider: 'devx', repository: '/repo/redline' },
    { id: 'pi-custom', provider_account_id: 'claude-main', harness_type: 'pi', model: 'anthropic-cli/private-preview', workspace_provider: 'devx', repository: '/repo/redline' },
  ];
}

function profileOptionsFixture() {
  return {
    generated_at: '2026-07-20T19:00:00Z',
    harnesses: [
      { id: 'codex-cli', label: 'Codex CLI', installed: true, version: '0.144.6', authentication: 'authenticated', models: { codex: [{ id: 'gpt-5.5', label: 'GPT-5.5', source: 'codex_cache' }] } },
      { id: 'claude-code', label: 'Claude Code', installed: true, version: '2.1.211', authentication: 'authenticated', models: { claude: [{ id: 'claude-opus-4-8', label: 'Claude Opus 4.8', source: 'pi_config', context_window: '200K', max_output: '32K' }] } },
      { id: 'cursor-agent', label: 'Cursor CLI', installed: true, version: '2026.10.01-e373342', authentication: 'authenticated', models: { cursor: [{ id: 'auto', label: 'Auto', source: 'cursor_cli' }, { id: 'composer-2.5', label: 'Composer 2.5', source: 'cursor_cli' }, { id: 'claude-opus-5-5-high', label: 'Claude Opus 5.5 1M High', source: 'cursor_cli' }] } },
      { id: 'pi', label: 'Pi', installed: true, version: '0.80.10', models: {
        codex: [{ id: 'openai-codex/gpt-5.6-sol', label: 'GPT-5.6 Sol', source: 'pi_config', context_window: '1M', max_output: '128K' }],
        claude: [{ id: 'anthropic-cli/claude-fable-5', label: 'Claude Fable 5', source: 'pi_config', context_window: '200K', max_output: '32K' }, { id: 'anthropic-cli/claude-opus-4-8', label: 'Claude Opus 4.8', source: 'pi_config', context_window: '200K', max_output: '32K' }],
      } },
      { id: 'hermes', label: 'Hermes', installed: true, version: '0.18.2', models: {} },
      { id: 'command', label: 'Custom command', installed: true },
    ],
  };
}

function taskTemplatesFixture() {
  return [{
    id: 'bug-hunt', name: 'Find and fix one reproducible bug',
    description: 'Reproduce one real defect, fix its root cause, and verify the affected suite.',
    prompt: 'Find ONE real, demonstrable bug. Reproduce it, fix it, and verify the affected suite.',
    priority: 80, type: 'recurring', dispatch_tier: 'behind',
    min_interval: 259200000000000, require_repo_change: true,
    requirements: ['Repository access', 'Test and static-analysis tools'],
  }];
}

function capacityFixture(provider) {
  return {
    provider,
    confidence: 'low',
    snapshot_count: 120,
    token_observation_count: 42,
    weekly: {
      window: 'weekly', confidence: 'low', estimated_tokens: { input: 25000000, output: 2000000, cache_read: 73000000, cache_creation: 0, total: 100000000 },
      measured_tokens: { input: 250000, output: 20000, cache_read: 730000, cache_creation: 0, total: 1000000 },
      observed_usage: .01, total_observed_usage: .02, unattributed_usage: .01, attribution_coverage: .5,
      closed_spans: 1, observed_spans: 2, unattributed_spans: 1,
      sources: [{ key: 'gatepost-pi', observations: 30, tokens: { total: 800000 }, fraction_of_measured_tokens: .8 }, { key: 'gatepost', observations: 12, tokens: { total: 200000 }, fraction_of_measured_tokens: .2 }],
      models: [{ key: provider === 'claude' ? 'claude-opus-4-8' : 'gpt-5.6-sol', observations: 42, tokens: { total: 1000000 }, fraction_of_measured_tokens: 1 }],
      accounting: { unit: provider === 'claude' ? 'usd_api_equivalent' : 'codex_credits', estimated_capacity_low: 120, estimated_capacity_high: 180, pricing_coverage: 1 },
    },
  };
}

async function loadDashboard(page, options = {}) {
  const state = {
    dashboard: dashboardFixture(), profiles: profileFixture(), profileOptions: profileOptionsFixture(),
    taskTemplates: taskTemplatesFixture(),
    runtimeConnections: [], agentContexts: [],
    runtimeJobs: {},
    requests: [], dashboardError: false, profileError: false, blockProfileDelete: false, taskCreateError: '',
    providerRefreshSnapshots: {}, profileResponses: null, waitForReady: true,
    efficiency: {}, efficiencyRequests: [], efficiencyStatus: 0, ...options,
  };
	if (state.pauseDashboard) state.dashboardGate = new Promise(resolve => { state.releaseDashboard = resolve; });
  state.tasks = {
    'audit-auth': { id: 'audit-auth', name: 'Audit authentication', priority: 70, type: 'recurring', state: 'queued', enabled: true, execution_profile_id: 'codex-devx', min_interval: 86400000000000, prompt: 'Inspect one bounded area.', require_repo_change: true, dispatch_tier: 'well_behind' },
  };

  // Existing specs exercise the Classic surface. New-layout tests start with
  // clean browser storage so the default and switch both get exercised.
  if (!options.newLayout) await page.addInitScript(() => {
    if (!localStorage.getItem('redline.dashboard.layout')) localStorage.setItem('redline.dashboard.layout', 'classic');
  });

  // Freeze the page clock to the fixture's reference instant so dashboard.js's
  // relative-time formatting can't drift across a bucket boundary (e.g. "1 day" vs
  // "24 hrs") based on how long the browser takes to load and render.
  if (options.fixedTime) await page.clock.setFixedTime(new Date(FIXTURE_NOW));
  else await page.clock.install({ time: new Date(FIXTURE_NOW) });

  await page.addInitScript(() => {
    window.__redlineEventSources = [];
    window.EventSource = class {
      constructor(url) { this.url = url; this.listeners = {}; window.__redlineEventSources.push(this); queueMicrotask(() => this.onopen?.({})); }
      addEventListener(name, listener) { (this.listeners[name] ||= []).push(listener); }
      emit(name, data) { for (const listener of this.listeners[name] || []) listener({ data: JSON.stringify(data) }); }
      fail() { this.onerror?.({}); }
      close() { this.closed = true; }
    };
  });

  await page.route('http://redline.test/**', async route => {
    const request = route.request(), url = new URL(request.url()), method = request.method();
    if (assets[url.pathname]) {
      const [body, contentType] = assets[url.pathname];
      const headers = url.pathname === '/' || url.pathname === '/efficiency' ? {
        'Content-Security-Policy': "default-src 'self'; img-src 'self'; style-src 'self'; script-src 'self'; connect-src 'self'",
      } : {};
      return route.fulfill({ status: 200, body, contentType, headers });
    }
    const json = (status, body) => route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) });
    if (method === 'POST' && ['/v1/scheduler/enable','/v1/scheduler/disable'].includes(url.pathname)) {
      state.requests.push({method,path:url.pathname,onlyTask:url.searchParams.get('only_task_id')});
      if (state.schedulerError) return json(409,{error:state.schedulerError});
      state.dashboard.scheduler.enabled = url.pathname.endsWith('/enable');
      return json(200,state.dashboard.scheduler);
    }
    if (url.pathname === '/v1/dashboard') {
		if (state.dashboardGate) { await state.dashboardGate; state.dashboardGate = null; }
      return state.dashboardError ? json(500, { error: 'dashboard unavailable' }) : json(200, state.dashboard);
    }
    if (url.pathname === '/v1/metrics/efficiency') {
      const params = Object.fromEntries(url.searchParams);
      state.efficiencyRequests.push(params);
      if (state.efficiencyGate) await state.efficiencyGate;
      if (state.efficiencyStatus) return json(state.efficiencyStatus, { error: state.efficiencyStatus === 404 ? `unhandled ${method} ${url.pathname}` : 'efficiency unavailable' });
      const report = typeof state.efficiency === 'function' ? state.efficiency(params) : efficiencyFixture({ ...state.efficiency, range: params.range, excludeEarly: params.exclude_early === 'true' });
      return json(200, report);
    }
    if (url.pathname === '/v1/notifications/mac') {
      state.alerts ||= { job_failed: true, scheduler_errors: false };
      if (method === 'PATCH') {
        const body = request.postDataJSON();
        state.requests.push({method, path:url.pathname, body});
        if (state.alertError) return json(403,{error:state.alertError});
        state.alerts[body.category] = body.enabled;
      }
      return json(200, state.alerts);
    }
    if (url.pathname.startsWith('/v1/accounts')) {
      state.accounts ||= [];
      const view = () => ({ accounts: state.accounts, restart_required: Boolean(state.accountsRestart) });
      if (url.pathname.startsWith('/v1/accounts/discover/')) return json(200, { cards: url.pathname.endsWith('/claude') ? state.accountCards || [] : [], hint: 'Sign in to more accounts in OpenUsage.' });
      if (method === 'GET') return json(200, view());
      const id = decodeURIComponent(url.pathname.split('/')[3] || ''), body = method === 'DELETE' ? undefined : request.postDataJSON();
      state.requests.push({ method, path: url.pathname, ...(body && { body }) });
      if (body?.label?.includes('@')) return json(400, { error: "label must not contain '@'; use a nickname rather than an email address" });
      if (method === 'POST') { state.accounts.push({ origin: 'managed', disabled: false, running: true, status: 'no_data', ...body }); return json(201, view()); }
      if (method === 'DELETE') {
        if (state.accountInUse === id) return json(409, { error: `account "${id}" is used by execution profiles nightly; disable it instead` });
        state.accounts = state.accounts.filter(account => account.id !== id);
      } else Object.assign(state.accounts.find(account => account.id === id), body);
      return json(200, view());
    }
    if (url.pathname === '/v1/profile-options') return json(200, state.profileOptions);
    if (url.pathname === '/v1/task-templates') return json(200, state.taskTemplates);
    if (url.pathname === '/v1/runtime-connections' && method === 'GET') return json(200, state.runtimeConnections);
    if (url.pathname === '/v1/runtime-connections' && method === 'POST') {
      const body = request.postDataJSON(); state.requests.push({ method, path: url.pathname, body });
      state.runtimeConnections.push(body); return json(201, body);
    }
    const runtimeMatch = url.pathname.match(/^\/v1\/runtime-connections\/([^/]+)$/);
    if (runtimeMatch && runtimeMatch[1] !== 'imports') {
      const id = decodeURIComponent(runtimeMatch[1]), item = state.runtimeConnections.find(connection => connection.id === id);
      if (method === 'GET') return item ? json(200, item) : json(404, { error: 'runtime connection not found' });
      if (method === 'PATCH') {
        const body = request.postDataJSON(); state.requests.push({ method, path: url.pathname, body });
        Object.assign(item, body); return json(200, item);
      }
      if (method === 'DELETE') {
        state.requests.push({ method, path: url.pathname });
        if (state.agentContexts.some(context => context.runtime_connection_id === id)) return json(409, { error: 'runtime connection has agent contexts' });
        state.runtimeConnections = state.runtimeConnections.filter(connection => connection.id !== id);
        return route.fulfill({ status: 204 });
      }
    }
    if (url.pathname === '/v1/runtime-connections/imports') return json(200, [{
      id: 'hermes-desktop', runtime: 'hermes', transport: 'gateway',
      url: 'http://hermes.test:9119', credential_source: 'hermes_desktop', max_concurrent_runs: 1,
    }]);
    const runtimeJobsMatch = url.pathname.match(/^\/v1\/runtime-connections\/([^/]+)\/jobs$/);
    if (runtimeJobsMatch && method === 'GET') {
      return json(200, state.runtimeJobs[decodeURIComponent(runtimeJobsMatch[1])] || []);
    }
    if (/^\/v1\/runtime-connections\/[^/]+\/discover$/.test(url.pathname) && method === 'POST') return json(200, {
      version: '0.17.0', profiles: [{ name: 'default', path: '/home/tester/.hermes', model: 'gpt-5.5', provider: 'openai-codex' }],
      profile_options: [{
        profile: { name: 'default', path: '/home/tester/.hermes', model: 'gpt-5.5', provider: 'openai-codex' },
        projects: [{ id: 'sample-app', name: 'Sample App', primary_path: '/home/tester/projects/sample-app' }],
        providers: [{ slug: 'openai-codex', authenticated: true, models: ['gpt-5.5', 'gpt-5.6-sol'] }],
      }],
    });
    if (url.pathname === '/v1/agent-contexts' && method === 'GET') return json(200, state.agentContexts);
    if (url.pathname === '/v1/agent-contexts' && method === 'POST') {
      const body = request.postDataJSON(); state.requests.push({ method, path: url.pathname, body });
      state.agentContexts.push(body); return json(201, body);
    }
    const contextMatch = url.pathname.match(/^\/v1\/agent-contexts\/([^/]+)$/);
    if (contextMatch && method === 'PATCH') {
      const body = request.postDataJSON(); state.requests.push({ method, path: url.pathname, body });
      if (Object.hasOwn(body, 'id')) return json(400, { error: 'invalid JSON: json: unknown field "id"' });
      const item = state.agentContexts.find(context => context.id === decodeURIComponent(contextMatch[1]));
      Object.assign(item, body);
      return json(200, item);
    }
    if (contextMatch && method === 'DELETE') {
      state.requests.push({ method, path: url.pathname });
      state.agentContexts = state.agentContexts.filter(item => item.id !== decodeURIComponent(contextMatch[1]));
      return route.fulfill({ status: 204 });
    }
		const capacityMatch = url.pathname.match(/^\/v1\/providers\/([^/]+)\/capacity$/);
		if (capacityMatch) {
			const provider = decodeURIComponent(capacityMatch[1]).startsWith('claude') ? 'claude' : 'codex';
			return json(200, capacityFixture(provider));
		}
    const providerPolicyMatch = url.pathname.match(/^\/v1\/providers\/([^/]+)\/policy$/);
    if (providerPolicyMatch && method === 'PATCH') {
      const id = decodeURIComponent(providerPolicyMatch[1]), body = request.postDataJSON();
      const provider = state.dashboard.providers.find(item => item.id === id);
      state.requests.push({ method, path: url.pathname, body });
      if (!provider) return json(404, { error: 'provider is not configured' });
      if (body.policy && !state.dashboard.policies[body.policy]) return json(400, { error: 'policy is not configured' });
      provider.policy = body.policy || provider.default_policy;
      provider.policy_source = body.policy ? 'override' : 'global';
      return json(200, { policy: provider.policy, source: provider.policy_source });
    }
    const resumeMatch = url.pathname.match(/^\/v1\/providers\/([^/]+)\/resume$/);
    if (resumeMatch && method === 'POST') {
      const provider = state.dashboard.providers.find(item => item.id === decodeURIComponent(resumeMatch[1]));
      if (!provider) return json(404, { error: 'provider is not configured' });
      state.requests.push({method, path: url.pathname});
      provider.paused = false;
      return json(200, provider);
    }
    const resetSettingsMatch = url.pathname.match(/^\/v1\/providers\/([^/]+)\/banked-resets\/settings$/);
    if (resetSettingsMatch) {
      const provider = state.dashboard.providers.find(item => item.id === decodeURIComponent(resetSettingsMatch[1]));
      const settings = provider?.banked_reset_settings;
      if (!settings) return json(404, { error: 'provider is not configured' });
      if (method === 'GET') {
        if (state.resetSettingsGate) { await state.resetSettingsGate; state.resetSettingsGate = null; }
        if (state.resetSettingsError) return json(500, { error: 'database is locked' });
      }
      if (method === 'PUT') {
        const body = request.postDataJSON(); state.requests.push({ method, path: url.pathname, body });
        if (state.resetSaveGate) { await state.resetSaveGate; state.resetSaveGate = null; }
        if (!/^\d+[dhm]$/.test(body.redeem_lead)) return json(400, { error: `banked_resets redeem_lead "${body.redeem_lead}" is not a valid duration` });
        Object.assign(settings, body, { source: 'override' });
      }
      if (method === 'DELETE') {
        state.requests.push({ method, path: url.pathname });
        Object.assign(settings, settings.configured);
      }
      return json(200, { ...settings, editable: state.resetSettingsEditable !== false });
    }
    const primerMatch = url.pathname.match(/^\/v1\/providers\/([^/]+)\/primer(\/run|\/history)?$/);
    if (primerMatch) {
      const id = decodeURIComponent(primerMatch[1]);
      const provider = state.dashboard.providers.find(item => item.id === id);
      if (!provider?.primer) return json(404, { error: 'provider is not configured' });
      if (state.primerGate && method === 'GET' && !primerMatch[2]) { await state.primerGate; state.primerGate = null; }
      if (state.primerError && method === 'GET') return json(500, { error: 'primer unavailable' });
      state.primerHistory ||= [];
      if (primerMatch[2] === '/history') return json(200, state.primerHistory);
      if (primerMatch[2] === '/run' && method === 'POST') {
        state.requests.push({ method, path: url.pathname });
        if (state.primerRunGate) { await state.primerRunGate; state.primerRunGate = null; }
        const attempt = { id: state.primerHistory.length + 1, provider_account_id: id, trigger: 'manual', outcome: 'fired',
          verification: 'pending', reason: 'Ping sent; checking that a new window opened.', started_at: FIXTURE_NOW, completed_at: FIXTURE_NOW };
        state.primerHistory.unshift(attempt);
        provider.primer.last_attempt = attempt;
        return json(200, attempt);
      }
      if (method === 'PATCH') {
        const body = request.postDataJSON(); state.requests.push({ method, path: url.pathname, body });
        if (body.mode === 'schedule' && body.enabled && !(body.times || []).length) return json(400, { error: 'schedule mode requires at least one time' });
        Object.assign(provider.primer.settings, body);
        provider.primer.configured = true;
      }
      return json(200, provider.primer);
    }
    const providerRefreshMatch = url.pathname.match(/^\/v1\/providers\/([^/]+)\/refresh$/);
    if (providerRefreshMatch && method === 'POST') {
      const id = decodeURIComponent(providerRefreshMatch[1]);
      const provider = state.dashboard.providers.find(item => item.id === id);
      state.requests.push({ method, path: url.pathname });
      if (!provider) return json(404, { error: 'provider is not configured' });
      if (state.providerRefreshSnapshots[id]) {
        provider.snapshot = state.providerRefreshSnapshots[id];
        provider.snapshot_stale = false;
        provider.error = '';
      }
      return json(200, provider.snapshot || {});
    }
    if (url.pathname === '/v1/profiles' && method === 'GET') {
      const profiles = state.profileResponses?.length ? state.profileResponses.shift() : state.profiles;
      return state.profileError ? json(500, { error: 'profiles unavailable' }) : json(200, profiles);
    }
    if (url.pathname === '/v1/profiles' && method === 'POST') {
      const body = request.postDataJSON(); state.requests.push({ method, path: url.pathname, body });
      if (state.profileSaveError) return json(400, { error: state.profileSaveError });
      const profile = { ...body, created_at: '2026-07-20T19:00:00Z' }; state.profiles.push(profile); return json(201, profile);
    }
    const profileMatch = url.pathname.match(/^\/v1\/profiles\/([^/]+)$/);
    if (profileMatch) {
      const id = decodeURIComponent(profileMatch[1]), profile = state.profiles.find(item => item.id === id);
      if (method === 'GET') return profile ? json(200, profile) : json(404, { error: 'profile not found' });
      if (method === 'DELETE') {
        state.requests.push({ method, path: url.pathname });
        if (state.blockProfileDelete) return json(409, { error: 'profile is assigned to a task' });
        state.profiles = state.profiles.filter(item => item.id !== id); return route.fulfill({ status: 204 });
      }
      if (method === 'PATCH') {
        const body = request.postDataJSON(); state.requests.push({ method, path: url.pathname, body }); Object.assign(profile, body); return json(200, profile);
      }
    }
    if (url.pathname === '/v1/tasks' && method === 'GET') return json(200, Object.values(state.tasks));
    if (url.pathname === '/v1/tasks' && method === 'POST') {
      const body = request.postDataJSON(); state.requests.push({ method, path: url.pathname, body });
      if (body.require_scheduler_off && state.dashboard.scheduler.enabled) return json(409, {error:'Scheduling was turned on'});
      if (state.taskCreateError) return json(400, { error: state.taskCreateError });
      const enabled = body.enabled !== false;
      const task = { ...body, id: 'created-task', enabled, state: enabled ? 'queued' : 'disabled' }; state.tasks[task.id] = task; return json(201, task);
    }
    const taskMatch = url.pathname.match(/^\/v1\/tasks\/([^/]+)(?:\/(enable|disable|retry))?$/);
    if (taskMatch) {
      const id = decodeURIComponent(taskMatch[1]), control = taskMatch[2], task = state.tasks[id];
      if (method === 'GET') return task ? json(200, task) : json(404, { error: 'task not found' });
      const resume = control === 'retry' && request.postDataJSON()?.resume_account;
      if (resume) {
        state.requests.push({ method, path: url.pathname, body: { resume_account: resume } });
        const current = state.dashboard.tasks.find(item => item.id === id).provider_account_id;
        if (current !== resume) return json(409, { error: `task now uses account ${current}, not ${resume}` });
        state.dashboard.providers.find(item => item.id === resume).paused = false;
        Object.assign(task, { enabled: true, state: 'queued' });
        return json(200, task);
      }
      if (method === 'POST' && control) { state.requests.push({ method, path: url.pathname }); task.enabled = control !== 'disable'; task.state = task.enabled ? 'queued' : 'disabled'; return json(200, task); }
      if (method === 'DELETE') return json(409, { error: 'task has run history' });
      if (method === 'PATCH') { const body = request.postDataJSON(); state.requests.push({ method, path: url.pathname, body }); Object.assign(task, body); return json(200, task); }
    }
    const logMatch = url.pathname.match(/^\/v1\/runs\/([^/]+)\/logs$/);
    if (logMatch) return json(200, { run_id: logMatch[1], stream: url.searchParams.get('stream'), content: url.searchParams.get('stream') === 'stderr' ? 'warning from stderr' : '{"type":"item.completed","item":{"type":"agent_message","text":"ok"}}\n{"type":"turn.completed","usage":{"input_tokens":9346,"cached_input_tokens":7040,"output_tokens":28}}\n{"type":"result","result":"ok"}' });
    const readMatch = url.pathname.match(/^\/v1\/runs\/([^/]+)\/read$/);
    if (readMatch && method === 'POST') { state.requests.push({ method, path: url.pathname }); return json(200, { read: true }); }
    if (url.pathname === '/v1/runs/read-all' && method === 'POST') { state.requests.push({ method, path: url.pathname }); return json(200, { read: true }); }
    const runMatch = url.pathname.match(/^\/v1\/runs\/([^/]+)$/);
    if (runMatch && method === 'GET') {
      const id = decodeURIComponent(runMatch[1]);
      const run = state.runDetails?.[id] || state.dashboard.runs.find(item => item.id === id);
      return run ? json(200, run) : json(404, { error: 'run not found' });
    }
    return json(404, { error: `unhandled ${method} ${url.pathname}` });
  });

  await page.goto(`http://redline.test${state.path || '/'}${state.hash || ''}`);
	if (state.waitForReady && state.newLayout) {
    await expect(page.locator('#jobsLive')).toContainText('Audit authentication');
  } else if (state.waitForReady) {
		await expect(page.getByRole('heading', { name: 'Scheduled jobs' })).toBeVisible();
		await expect(page.locator('#tasks-body').getByText('Audit authentication')).toBeVisible();
	}
  return state;
}

function candidatesFixture(providerID = 'codex-main', opts = {}) {
  const observed = FIXTURE_NOW;
  const eligible = opts.eligible !== false;
  return {
    generated_at: observed,
    provider_account_id: providerID,
    dispatch_available: opts.dispatch_available !== false,
    provider_reason: opts.provider_reason || '',
    snapshot_observed_at: observed,
    snapshot_stale: opts.snapshot_stale || false,
    selected_task_id: eligible ? 'audit-auth' : '',
    candidates: [
      {
        task_id: 'audit-auth', name: 'Audit authentication', priority: 70,
        eligible: eligible,
        reason: eligible ? '' : (opts.ineligible_reason || 'weekly remaining is below threshold'),
      },
      {
        task_id: 'fix-perf', name: 'Fix performance regression', priority: 50,
        eligible: false,
        reason: opts.second_reason || 'concurrency limit reached',
      },
    ],
  };
}

async function loadMobileDashboard(page, options = {}) {
  const state = {
    dashboard: dashboardFixture(),
    candidates: {},
    requests: [],
    dashboardError: false,
    sessionExpired: false,
    waitForReady: true,
    ...options,
  };

  // Default candidates per provider
  if (!state.candidates['claude-main']) state.candidates['claude-main'] = candidatesFixture('claude-main');
  if (!state.candidates['codex-main']) state.candidates['codex-main'] = candidatesFixture('codex-main');

  if (options.fixedTime) await page.clock.setFixedTime(new Date(FIXTURE_NOW));
  else await page.clock.install({ time: new Date(FIXTURE_NOW) });

  await page.addInitScript(() => {
    window.__redlineEventSources = [];
    window.EventSource = class {
      constructor(url) { this.url = url; this.listeners = {}; window.__redlineEventSources.push(this); queueMicrotask(() => this.onopen?.({})); }
      addEventListener(name, listener) { (this.listeners[name] ||= []).push(listener); }
      emit(name, data) { for (const listener of this.listeners[name] || []) listener({ data: JSON.stringify(data) }); }
      fail() { this.onerror?.({}); }
      close() {}
    };
  });

  await page.route('http://redline.test/**', async route => {
    const request = route.request(), url = new URL(request.url()), method = request.method();

    if (assets[url.pathname]) {
      const [body, contentType] = assets[url.pathname];
      return route.fulfill({ status: 200, body, contentType });
    }

    const json = (status, body) => route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) });

    if (method === 'POST' && ['/v1/scheduler/enable','/v1/scheduler/disable'].includes(url.pathname)) {
      state.requests.push({method,path:url.pathname,onlyTask:url.searchParams.get('only_task_id')});
      if (state.schedulerError) return json(409,{error:state.schedulerError});
      state.dashboard.scheduler.enabled = url.pathname.endsWith('/enable');
      return json(200,state.dashboard.scheduler);
    }
    if (url.pathname === '/v1/dashboard') {
      state.requests.push({ method, path: url.pathname });
      if (state.sessionExpired) return json(401, { error: 'Redline API authentication is required' });
      return state.dashboardError
        ? json(500, { error: 'dashboard unavailable' })
        : json(200, state.dashboard);
    }

    const candidatesMatch = url.pathname.match(/^\/v1\/providers\/([^/]+)\/candidates$/);
    if (candidatesMatch) {
      const id = decodeURIComponent(candidatesMatch[1]);
      return json(200, state.candidates[id] || candidatesFixture(id));
    }

    const providerControlMatch = url.pathname.match(/^\/v1\/providers\/([^/]+)\/(pause|resume|refresh)$/);
    if (providerControlMatch && method === 'POST') {
      const id = decodeURIComponent(providerControlMatch[1]), control = providerControlMatch[2];
      state.requests.push({ method, path: url.pathname });
      if (control === 'pause') {
        const p = state.dashboard.providers.find(x => x.id === id);
        if (p) p.paused = true;
      } else if (control === 'resume') {
        const p = state.dashboard.providers.find(x => x.id === id);
        if (p) p.paused = false;
      }
      return json(200, { provider_account_id: id, paused: control === 'pause' });
    }

    const taskControlMatch = url.pathname.match(/^\/v1\/tasks\/([^/]+)\/(enable|disable|retry)$/);
    if (taskControlMatch && method === 'POST') {
      state.requests.push({ method, path: url.pathname });
      return json(200, { id: decodeURIComponent(taskControlMatch[1]), enabled: taskControlMatch[2] !== 'disable' });
    }

    const readMatch = url.pathname.match(/^\/v1\/runs\/([^/]+)\/read$/);
    if (readMatch && method === 'POST') {
      state.requests.push({ method, path: url.pathname });
      return json(200, { read: true });
    }
    if (url.pathname === '/v1/runs/read-all' && method === 'POST') {
      state.requests.push({ method, path: url.pathname });
      return json(200, { read: true });
    }

    const eventsMatch = url.pathname.match(/^\/v1\/runs\/([^/]+)\/events$/);
    if (eventsMatch) {
      return json(200, state.runEvents || [
        { id: 'ev-1', type: 'run_started', occurred_at: FIXTURE_NOW, message: 'Run started' },
        { id: 'ev-2', type: 'run_completed', occurred_at: FIXTURE_NOW, message: 'Run completed' },
      ]);
    }

    const logsMatch = url.pathname.match(/^\/v1\/runs\/([^/]+)\/logs$/);
    if (logsMatch) {
      const stream = url.searchParams.get('stream') || 'stdout';
      return json(200, { run_id: logsMatch[1], stream, content: stream === 'stderr' ? 'warning: deprecated API call' : '{"type":"result","result":"ok"}' });
    }

    const taskDispatchMatch = url.pathname.match(/^\/v1\/tasks\/([^/]+)\/dispatch$/);
    if (taskDispatchMatch && method === 'POST') {
      state.requests.push({ method, path: url.pathname, taskID: decodeURIComponent(taskDispatchMatch[1]), body: request.postData() });
      if (state.dispatchOutcome === 409) return json(409, { error: 'provider is paused' });
      if (state.dispatchOutcome === 202) return route.fulfill({ status: 202, contentType: 'application/json', body: JSON.stringify({ result: { decision: 'RUN' }, run: { id: 'new-run-1' } }) });
      return json(200, { result: { decision: 'WAIT', reason: 'candidate is no longer eligible' } });
    }

    return json(404, { error: `unhandled ${method} ${url.pathname}` });
  });

  await page.goto('http://redline.test/m');

  if (state.waitForReady) {
    await expect(page.locator('#m-usage-list')).toBeVisible();
    // Wait for at least one provider card
    await expect(page.locator('[data-testid="provider-card"]').first()).toBeVisible();
  }

  return state;
}

module.exports = { assets, efficiencyFixture, loadDashboard, loadMobileDashboard, candidatesFixture, dashboardFixture, cursorUsageFixture, cursorProviderFixture, apiCreditsProviderFixture, apiCreditsNoPromoFixture, claudeCreditsProviderFixture, profileFixture, profileOptionsFixture, taskTemplatesFixture, capacityFixture };
