const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');

// The edit form pre-fills the interval field with durationInput(); saving the
// form sends that text back to the server's time.ParseDuration. The text must
// therefore name exactly the stored interval. Go parses "1.0166666666666666h"
// as 1h0m59.999999999s, so a 61-minute interval must not be written in hours.
function loadDurationInput() {
  const source = fs.readFileSync(path.join(__dirname, '../../internal/api/dashboard/dashboard.js'), 'utf8');
  const start = source.indexOf('function durationInput(');
  assert.ok(start >= 0, 'durationInput exists');
  const end = source.indexOf('\nasync function ', start);
  const context = vm.createContext({});
  vm.runInContext(source.slice(start, end), context);
  return context.durationInput;
}

// Parses the units durationInput may emit, with exact integer arithmetic.
function parseExact(text) {
  const match = /^(\d+)(d|h|m|s|ms|us|ns)$/.exec(text);
  assert.ok(match, `${text} is a whole-unit duration`);
  const unit = {
    d: 86_400_000_000_000n, h: 3_600_000_000_000n, m: 60_000_000_000n,
    s: 1_000_000_000n, ms: 1_000_000n, us: 1_000n, ns: 1n,
  }[match[2]];
  return BigInt(match[1]) * unit;
}

test('durationInput round-trips whole minutes exactly', () => {
  const durationInput = loadDurationInput();
  for (const minutes of [1, 10, 61, 65, 90, 1441, 2 * 24 * 60 + 7]) {
    const nanos = minutes * 60_000_000_000;
    assert.equal(parseExact(durationInput(nanos)), BigInt(nanos), `${minutes}m`);
  }
  assert.equal(durationInput(3 * 86_400_000_000_000), '3d');
  assert.equal(durationInput(2 * 3_600_000_000_000), '2h');
  assert.equal(durationInput(0), '');
});

test('durationInput round-trips intervals that are not whole minutes exactly', () => {
  const durationInput = loadDurationInput();
  // 1h1s used to be written as "60.016666666666666m", which parses 1ns short.
  const cases = [
    [3_601_000_000_000, '3601s'],
    [90_000_000_000, '90s'],
    [61_500_000_000, '61500ms'],
    [60_000_001_000, '60000001us'],
    [3_600_000_000_001, '3600000000001ns'],
  ];
  for (const [nanos, text] of cases) {
    assert.equal(durationInput(nanos), text);
    assert.equal(parseExact(text), BigInt(nanos), text);
  }
  assert.equal(durationInput(61 * 60_000_000_000), '61m');
});
