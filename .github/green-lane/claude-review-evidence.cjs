const fs = require('node:fs');
const path = require('node:path');

const SHA_RE = /^[0-9a-f]{40}$/;
const REQUIRED_FIELDS = new Set([
  'pr',
  'head_sha',
  'status',
  'verdict',
  'unresolved',
  'unknown_caveats',
  'review',
  'findings',
]);

function validateClaudeReview(raw, context, actionOutcome, conclusion) {
  if (actionOutcome !== 'success' || conclusion !== 'success') {
    throw new Error(`Claude review action did not succeed (outcome=${actionOutcome}, conclusion=${conclusion})`);
  }
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) {
    throw new Error('Structured review output must be a JSON object');
  }
  const keys = Object.keys(raw);
  if (keys.length !== REQUIRED_FIELDS.size || !keys.every(k => REQUIRED_FIELDS.has(k))) {
    throw new Error('Incomplete or unknown structured review fields');
  }
  if (!Number.isInteger(raw.pr) || raw.pr !== context.pr) {
    throw new Error(`Review PR mismatch: got ${raw.pr}, want ${context.pr}`);
  }
  if (typeof raw.head_sha !== 'string' || !SHA_RE.test(raw.head_sha) || raw.head_sha !== context.head_sha) {
    throw new Error(`Review head SHA mismatch: got ${raw.head_sha}, want ${context.head_sha}`);
  }
  if (raw.status !== 'completed' || !['approve', 'changes_requested', 'unknown'].includes(raw.verdict)) {
    throw new Error(`Review not completed/known: status=${raw.status}, verdict=${raw.verdict}`);
  }
  if (typeof raw.unresolved !== 'boolean' || typeof raw.unknown_caveats !== 'boolean') {
    throw new Error('Invalid boolean state for unresolved/unknown_caveats');
  }
  if (typeof raw.review !== 'string' || !raw.review.trim() || !Array.isArray(raw.findings)) {
    throw new Error('Empty review body or invalid findings list');
  }
  for (const finding of raw.findings) {
    if (
      !finding ||
      typeof finding !== 'object' ||
      Array.isArray(finding) ||
      Object.keys(finding).length !== 2 ||
      !['blocking', 'nonblocking'].includes(finding.severity) ||
      typeof finding.text !== 'string' ||
      !finding.text.trim()
    ) {
      throw new Error('Invalid finding entry in structured review');
    }
  }
  const blocking = raw.findings.some(f => f.severity === 'blocking');
  if (blocking && !raw.unresolved) {
    throw new Error('Inconsistent unresolved state: blocking finding with unresolved=false');
  }
  const clear = raw.verdict === 'approve' && !raw.unresolved && !raw.unknown_caveats && !blocking;
  return {
    version: 1,
    ...context,
    review: raw,
    blocking_count: raw.findings.filter(f => f.severity === 'blocking').length,
    nonblocking_count: raw.findings.filter(f => f.severity === 'nonblocking').length,
    clear,
  };
}

if (require.main === module) {
  const context = {
    pr: Number.parseInt(process.env.PR_NUMBER || '', 10),
    head_sha: process.env.REVIEW_HEAD || '',
    repository: process.env.GITHUB_REPOSITORY || '',
    workflow_ref: process.env.GITHUB_WORKFLOW_REF || '',
    workflow_sha: process.env.GITHUB_WORKFLOW_SHA || '',
    run_id: Number.parseInt(process.env.GITHUB_RUN_ID || '', 10),
    run_attempt: Number.parseInt(process.env.GITHUB_RUN_ATTEMPT || '', 10),
    job: process.env.GITHUB_JOB || '',
  };
  const raw = JSON.parse(process.env.CLAUDE_STRUCTURED_OUTPUT || 'null');
  const record = validateClaudeReview(raw, context, process.env.CLAUDE_OUTCOME, process.env.CLAUDE_CONCLUSION);
  const outDir = path.resolve('review-evidence');
  fs.mkdirSync(outDir, { recursive: true });
  fs.writeFileSync(path.join(outDir, 'raw-review.json'), JSON.stringify(raw, null, 2));
  fs.writeFileSync(path.join(outDir, 'record.json'), JSON.stringify(record, null, 2));
  if (!record.clear) {
    console.error(`Review did not clear: verdict=${raw.verdict} blocking=${record.blocking_count} unresolved=${raw.unresolved} caveats=${raw.unknown_caveats}`);
    process.exit(1);
  }
  console.log(`Review clear for PR #${context.pr} at ${context.head_sha.slice(0, 12)} (${record.nonblocking_count} nonblocking suggestions)`);
}

module.exports = { validateClaudeReview };
