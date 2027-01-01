const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');

// Loads the run-log formatter from dashboard.js without a browser.
function loadFormatterContext({withUsage = false} = {}) {
  const source = fs.readFileSync(path.join(__dirname, '../../internal/api/dashboard/dashboard.js'), 'utf8');
  const start = source.indexOf(withUsage ? 'function logUsage(' : 'function contentText(');
  const end = source.indexOf('function renderLogContent(');
  assert.ok(start >= 0 && end > start, 'log formatter functions exist');
  const globals = {title: (v) => String(v), relative: () => '', tokenNumber: (v) => String(v || 0)};
  if (!withUsage) globals.logUsage = () => '';
  const context = vm.createContext(globals);
  vm.runInContext(source.slice(start, end), context);
  return context;
}
function loadFormatter() { return loadFormatterContext().formattedLogLine; }

test('a Claude message whose content is a plain string formats instead of throwing', () => {
  const format = loadFormatter();
  assert.equal(format(JSON.stringify({type: 'assistant', message: {content: 'All done'}})), 'ASSISTANT\nAll done');
  assert.equal(format(JSON.stringify({type: 'user', message: {content: 'Please fix it'}})), 'USER\nPlease fix it');
});

test('block-array message content still formats', () => {
  const format = loadFormatter();
  assert.equal(format(JSON.stringify({type: 'assistant', message: {content: [{type: 'text', text: 'hi'}]}})), 'ASSISTANT\nhi');
  assert.equal(format(JSON.stringify({type: 'assistant', message: {content: [{type: 'tool_use', name: 'Bash'}]}})), 'TOOLS\nBash');
  assert.equal(format(JSON.stringify({type: 'user', message: {content: [{type: 'tool_result'}]}})), 'TOOL RESULTS · 1');
});

// Claude's error results carry `errors` instead of `result`.
test('a failed Claude result shows why the run ended', () => {
  const format = loadFormatter();
  const result = (fields) => format(JSON.stringify({type: 'result', is_error: true, ...fields}));
  assert.equal(
    result({subtype: 'error_during_execution', errors: ['No conversation found with session ID: sess-gone']}),
    'RESULT · error_during_execution\nNo conversation found with session ID: sess-gone',
  );
  assert.equal(
    result({subtype: 'error_during_execution', errors: ['first', 'second']}),
    'RESULT · error_during_execution\nfirst\nsecond',
  );
  assert.equal(result({subtype: 'error_max_turns', errors: []}), 'RESULT · error_max_turns\nerror_max_turns');
});

// agy names its stream records with "event", not "type". These are recorded runs.
function formatFixture(name) {
  const format = loadFormatter();
  const file = path.join(__dirname, '../../internal/tokenlog/testdata', name);
  return fs.readFileSync(file, 'utf8').split('\n').filter(Boolean).map(format);
}

test('an Antigravity transcript shows the model, the reply and the outcome', () => {
  assert.deepEqual(formatFixture('agy-stream.jsonl'), [
    'SESSION STARTED\ngemini-4-hydrogen-low',
    'STEP · user_input',
    'ASSISTANT\nPONG',
    'STEP · agent_response',
    'RESULT · success\nPONG',
  ]);
});

test('an Antigravity transcript shows tool calls, their errors and refused actions', () => {
  const lines = formatFixture('agy-denied-stream.jsonl');
  assert.equal(lines[3], 'TOOL · write_file');
  assert.match(lines[6], /^TOOL · write_file\npermission check failed for write_file/);
  assert.equal(lines[7], 'RESULT · success\n(no response)\nRefused: write_file');
});

test('a failed Antigravity result shows its error', () => {
  const format = loadFormatter();
  assert.equal(
    format(JSON.stringify({event: 'result', result: {status: 'ERROR', response: '', error: 'model unavailable'}})),
    'RESULT · error\nmodel unavailable',
  );
});

test('consecutive Antigravity reply deltas read as one reply with their spacing', () => {
  const {formatLogContent} = loadFormatterContext();
  const delta = (text, index = 1) => JSON.stringify({event: 'step_update', step_update: {step_index: index, step_type: 'agent_response', text_delta: text}});
  assert.equal(
    formatLogContent([delta('Hello '), delta('world'), delta('\n'), delta('Next', 2)].join('\n')),
    'ASSISTANT\nHello world\n\nASSISTANT\nNext',
  );
});

test('a record with unexpected field types shows as written instead of hiding the log', () => {
  const {formatLogContent} = loadFormatterContext();
  const odd = JSON.stringify({event: 'result', result: {response: {message: 'ok'}}});
  const deniedObject = JSON.stringify({event: 'result', result: {response: 'ok', denied_actions: {action: 'x'}}});
  assert.equal(
    formatLogContent([odd, deniedObject, JSON.stringify({event: 'init', init: {model: 'm'}})].join('\n')),
    `${odd}\n\n${deniedObject}\n\nSESSION STARTED\nm`,
  );
});

test('an Antigravity result shows its cache reads and thinking tokens', () => {
  const {formattedLogLine} = loadFormatterContext({withUsage: true});
  const file = path.join(__dirname, '../../internal/tokenlog/testdata/agy-denied-stream.jsonl');
  const result = fs.readFileSync(file, 'utf8').split('\n').filter(Boolean).at(-1);
  assert.equal(
    formattedLogLine(result),
    'RESULT · success\n(no response)\nRefused: write_file\n12521 input · 0 cached · 248 output · 166 reasoning',
  );
});
