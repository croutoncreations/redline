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
