const fs = require('node:fs');

const REQUIRED_CHECKS = [
  'actionlint',
  'go',
  'homebrew',
  'dashboard',
  'linux-smoke',
  'windows-smoke',
  'macos',
  'macos-intel',
];

const HOLD_LABELS = ['green-lane-hold', 'maintenance:skip', 'do-not-touch'];
const ALLOWED_AUTHORS = ['jfox85'];
const SHA_RE = /^[a-f0-9]{40}$/;
const WORKFLOW_FILE_RE = /^\.github\/workflows\//i;

// Mirrors DefaultDeniedPaths() in internal/greenlane/config.go so Steward
// refreshes any PR that Main Drift actually blocks.
const SENSITIVE_PATTERNS = [
  /^\.github\/workflows\//i,
  /^\.github\/actions\//i,
  /^\.github\/green-lane(\/|\.yml$)/i,
  /^\.github\/prompts\//i,
  /^\.github\/release-notes-/i,
  /(^|\/)\.env/i,
  /secret/i,
  /credential/i,
  /\.(pem|p12|keystore|jks|entitlements|lock)$/i,
  /(^|\/)CODEOWNERS$/i,
  /^(\.github|docs)\/CODEOWNERS$/i,
  /(^|\/)(go\.sum|package-lock\.json|pnpm-lock\.yaml|yarn\.lock|Package\.resolved|gradle\.lockfile)$/i,
  /(^|\/)playwright\.config\./i,
  /^internal\/apiauth\//i,
  /^internal\/nativeusage\/credentials/i,
  /^macos\/Sources\/RedlineKit\/APICredentialStore\.swift$/i,
  /^\.goreleaser\.yaml$/i,
  /^scripts\/(brew-lint|check-homebrew-versions|update-homebrew-cask|package-macos-release|generate-sparkle-appcast|rehearse-macos-release-vm)\.sh$/i,
  /^scripts\/lib\/macos-signing\.sh$/i,
  /^macos\/(.*\/)?Info\.plist$/i,
  /^internal\/store\/migrations\.go$/i,
  /^internal\/greenlane\//i,
  /^cmd\/green-lane-(check|provenance|repro-analyze)\//i,
];

const isHeld = pr => pr.labels?.some(l => HOLD_LABELS.includes(l.name));
const isAllowedAuthor = pr => ALLOWED_AUTHORS.some(a => a.toLowerCase() === (pr.user?.login || '').toLowerCase());
const isSensitivePath = p => SENSITIVE_PATTERNS.some(re => re.test(p));
const touchesWorkflowFiles = files =>
  Array.isArray(files) &&
  files.some(f => WORKFLOW_FILE_RE.test(f?.filename || '') || WORKFLOW_FILE_RE.test(f?.previous_filename || ''));
const isWorkflowPermissionError = err => /without `workflows` permission/i.test(String(err?.message || err || ''));

