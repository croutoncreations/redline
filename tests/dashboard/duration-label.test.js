const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');

// The job list labels each recurring job's minimum interval. The API accepts
// any positive Go duration, so a sub-minute interval must not be rounded to
// whole minutes ("30s" read "1m minimum" and "10s" read "0m minimum").
function loadDuration() {
  const source = fs.readFileSync(path.join(__dirname, '../../internal/api/dashboard/dashboard.js'), 'utf8');
  const start = source.indexOf('const duration = (nanos)');
  assert.ok(start >= 0, 'duration exists');
  const end = source.indexOf('\nconst title =', start);
  const context = vm.createContext({});
  vm.runInContext(source.slice(start, end) + '\nthis.duration = duration;', context);
  return context.duration;
}

const S = 1e9;

test('duration labels whole days, hours and minutes as before', () => {
  const duration = loadDuration();
  assert.equal(duration(0), 'Always eligible');
  assert.equal(duration(86400 * S), '1d minimum');
  assert.equal(duration(2 * 3600 * S), '2h minimum');
  assert.equal(duration(90 * 60 * S), '90m minimum');
});

test('duration does not round sub-minute or fractional-minute intervals', () => {
  const duration = loadDuration();
  assert.equal(duration(10 * S), '10s minimum');
  assert.equal(duration(30 * S), '30s minimum');
  assert.equal(duration(90 * S), '90s minimum');
  assert.equal(duration(500e6), '500ms minimum');
});
