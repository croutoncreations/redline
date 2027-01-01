const test = require('node:test');
const assert = require('node:assert/strict');
const steward = require('./steward.cjs');

const MAIN_SHA = '1111111111111111111111111111111111111111';
const BASE_SHA = '2222222222222222222222222222222222222222';
const HEAD_SHA = '3333333333333333333333333333333333333333';

function makeContext(overrides = {}) {
  return {
    repo: { owner: 'croutoncreations', repo: 'redline' },
    ref: 'refs/heads/main',
    eventName: 'schedule',
    sha: MAIN_SHA,
    ...overrides,
  };
}

function makePR(number, overrides = {}) {
  return {
    number,
    state: 'open',
    draft: false,
    user: { login: 'jfox85' },
    labels: [],
    base: { ref: 'main', sha: BASE_SHA },
    head: { sha: HEAD_SHA, repo: { full_name: 'croutoncreations/redline' } },
    mergeable: true,
    mergeable_state: 'clean',
    updated_at: '2026-12-27T00:00:00Z',
    ...overrides,
  };
}

function makeHarness({
  mainConclusion = 'success',
  mainRunHead = MAIN_SHA,
  prs = [],
  checksByRef = {},
  filesByPR = {},
  behindBy = 5,
  driftFiles = [],
  inQueue = new Set(),
  updateError = null,
} = {}) {
  const updatedCalls = [];
  const logs = [];
  const updateClient = {
    rest: {
      pulls: {
        updateBranch: async params => {
          if (updateError) throw updateError;
          updatedCalls.push(params);
          return { data: {} };
        },
      },
    },
  };
  const github = {
    rest: {
      git: {
        getRef: async () => ({ data: { object: { sha: MAIN_SHA } } }),
      },
      actions: {
        listWorkflowRuns: async () => ({
          data: {
            workflow_runs: mainConclusion
              ? [{ id: 100, event: 'push', status: 'completed', conclusion: mainConclusion, head_sha: mainRunHead }]
              : [],
          },
        }),
      },
      pulls: {
        list: 'pulls.list',
        listFiles: 'pulls.listFiles',
        get: async ({ pull_number }) => ({ data: prs.find(p => p.number === pull_number) }),
      },
      repos: {
        compareCommitsWithBasehead: async ({ basehead }) => {
          if (basehead.startsWith(`${MAIN_SHA}...`)) {
            return { data: { behind_by: behindBy, merge_base_commit: { sha: BASE_SHA } } };
          }
          return { data: { files: driftFiles } };
        },
      },
      checks: {
        listForRef: async ({ ref }) => ({ data: { check_runs: checksByRef[ref] || [] } }),
      },
    },
    paginate: async (fn, params) => {
      if (fn === 'pulls.listFiles') return filesByPR[params.pull_number] || [{ filename: 'internal/api/server.go' }];
      return prs;
    },
    graphql: async (_q, { n }) => ({
      repository: { pullRequest: { isInMergeQueue: inQueue.has(n) } },
    }),
  };
  const core = { info: m => logs.push(m), warning: m => logs.push(m) };
  return { github, updateClient, core, updatedCalls, logs };
}

test('pauses without updating any branches when main CI is failing or only passed on an older tip', async () => {
  process.env.STEWARD_ENABLED = 'true';
  for (const opts of [{ mainConclusion: 'failure' }, { mainConclusion: 'success', mainRunHead: BASE_SHA }]) {
    const { github, updateClient, core, updatedCalls } = makeHarness({
      ...opts,
      prs: [makePR(544)],
    });
    const report = await steward({
      github,
      updateClient,
      context: makeContext(),
      core,
      now: () => Date.parse('2026-12-27T12:00:00Z'),
      write: async () => {},
    });
    assert.equal(report.state, 'paused_main_unhealthy');
    assert.equal(updatedCalls.length, 0);
  }
});

test('refuses live mode when App updateClient is missing', async () => {
  process.env.STEWARD_ENABLED = 'true';
  const { github, core } = makeHarness({ prs: [makePR(544)] });
  await assert.rejects(
    () =>
      steward({
        github,
        updateClient: undefined,
        context: makeContext(),
        core,
        now: () => Date.parse('2026-12-27T12:00:00Z'),
        write: async () => {},
      }),
    /GitHub App updateClient/
  );
});

test('refreshes PR with stale required CI failure once main is green', async () => {
  process.env.STEWARD_ENABLED = 'true';
  process.env.STEWARD_MAX_UPDATES = '2';
  const { github, updateClient, core, updatedCalls } = makeHarness({
    prs: [makePR(544)],
    checksByRef: {
      [HEAD_SHA]: [{ name: 'homebrew', status: 'completed', conclusion: 'failure' }],
    },
  });
  const report = await steward({
    github,
    updateClient,
    context: makeContext(),
    core,
    now: () => Date.parse('2026-12-27T12:00:00Z'),
    write: async () => {},
  });
  assert.equal(report.state, 'completed');
  assert.equal(updatedCalls.length, 1);
  assert.deepEqual(updatedCalls[0], {
    owner: 'croutoncreations',
    repo: 'redline',
    pull_number: 544,
    expected_head_sha: HEAD_SHA,
  });
  assert.equal(report.updated[0].reasons[0], 'stale_ci_failure:homebrew');
});