// Coordinates mechanical branch refreshes around `main` CI health.
// Never approves, merges, or enqueues PRs; never checks out or runs PR code.
async function steward({
  github,
  updateClient,
  context,
  core,
  now = () => Date.now(),
  write = r => fs.writeFileSync('steward-result.json', JSON.stringify(r, null, 2)),
}) {
  const repo = context.repo;
  const fullRepo = `${repo.owner}/${repo.repo}`;
  const dryRun = process.env.STEWARD_ENABLED !== 'true' && process.env.STEWARD_APPLY !== 'true';
  const maxUpdates = Math.max(1, Number.parseInt(process.env.STEWARD_MAX_UPDATES || '2', 10) || 2);
  const cooldownMinutes = Math.max(0, Number.parseInt(process.env.STEWARD_COOLDOWN_MINUTES || '90', 10) || 90);
  const driftFilesThreshold = Math.max(1, Number.parseInt(process.env.STEWARD_DRIFT_FILES || '250', 10) || 250);
  const driftCommitsThreshold = Math.max(1, Number.parseInt(process.env.STEWARD_DRIFT_COMMITS || '50', 10) || 50);
  const refreshBehind = process.env.STEWARD_REFRESH_BEHIND === 'true';

  const report = {
    state: 'completed',
    dry_run: dryRun,
    main_tip: context.sha,
    main_ci: null,
    updated: [],
    skipped: [],
    errors: [],
  };

  const finish = async (state, reason) => {
    report.state = state;
    report.reason = reason;
    await write(report);
    core.info(reason);
    return report;
  };

  if (
    fullRepo !== 'croutoncreations/redline' ||
    context.ref !== 'refs/heads/main' ||
    !['schedule', 'workflow_dispatch', 'workflow_run'].includes(context.eventName) ||
    !SHA_RE.test(context.sha || '')
  ) {
    throw new Error('PR Steward is restricted to trusted Redline main schedule/dispatch/CI completion');
  }

  if (!dryRun && typeof updateClient?.rest?.pulls?.updateBranch !== 'function') {
    throw new Error('PR Steward requires a GitHub App updateClient so refreshed branches trigger pull_request CI');
  }

  // 1. Verify current main tip matches this run's trusted ref.
  const mainTip = (await github.rest.git.getRef({ ...repo, ref: 'heads/main' })).data.object.sha;
  report.main_tip = mainTip;

  // 2. Coordinate around main health: require a completed green CI run on the
  // exact current main tip (never fall back to an older run while current main
  // CI is still running or failed).
  const runsResp = await github.rest.actions.listWorkflowRuns({
    ...repo,
    workflow_id: 'ci.yml',
    branch: 'main',
    head_sha: mainTip,
    per_page: 20,
  });
  const mainRuns = (runsResp.data.workflow_runs || []).filter(
    r => (r.event === 'push' || r.event === 'workflow_dispatch') && r.status === 'completed' && r.head_sha === mainTip
  );
  const latestMainRun = mainRuns[0] || null;
  report.main_ci = latestMainRun
    ? {
        id: latestMainRun.id,
        head_sha: latestMainRun.head_sha,
        conclusion: latestMainRun.conclusion,
        matches_tip: true,
      }
    : null;

  if (!latestMainRun || latestMainRun.conclusion !== 'success') {
    return finish(
      'paused_main_unhealthy',
      `Main CI is not green on current tip ${mainTip.slice(0, 8)} (${latestMainRun ? latestMainRun.conclusion : 'no completed run'}); pausing branch updates`
    );
  }

  // 3. Scan open PRs targeting main (oldest first) and refresh up to maxUpdates.
  const prs = await github.paginate(github.rest.pulls.list, {
    ...repo,
    state: 'open',
    base: 'main',
    sort: 'created',
    direction: 'asc',
    per_page: 100,
  });

  const nowMs = now();
  const cooldownMs = cooldownMinutes * 60 * 1000;

  for (const listed of prs) {
    if (report.updated.length >= maxUpdates) break;
    const number = listed.number;
    if (listed.draft) {
      report.skipped.push({ pr: number, reason: 'draft' });
      continue;
    }
    if (isHeld(listed)) {
      report.skipped.push({ pr: number, reason: 'hold_label' });
      continue;
    }
    if (!isAllowedAuthor(listed)) {
      report.skipped.push({ pr: number, reason: 'author_not_allowed' });
      continue;
    }
    if (listed.head?.repo?.full_name !== fullRepo) {
      report.skipped.push({ pr: number, reason: 'fork' });
      continue;
    }

    // Check merge-queue membership before touching the branch.
    let inQueue = false;
    try {
      const q = await github.graphql(
        `query($owner:String!,$repo:String!,$n:Int!){repository(owner:$owner,name:$repo){pullRequest(number:$n){isInMergeQueue}}}`,
        { owner: repo.owner, repo: repo.repo, n: number }
      );
      inQueue = q?.repository?.pullRequest?.isInMergeQueue === true;
    } catch (err) {
      report.errors.push({ pr: number, step: 'queue_check', error: String(err?.message || err).slice(0, 300) });
      continue;
    }
    if (inQueue) {
      report.skipped.push({ pr: number, reason: 'in_merge_queue' });
      continue;
    }

    const { data: pr } = await github.rest.pulls.get({ ...repo, pull_number: number });
    if (pr.state !== 'open' || pr.draft || isHeld(pr) || pr.base.ref !== 'main') {
      report.skipped.push({ pr: number, reason: 'state_changed' });
      continue;
    }
    if (pr.mergeable !== true || pr.mergeable_state === 'dirty') {
      report.skipped.push({ pr: number, reason: 'conflicted_or_unknown' });
      continue;
    }

    // Cooldown guard: avoid repeatedly updating a PR that was just pushed/updated.
    const updatedMs = Date.parse(pr.updated_at);
    if (Number.isFinite(updatedMs) && nowMs - updatedMs < cooldownMs) {
      report.skipped.push({ pr: number, reason: 'cooldown' });
      continue;
    }

    // Check how far behind main this PR is.
    const { data: cmp } = await github.rest.repos.compareCommitsWithBasehead({
      ...repo,
      basehead: `${mainTip}...${pr.head.sha}`,
    });
    if (cmp.behind_by === 0) {
      report.skipped.push({ pr: number, reason: 'current_with_main' });
      continue;
    }
    const mergeBase = cmp.merge_base_commit?.sha;
    if (!SHA_RE.test(mergeBase || '')) {
      report.skipped.push({ pr: number, reason: 'no_merge_base' });
      continue;
    }

    const reasons = [];

    // Reason 1: stale required CI check failed on PR head while main is now green.
    const { data: checksResp } = await github.rest.checks.listForRef({
      ...repo,
      ref: pr.head.sha,
      per_page: 100,
    });
    const failedChecks = (checksResp.check_runs || [])
      .filter(
        c =>
          REQUIRED_CHECKS.includes(c.name) &&
          c.status === 'completed' &&
          c.conclusion &&
          c.conclusion !== 'success'
      )
      .map(c => c.name);
    if (failedChecks.length > 0) {
      reasons.push(`stale_ci_failure:${[...new Set(failedChecks)].sort().join(',')}`);
    }

    // Reason 2: Main Drift (sensitive path changed on main, or approaching 300-file compare cap).
    if (cmp.behind_by >= driftCommitsThreshold) {
      reasons.push(`behind_commits:${cmp.behind_by}`);
    } else {
      const { data: driftCmp } = await github.rest.repos.compareCommitsWithBasehead({
        ...repo,
        basehead: `${mergeBase}...${mainTip}`,
      });
      const driftFiles = driftCmp.files || [];
      if (driftFiles.length >= driftFilesThreshold) {
        reasons.push(`drift_files:${driftFiles.length}`);
      } else {
        const sensitive = driftFiles
          .flatMap(f => (f.previous_filename ? [f.filename, f.previous_filename] : [f.filename]))
          .filter(isSensitivePath);
        if (sensitive.length > 0) {
          reasons.push(`main_drift:${sensitive[0]}`);
        }
      }
    }

    // Reason 3: optional behind-main refresh for non-queue repos.
    if (reasons.length === 0 && refreshBehind) {
      reasons.push(`behind_main:${cmp.behind_by}`);
    }

    if (reasons.length === 0) {
      report.skipped.push({ pr: number, reason: 'no_refresh_needed', behind_by: cmp.behind_by });
      continue;
    }

    // The Green Lane Merge App intentionally lacks `workflows` permission, so
    // skip PRs that modify .github/workflows/** instead of logging errors.
    const prFiles = await github.paginate(github.rest.pulls.listFiles, {
      ...repo,
      pull_number: number,
      per_page: 100,
    });
    if (touchesWorkflowFiles(prFiles)) {
      report.skipped.push({ pr: number, reason: 'workflow_files_require_human' });
      continue;
    }

    if (dryRun) {
      report.updated.push({ pr: number, head: pr.head.sha, reasons, dry_run: true });
      core.info(`[dry-run] Would update PR #${number} (${reasons.join('; ')})`);
      continue;
    }

    // Revalidate main tip and PR eligibility immediately before mutating so a
    // hold label added mid-run or a new unverified main commit stops the update.
    const freshTip = (await github.rest.git.getRef({ ...repo, ref: 'heads/main' })).data.object.sha;
    if (freshTip !== mainTip) {
      return finish(
        'paused_main_moved',
        `Main moved from ${mainTip.slice(0, 8)} to ${freshTip.slice(0, 8)} during Steward run; deferring remaining updates until new tip CI is verified`
      );
    }
    const { data: freshPR } = await github.rest.pulls.get({ ...repo, pull_number: number });
    if (
      freshPR.state !== 'open' ||
      freshPR.draft ||
      isHeld(freshPR) ||
      freshPR.base.ref !== 'main' ||
      freshPR.head.sha !== pr.head.sha
    ) {
      report.skipped.push({ pr: number, reason: 'state_changed_before_update' });
      continue;
    }

    try {
      await updateClient.rest.pulls.updateBranch({
        ...repo,
        pull_number: number,
        expected_head_sha: freshPR.head.sha,
      });
      report.updated.push({ pr: number, head: pr.head.sha, reasons, dry_run: false });
      core.info(`Updated PR #${number} onto ${mainTip.slice(0, 8)} (${reasons.join('; ')})`);
    } catch (err) {
      if (isWorkflowPermissionError(err)) {
        report.skipped.push({ pr: number, reason: 'workflow_files_require_human' });
      } else if (err?.status === 422) {
        report.skipped.push({ pr: number, reason: 'update_branch_rejected_422', error: String(err.message || '').slice(0, 200) });
      } else {
        report.errors.push({ pr: number, step: 'update_branch', error: String(err?.message || err).slice(0, 300) });
      }
    }
  }

  return finish(
    'completed',
    `${dryRun ? '[dry-run] ' : ''}Steward processed ${prs.length} open PRs: ${report.updated.length} updated, ${report.skipped.length} skipped, ${report.errors.length} errors`
  );
}

module.exports = Object.assign(steward, { isSensitivePath });
