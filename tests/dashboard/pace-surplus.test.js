const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');

test('mobile.js names the pace surplus to the nearest point, as the desktop does', () => {
  const source = fs.readFileSync(path.join(__dirname, '../../internal/api/dashboard/mobile.js'), 'utf8');
  const start = source.indexOf('function providerPressure(');
  assert.ok(start >= 0, 'providerPressure exists');
  const context = vm.createContext({accountMismatch: () => false, signedOut: () => false, isAPICredits: () => false});
  vm.runInContext(source.slice(start, source.indexOf('\n}', start) + 2), context);
  const label = gap => context.providerPressure({snapshot: {}, latest_decision: {decision: 'WAIT', pace_gap: gap}}).label;

  // 0.14 * 100 is 14.000000000000002, which must not read as 15.
  assert.equal(label(0.14), '14% surplus');
  assert.equal(label(0.07), '7% surplus');
  assert.equal(label(0.152), '15% surplus');
  assert.equal(label(0.001), 'Watching');
  assert.equal(label(-0.2), 'Watching');
});
