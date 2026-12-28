const test = require('node:test');
const assert = require('node:assert/strict');
const { validateClaudeReview } = require('./claude-review-evidence.cjs');

const HEAD = 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa';
const CTX = { pr: 500, head_sha: HEAD };

function baseReview(overrides = {}) {
  return {
    pr: 500,
    head_sha: HEAD,
    status: 'completed',
    verdict: 'approve',
    unresolved: false,
    unknown_caveats: false,
    review: 'Checked diff against base; invariants hold.',
    findings: [],
    ...overrides,
  };
}

test('approves with zero blocking findings even when nonblocking suggestions exist', () => {
  const rec = validateClaudeReview(
    baseReview({ findings: [{ severity: 'nonblocking', text: 'Optional naming tweak' }] }),
    CTX,
    'success',
    'success'
  );
  assert.equal(rec.clear, true);
  assert.equal(rec.blocking_count, 0);
  assert.equal(rec.nonblocking_count, 1);
});

test('rejects blocking finding or changes_requested', () => {
  const rec = validateClaudeReview(
    baseReview({
      verdict: 'changes_requested',
      unresolved: true,
      findings: [{ severity: 'blocking', text: 'Nil dereference in handler' }],
    }),
    CTX,
    'success',
    'success'
  );
  assert.equal(rec.clear, false);
  assert.equal(rec.blocking_count, 1);
});

test('throws on head SHA mismatch or inconsistent blocking/unresolved state', () => {
  assert.throws(
    () => validateClaudeReview(baseReview({ head_sha: 'b'.repeat(40) }), CTX, 'success', 'success'),
    /head SHA mismatch/
  );
  assert.throws(
    () =>
      validateClaudeReview(
        baseReview({ unresolved: false, findings: [{ severity: 'blocking', text: 'Bug' }] }),
        CTX,
        'success',
        'success'
      ),
    /Inconsistent unresolved state/
  );
});
