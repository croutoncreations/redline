const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const source = fs.readFileSync(path.join(__dirname, '../../internal/api/dashboard/dashboard.js'), 'utf8');
function load(context, name) {
  const start = source.indexOf(`function ${name}(`);
  assert.ok(start >= 0, name);
  vm.runInContext(source.slice(start, source.indexOf('\n}', start) + 2), context);
}

test('Muse is offered only for the linked personal assistant', () => {
  const provider = {value: 'personal'};
  const harness = {};
  const context = vm.createContext({
    $: selector => selector === '#profile-provider' ? provider : harness,
    isAPICredits: () => false, escapeHTML: value => value,
    providerCatalog: [{id: 'personal', provider: 'muse'}, {id: 'code', provider: 'codex'}],
    harnessCatalog: [{id: 'muse', label: 'Muse', installed: true}, {id: 'codex-cli', label: 'Codex', installed: true}],
  });
  for (const name of ['selectedAccount', 'providerKind', 'preferredHarness', 'setHarnessControl']) load(context, name);
  context.setHarnessControl('codex-cli');
  assert.equal(harness.value, 'muse');
  assert.doesNotMatch(harness.innerHTML, /codex-cli/);
  provider.value = 'code';
  context.setHarnessControl('muse');
  assert.equal(harness.value, 'codex-cli');
  assert.doesNotMatch(harness.innerHTML, /muse/);
});

test('Muse output is readable in the run log', () => {
  const context = vm.createContext({});
  load(context, 'formattedLogLine');
  assert.equal(context.formattedLogLine('{"type":"muse.result","output":"5291"}'), 'RESULT · Muse\n5291');
});

test('desktop and mobile Muse cards show one weekly balance and reset', () => {
  const account = {id: 'muse', provider: 'muse', snapshot: {
    weekly: {remaining: 0.48, resets_at: '2026-12-30T00:38:02Z'},
  }};
  const context = vm.createContext({
    isAPICredits: () => false, isClaudeCredits: () => false, providerPressure: () => ({label:'Waiting'}),
    relative: () => 'in 4 days', percent: n => Math.round(n * 100), escapeHTML: String, esc: String, title: String,
    antigravityPool: () => '', accountMismatch: () => false, signedOut: () => false, loginCommand: () => '',
    pendingReset: () => null, pendingResetNote: () => '', pendingResetDetail: () => '', bankedResets: () => '',
    policyControl: () => '', primerSummary: () => '', concurrencyStatus: () => '', meter: label => label,
    capacityCache: new Map(), isMonthly: () => false, openProviderIDs: new Set(),
    ring: n => Math.round(n * 100) + '%', providerLabel: () => 'Muse personal assistant',
  });
  load(context, 'providerName');
  load(context, 'providerCompact');
  const mobile = fs.readFileSync(path.join(__dirname, '../../internal/api/dashboard/mobile.js'), 'utf8');
  const start = mobile.indexOf('function renderUsageProvider(');
  vm.runInContext(mobile.slice(start, mobile.indexOf('\n}', start) + 2), context);
  for (const card of [context.providerCompact(account), context.renderUsageProvider(account)]) {
    assert.match(card, /Muse/);
    assert.match(card, /48%/);
    assert.match(card, /weekly/i);
    assert.match(card, /in 4 days/);
    assert.doesNotMatch(card, /5h|5-hour|Session|codex\.svg/);
  }
});

test('queue dashboard and detail sheet use a weekly-only ring for Muse', () => {
  const context = vm.createContext({
    latestDashboard: {generated_at: '2026-12-26T00:38:02Z'},
    signedOut: () => false, loginCommand: () => '', antigravityPool: () => '',
    providerPressure: () => ({label: 'Waiting'}), percent: n => Math.round(n * 100),
    escapeHTML: String, pendingResetNote: () => '',
  });
  vm.runInContext(fs.readFileSync(path.join(__dirname, '../../internal/api/dashboard/capacity.js'), 'utf8'), context);
  const account = {id: 'personal', provider: 'muse', snapshot: {
    weekly: {remaining: 0.48, resets_at: '2026-12-30T00:38:02Z'},
  }};
  for (const large of [false, true]) {
    const card = context.ringSummary(account, large);
    assert.match(card, /48%/);
    assert.match(card, /4d 0h/);
    assert.match(card, /Weekly/);
    assert.doesNotMatch(card + context.ringKey(true), /5h|5-hour|five hour|r="32"/i);
  }
  assert.match(context.ringSummary({...account, provider: 'codex'}), /Five hour/);
  assert.match(context.ringKey(), /5h inside/);
});
