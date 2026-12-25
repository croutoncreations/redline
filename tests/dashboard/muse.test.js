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
