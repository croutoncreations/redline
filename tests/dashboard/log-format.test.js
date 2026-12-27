const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');

// Loads the run-log formatter from dashboard.js without a browser.
function loadFormatter() {
  const source = fs.readFileSync(path.join(__dirname, '../../internal/api/dashboard/dashboard.js'), 'utf8');
  const start = source.indexOf('function contentText(');
  const end = source.indexOf('function formatLogContent(');
  assert.ok(start >= 0 && end > start, 'log formatter functions exist');
  const context = vm.createContext({title: (v) => String(v), logUsage: () => '', relative: () => ''});
  vm.runInContext(source.slice(start, end), context);
  return context.formattedLogLine;
}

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