test('refreshes PR when main touched a sensitive path (Main Drift)', async () => {
  process.env.STEWARD_ENABLED = 'true';
  const { github, updateClient, core, updatedCalls } = makeHarness({
    prs: [makePR(601)],
    driftFiles: [{ filename: '.github/workflows/ci.yml' }],
  });
  const report = await steward({
    github,
    updateClient,
    context: makeContext(),
    core,
    now: () => Date.parse('2026-12-27T12:00:00Z'),
    write: async () => {},
  });
  assert.equal(updatedCalls.length, 1);
  assert.equal(report.updated[0].reasons[0], 'main_drift:.github/workflows/ci.yml');
});

test('respects cooldown, hold labels, drafts, queue membership, conflicts, and maxUpdates cap', async () => {
  process.env.STEWARD_ENABLED = 'true';
  process.env.STEWARD_MAX_UPDATES = '1';
  process.env.STEWARD_COOLDOWN_MINUTES = '90';
  const { github, updateClient, core, updatedCalls } = makeHarness({
    prs: [
      makePR(1, { draft: true }),
      makePR(2, { labels: [{ name: 'green-lane-hold' }] }),
      makePR(3), // in merge queue
      makePR(4, { mergeable: false, mergeable_state: 'dirty' }),
      makePR(5, { updated_at: '2026-12-27T11:30:00Z' }), // within 90m cooldown
      makePR(6), // eligible #1
      makePR(7), // eligible #2 (stopped by maxUpdates=1)
    ],
    inQueue: new Set([3]),
    checksByRef: {
      [HEAD_SHA]: [{ name: 'homebrew', status: 'completed', conclusion: 'failure' }],
    },
  });
  const report = await steward({
    github,
    updateClient,
    context: makeContext(),
    core,
    now: () => Date.parse('2026-12-27T12:00:00Z'),
    write: async () => {},
  });
  assert.equal(updatedCalls.length, 1);
  assert.equal(updatedCalls[0].pull_number, 6);
});

test('dry-run when STEWARD_ENABLED is not true performs no writes', async () => {
  delete process.env.STEWARD_ENABLED;
  delete process.env.STEWARD_APPLY;
  const { github, core, updatedCalls } = makeHarness({
    prs: [makePR(544)],
    checksByRef: {
      [HEAD_SHA]: [{ name: 'homebrew', status: 'completed', conclusion: 'failure' }],
    },
  });
  const report = await steward({
    github,
    context: makeContext(),
    core,
    now: () => Date.parse('2026-12-27T12:00:00Z'),
    write: async () => {},
  });
  assert.equal(report.dry_run, true);
  assert.equal(report.updated.length, 1);
  assert.equal(report.updated[0].dry_run, true);
  assert.equal(updatedCalls.length, 0);
});

test('handles 422 conflict from updateBranch gracefully', async () => {
  process.env.STEWARD_ENABLED = 'true';
  const err = Object.assign(new Error('merge conflict'), { status: 422 });
  const { github, updateClient, core } = makeHarness({
    prs: [makePR(544)],
    checksByRef: {
      [HEAD_SHA]: [{ name: 'homebrew', status: 'completed', conclusion: 'failure' }],
    },
    updateError: err,
  });
  const report = await steward({
    github,
    updateClient,
    context: makeContext(),
    core,
    now: () => Date.parse('2026-12-27T12:00:00Z'),
    write: async () => {},
  });
  assert.equal(report.state, 'completed');
  assert.equal(report.errors.length, 0);
  assert.equal(report.skipped.some(s => s.pr === 544 && s.reason === 'update_branch_rejected_422'), true);
});

test('skips PRs touching .github/workflows without calling updateBranch or logging errors', async () => {
  process.env.STEWARD_ENABLED = 'true';
  const { github, updateClient, core, updatedCalls } = makeHarness({
    prs: [makePR(531), makePR(709)],
    checksByRef: {
      [HEAD_SHA]: [{ name: 'homebrew', status: 'completed', conclusion: 'failure' }],
    },
    filesByPR: {
      531: [{ filename: '.github/workflows/ci.yml' }],
      709: [{ filename: 'internal/api/server.go', previous_filename: '.github/workflows/ios-beta.yml' }],
    },
  });
  const report = await steward({
    github,
    updateClient,
    context: makeContext(),
    core,
    now: () => Date.parse('2026-12-27T12:00:00Z'),
    write: async () => {},
  });
  assert.equal(report.state, 'completed');
  assert.equal(report.errors.length, 0);
  assert.equal(updatedCalls.length, 0);
  assert.equal(report.skipped.some(s => s.pr === 531 && s.reason === 'workflow_files_require_human'), true);
  assert.equal(report.skipped.some(s => s.pr === 709 && s.reason === 'workflow_files_require_human'), true);
});

test('classifies GitHub App workflows-permission error from updateBranch as skipped', async () => {
  process.env.STEWARD_ENABLED = 'true';
  const err = Object.assign(
    new Error('refusing to allow a GitHub App to create or update workflow `.github/workflows/ci.yml` without `workflows` permission'),
    { status: 422 }
  );
  const { github, updateClient, core } = makeHarness({
    prs: [makePR(575)],
    checksByRef: {
      [HEAD_SHA]: [{ name: 'homebrew', status: 'completed', conclusion: 'failure' }],
    },
    updateError: err,
  });
  const report = await steward({
    github,
    updateClient,
    context: makeContext(),
    core,
    now: () => Date.parse('2026-12-27T12:00:00Z'),
    write: async () => {},
  });
  assert.equal(report.state, 'completed');
  assert.equal(report.errors.length, 0);
  assert.equal(report.skipped.some(s => s.pr === 575 && s.reason === 'workflow_files_require_human'), true);
});
