const $ = (selector) => document.querySelector(selector);
const escapeHTML = (value = "") => String(value).replace(/[&<>'"]/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;',"'":'&#39;','"':'&quot;'}[c]));
const relative = (value) => {
  if (!value) return "—";
  const seconds = Math.round((new Date(value) - Date.now()) / 1000), abs = Math.abs(seconds);
  let amount, unit;
  if (abs < 60) { amount = abs; unit = "sec"; }
  else if (abs < 3600) { amount = Math.round(abs/60); unit = "min"; if (amount >= 60) { amount = 1; unit = "hr"; } }
  else if (abs < 86400) { amount = Math.round(abs/3600); unit = "hr"; if (amount >= 24) { amount = 1; unit = "day"; } }
  // Days stay exact for the first two weeks (weekly resets live there); past
  // that, a count of days is hard to read, so step up to weeks, months, years.
  else if (abs < 14 * 86400) { amount = Math.round(abs/86400); unit = "day"; if (amount >= 14) { amount = 2; unit = "week"; } }
  else if (abs < 56 * 86400) { amount = Math.round(abs/(7*86400)); unit = "week"; }
  else if (abs < 365 * 86400) { amount = Math.round(abs/(30.44*86400)); unit = "month"; if (amount >= 12) { amount = 1; unit = "year"; } }
  else { amount = Math.round(abs/(365.25*86400)); unit = "year"; }
  return seconds >= 0 ? `in ${amount} ${unit}${amount === 1 ? "" : "s"}` : `${amount} ${unit}${amount === 1 ? "" : "s"} ago`;
};
const shortTime = (value) => value ? new Intl.DateTimeFormat(undefined,{month:'short',day:'numeric',hour:'numeric',minute:'2-digit'}).format(new Date(value)) : "—";
const duration = (nanos) => {
  if (!nanos) return "Always eligible";
  const hours = nanos / 3.6e12;
  if (hours >= 24 && hours % 24 === 0) return `${hours/24}d minimum`;
  // Only whole hours read as hours; 90 minutes is "90m", not a rounded "2h".
  if (Number.isInteger(hours)) return `${hours}h minimum`;
  // The API accepts any positive duration, so name the interval in the largest
  // unit that divides it exactly instead of rounding it to whole minutes.
  for (const [unit, size] of [['m', 6e10], ['s', 1e9], ['ms', 1e6], ['us', 1e3]]) {
    if (nanos % size === 0) return `${nanos/size}${unit} minimum`;
  }
  return `${nanos}ns minimum`;
};
const title = (value) => String(value || "").replace(/[_-]/g," ").replace(/\b\w/g,c=>c.toUpperCase());
const dispatchTierLabel = (value) => ({behind:'Standard surplus',well_behind:'High surplus',expiring:'Near expiry',firesale:'Firesale (lots expiring)'}[value] || title(value));
const percent = (remaining) => Math.max(0,Math.min(100,Math.round((remaining || 0)*100)));
const compactNumber = (value) => new Intl.NumberFormat(undefined,{notation:'compact',maximumFractionDigits:1}).format(value || 0);
const tokenNumber = (value) => new Intl.NumberFormat().format(value || 0);

let currentRun = null, currentLogContent = '', currentLogView = 'formatted';
let latestRuns = [], latestAttempts = [], taskNames = new Map();
let showAllRuns = false, showAllAttempts = false;
const ACTIVITY_PREVIEW = 8;
let profiles = [], profilesLoaded = false, taskTemplates = [], providerAccounts = [], providerCatalog = [], harnessCatalog = [], editingProfile = '', workspaceBeforeMuse = '', policyCatalog = {};
let runtimeConnections = [], agentContexts = [], hermesDiscovery = null, editingRuntimeConnection = '', profileFormError = '', profileDiscoveryError = '';
let latestDashboard = null, onboardingStep = 1, onboardingEvaluated = false, onboardingProfileID = '';
// Tabs such as #Activity belong to the dashboard layout. Only #/ routes
// address records. Leaving a record also cancels its outstanding requests.
const recordRoute = () => location.hash.startsWith('#/') ? location.hash : '';
let dashboardRoute = '', dashboardRouteRevision = 0, dashboardRouteError = '';

// Fragments survive the local sign-in redirect without becoming API paths or credentials.
// Apply each navigation once; live dashboard events must not reopen dismissed dialogs.
async function applyDashboardRoute() {
  if (!latestDashboard || dashboardRoute === recordRoute()) return;
  dashboardRoute = recordRoute();
  dashboardRouteError = '';
  $('#error-banner').hidden = true;
  const revision = ++dashboardRouteRevision;
  const isCurrent = () => revision === dashboardRouteRevision && dashboardRoute === recordRoute();
  for (const selector of ['#task-dialog', '#logs-dialog']) {
    if ($(selector).open) $(selector).close();
  }
  if (!dashboardRoute) return;
  try {
    const match = dashboardRoute.match(/^#\/(jobs|runs)\/([^/]+)$/);
    if (!match) throw new Error('Invalid link. Open a job or run from search again.');
    const id = decodeURIComponent(match[2]);
    if (!id.trim()) throw new Error('The link is missing a job or run ID.');
    const opened = match[1] === 'jobs' ? await openTask(id, '', isCurrent) : await openLogs(id, { isCurrent, acknowledge: false });
    if (opened === false && isCurrent()) dashboardRouteError = $('#error-banner').textContent;
  } catch (error) {
    if (!isCurrent()) return;
    $('#error-banner').hidden = false;
    dashboardRouteError = `Could not open Redline link: ${error.message}`;
    $('#error-banner').textContent = dashboardRouteError;
  }
}
const capacityCache = new Map();

const onboardingStorage = {
  get(key) { try { return localStorage.getItem(`redline.onboarding.${key}`); } catch (_) { return null; } },
  set(key,value) { try { localStorage.setItem(`redline.onboarding.${key}`,value); } catch (_) {} },
  remove(key) { try { localStorage.removeItem(`redline.onboarding.${key}`); } catch (_) {} },
};

function providerName(provider) {
  return provider === 'duet' ? 'Claude Duet (beta)' : provider === 'muse' ? 'Muse' : provider === 'claude' ? 'Claude' : provider === 'codex' ? 'Codex' : provider === 'cursor' ? 'Cursor' : provider === 'antigravity' ? 'Antigravity' : API_CREDITS_NAMES[provider] || title(provider);
}
// An Antigravity account tracks one model group of the Google plan; the
// group is named next to the account so two Antigravity tiles are told apart.
const ANTIGRAVITY_POOLS = {gemini:'Gemini', partner:'Claude & GPT'};
const antigravityPool = (item) => ANTIGRAVITY_POOLS[String(item?.antigravity_pool || '').toLowerCase()] || '';
// The agy models that draw on an Antigravity account's pool; the server
// refuses a profile whose model is from the other pool.
function antigravityModelsFor(pool, models) {
  if (pool === 'partner') return models.filter(model => /^(claude|gpt)-/i.test(model.id));
  if (pool === 'gemini') return models.filter(model => /^gemini-/i.test(model.id));
  return models;
}
const catalogProvider = (provider) => ({id:provider.id,provider:provider.provider,antigravity_pool:provider.antigravity_pool || ''});
// The models a harness offers an account: its provider's list, narrowed to
// the account's pool on Antigravity.
function harnessModelsFor(harness, account) {
  const models = harness?.models?.[account?.provider || ''] || [];
  return account?.provider === 'antigravity' ? antigravityModelsFor(account.antigravity_pool, models) : models;
}
// An API credits account (OpenAI, or Claude via the Claude Console): a dollar
// balance of promotional credit, not a subscription window. Only some runs
// are given its API key, so they are the only harnesses a profile on it may
// use (the server enforces it): pi and command on OpenAI, and Claude Code too
// on Claude. A pi profile must name the vendor's API model prefix.
const API_CREDITS = 'openai-api-credits';
const CLAUDE_API_CREDITS = 'anthropic-api-credits';
const API_CREDITS_NAMES = {[API_CREDITS]:'OpenAI API credits',[CLAUDE_API_CREDITS]:'Claude API credits'};
const API_CREDITS_HARNESSES = {[API_CREDITS]:['pi','command'],[CLAUDE_API_CREDITS]:['claude-code','pi','command']};
const API_CREDITS_PI_PREFIX = {[API_CREDITS]:'openai/',[CLAUDE_API_CREDITS]:'anthropic/'};
const API_CREDITS_PI_EXAMPLE = {[API_CREDITS]:'openai/gpt-5.6-sol',[CLAUDE_API_CREDITS]:'anthropic/claude-sonnet-4-6'};
const isAPICredits = (provider) => Object.hasOwn(API_CREDITS_NAMES, String(provider || '').toLowerCase());
const isClaudeCredits = (provider) => String(provider || '').toLowerCase() === CLAUDE_API_CREDITS;

function usageSourceName(source) {
  return String(source).toLowerCase() === 'openusage' ? 'OpenUsage' : title(source);
}

function directHarnessFor(provider) {
  const id = provider === 'duet' ? 'duet' : provider === 'muse' ? 'muse' : provider === 'claude' ? 'claude-code' : provider === 'codex' ? 'codex-cli' : provider === 'cursor' ? 'cursor-agent' : provider === 'antigravity' ? 'antigravity' : isClaudeCredits(provider) ? 'claude-code' : isAPICredits(provider) ? 'pi' : '';
  return harnessCatalog.find(item => item.id === id);
}

// accountID names the account in commands that take one (an API credits
// account's session key is saved per account, from the local CLI only).
function providerSetupGuidance(provider, accountID = '<id>') {
  if (isAPICredits(provider)) return {label:'Pi',login:`redline account set-session-key ${accountID}`,url:'https://pi.dev'};
  if (provider === 'claude') return {label:'Claude Code',login:'claude auth login',url:'https://docs.anthropic.com/en/docs/claude-code/getting-started'};
  if (provider === 'codex') return {label:'Codex CLI',login:'codex login',url:'https://developers.openai.com/codex/cli/'};
  if (provider === 'muse') return {label:'Muse personal assistant',login:'muse-cli auth export',url:''};
  if (provider === 'cursor') return {label:'Cursor CLI',login:'agent login',url:'https://cursor.com/docs/cli/installation'};
  if (provider === 'duet') return {label:'Claude Duet',login:'Keep Duet open on Tasks with Settings → Usage → Claude Duet usage open. Grant Accessibility access to Redline.',url:''};
  if (provider === 'antigravity') return {label:'Antigravity CLI',login:'agy login',url:'https://antigravity.google/'};
  return {label:providerName(provider),login:'',url:''};
}

function installedHarnessesFor(provider) {
  const preferred = provider === 'duet' ? ['duet'] : provider === 'muse' ? ['muse'] : provider === 'claude' ? ['claude-code','pi'] : provider === 'codex' ? ['codex-cli','pi'] : provider === 'cursor' ? ['cursor-agent'] : provider === 'antigravity' ? ['antigravity'] : [];
  const authenticationRank = harness => harness.authentication === 'authenticated' ? 0 : harness.authentication === 'signed_out' ? 2 : 1;
  return preferred.map(id => harnessCatalog.find(item => item.id === id))
    .filter(item => item?.installed && (item.id !== 'pi' || (item.models?.[provider] || []).length > 0))
    .sort((left,right) => authenticationRank(left) - authenticationRank(right));
}

function renderOnboardingAccounts() {
  const providers = latestDashboard?.providers || [];
  $('#onboarding-accounts').innerHTML = providers.map(item => {
    const harness = directHarnessFor(item.provider);
    const guidance = providerSetupGuidance(item.provider, item.id);
    const source = item.usage_source?.active || item.snapshot?.source || 'not available';
    const usageReady = Boolean(item.snapshot) && !item.snapshot_stale;
    const authenticated = harness?.authentication === 'authenticated';
    const installStatus = harness?.installed
      ? `${escapeHTML(harness.label)} · Installed${harness.version ? ` · v${escapeHTML(harness.version)}` : ''}`
      : `<a href="${escapeHTML(guidance.url)}" target="_blank" rel="noopener noreferrer">Install ${escapeHTML(guidance.label)} ↗</a>`;
    const authStatus = authenticated
      ? 'Agent sign-in verified'
      : `Sign in from Terminal · <code>${escapeHTML(guidance.login)}</code>`;
    if (item.provider === 'duet') return `<article class="onboarding-account">
      <div><strong>Claude Duet · opt-in beta</strong><span>${escapeHTML(item.id)}</span></div>
      <ul><li>macOS only. Keep Claude Duet running with Tasks and Settings → Usage → Claude Duet usage open. You can hide it with ⌘H.</li>
      <li class="${authenticated && usageReady ? 'ready' : 'needs-action'}">${escapeHTML(harness?.error || item.usage_source?.last_error || (authenticated && usageReady ? 'Native usage verified' : 'Check Accessibility access and refresh usage.'))}</li></ul></article>`;
    if (item.provider === 'muse') return `<article class="onboarding-account">
      <div><strong>Muse personal assistant · beta</strong><span>${escapeHTML(item.id)}</span></div>
      <ul><li>Jobs go to separate Muse side chats. Muse can use your connected services.</li>
      <li class="${authenticated && usageReady ? 'ready' : 'needs-action'}">${escapeHTML(item.usage_source?.last_error || harness?.error || (authenticated && usageReady ? 'Weekly usage verified' : 'Check muse-cli status and refresh usage.'))}</li></ul></article>`;
    if (isAPICredits(item.provider)) return creditsOnboardingAccount(item, usageReady, source);
    return `<article class="onboarding-account">
      <div><strong>${escapeHTML(providerName(item.provider))}</strong><span>${escapeHTML(item.id)}</span></div>
      <ul>
        <li class="${harness?.installed ? 'ready' : 'needs-action'}">${installStatus}</li>
        <li class="${authenticated ? 'ready' : 'needs-action'}">${authStatus}</li>
        <li class="${usageReady ? 'ready' : 'needs-action'}">${usageReady ? 'Subscription usage verified' : `Usage check needed${item.error ? ` · ${escapeHTML(item.error)}` : ''}`}</li>
        <li>Usage source · Automatic → ${escapeHTML(usageSourceName(source))}${item.usage_source?.last_error ? ` · fallback active` : ''}</li>
      </ul>
    </article>`;
  }).join('') || '<p class="empty">No provider accounts are configured.</p>';
}

function setOnboardingDefaults(preserveProvider=false) {
  const providerSelect = $('#onboarding-provider');
  const previous = preserveProvider ? providerSelect.value : '';
  providerSelect.innerHTML = providerCatalog.map(item => `<option value="${escapeHTML(item.id)}">${escapeHTML(providerName(item.provider))} · ${escapeHTML(item.id)}</option>`).join('');
  if (previous && providerCatalog.some(item => item.id === previous)) providerSelect.value = previous;
  else {
    const hasFreshUsage = item => {
      const account = latestDashboard?.providers?.find(provider => provider.id === item.id);
      return Boolean(account?.snapshot) && !account.snapshot_stale;
    };
    const readyProvider = providerCatalog.find(item => hasFreshUsage(item) && installedHarnessesFor(item.provider).some(harness => harness.authentication === 'authenticated'))
      || providerCatalog.find(item => installedHarnessesFor(item.provider).some(harness => harness.authentication === 'authenticated'))
      || providerCatalog.find(item => hasFreshUsage(item) && installedHarnessesFor(item.provider).length > 0)
      || providerCatalog.find(item => installedHarnessesFor(item.provider).length > 0);
    if (readyProvider) providerSelect.value = readyProvider.id;
  }
  const provider = providerCatalog.find(item => item.id === providerSelect.value)?.provider || '';
  const choices = installedHarnessesFor(provider);
  $('#onboarding-harness').innerHTML = choices.map(item => `<option value="${escapeHTML(item.id)}">${escapeHTML(item.label)}${item.version ? ` · v${escapeHTML(item.version)}` : ''}</option>`).join('');
  if (!choices.length) $('#onboarding-harness').innerHTML = '<option value="">No supported agent CLI found</option>';
  syncOnboardingHarness();
  $('#onboarding-profile-id').value = onboardingProfileID || `${provider || 'agent'}-worktree`;
  if (!onboardingProfileID) $('#onboarding-workspace').value = provider === 'muse' ? 'existing-directory' : 'git-worktree';
}

function setOnboardingModels() {
  const account = providerCatalog.find(item => item.id === $('#onboarding-provider').value);
  const harness = harnessCatalog.find(item => item.id === $('#onboarding-harness').value);
  const models = harnessModelsFor(harness, account);
  // An antigravity run always names its model, so the pool it spends is the
  // one it was scheduled against; there is no "harness decides".
  const fallback = harness?.id === 'antigravity' ? '' : '<option value="default">Default model (harness decides)</option>';
  $('#onboarding-model').innerHTML = models.length
    ? models.map(model => `<option value="${escapeHTML(model.id)}">${escapeHTML(modelLabel(model))}</option>`).join('') + fallback
    : fallback || '<option value="">No models found: sign in with agy login</option>';
}

function syncOnboardingHarness() {
  setOnboardingModels();
  const existing = onboardingProfileID && profiles.find(profile => profile.id === onboardingProfileID);
  if (existing?.harness_type === 'hermes' && $('#onboarding-harness').value !== 'hermes') $('#onboarding-workspace').value = 'git-worktree';
}

function selectExistingOnboardingValue(select, value, label) {
  if (!value) return;
  if (![...select.options].some(option => option.value === value)) {
    const option = document.createElement('option');
    option.value = value;
    option.textContent = label || title(value);
    select.append(option);
  }
  select.value = value;
}

function useExistingOnboardingProfile(profile) {
  if (!profile) return;
  $('#onboarding-provider').value = profile.provider_account_id;
  setOnboardingDefaults(true);
  const harness = harnessCatalog.find(item => item.id === profile.harness_type);
  selectExistingOnboardingValue($('#onboarding-harness'),profile.harness_type,harness?.label);
  setOnboardingModels();
  selectExistingOnboardingValue($('#onboarding-model'),profile.model || 'default',profile.model || 'Default model (harness decides)');
  $('#onboarding-profile-id').value = profile.id;
  selectExistingOnboardingValue($('#onboarding-workspace'),profile.workspace_provider,title(profile.workspace_provider));
  $('#onboarding-repository').value = profile.repository || '';
  $('#onboarding-base-branch').value = profile.base_branch || '';
  onboardingProfileID = profile.id;
}

function needsAgentInstall() {
  return !onboardingProfileID && !providerCatalog.some(item => installedHarnessesFor(item.provider).length);
}

function updateAccountStep() {
  const missing = needsAgentInstall();
  $('#onboarding-install-hint').hidden = !missing;
  $('#onboarding-next').disabled = missing || $('#onboarding-refresh-detection').disabled;
}

function showOnboardingStep(step) {
  showOnboardingError('');
  $('#onboarding-next').disabled = false;
  onboardingStep = Math.max(1,Math.min(4,step));
  document.querySelectorAll('[data-onboarding-step]').forEach(section => { section.hidden = Number(section.dataset.onboardingStep) !== onboardingStep; });
  const profileID = $('#onboarding-profile-id');
  if (onboardingStep === 3 && onboardingProfileID) profileID.value = onboardingProfileID;
  profileID.disabled = onboardingStep === 3 && Boolean(onboardingProfileID);
  $('#onboarding-progress').textContent = `${onboardingStep} of 4`;
  $('#onboarding-back').hidden = onboardingStep === 1;
  $('#queue-only').hidden = onboardingStep !== 4 || !firstJob();
  if (onboardingStep !== 4) $('#onboarding-next').textContent = 'Continue';
  if (onboardingStep === 2) updateAccountStep();
  if (onboardingStep === 4) renderOnboardingReview();
}

function showOnboardingError(message) {
  $('#onboarding-error').hidden = !message;
  $('#onboarding-error').textContent = message || '';
}

function firstJob() {
  return latestDashboard?.scheduler?.enabled === false && latestDashboard.tasks?.length === 0 && latestDashboard.runs?.length === 0;
}

async function finishJobCreation(task, start) {
  let failure = '';
  if (start) {
    try {
      if (!task?.id) throw new Error('Missing job ID. Review the queue before enabling scheduling.');
      await apiRequest('/v1/scheduler/enable?only_task_id=' + encodeURIComponent(task.id), {method:'POST'});
    } catch (error) { failure = error.message; }
  }
  const refreshError = await refresh();
  if (refreshError) {
    $('#error-banner').textContent = 'Job saved. Scheduling status is unknown. Refresh before making changes.';
    return false;
  }
  if (failure && latestDashboard.scheduler.enabled === false) {
    showSchedulerSetup(true);
    schedulerError('Job saved. Scheduling could not be confirmed. ' + failure);
  }
  return latestDashboard.scheduler.enabled === false;
}

function renderOnboardingReview() {
  const schedulerOn = Boolean(latestDashboard?.scheduler?.enabled);
  if (onboardingStep === 4) {
    $('#onboarding-next').dataset.requireOff = String(!schedulerOn);
    $('#onboarding-next').textContent = schedulerOn ? 'Create enabled job' : firstJob() ? 'Create job & enable scheduling' : 'Queue job & review scheduling';
    $('#onboarding-activation').textContent = schedulerOn
      ? 'This job will be saved enabled and can run when your capacity policy allows.'
      : firstJob() ? 'Automatic scheduling can run this job as soon as capacity allows and applies to future enabled jobs. Choose Queue only to keep scheduling off.'
      : 'This job will be saved enabled and wait in the queue. Next, review how to turn on automatic scheduling for all enabled jobs.';
  }
  const provider = providerCatalog.find(item => item.id === $('#onboarding-provider').value);
  const harness = harnessCatalog.find(item => item.id === $('#onboarding-harness').value);
  const selectedModel = $('#onboarding-model').value || 'default';
  const model = harnessModelsFor(harness, provider).find(item => item.id === selectedModel);
  $('#onboarding-review').innerHTML = `
    <div><span>Route</span><strong>${escapeHTML(providerName(provider?.provider || ''))} · ${escapeHTML(harness?.label || $('#onboarding-harness').value)} · ${escapeHTML(model ? modelLabel(model) : selectedModel)}</strong></div>
    <div><span>Workspace</span><strong>${escapeHTML(title($('#onboarding-workspace').value))} · ${escapeHTML($('#onboarding-repository').value)}</strong></div>
    <div><span>Activation</span><strong>Enabled · ${schedulerOn ? 'Scheduler is on; eligible work may run' : firstJob() ? 'Choose automatic scheduling or queue only' : 'Scheduler is off; job will wait'}</strong></div>`;
}

function syncOnboardingJobType() {
  const recurring = $('#onboarding-job-type').value === 'recurring';
  $('#onboarding-job-interval-field').hidden = !recurring;
  renderOnboardingReview();
}

async function saveOnboardingProfile() {
  showOnboardingError('');
  const id = $('#onboarding-profile-id').value.trim(), repository = $('#onboarding-repository').value.trim();
  if (!$('#onboarding-harness').value) throw new Error('Install a supported agent CLI before creating a profile.');
  if (!id) throw new Error('Choose a profile name.');
  if (!repository) throw new Error('Choose a repository path before continuing.');
  const existing = onboardingProfileID ? profiles.find(item => item.id === onboardingProfileID) : undefined;
  if (!onboardingProfileID && profiles.some(item => item.id === id)) throw new Error(`A profile named ${id} already exists. Choose another name.`);
  const harnessType = $('#onboarding-harness').value;
  const preserveHarnessConfiguration = existing?.harness_type === harnessType;
  const leavingHermes = existing?.harness_type === 'hermes' && harnessType !== 'hermes';
  const payload = {
    id, provider_account_id:$('#onboarding-provider').value, agent_context_id:leavingHermes ? '' : existing?.agent_context_id || '',
    harness_type:harnessType, model:$('#onboarding-model').value || 'default', budget_model_group:existing?.budget_model_group || '',
    workspace_provider:leavingHermes ? 'git-worktree' : $('#onboarding-workspace').value, repository, base_branch:$('#onboarding-base-branch').value.trim(),
    cleanup_policy:existing?.cleanup_policy || '', require_clean:existing?.require_clean || false,
    harness_command:preserveHarnessConfiguration ? existing?.harness_command || '' : '',
    harness_args:preserveHarnessConfiguration ? existing?.harness_args || [] : [], workspace_args:leavingHermes ? [] : existing?.workspace_args || [],
    prepare_command:existing?.prepare_command || '', finalize_command:existing?.finalize_command || '',
    on_usage_limit_command:existing?.on_usage_limit_command || '',
    retry_after_usage_limit:existing?.retry_after_usage_limit || false,
  };
  const persistedID = existing?.id || id;
  const saved = await apiRequest(existing ? `/v1/profiles/${encodeURIComponent(persistedID)}` : '/v1/profiles',{
    method:existing ? 'PATCH' : 'POST', body:JSON.stringify(existing ? {...payload,id:undefined} : payload),
  });
  onboardingProfileID = saved.id || persistedID;
  await loadProfiles(true);
}

async function saveOnboardingJob(queueOnly) {
  showOnboardingError('');
  const name = $('#onboarding-job-name').value.trim(), prompt = $('#onboarding-job-prompt').value.trim();
  if (!name) throw new Error('Name the job before creating it.');
  if (!prompt) throw new Error('Give the job a bounded prompt before creating it.');
  if ($('#onboarding-job-type').value === 'recurring' && !$('#onboarding-job-interval').value.trim()) throw new Error('Choose a minimum interval for the recurring job.');
  const start = !queueOnly && !$('#queue-only').hidden;
  const task = await apiRequest('/v1/tasks',{method:'POST',body:JSON.stringify({
    name, execution_profile_id:onboardingProfileID || $('#onboarding-profile-id').value.trim(), runtime_job_id:'',
    priority:50, type:$('#onboarding-job-type').value, dispatch_tier:$('#onboarding-job-tier').value,
    min_interval:$('#onboarding-job-type').value === 'recurring' ? $('#onboarding-job-interval').value.trim() : '', prompt, prompt_file:'', require_repo_change:false,
    enabled:true, require_scheduler_off:queueOnly || $('#onboarding-next').dataset.requireOff === 'true',
  })});
  onboardingStorage.set('completed','true');
  onboardingStorage.remove('dismissed');
  $('#onboarding-dialog').close();
  const waiting = await finishJobCreation(task,start);
  if (!start && !queueOnly && waiting) showSchedulerSetup(true);
}

async function advanceOnboarding(event) {
  $('#queue-only').disabled = true;
  const button = $('#onboarding-next');
  const back = $('#onboarding-back');
  button.disabled = true;
  back.disabled = true;
  try {
    if (onboardingStep === 3) { await saveOnboardingProfile(); showOnboardingStep(4); }
    else if (onboardingStep === 4) await saveOnboardingJob(event.currentTarget.id === 'queue-only');
    else showOnboardingStep(onboardingStep + 1);
  } catch (error) {
    if (onboardingStep === 4 && error.status === 409 && !(await refresh())) showOnboardingStep(4);
    showOnboardingError(error.message);
  }
  finally { $('#queue-only').disabled = false; button.disabled = false; back.disabled = false; if (onboardingStep === 2) updateAccountStep(); }
}

async function openOnboarding(step=1) {
  try {
    const [, , currentDashboard] = await Promise.all([
      loadProfiles(true), loadProfileOptions(), step === 'resume' ? apiRequest('/v1/dashboard') : Promise.resolve(latestDashboard),
    ]);
    if (currentDashboard) {
      latestDashboard = currentDashboard;
      providerCatalog = currentDashboard.providers.map(catalogProvider);
      providerAccounts = providerCatalog.map(provider => provider.id);
    }
    const providerReady = currentDashboard?.providers?.some(item => item.snapshot && !item.snapshot_stale);
    const resolvedStep = step === 'resume' ? (!providerReady ? 2 : (profiles.length ? 4 : 1)) : step;
    renderOnboardingAccounts();
    onboardingProfileID = '';
    setOnboardingDefaults();
    if (step === 'resume' && profiles.length) useExistingOnboardingProfile(profiles[0]);
    showOnboardingStep(resolvedStep);
    $('#onboarding-error').hidden = true;
    if (!$('#onboarding-dialog').open) $('#onboarding-dialog').showModal();
  } catch (error) {
    $('#error-banner').hidden = false;
    $('#error-banner').textContent = `Could not start setup: ${error.message}`;
  }
}

function renderGettingStarted(data) {
  const providerReady = data.providers.some(item => item.snapshot && !item.snapshot_stale);
  const checks = [
    {done:providerReady,label:providerReady ? 'Provider capacity detected' : 'Verify a provider subscription'},
    {done:profiles.length > 0,label:profiles.length ? 'Execution profile created' : 'Create an execution profile'},
    {done:data.tasks.length > 0,label:data.tasks.length ? 'First job created' : 'Create your first job'},
  ];
  const complete = checks.every(item => item.done);
  $('#getting-started').hidden = complete;
  $('#getting-started-steps').innerHTML = checks.map(item => `<li class="${item.done ? 'done' : ''}">${item.done ? '✓' : '○'} ${escapeHTML(item.label)}</li>`).join('');
  $('#getting-started-summary').textContent = `${checks.filter(item => item.done).length} of ${checks.length} setup checks complete.`;
}

async function considerFirstRun(data) {
  if (data.demo?.synthetic) return;
  if (!profilesLoaded) await loadProfiles(true);
  renderGettingStarted(data);
  if (onboardingEvaluated) return;
  onboardingEvaluated = true;
  if (!recordRoute() && !location.hash.startsWith('#Resets') && !data.tasks.length && !profiles.length && !onboardingStorage.get('dismissed') && !onboardingStorage.get('completed')) await openOnboarding(1);
}
// name is the window's accessible name when the visible label does not say
// which window it is (a Duet balance such as "$5.00 left").
function meter(label, remaining, reset, name = label) {
  const value = percent(remaining), tone = value < 15 ? "danger" : value < 35 ? "warn" : "";
  return `<div><div class="meter-head"><span>${escapeHTML(label)}</span><b>${value}% left</b></div><progress class="meter-progress ${tone}" max="100" value="${value}" aria-label="${escapeHTML(name)}: ${value}% remaining"></progress><div class="reset">Resets ${escapeHTML(relative(reset))} · ${escapeHTML(shortTime(reset))}</div></div>`;
}
// A window whose clock has not started: full, with no reset time yet because
// the provider starts the countdown on first use. Says how the clock runs
// rather than showing a made-up reset.
function notStartedMeter(label) {
  return `<div data-testid="short-window-not-started"><div class="meter-head"><span>${escapeHTML(label)}</span><b>100% left</b></div><progress class="meter-progress" max="100" value="100" aria-label="${escapeHTML(label)}: 100% remaining"></progress><div class="reset">Starts on first use · resets 5h after</div></div>`;
}
// Banked resets are on-demand refills of an exhausted window. Absent means the
// provider did not report them, which is not the same as zero, so the row is
// only drawn when a count is known.
const RESET_SOON_MS = 3 * 86400000;
const RESET_KINDS = {
  full: { label: 'Full', help: 'Refills the 5-hour and weekly limits.' },
  session: { label: '5-hour', help: 'Refills the 5-hour limit only.' },
  weekly: { label: 'Weekly', help: 'Refills the weekly limit.' },
  opus: { label: 'Opus', help: 'Refills the Opus weekly limit only.' },
  sonnet: { label: 'Sonnet', help: 'Refills the Sonnet weekly limit only.' },
  fable: { label: 'Fable', help: "Refills the 5-hour limit and the Fable allowance, and gives back what Fable used of the weekly limit. It doesn't reset the whole week." },
};
const resetExpiryText = (value) => {
  const date = new Date(value);
  const options = { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' };
  if (date.getFullYear() !== new Date().getFullYear()) options.year = 'numeric';
  return new Intl.DateTimeFormat(undefined, options).format(date);
};
// Why a held reset can't be spent now, in Claude Code's words.
const RESET_UNAVAILABLE = {
  paused: 'paused', not_started: "isn't active yet", cooldown: 'a reset was just used; try again in a minute',
  blocked_five_hour: "can't be used while you're at your 5-hour limit", blocked_seven_day: "can't be used while you're at your weekly limit",
  blocked_opus: "can't be used while you're at your Opus limit", blocked_sonnet: "can't be used while you're at your Sonnet limit",
  blocked_other: "can't be used while you're at another limit it doesn't refill", cannot_clear: "doesn't refill the limit you've reached",
  needs_limit: 'usable once you reach a limit it refills', unavailable: "can't be used right now",
};
const resetHeld = d => d.paused || (d.starts_at && new Date(d.starts_at) > Date.now());
const resetReasonText = d => d.unavailable_reason ? (RESET_UNAVAILABLE[d.unavailable_reason] || RESET_UNAVAILABLE.unavailable) : '';
// bankedResetGroups splits the reset details by kind, keeping each distinct
// expiry. It returns null unless the live details account for every reset in
// the aggregate count, so a partial or stale breakdown is never shown.
function bankedResetGroups(snap, count) {
  const details = (snap?.banked_reset_details || []).filter(d => d.resets_left > 0 && (!d.expires_at || new Date(d.expires_at) > Date.now()));
  // Held (paused or not yet started) resets are not in the count; list them
  // with their reason so they are not mistaken for usable ones.
  if (!details.length || details.filter(d => !resetHeld(d)).reduce((sum, d) => sum + d.resets_left, 0) !== count) return null;
  const groups = new Map();
  for (const d of details) {
    const kind = RESET_KINDS[d.kind] ? d.kind : '';
    const group = groups.get(kind) || { kind, count: 0, held: 0, expiries: new Map(), undated: 0, reasons: new Map() };
    if (resetHeld(d)) group.held += d.resets_left;
    else group.count += d.resets_left;
    const reason = resetReasonText(d);
    if (reason) group.reasons.set(reason, (group.reasons.get(reason) || 0) + d.resets_left);
    if (resetHeld(d)) { groups.set(kind, group); continue; }
    if (d.expires_at) group.expiries.set(d.expires_at, (group.expiries.get(d.expires_at) || 0) + d.resets_left);
    else group.undated += d.resets_left;
    groups.set(kind, group);
  }
  const order = ['full', 'weekly', 'session', 'fable', 'opus', 'sonnet', ''];
  return [...groups.values()].sort((a, b) => order.indexOf(a.kind) - order.indexOf(b.kind)).map(group => {
    const expiries = [...group.expiries.entries()].sort((a, b) => new Date(a[0]) - new Date(b[0]));
    const soonest = expiries[0]?.[0];
    return { ...group, lines: [...resetExpiryLines(group, expiries), ...[...group.reasons.entries()].map(([text, n]) => ({ soon: false, hint: true, text: group.count + group.held > 1 ? `${n} ${text}` : text.charAt(0).toUpperCase() + text.slice(1) }))], soonest, soon: soonest && new Date(soonest) - Date.now() < RESET_SOON_MS };
  });
}
// One line per distinct expiry, so many dates never wrap into one long run.
// Beyond MAX_EXPIRY_LINES the rest collapse into a single "+N more" line.
const MAX_EXPIRY_LINES = 3;
function resetExpiryLines(group, expiries) {
  if (!expiries.length && !group.undated) return [];
  const isSoon = at => new Date(at) - Date.now() < RESET_SOON_MS;
  if (expiries.length === 1 && !group.undated) {
    return [{ soon: isSoon(expiries[0][0]), text: `${group.count === 1 ? 'Expires' : 'All expire'} ${resetExpiryText(expiries[0][0])} · ${relative(expiries[0][0])}` }];
  }
  const lines = expiries.map(([at, n]) => ({ soon: isSoon(at), text: `Expires ${resetExpiryText(at)}${n > 1 ? ` ×${n}` : ''} · ${relative(at)}` }));
  if (group.undated) lines.push({ soon: false, text: `No expiry reported${group.undated > 1 ? ` ×${group.undated}` : ''}` });
  if (lines.length <= MAX_EXPIRY_LINES + 1) return lines;
  const hidden = expiries.slice(MAX_EXPIRY_LINES);
  const hiddenResets = hidden.reduce((sum, [, n]) => sum + n, 0) + group.undated;
  const last = hidden.length ? `, last ${resetExpiryText(hidden[hidden.length - 1][0])}` : '';
  return [...lines.slice(0, MAX_EXPIRY_LINES), { soon: false, text: `+${hiddenResets} more${last}` }];
}
// A publicly announced Codex reset whose deadline has not passed. It is a
// tracker report of a global reset, not proof this account refills, so it is
// worded as "expected" and never replaces the account's own reset times.
function pendingReset(item) {
  const p = item?.pending_reset;
  return p && p.expected_by && new Date(p.expected_by) > Date.now() ? p : null;
}
// expected_by is the announced deadline, so the reset is due *by* then, not
// at it: "Announced reset by 4:00 PM (in 3 hrs)".
function pendingResetText(p) {
  return `Announced reset by ${shortTime(p.expected_by)} (${relative(p.expected_by)})${p.firesale ? ' · firesale running' : ''}`;
}
function pendingResetNote(item) {
  const p = pendingReset(item);
  return p ? `<span class="pending-reset" data-testid="pending-reset">${escapeHTML(pendingResetText(p))}</span>` : '';
}
function pendingResetDetail(item) {
  const p = pendingReset(item);
  if (!p) return '';
  const who = p.source ? `@${p.source}` : 'a public post';
  // Tracker data is untrusted: only an https link is ever made clickable.
  const link = /^https:\/\//i.test(p.url || '') ? ` · <a href="${escapeHTML(p.url)}" target="_blank" rel="noopener noreferrer" aria-label="View the announcement by ${escapeHTML(who)} (opens in a new tab)">view post</a>` : '';
  const details = p.announcement_key ? ` · <a href="/#Resets/${encodeURIComponent(p.announcement_key)}">details</a>` : '';
  return `<div class="pending-reset-detail" data-testid="pending-reset-detail"><div class="meter-head"><span>Announced reset</span><b>unconfirmed</b></div><div class="reset">${p.kind === 'SCHEDULED' ? 'Scheduled' : 'Promised'} to land by ${escapeHTML(shortTime(p.expected_by))} (${escapeHTML(relative(p.expected_by))})${p.firesale ? ' · firesale running' : ''}</div><div class="reset">Announced by ${escapeHTML(who)}${link}${details} · not confirmed for this account</div></div>`;
}
function bankedResets(snap) {
  const count = snap?.banked_resets;
  if (count == null) return '';
  const help = `<i class="help" tabindex="0" data-help="One-time resets the provider has granted this account. Spending one refills an exhausted usage limit. Redeem it from the provider's own app or CLI.">?</i>`;
  const groups = count > 0 ? bankedResetGroups(snap, count) : null;
  if (groups) {
    const rows = groups.map(group => {
      const kind = RESET_KINDS[group.kind];
      const name = kind ? `${kind.label} reset${group.count + group.held === 1 ? '' : 's'}` : `Reset${group.count + group.held === 1 ? '' : 's'}`;
      const groupHelp = kind ? ` <i class="help" tabindex="0" data-help="${escapeHTML(kind.help)}">?</i>` : '';
      const lines = group.lines.map(line => `<div class="reset${line.soon ? ' soon' : ''}${line.hint ? ' hint' : ''}">${escapeHTML(line.text)}</div>`).join('');
      return `<div class="banked-reset-kind" data-reset-kind="${escapeHTML(group.kind || 'other')}"><div class="meter-head"><span>${escapeHTML(name)}${groupHelp}</span><b>${escapeHTML(group.count)}${group.held ? ` <small>+${escapeHTML(group.held)} held</small>` : ''}</b></div>${lines}</div>`;
    }).join('');
    return `<div class="banked-resets grouped" data-banked-resets="${escapeHTML(count)}"><div class="meter-head"><span>Banked resets ${help}</span><b>${escapeHTML(count)} available</b></div>${rows}</div>`;
  }
  // A stored expiry can lapse while the snapshot sits unrefreshed; never
  // show "Expires … ago".
  const expires = count > 0 && snap.banked_resets_expire_at && new Date(snap.banked_resets_expire_at) > Date.now() ? snap.banked_resets_expire_at : null;
  const soon = expires && new Date(expires) - Date.now() < RESET_SOON_MS;
  const detail = expires
    ? `${count === 1 ? 'Expires' : 'Next expires'} ${relative(expires)} · ${shortTime(expires)}`
    : count > 0 ? 'Spend one to refill an exhausted limit' : 'None available right now';
  return `<div class="banked-resets${soon ? ' soon' : ''}" data-banked-resets="${escapeHTML(count)}"><div class="meter-head"><span>Banked resets ${help}</span><b>${escapeHTML(count)} available</b></div><div class="reset">${escapeHTML(detail)}</div></div>`;
}
function policyControl(item, provider) {
  const defaultPolicy = item.default_policy || item.policy || 'default';
  const selected = item.policy_source === 'override' ? item.policy : '';
  const options = Object.keys(policyCatalog).sort().map(name =>
    `<option value="${escapeHTML(name)}"${selected === name ? ' selected' : ''}>${escapeHTML(title(name))}</option>`
  ).join('');
  // Without its own option a removed override would read as Default, and
  // picking Default would then not register as a change.
  const missing = selected && !policyCatalog[selected]
    ? `<option value="${escapeHTML(selected)}" selected disabled>${escapeHTML(title(selected))} · not configured</option>` : '';
  const configured = policyCatalog[item.policy] || {};
  const reserve = configured.rolling_reserve == null ? '' : ` · preserves ${percent(configured.rolling_reserve)}% of the current window`;
  return `<span class="policy-control"><label><span>Dispatch policy <i class="help" tabindex="0" data-help="Policies control how early Redline admits background work and how much short-window capacity it protects. Choose Default to follow YAML configuration.">?</i></span><select data-provider-policy="${escapeHTML(item.id)}" aria-label="${escapeHTML(title(provider))} dispatch policy"><option value=""${selected === '' ? ' selected' : ''}>Default · ${escapeHTML(title(defaultPolicy))}</option>${missing}${options}</select></label><small>Using ${escapeHTML(title(item.policy))} via ${escapeHTML(item.policy_source)}${escapeHTML(reserve)}</small></span>`;
}
const primerTime = (value, zone, weekday) => {
  if (!value) return '—';
  try { return new Intl.DateTimeFormat(undefined,{...(weekday ? {weekday:'short'} : {}),hour:'numeric',minute:'2-digit',timeZone:zone || undefined}).format(new Date(value)); }
  catch { return shortTime(value); }
};
const primerClock = (value, zone) => primerTime(value, zone, true);
const primerHour = (value, zone) => primerTime(value, zone, false);
function primerOutcome(attempt) {
  if (!attempt) return '';
  if (attempt.outcome === 'fired') {
    return {verified:'✓ opened a window',unverified:'⚠ sent, but no window opened',unknown:'sent, not confirmed',pending:'sent, confirming…'}[attempt.verification] || 'sent';
  }
  return {skipped:'skipped',failed:'✕ failed',running:'sending…'}[attempt.outcome] || attempt.outcome;
}
function primerSummary(item) {
  const status = item.primer;
  if (!status) return item.primer_error ? `<span class="primer-summary"><span class="primer-head"><span><b>Window primer</b><em>Unavailable</em></span></span><small class="primer-last failed">${escapeHTML(item.primer_error)}</small></span>` : '';
  const settings = status.settings || {}, zone = status.timezone;
  const on = settings.enabled;
  const mode = settings.mode === 'reset' ? 'After every reset' : `At ${(settings.times || []).join(', ') || '—'}${settings.days?.length ? ` · ${settings.days.map(title).join(' ')}` : ''}`;
  const next = on && status.next_ping_at ? `Next ping ${primerClock(status.next_ping_at, zone)}` : on ? 'No ping scheduled' : 'Off';
  const unsupported = status.supported === false ? `<small class="primer-last unverified">${escapeHTML(status.unsupported_reason || 'Unsupported for this account.')}</small>` : '';
  const forecast = on && status.forecast?.length
    ? `<small class="primer-forecast">${status.forecast.slice(0,4).map(window => `${escapeHTML(primerHour(window.start, zone))}–${escapeHTML(primerHour(window.end, zone))}`).join(' · ')}</small>` : '';
  const last = status.last_attempt;
  const lastLine = last ? `<small class="primer-last ${escapeHTML(last.outcome)} ${escapeHTML(last.verification || '')}">Last ${escapeHTML(relative(last.started_at))}: ${escapeHTML(primerOutcome(last))}${last.reason ? ` — ${escapeHTML(last.reason)}` : ''}</small>` : '';
  return `<span class="primer-summary${on ? ' on' : ''}"><span class="primer-head"><span><b>Window primer <i class="help" tabindex="0" data-help="Sends one tiny message so Claude's 5-hour window starts when you want it to. It skips when a window is already open or a Redline job is running on this account.">?</i></b><em>${escapeHTML(on ? mode : 'Off')}</em></span><button type="button" class="inline-button" data-primer-configure="${escapeHTML(item.id)}">Configure</button></span>${on ? `<small>${escapeHTML(next)} · ${escapeHTML(zone)}</small>` : ''}${unsupported}${forecast}${lastLine}</span>`;
}
function concurrencyStatus(item) {
  const active = item.active_runs || 0, maximum = item.max_concurrent_runs || 1;
  const source = item.concurrency_source === 'override' ? 'custom override' : `config default ${item.default_max_concurrent_runs || maximum}`;
  const reset = item.concurrency_source === 'override' ? `<button type="button" data-provider-concurrency-reset="${escapeHTML(item.id)}">Use default</button>` : '';
  const pools = Object.entries(item.pool_concurrency || {}).sort(([left],[right]) => left.localeCompare(right)).map(([pool,limit]) =>
    `<span><b>${escapeHTML(title(pool))}</b><i>${item.active_pool_claims?.[pool] || 0}/${limit}</i></span>`
  ).join('');
  return `<span class="concurrency-status"><span><b>Parallel runs <i class="help" tabindex="0" data-help="The provider limit caps all simultaneous runs. Hermes connection and context limits, plus optional allowance-pool limits, apply independently.">?</i></b><span class="concurrency-control"><input data-provider-concurrency="${escapeHTML(item.id)}" type="number" min="1" max="32" value="${maximum}" aria-label="${escapeHTML(title(item.provider))} parallel run limit"><i>${active}/${maximum} active · ${escapeHTML(source)}</i>${reset}</span></span>${pools ? `<small>${pools}</small>` : ''}</span>`;
}
// The command that signs a provider's CLI back in, or '' if unknown. Matches
// ProviderRecovery.loginCommand on macOS.
function loginCommand(provider) {
  return {muse:'muse-cli auth export', claude:'claude auth login', codex:'codex login', cursor:'agent login', antigravity:'agy login'}[String(provider || '').toLowerCase()] || '';
}
// Stale because the provider's CLI signed out: the one stale cause a person
// fixes, so it is named rather than left as "usage unavailable".
function signedOut(item) {
  return Boolean(item.snapshot_stale && item.usage_source?.reason === 'signed_out');
}
// The Cursor CLI that runs jobs and the Cursor app whose usage is read are
// signed in to different accounts (or one cannot be confirmed). Nothing is
// scheduled until they match.
function accountMismatch(item) {
  return Boolean(item.snapshot_stale && item.usage_source?.reason === 'account_mismatch');
}
// Cursor's account window is its monthly subscription. Decision reasons and
// details are phrased for the weekly allowances Claude and Codex have; say
// "monthly" instead of implying a week that does not exist.
function providerPressure(item) {
  const pressure = basePressure(item);
  if ((item.snapshot?.weekly?.period_seconds || 0) <= 8 * 86400) return pressure;
  const monthly = text => String(text || '').replace(/\bWeekly\b/g,'Monthly').replace(/\bweekly\b/g,'monthly').replace(/\bWeek resets\b/g,'Month resets');
  return {...pressure, label:monthly(pressure.label), detail:monthly(pressure.detail)};
}
function basePressure(item) {
  if (item.paused) return {label:'Paused',detail:'Scheduling is paused for this provider.',tone:'paused'};
  if (item.run_login_unknown) return {label:'Dispatch held · login unknown',detail:item.run_login_unknown,tone:'near'};
  if (item.snapshot?.weekly_unavailable && !item.snapshot_stale && item.weekly_policy === 'session_only') return {label:'Weekly not reported · session-only scheduling',detail:item.latest_decision?.reason || 'Scheduling uses the 5-hour window above its protected reserve; the hidden weekly cap is not reported.',tone:'neutral'};
  if (item.snapshot?.weekly_unavailable && !item.snapshot_stale && !['RUN','ADMIT'].includes(item.latest_decision?.decision)) return {label:'Dispatch held · weekly not reported',detail:'This account does not report a weekly limit, so Redline holds dispatch until a policy exists for it.',tone:'neutral'};
  if (accountMismatch(item)) return {
    label:'Accounts differ',
    detail:`${item.usage_source?.last_error || (item.provider === 'antigravity' ? 'The agy CLI is signed in to a different Google account than before.' : 'The Cursor CLI and the Cursor app are signed in to different accounts.')} Scheduling is paused until they match.`,
    tone:'near',
  };
  if (signedOut(item)) {
    const login = loginCommand(item.provider);
    return {label:'Signed out',detail:`${login ? `Run ${login} on this Mac to sign in again.` : 'Sign in again on this Mac.'} Scheduling is paused until usage can be read.`,tone:'near'};
  }
  if (item.snapshot_stale) return {
    label:'Usage unavailable',
    detail:'The last successful usage sample is stale. Scheduling is paused until a fresh sample is available.',
    tone:'near',
  };
  const current = item.latest_decision;
  if (!current) return {label:'Evaluating',detail:'Waiting for the first scheduler decision.',tone:'neutral'};
  const normalizedReason = ({
    'weekly remaining is well behind pace':'Weekly capacity surplus is above the configured pace trigger',
    'weekly remaining is behind configured pace':'Weekly capacity surplus meets a configured pace threshold',
    'weekly remaining meets pace threshold':'Weekly capacity surplus meets a configured pace threshold',
    'weekly remaining meets weekly-only pace threshold':'Weekly capacity left before reset meets a weekly-only pace threshold (no 5-hour limit)',
    'no pace threshold matched':'No actionable capacity surplus yet',
    'no actionable weekly overflow':'No actionable weekly surplus yet',
    'weekly remaining exceeds prorated short-window throughput':'Weekly capacity exceeds the remaining prorated 5-hour throughput',
  })[current.reason] || current.reason || '';
  if (current.decision === 'RUN') {
    const pressure = {
      behind: {label:'Run now · surplus',detail:'Standard background jobs are eligible.'},
      well_behind: {label:'Run now · surplus',detail:'More discretionary background jobs are eligible.'},
      expiring: {label:'Run now · high surplus',detail:'Jobs through the near-expiry tier are eligible because weekly allowance is at risk of expiring unused.'},
      firesale: {label:'Run now · firesale',detail:'All job tiers are eligible; firesale intervals and the provider\'s firesale concurrency limit are in effect.'},
    }[current.unlocked_tier] || {label:'Run now',detail:'Background work is eligible.'};
    const weekly = item.snapshot?.weekly;
    if (current.unlocked_tier === 'expiring' && weekly) {
      const remaining = percent(weekly.remaining), reset = relative(weekly.resets_at);
      if (item.snapshot?.short) {
        const reserve = percent(policyCatalog[item.policy]?.rolling_reserve || 0);
        return {label:pressure.label,detail:`Week resets ${reset}; ${remaining}% remains; ${reserve}% of the current 5-hour window is protected. ${normalizedReason}.`,tone:'triggered'};
      }
      return {label:pressure.label,detail:`Week resets ${reset}; ${remaining}% remains; no current 5-hour limit; ${Math.round((current.pace_gap || 0)*100)}% capacity surplus.`,tone:'triggered'};
    }
    return {label:pressure.label,detail:`${pressure.detail}${normalizedReason ? ` ${normalizedReason}.` : ''}`,tone:'triggered'};
  }
  if (current.mode === 'active_run') {
    return {label:'Running · limit reached',detail:current.reason || 'Redline is waiting for an active run to finish.',tone:'triggered'};
  }
  if (current.mode === 'window_slots') {
    if (current.reason === 'current 5-hour reserve protected') {
      return {label:'Protected · 5h reserve',detail:current.reason,tone:'protected'};
    }
    const margin = policyCatalog[item.policy]?.trigger_margin || 0;
    const distance = Math.max(0,margin - (current.overflow || 0));
    const points = Math.max(0,Math.ceil((distance * 100) - .000001));
    const projected = current.projected_trigger_at && new Date(current.projected_trigger_at) > new Date()
      ? `Likely eligible ${relative(current.projected_trigger_at)}`
      : '';
    return {
      label:projected || `Watching · ${points}% to trigger`,
      detail:`${current.projection_basis || 'Assumes weekly usage stays unchanged.'} ${points} percentage point${points === 1 ? '' : 's'} of additional projected weekly overflow needed.${normalizedReason ? ` ${normalizedReason}.` : ''}`,
      tone:points <= 2 ? 'near' : 'neutral',
    };
  }
  const pacePoints = Math.round((current.pace_gap || 0) * 100);
  if (current.projected_trigger_at && new Date(current.projected_trigger_at) > new Date()) {
    return {
      label:`Likely eligible ${relative(current.projected_trigger_at)}`,
      detail:`${current.projection_basis || 'Assumes weekly usage stays unchanged.'}${normalizedReason ? ` ${normalizedReason}.` : ''}`,
      tone:'neutral',
    };
  }
  if (pacePoints > 0) {
    return {label:`${pacePoints}% capacity surplus`,detail:normalizedReason || 'Waiting for a configured pace threshold.',tone:pacePoints >= 15 ? 'near' : 'neutral'};
  }
  return {label:'No actionable surplus',detail:normalizedReason || 'No dispatch threshold is currently active.',tone:'healthy'};
}
// ── API credits (OpenAI and Claude) ──────────────────────────────────────────────────────
// Dollars, the promotional grant's expiry, the floor and pacing rules, and the
// paid credit that is shown but never scheduled. Never a weekly, monthly or
// 5-hour figure and no capacity evidence: the balance is not a window.
// Grants lapse at 00:00 UTC, so the date is the UTC one: local time would
// show the day before everywhere west of Greenwich.
const creditsDate = (value, year = false) => new Intl.DateTimeFormat(undefined,{weekday:'short',month:'short',day:'numeric',timeZone:'UTC',...(year ? {year:'numeric'} : {})}).format(new Date(value));
const creditsGrantDate = (value) => creditsDate(value, new Date(value).getUTCFullYear() !== new Date().getUTCFullYear());
// The credits decision label and its reason, worded the same on every surface
// (mobile.js, macOS and the phone core keep the same map).
function creditsDecisionLabel(decision) {
  if (!decision) return 'Evaluating';
  if (decision.decision === 'RUN' || decision.decision === 'ADMIT') return decision.unlocked_tier === 'firesale' ? 'Run now · firesale' : 'Run now';
  if (decision.decision === 'UNKNOWN') return 'Dispatch held';
  const reason = decision.reason || '';
  return /in flight/.test(reason) ? 'Held · run in flight' : /floor/.test(reason) ? 'Held · at the floor' : /no promotional/.test(reason) ? 'Held · no promotional credit' : 'Holding credit';
}
const creditsReasonText = (reason) => reason ? `${reason.charAt(0).toUpperCase()}${reason.slice(1)}` : '';
// Onboarding for a credits account: no harness to install and no
// subscription; the balance is read with the account's saved keys.
function creditsOnboardingAccount(item, usageReady, source) {
  const out = creditsSignedOut(item);
  const balance = usageReady && !out
    ? `<li class="ready">Balance read from ${isClaudeCredits(item.provider) ? 'the Claude Console' : 'OpenAI'}</li>`
    : `<li class="needs-action">${out ? 'Session key needed' : 'Balance not read yet'} · <code>${escapeHTML(`redline account set-session-key ${item.id}`)}</code></li>`;
  return `<article class="onboarding-account">
      <div><strong>${escapeHTML(providerName(item.provider))}</strong><span>${escapeHTML(item.id)}</span></div>
      <ul>
        ${balance}
        <li>Jobs run with the account's API key · <code>${escapeHTML(`redline account set-api-key ${item.id}`)}</code></li>
        <li>Usage source · ${escapeHTML(usageSourceName(source))}</li>
      </ul>
    </article>`;
}
const CREDIT_GRANT_KINDS = {promo:'ChatGPT subscription grant', auto_recharge:'Auto recharge', purchase:'Purchased credit', other:'Credit grant'};
const CLAUDE_CREDIT_GRANT_KINDS = {...CREDIT_GRANT_KINDS, promo:'Claude subscription credit', other:'Other promotional credit'};
const creditGrantKinds = (provider) => isClaudeCredits(provider) ? CLAUDE_CREDIT_GRANT_KINDS : CREDIT_GRANT_KINDS;
// The signed-out fix: the CLI command, and on Claude where the key comes from.
function creditsSignedOutFix(item) {
  const command = `redline account set-session-key ${item.id}`;
  return isClaudeCredits(item.provider) ? `Paste the sessionKey cookie from platform.claude.com: ${command}` : `Run ${command}`;
}
function creditsPromoFraction(credits) {
  return credits?.promo_granted > 0 ? Math.max(0, Math.min(1, credits.promo_remaining / credits.promo_granted)) : 0;
}
function creditsTone(fraction) {
  const value = fraction * 100;
  return value < 15 ? 'danger' : value < 35 ? 'warn' : '';
}
function creditsExpiryLine(credits) {
  return credits?.promo_remaining > 0 && credits.expires_at ? `Expires ${relative(credits.expires_at)} · ${creditsDate(credits.expires_at)}` : 'No promotional credit';
}
// Words the window exactly ("1 hour 30 minutes"): the scheduler uses the full
// duration, so rounding would promise work earlier or later than it starts.
function creditsWindowText(seconds) {
  const secs = seconds || 259200;
  const unit = (n, word) => `${n} ${word}${n === 1 ? '' : 's'}`;
  if (secs % 86400 === 0) return unit(secs / 86400, 'day');
  const h = Math.floor(secs / 3600), m = Math.floor((secs % 3600) / 60), s = secs % 60;
  return [h && unit(h, 'hour'), m && unit(m, 'minute'), s && unit(s, 'second')].filter(Boolean).join(' ');
}
function creditsRuleLine(credits) {
  const pacing = credits.pacing === 'even' ? 'Even pacing across the grant' : `Firesale: runs within ${creditsWindowText(credits.firesale_window_seconds)} of expiry`;
  return `Jobs start above ${cursorMoney(credits.min_promo_balance || 0)} · ${pacing}`;
}
// Signed out means the platform session key is missing or expired.
function creditsSignedOut(item) {
  return item.account_status === 'signed_out' || signedOut(item);
}
// The window-based pressure words (surplus, pace, weekly not reported) do not
// describe a dollar balance; a held balance says why in the decision's words.
function creditsPressure(item) {
  if (item.paused || item.run_login_unknown) return basePressure(item);
  if (creditsSignedOut(item)) return {label:'Session key needed',detail:creditsSignedOutFix(item),tone:'near'};
  if (item.snapshot_stale) return {label:'Usage unavailable',detail:'The last balance read is out of date. Jobs are held until the balance can be read.',tone:'near'};
  const current = item.latest_decision;
  if (!current) return {label:'Evaluating',detail:'Waiting for the first scheduler decision.',tone:'neutral'};
  const label = creditsDecisionLabel(current), reason = creditsReasonText(current.reason);
  if (current.decision === 'RUN' || current.decision === 'ADMIT') return {label,detail:reason || 'Background work is eligible',tone:'triggered'};
  return {label,detail:reason || 'Waiting for the promotional balance to qualify',tone:current.decision === 'UNKNOWN' ? 'near' : 'neutral'};
}
function creditsCompact(item) {
  const snap = item.snapshot, credits = snap?.credits, stale = Boolean(item.snapshot_stale), out = creditsSignedOut(item);
  const label = String(item.label || '').trim(), name = providerName(String(item.provider).toLowerCase());
  const kinds = creditGrantKinds(item.provider);
  // Claude credits wear the Claude artwork; OpenAI credits keep the neutral $.
  const logo = isClaudeCredits(item.provider) ? '<span class="provider-logo claude" aria-hidden="true"><img src="/assets/claude.svg" alt=""></span>' : '<span class="provider-logo credits" aria-hidden="true">$</span>';
  const source = item.usage_source?.active || snap?.source || 'unknown';
  const fraction = creditsPromoFraction(credits), value = Number((fraction * 100).toFixed(1));
  const noPromo = Boolean(credits) && !(credits.promo_remaining > 0);
  const pressure = creditsPressure(item);
  const headline = out ? 'Session key needed'
    : !credits ? (stale ? 'Usage unavailable' : '—')
    : stale ? `Last known ${cursorMoney(credits.promo_remaining)}`
    : noPromo ? `${cursorMoney(0)} promo`
    : `${cursorMoney(credits.promo_remaining)} left`;
  const secondary = out ? creditsSignedOutFix(item)
    : stale ? `Last sample ${relative(snap?.observed_at)}`
    : credits ? creditsExpiryLine(credits) : 'Waiting for the balance';
  // Stale keeps the last-known bar, muted; signed out shows none.
  const barValue = out ? 0 : value, barTone = stale ? 'muted' : creditsTone(fraction);
  let details = `<p class="no-data">${escapeHTML(item.error || 'Waiting for usage data.')}</p>`;
  // Signed out, the old balance and decision are not shown: only the fix.
  if (out) details = `<span class="decision-detail ${escapeHTML(pressure.tone)}" data-testid="credits-signed-out"><b>${escapeHTML(pressure.label)}</b><span>${escapeHTML(pressure.detail)}</span></span>`;
  else if (credits) {
    const lastKnown = stale ? 'Last known p' : 'P';
    // A stale balance is a last-known figure, muted rather than coloured.
    const tone = stale ? 'muted' : creditsTone(fraction);
    const promo = noPromo
      ? `<div data-testid="credits-promo"><div class="meter-head"><span>${lastKnown}romotional credit</span><b>${escapeHTML(cursorMoney(0))}</b></div><progress class="meter-progress credits-progress" max="100" value="0" aria-label="No promotional credit"></progress><div class="reset credits-expiry">No promotional credit</div></div>`
      : `<div data-testid="credits-promo"><div class="meter-head"><span>${lastKnown}romotional credit</span><b>${escapeHTML(`${cursorMoney(credits.promo_remaining)} of ${cursorMoney(credits.promo_granted)} left`)}</b></div><progress class="meter-progress credits-progress ${tone}" max="100" value="${value}" aria-label="${value}% of promotional credit left"></progress><div class="reset credits-expiry">${escapeHTML(creditsExpiryLine(credits))}</div></div>`;
    const rules = `<div class="credits-rules" data-testid="credits-rules">${escapeHTML(creditsRuleLine(credits))}</div>`;
    const paid = credits.paid_available > 0 ? `<div class="credits-paid" data-testid="credits-paid"><span>Other credit</span><b>${escapeHTML(`${cursorMoney(credits.paid_available)} · shown only, never scheduled`)}</b></div>` : '';
    const grants = (credits.grants || []).filter(grant => grant.remaining > 0).map(grant =>
      `<div class="credits-grant" data-testid="credits-grant"><span>${escapeHTML(kinds[grant.kind] || kinds.other)}</span><b>${escapeHTML(`${cursorMoney(grant.remaining)} of ${cursorMoney(grant.amount)}`)}</b>${grant.expires_at ? `<i>expires ${escapeHTML(creditsGrantDate(grant.expires_at))}</i>` : ''}</div>`).join('');
    const decisionDetail = `<span class="decision-detail ${escapeHTML(pressure.tone)}"><b>${escapeHTML(pressure.label)}</b><span>${escapeHTML(pressure.detail)}${item.latest_decision_at ? ` · checked ${escapeHTML(relative(item.latest_decision_at))}` : ''}</span></span>`;
    details = `${decisionDetail}${concurrencyStatus(item)}<div class="meters">${promo}${rules}${paid}${grants ? `<div class="credits-grants"><span class="cursor-group-label">Grants</span>${grants}</div>` : ''}</div>`;
  }
  const sourceError = item.usage_source?.last_error && !out ? `<span class="source-error">${escapeHTML(item.usage_source.last_error)}</span>` : '';
  return `<div class="provider-compact credits-compact${stale ? ' stale' : ''}${out ? ' signed-out' : ''}" data-provider-id="${escapeHTML(item.id)}"><button class="provider-trigger" type="button" aria-label="Show ${escapeHTML([name, label].filter(Boolean).join(' '))} usage details">${logo}<span class="provider-summary"><span class="provider-copy-line"><strong class="provider-name" title="${escapeHTML([name, label].filter(Boolean).join(' · '))}"><span class="provider-name-text">${escapeHTML(name)}${label ? ` <span class="provider-account">${escapeHTML(label)}</span>` : ''}</span></strong><b>${escapeHTML(headline)}</b></span><span class="provider-window-line"><span>${escapeHTML(secondary)}</span></span><span class="provider-pressure ${escapeHTML(pressure.tone)}">${escapeHTML(pressure.label)}</span><progress class="compact-progress credits-progress ${barTone}" max="100" value="${barValue}" aria-label="${escapeHTML(headline)}"></progress></span></button><span class="provider-detail"><span class="detail-head"><strong>${stale && !out ? `Last known balance${label ? ` · ${escapeHTML(label)}` : ''}` : `${escapeHTML(name)}${label ? ` ${escapeHTML(label)}` : ''}`}</strong><span>${escapeHTML(title(source))} · ${snap ? `sampled ${escapeHTML(relative(snap.observed_at))}` : 'offline'}</span></span>${item.error && !out ? `<span class="source-error">${escapeHTML(item.error)}</span>` : ''}${sourceError}${details}</span></div>`;
}
function providerCompact(item) {
  if (isAPICredits(item.provider)) return creditsCompact(item);
  const snap = item.snapshot, provider = String(item.provider || item.id).toLowerCase();
  const stale = Boolean(item.snapshot_stale);
  const source = item.usage_source?.active || snap?.source || 'unknown';
  const icon = provider === 'claude' || provider === 'duet' ? 'claude.svg' : provider === 'cursor' || provider === 'antigravity' || provider === 'muse' ? '' : 'codex.svg';
  // A Team seat reports no weekly window: no weekly number and no weekly
  // bar. Its 5-hour window is the number it does have, so the headline and
  // the bar show that instead, labelled 5h -- never as a weekly figure.
  const notReported = Boolean(snap?.weekly_unavailable) && !stale;
  const weekly = snap?.weekly, value = weekly ? percent(weekly.remaining) : 0;
  const shortHeadline = notReported && !weekly
    ? (snap?.short ? percent(snap.short.remaining) : snap?.short_window_not_started ? 100 : null)
    : null;
  const tone = weekly ? (value < 35 ? 'warn' : '') : shortHeadline !== null && shortHeadline < 35 ? 'warn' : '';
  // Several accounts of one provider: the owner's label names the tile.
  const label = String(item.label || '').trim() || antigravityPool(item);
  const plan = String(snap?.plan || '').trim();
  // Cursor's subscription resets monthly; its account window is not a week.
  const monthly = (weekly?.period_seconds || 0) > 8 * 86400;
  const periodWord = monthly ? 'monthly' : 'weekly';
  const pressure = providerPressure(item);
  const weeklyReset = stale ? `Last sample ${relative(snap?.observed_at)}` : notReported ? 'Weekly not reported' : weekly ? `${monthly ? 'Month' : 'Week'} resets ${relative(weekly.resets_at)}` : 'Weekly reset unavailable';
  // An untouched window has no reset yet: the provider starts its clock on
  // first use. It is full, not absent, and no reset time is invented for it.
  const login = loginCommand(item.provider);
  const shortWindow = accountMismatch(item) ? (provider === 'antigravity' ? 'Google account changed' : 'CLI and app accounts differ') : signedOut(item) ? (login ? `Signed out · run ${login}` : 'Signed out') : stale ? 'Fresh usage required' : snap?.short
    ? `5h ${percent(snap.short.remaining)}% · resets ${relative(snap.short.resets_at)}`
    : snap?.short_window_not_started ? '5h 100% · starts on first use'
    : snap?.short_window_unavailable ? '5h unavailable · dispatch held'
    : provider === 'muse' ? 'Personal assistant'
    : snap ? 'No 5h limit' : '5h unavailable';
  let details = `<p class="no-data">${escapeHTML(item.error || 'Waiting for usage data.')}</p>`;
  if (snap) {
    const windows = [];
    const lastKnown = stale ? 'Last known ' : '';
    if (snap.short) windows.push(meter(`${lastKnown}5-hour window`,snap.short.remaining,snap.short.resets_at));
    else if (snap.short_window_not_started) windows.push(notStartedMeter(`${lastKnown}5-hour window`));
    else if (snap.short_window_unavailable) windows.push('<div data-testid="short-window-unavailable"><div class="meter-head"><span>5-hour window</span><b>unavailable</b></div><div class="reset">Reset time unavailable · dispatch holds until readable</div></div>');
    const duetCredit = item.display_balance;
    const accountWindow = monthly ? 'monthly subscription' : 'weekly allowance';
    if (snap.weekly) windows.push(meter(`${lastKnown}${duetCredit || accountWindow}`,snap.weekly.remaining,snap.weekly.resets_at,`${lastKnown}${accountWindow}${duetCredit ? ` (${duetCredit})` : ''}`));
    else if (snap.weekly_unavailable) windows.push(`<div data-testid="weekly-not-reported"><div class="meter-head"><span>weekly allowance</span><b>not reported</b></div><div class="reset">Weekly limit not reported for this account · ${item.weekly_policy === 'session_only' ? 'session-only scheduling' : 'dispatch holds'}</div></div>`);
    (snap.allowances || []).filter(window => window.scope === 'model').forEach(window => {
      const model = `${lastKnown}${window.source_label || title(window.key)}`, inferred = window.reset_inferred ? ' · reset inferred' : '';
      const period = { weekly: ' weekly allowance', monthly: ' monthly allowance' }[window.role] || '';
      windows.push(meter(`${model}${inferred}`,window.remaining,window.resets_at,`${model}${period}${inferred}`));
    });
    const resets = bankedResets(snap);
    if (resets) windows.push(resets);
    const pending = pendingResetDetail(item);
    if (pending) windows.push(pending);
    const decisionDetail = `<span class="decision-detail ${escapeHTML(pressure.tone)}"><b>${escapeHTML(pressure.label)}</b><span>${escapeHTML(pressure.detail)}${item.latest_decision_at ? ` · checked ${escapeHTML(relative(item.latest_decision_at))}` : ''}</span></span>`;
    details = `${decisionDetail}${policyControl(item, provider)}${primerSummary(item)}${concurrencyStatus(item)}<div class="meters">${windows.join('')}</div>`;
  }
  const cached = capacityCache.get(item.id);
  // Empirical capacity is estimated per weekly window; it has no meaning for
  // a monthly subscription, so a monthly provider does not show or load it.
  const evidence = monthly ? '' : cached ? renderCapacityEvidence(cached) : '<span class="capacity-loading">Open to load empirical capacity evidence.</span>';
  const sourceError = item.usage_source?.last_error && !signedOut(item) ? `<span class="source-error">${escapeHTML(item.usage_source.last_error)}</span>` : '';
  return `<div class="provider-compact${stale ? ' stale' : ''}" data-provider-id="${escapeHTML(item.id)}"><button class="provider-trigger" type="button" aria-label="Show ${escapeHTML([title(provider), label].filter(Boolean).join(' '))} usage details${pendingReset(item) ? `. ${escapeHTML(pendingResetText(pendingReset(item)))}` : ''}"><span class="provider-logo ${escapeHTML(provider)}">${icon ? `<img src="/assets/${icon}" alt="">` : `<span aria-hidden="true">${escapeHTML(providerName(provider).charAt(0))}</span>`}</span><span class="provider-summary"><span class="provider-copy-line"><strong class="provider-name" title="${escapeHTML([providerName(provider), label, plan].filter(Boolean).join(' · '))}"><span class="provider-name-text">${escapeHTML(providerName(provider))}${label ? ` <span class="provider-account">${escapeHTML(label)}</span>` : ''}</span>${plan ? `<small class="cursor-plan provider-plan">${escapeHTML(plan)}</small>` : ''}</strong><b>${stale ? 'Usage unavailable' : weekly ? `${value}% ${periodWord}` : shortHeadline !== null ? `${shortHeadline}% 5h` : '—'}</b></span><span class="provider-window-line"><span>${escapeHTML(shortWindow)}</span><span>${escapeHTML(weeklyReset)}</span></span><span class="provider-pressure ${escapeHTML(pressure.tone)}">${escapeHTML(pressure.label)}</span>${shortHeadline !== null ? `<progress class="compact-progress ${tone}" max="100" value="${shortHeadline}" aria-label="${shortHeadline}% 5-hour remaining"></progress>` : notReported ? '' : `<progress class="compact-progress ${tone}" max="100" value="${stale ? 0 : value}" aria-label="${stale ? 'Usage unavailable' : `${value}% ${periodWord} remaining`}"></progress>`}${pendingResetNote(item)}</span></button><span class="provider-detail"><span class="detail-head"><strong>${stale ? `Last known usage${label ? ` · ${escapeHTML(label)}` : ''}` : `${escapeHTML(title(provider))}${label ? ` ${escapeHTML(label)}` : ''} capacity`}</strong><span>${escapeHTML(title(source))} · ${snap ? `sampled ${escapeHTML(relative(snap.observed_at))}` : 'offline'}</span></span>${item.error ? `<span class="source-error">${escapeHTML(item.error)}</span>` : ''}${sourceError}${details}${monthly ? '' : `<span class="capacity-evidence" data-capacity-evidence${cached ? ' data-loaded="true"' : ''}>${evidence}</span>`}</span></div>`;
}
// ── Cursor usage (display only) ─────────────────────────────────────────────
// Cursor's monthly model pools, Grok Bot's weekly allowance, on-demand spend and
// credits are shown for reference. Redline cannot dispatch to Cursor, so this
// card has no policy, pause or queue controls and never feeds scheduling.
const cursorDate = (value) => new Intl.DateTimeFormat(undefined,{weekday:'short',month:'short',day:'numeric',hour:'numeric',minute:'2-digit',timeZoneName:'short'}).format(new Date(value));
const cursorMoney = (value) => new Intl.NumberFormat(undefined,{style:'currency',currency:'USD'}).format(value);
function cursorAmount(value, unit) {
  if (unit === 'usd') return cursorMoney(value);
  if (unit === 'percent') return `${Math.round(value)}%`;
  const n = Number.isInteger(value) ? String(value) : value.toFixed(1);
  return unit ? `${n} ${unit}` : n;
}
// Freshness is judged against expires_at on this clock, not the server's flag,
// with the same 2-minute grace the server uses: OpenUsage rotates its card a
// few seconds after expiry, which is not the same as missing a refresh.
const CURSOR_STALE_GRACE_MS = 2 * 60 * 1000;
function cursorStale(report) {
  if (!report?.fetched_at) return false;
  return !report.expires_at || new Date(report.expires_at).getTime() + CURSOR_STALE_GRACE_MS <= Date.now();
}
function cursorState(report) {
  const hasData = (report.meters || []).length || (report.balances || []).length;
  if (!hasData) return {label:'No data', tone:'paused'};
  if (cursorStale(report)) return {label:'Out of date', tone:'near'};
  if ((report.errors || []).length) return {label:'Partial', tone:'near'};
  return {label:'Up to date', tone:'healthy'};
}
function cursorLimit(meter) { return meter.limit > 0 ? meter.limit : null; }
function cursorMeter(meter, lastKnown) {
  const label = `${lastKnown ? 'Last known ' : ''}${meter.label}`;
  const reset = meter.resets_at ? `Resets ${relative(meter.resets_at)} · ${cursorDate(meter.resets_at)}` : 'Reset date not reported';
  const limit = cursorLimit(meter);
  if (limit == null) {
    // No denominator: report what was spent, never a bar or a percentage.
    const spent = meter.unit === 'usd' ? `${cursorMoney(meter.used)} spent` : `${cursorAmount(meter.used, meter.unit)} used`;
    return `<div class="cursor-meter" data-testid="cursor-meter-${escapeHTML(meter.key)}"><div class="meter-head"><span>${escapeHTML(label)}</span><b>${escapeHTML(spent)}</b></div><div class="reset">${escapeHTML(meter.resets_at ? reset : 'No limit reported')}</div></div>`;
  }
  // What is left, like every provider meter: a full bar is plenty, and the
  // tone thresholds are the same 35% / 15% left.
  const leftPct = Math.max(0, Math.min(100, (limit - meter.used) / limit * 100));
  const exhausted = meter.used >= limit;
  const left = Math.round(leftPct);
  const tone = exhausted || left < 15 ? 'danger' : left < 35 ? 'warn' : '';
  const value = exhausted ? 'Used up'
    : meter.unit === 'percent' && limit === 100 ? `${left}% left`
    : `${cursorAmount(limit - meter.used, meter.unit)} of ${cursorAmount(limit, meter.unit)} left`;
  const detail = exhausted && meter.resets_at ? `Available again ${relative(meter.resets_at)} · ${cursorDate(meter.resets_at)}` : reset;
  return `<div class="cursor-meter${exhausted ? ' exhausted' : ''}" data-testid="cursor-meter-${escapeHTML(meter.key)}"><div class="meter-head"><span>${escapeHTML(label)}</span><b>${escapeHTML(value)}</b></div><progress class="meter-progress ${tone}" max="100" value="${leftPct.toFixed(1)}" aria-label="${escapeHTML(meter.label)} ${left}% remaining"></progress><div class="reset">${escapeHTML(detail)}</div></div>`;
}
function cursorBalance(balance, lastKnown) {
  const label = `${lastKnown ? 'Last known ' : ''}${balance.label}`;
  const upcoming = (balance.expires_at || []).filter(value => new Date(value) > Date.now()).sort();
  const detail = upcoming.length ? `<div class="reset">Next expires ${escapeHTML(relative(upcoming[0]))} · ${escapeHTML(cursorDate(upcoming[0]))}</div>` : '';
  return `<div class="cursor-meter" data-testid="cursor-balance-${escapeHTML(balance.key)}"><div class="meter-head"><span>${escapeHTML(label)}</span><b>${escapeHTML(cursorAmount(balance.available, balance.unit))} available</b></div>${detail}</div>`;
}
// Rail summary: Grok Bot's weekly meter first, then the two monthly pools, each
// described on its own. Never merged into one figure.
function cursorDescribe(meter, short) {
  const name = short && meter.key === 'autoUsage' ? 'Cursor' : short && meter.key === 'apiUsage' ? 'Other' : meter.label;
  const limit = cursorLimit(meter);
  if (limit == null) return `${name} ${meter.unit === 'usd' ? `${cursorMoney(meter.used)} spent` : cursorAmount(meter.used, meter.unit)}`;
  if (meter.used >= limit) return `${name} used up`;
  return `${name} ${Math.round(Math.max(0, limit - meter.used) / limit * 100)}% left`;
}
function cursorSummaryParts(report, stale) {
  if (!report.fetched_at) return ['Waiting for usage data', ''];
  if (stale) return [`Last read ${relative(report.fetched_at)}`, 'Fresh usage required'];
  const meters = report.meters || [];
  const grok = meters.find(meter => meter.key === 'grokBot');
  const monthly = meters.filter(meter => meter.key === 'autoUsage' || meter.key === 'apiUsage');
  return [
    grok ? `${cursorDescribe(grok)}${grok.resets_at ? ` · resets ${relative(grok.resets_at)}` : ''}` : 'Grok Bot not reported',
    monthly.map(meter => cursorDescribe(meter, true)).join(' · '),
  ];
}
// With a Cursor provider account the monthly pools gate Cursor jobs, so the
// card must not claim Redline ignores them. Grok Bot, on-demand and credits
// never schedule anything either way.
function cursorScheduled() {
  return (latestDashboard?.providers || []).some(provider => provider.provider === 'cursor');
}
function cursorCompact(report) {
  if (!report) return '';
  const scheduled = cursorScheduled();
  const badge = scheduled
    ? '<b class="usage-only-badge" title="Monthly pools schedule Cursor jobs on the Cursor account card. Grok Bot, on-demand spend and credits never do.">Usage detail</b>'
    : '<b class="usage-only-badge" title="Shown for reference. Redline does not schedule or submit work to Cursor or Grok Bot.">Usage only</b>';
  const explainer = scheduled
    ? '<b>Usage detail</b><span>The monthly pools here gate jobs on the Cursor account above. Grok Bot, on-demand spend and credits are shown for reference and never schedule work.</span>'
    : '<b>Usage only · not a queue</b><span>Redline shows this for reference. It does not schedule, pause or submit jobs to Cursor or Grok Bot, and none of these meters affect Claude or Codex decisions.</span>';
  const stale = cursorStale(report), state = cursorState(report), meters = report.meters || [], balancesList = report.balances || [];
  const groups = [['monthly','Monthly · billing cycle'],['weekly','Weekly'],['on_demand','On-demand spend']].map(([group, heading]) => {
    const rows = meters.filter(meter => meter.group === group);
    return rows.length ? `<div class="cursor-group" data-testid="cursor-group-${group}"><span class="cursor-group-label">${escapeHTML(heading)}</span><div class="meters">${rows.map(meter => cursorMeter(meter, stale)).join('')}</div></div>` : '';
  }).join('');
  const balances = balancesList.length
    ? `<div class="cursor-group" data-testid="cursor-group-balances"><span class="cursor-group-label">Credits</span><div class="meters">${balancesList.map(balance => cursorBalance(balance, stale)).join('')}</div></div>` : '';
  const source = report.source === 'openusage' ? 'OpenUsage' : report.source === 'cursor' ? 'Cursor (built-in)' : '';
  const updated = report.fetched_at ? `${source ? `${source} · ` : ''}read ${relative(report.fetched_at)}` : 'not read yet';
  const errors = (report.errors || []).slice(0, 2).map(error => `<span class="source-error">${escapeHTML(error)}</span>`).join('');
  const refreshError = report.refresh_error ? `<span class="source-error">${escapeHTML(report.refresh_error)}</span>` : '';
  const partial = meters.length && (report.errors || []).length ? '<p class="cursor-note">Some Cursor usage could not be read; the rest is shown.</p>' : '';
  const notReported = (report.not_reported || []).length && (meters.length || balancesList.length)
    ? `<p class="cursor-note" data-testid="cursor-not-reported">Not reported: ${escapeHTML(report.not_reported.join(', '))}</p>` : '';
  const empty = !meters.length && !balancesList.length
    ? `<p class="no-data">${escapeHTML(report.fetched_at ? 'Cursor reported no usage meters.' : 'Waiting for the first Cursor usage read.')}</p>` : '';
  const [primary, secondary] = cursorSummaryParts(report, stale);
  const plan = report.plan ? ` <small class="cursor-plan">${escapeHTML(report.plan)}</small>` : '';
  return `<div class="provider-compact cursor-compact${stale ? ' stale' : ''}" data-provider-id="cursor-usage" data-testid="cursor-card" data-stale="${stale}"><button class="provider-trigger" type="button" aria-label="Show Cursor usage details (${scheduled ? 'usage detail' : 'usage only, not scheduled'})"><span class="provider-logo cursor" aria-hidden="true">C</span><span class="provider-summary"><span class="provider-copy-line"><strong title="${escapeHTML(['Cursor', report.plan].filter(Boolean).join(' · '))}">Cursor${plan}</strong>${badge}</span><span class="provider-window-line"><span>${escapeHTML(primary)}</span>${secondary ? `<span>${escapeHTML(secondary)}</span>` : ''}</span><span class="provider-pressure ${escapeHTML(state.tone)}" data-testid="cursor-state">${escapeHTML(state.label)}</span></span></button><span class="provider-detail"><span class="detail-head"><strong>${stale ? 'Last known Cursor usage' : 'Cursor usage'}</strong><span>${escapeHTML(updated)}</span></span><span class="decision-detail paused" data-testid="cursor-usage-only">${explainer}</span>${errors}${refreshError}${partial}${empty}${groups}${balances}${notReported}</span></div>`;
}
let cursorRenderedStale = null;
function renderCursorCard(report, keepOpen = false) {
  const strip = $('#usage-strip');
  const existing = strip.querySelector('.cursor-compact');
  const wasOpen = keepOpen || existing?.classList.contains('open');
  existing?.remove();
  cursorRenderedStale = report ? cursorStale(report) : null;
  if (!report) return;
  const template = document.createElement('template');
  template.innerHTML = cursorCompact(report);
  const card = template.content.firstElementChild;
  strip.appendChild(card);
  if (wasOpen) { alignProviderDetail(card); card.classList.add('open'); }
  card.addEventListener('mouseenter', () => alignProviderDetail(card));
  card.querySelector('.provider-trigger').addEventListener('focus', () => alignProviderDetail(card));
  card.querySelector('.provider-trigger').addEventListener('click', event => {
    event.stopPropagation();
    alignProviderDetail(card);
    document.querySelectorAll('.provider-compact.open').forEach(open => { if (open !== card) open.classList.remove('open'); });
    card.classList.toggle('open');
  });
  card.querySelector('.provider-detail').addEventListener('click', event => event.stopPropagation());
}
// The provider tiles are disclosure buttons: tell assistive tech whether their
// details panel is showing. The panel is visible while the tile is open (click),
// focused or hovered, so mirror all three rather than only the click-toggled class.
function syncProviderExpanded() {
  document.querySelectorAll('.provider-compact').forEach(card => {
    const trigger = card.querySelector('.provider-trigger');
    if (trigger) trigger.setAttribute('aria-expanded', String(card.classList.contains('open') || card.matches(':focus-within') || card.matches(':hover')));
  });
}
{
  const strip = $('#usage-strip');
  new MutationObserver(syncProviderExpanded).observe(strip, {subtree: true, childList: true, attributes: true, attributeFilter: ['class']});
  strip.addEventListener('focusin', syncProviderExpanded);
  strip.addEventListener('focusout', () => setTimeout(syncProviderExpanded));
  strip.addEventListener('pointerover', syncProviderExpanded);
  strip.addEventListener('pointerout', () => setTimeout(syncProviderExpanded));
}
// Re-render once the report crosses its expiry, even if no new data arrives.
setInterval(() => {
  const report = latestDashboard?.cursor_usage;
  if (report && cursorStale(report) !== cursorRenderedStale) { renderCursorCard(report); layout?.cursorExpired(); }
}, 1000);
// The details panel opens below its tile, left-aligned; a tile in the
// right-hand columns would push it past the window, so it opens leftwards.
function alignProviderDetail(card) {
  const detail = card.querySelector('.provider-detail');
  if (!detail) return;
  // Narrow windows show details as a fixed full-width panel; leave it be.
  if (getComputedStyle(detail).position === 'fixed') { card.classList.remove('detail-left'); return; }
  const width = detail.offsetWidth || 390;
  card.classList.toggle('detail-left', card.getBoundingClientRect().left + 8 + width > document.documentElement.clientWidth - 8);
}
function providerError(message) {
  const banner = $('#accountSheet')?.open ? $('#account-error') : $('#error-banner');
  banner.hidden = false;
  banner.textContent = message;
}
function wireProviderDetails() {
  document.querySelectorAll('.provider-compact:not(.cursor-compact)').forEach(card => {
    const trigger = card.querySelector('.provider-trigger');
    card.addEventListener('mouseenter', () => alignProviderDetail(card));
    trigger.addEventListener('focus', () => alignProviderDetail(card));
    trigger.addEventListener('click', () => alignProviderDetail(card));
    card.addEventListener('mouseenter', () => loadCapacityEvidence(card));
    trigger.addEventListener('focus', () => loadCapacityEvidence(card));
    trigger.addEventListener('click', event => {
      event.stopPropagation();
      document.querySelectorAll('.provider-compact.open').forEach(open => { if (open !== card) open.classList.remove('open'); });
      card.classList.toggle('open');
      if (card.classList.contains('open')) loadCapacityEvidence(card);
    });
  });
  document.querySelectorAll('#usage-strip [data-provider-policy]').forEach(select => {
    select.addEventListener('click', event => event.stopPropagation());
    select.addEventListener('change', async event => {
      event.stopPropagation();
      const control = event.currentTarget, providerID = control.dataset.providerPolicy;
      control.disabled = true;
      try {
        await apiRequest(`/v1/providers/${encodeURIComponent(providerID)}/policy`, {
          method: 'PATCH', body: JSON.stringify({policy: control.value})
        });
        await refresh();
      } catch (error) {
        providerError(`Could not update provider policy: ${error.message}`);
        control.disabled = false;
      }
    });
  });
  document.querySelectorAll('#usage-strip [data-provider-concurrency]').forEach(input => {
    input.addEventListener('click', event => event.stopPropagation());
    input.addEventListener('change', async event => {
      event.stopPropagation();
      const control = event.currentTarget, providerID = control.dataset.providerConcurrency;
      const limit = Number(control.value);
      if (!Number.isInteger(limit) || limit < 1 || limit > 32) {
        providerError('Provider parallel runs must be between 1 and 32.');
        return;
      }
      control.disabled = true;
      try {
        await apiRequest(`/v1/providers/${encodeURIComponent(providerID)}/concurrency`, {
          method:'PATCH', body:JSON.stringify({max_concurrent_runs:limit})
        });
        await refresh();
      } catch (error) {
        providerError(`Could not update provider concurrency: ${error.message}`);
        control.disabled = false;
      }
    });
  });
  document.querySelectorAll('#usage-strip [data-primer-configure]').forEach(button => {
    button.addEventListener('click', event => {
      event.stopPropagation();
      openPrimer(event.currentTarget.dataset.primerConfigure);
    });
  });
  document.querySelectorAll('#usage-strip [data-provider-concurrency-reset]').forEach(button => {
    button.addEventListener('click', async event => {
      event.stopPropagation();
      const control = event.currentTarget, providerID = control.dataset.providerConcurrencyReset;
      control.disabled = true;
      try {
        await apiRequest(`/v1/providers/${encodeURIComponent(providerID)}/concurrency`, {
          method:'PATCH', body:JSON.stringify({max_concurrent_runs:0})
        });
        await refresh();
      } catch (error) {
        providerError(`Could not reset provider concurrency: ${error.message}`);
        control.disabled = false;
      }
    });
  });
}
function evidenceRows(items = []) {
  return items.slice(0,4).map(item => `<span><b>${escapeHTML(item.key)}</b><i>${percent(item.fraction_of_measured_tokens)}%</i></span>`).join('') || '<em>No classified evidence</em>';
}
function accountingSummary(accounting) {
  if (!accounting) return 'No weighted accounting estimate';
  const low = compactNumber(accounting.estimated_capacity_low), high = compactNumber(accounting.estimated_capacity_high);
  const amount = accounting.unit === 'usd_api_equivalent' ? `$${low}–$${high}` : `${low}–${high}`;
  const unit = accounting.unit === 'usd_api_equivalent' ? 'API-dollar equivalent' : title(accounting.unit);
  return `${amount} ${unit} · ${percent(accounting.pricing_coverage)}% priced`;
}
function renderCapacityEvidence(data) {
  const estimate = data.weekly || data.short;
  if (!estimate) return '<span class="capacity-loading">Not enough correlated usage evidence yet.</span>';
  const measured = estimate.measured_tokens || {}, total = measured.total || 0;
  const mix = [['uncached',measured.input],['cached',measured.cache_read],['output',measured.output],['cache write',measured.cache_creation]]
    .filter(([,tokens]) => tokens > 0)
    .map(([label,tokens]) => `<span>${escapeHTML(label)} <b>${total ? Math.round(tokens/total*100) : 0}%</b></span>`).join('');
  const crossCheck = data.ratio_derived_weekly_tokens ? ` · 5h cross-check ${compactNumber(data.ratio_derived_weekly_tokens)}${data.ratio_derived_difference != null ? ` (${Math.round(data.ratio_derived_difference*100)}% apart)` : ''}` : '';
  return `<span class="capacity-card"><span class="capacity-title"><strong>Empirical ${escapeHTML(estimate.window)} capacity</strong><i class="confidence ${escapeHTML(estimate.confidence)}">${escapeHTML(estimate.confidence)}</i></span><b class="capacity-total">${escapeHTML(compactNumber(estimate.estimated_tokens?.total))} processed tokens</b><span class="capacity-meta">${percent(estimate.attribution_coverage)}% attributed · ${estimate.closed_spans || 0}/${estimate.observed_spans || 0} drain spans${escapeHTML(crossCheck)} · ${escapeHTML(accountingSummary(estimate.accounting))}</span><span class="token-mix">${mix}</span><span class="evidence-label">Sources</span><span class="evidence-rows">${evidenceRows(estimate.sources)}</span><span class="evidence-label">Models</span><span class="evidence-rows">${evidenceRows(estimate.models)}</span></span>`;
}
async function loadCapacityEvidence(card) {
  const target = card.querySelector('[data-capacity-evidence]');
  if (!target || target.dataset.loaded === 'true' || target.dataset.loading === 'true') return;
  const providerID = card.dataset.providerId;
  if (capacityCache.has(providerID)) {
    target.innerHTML = renderCapacityEvidence(capacityCache.get(providerID)); target.dataset.loaded = 'true';
    return;
  }
  target.dataset.loading = 'true';
  target.innerHTML = '<span class="capacity-loading">Loading empirical capacity evidence…</span>';
  try {
    const response = await fetch(`/v1/providers/${encodeURIComponent(providerID)}/capacity`), data = await response.json();
    if (!response.ok) throw new Error(data.error || `HTTP ${response.status}`);
    capacityCache.set(providerID, data);
    target.innerHTML = renderCapacityEvidence(data); target.dataset.loaded = 'true';
  } catch (error) {
    target.innerHTML = `<span class="capacity-loading error">Capacity evidence unavailable: ${escapeHTML(error.message)}</span>`;
  } finally { target.dataset.loading = 'false'; }
}
function resetHold(task, now = Date.now()) {
  if (task.state !== 'queued' || !task.retry_not_before) return null;
  const retry = new Date(task.retry_not_before);
  return retry.getTime() > now ? retry : null;
}
function taskSchedule(task, now = Date.now()) {
  const schedulerOff = !latestDashboard?.scheduler?.enabled && task.enabled && task.state === 'queued';
  const firesaleInterval = task.type === 'recurring' && task.firesale_min_interval > 0
    ? ` · ${duration(task.firesale_min_interval).replace(' minimum','')} in firesale` : '';
  // One-off jobs never re-run after success, so an interval has no effect on them.
  const interval = task.type === 'recurring' ? duration(task.min_interval) : 'Runs once';
  // A run that stopped at the usage limit leaves its task queued until the reset.
  const retryNotBefore = resetHold(task, now);
  const recurrence = (schedulerOff ? 'Waiting for global scheduling'
    : retryNotBefore ? `Usage limit reached · ${task.resume_run_id ? 'continues' : 'restarts'} after reset` : interval) + firesaleInterval;
  const status = schedulerOff ? 'Ready · scheduler off' : retryNotBefore ? (task.resume_run_id ? `Resumes ${relative(retryNotBefore)}` : `Retry after ${shortTime(retryNotBefore)}`) : task.state;
  const statusClass = schedulerOff || retryNotBefore ? 'wait' : task.state;
  return { recurrence, status, statusClass, retryNotBefore, schedulerOff };
}
const statusIcons = new Map([
  ['queued', 'M8 1.5a6.5 6.5 0 1 0 0 13 6.5 6.5 0 0 0 0-13 M8 4v4l3 1.5'],
  ['running', 'M4 2.5v11L13 8Z'],
  ['completed', 'M2 8l4 4 8-8'],
  ['failed', 'M8 1.5a6.5 6.5 0 1 0 0 13 6.5 6.5 0 0 0 0-13 M8 4.5v4 M8 11.3v.2'],
  ['disabled', 'M5.5 3v10 M10.5 3v10'],
  ['wait', 'M3 2h10 M3 14h10 M4 2v2q0 2 4 4-4 2-4 4v2 M12 2v2q0 2-4 4 4 2 4 4v2'],
]);
function statusBadge(state, label, held = false) {
  const kind = statusIcons.has(state) ? state : 'unknown';
  const path = statusIcons.get(kind) || 'M3 8h10';
  return `<span class="status job-badge ${kind}"${held ? ' data-testid="usage-limit-hold"' : ''}><svg aria-hidden="true" viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="${path}"/></svg>${escapeHTML(label)}</span>`;
}
function renderTasks(tasks) {
  if (layout) return layout.queue(tasks);
  const byState = (state) => tasks.filter(task => task.state === state).length;
  const running = byState('running'), failed = byState('failed'), disabled = byState('disabled');
  const summary = [`${tasks.length} job${tasks.length === 1 ? '' : 's'}`];
  if (running) summary.push(`${running} running`);
  if (failed) summary.push(`${failed} failed`);
  if (disabled) summary.push(`${disabled} disabled`);
  $('#task-count').textContent = summary.join(' · ');
  $('#task-count').classList.toggle('count-attention', failed > 0);
  $('#tasks-body').innerHTML = tasks.length ? tasks.map(task => {
    const { recurrence, status, statusClass, retryNotBefore } = taskSchedule(task);
    return `<tr class="task-row" data-task-row="${escapeHTML(task.id)}" tabindex="0"><td><span class="priority">P${task.priority}</span></td><td><span class="job-name">${escapeHTML(task.name)}</span><span class="subtle">${escapeHTML(task.id)}</span></td><td><span class="tier tier-${escapeHTML(task.dispatch_tier || 'behind')}">${escapeHTML(dispatchTierLabel(task.dispatch_tier || 'behind'))}</span></td><td><span class="tag">${escapeHTML(task.provider_account_id)}</span><span class="tag">${escapeHTML(task.model || task.harness_type)}</span></td><td><span class="job-name">${escapeHTML(task.type === 'one_off' ? 'One-off' : title(task.type))}</span><span class="subtle">${escapeHTML(recurrence)}${task.require_repo_change ? ' · repo change required' : ''}</span></td><td>${statusBadge(statusClass, status === task.state ? title(status) : status, retryNotBefore)}</td><td><button class="manage-button" type="button" data-task="${escapeHTML(task.id)}" aria-label="Manage ${escapeHTML(task.name)}">Manage</button></td></tr>`;
  }).join('') : '<tr><td colspan="7" class="empty">No jobs are queued yet. Create one to start using spare capacity.</td></tr>';
  document.querySelectorAll('.manage-button').forEach(button => button.addEventListener('click',event => { event.stopPropagation(); openTask(button.dataset.task); }));
  document.querySelectorAll('[data-task-row]').forEach(row => {
    row.addEventListener('click',() => openTask(row.dataset.taskRow));
    row.addEventListener('keydown',event => {
      if (event.key === 'Enter' || event.key === ' ') {
        event.preventDefault();
        openTask(row.dataset.taskRow);
      }
    });
  });
}
function setToggleActive(button, active) {
  button.classList.toggle('active', active);
  button.setAttribute('aria-pressed', String(active));
}
function showMoreButton(total, kind, expanded, noun) {
  if (total <= ACTIVITY_PREVIEW) return '';
  const label = expanded ? `Show latest ${ACTIVITY_PREVIEW}` : `Show all ${total} ${noun}`;
  return `<button type="button" class="show-more" data-show-more="${kind}">${label}</button>`;
}
function artifactLinks(artifacts = []) {
  return artifacts.filter(artifact => /^https?:\/\//i.test(artifact.url || '')).map(artifact =>
    `<a href="${escapeHTML(artifact.url)}" target="_blank" rel="noreferrer">${escapeHTML(artifact.label || title(artifact.type || 'link'))} ↗</a>`
  ).join('');
}
function renderRuns(runs, unreadRuns = 0) {
  latestRuns = runs;
  $('#run-count').textContent = unreadRuns
    ? unreadRuns > runs.length ? `${unreadRuns} new` : `${unreadRuns} new · ${runs.length} total`
    : `${runs.length} run${runs.length === 1 ? '' : 's'}`;
  $('#run-count').classList.toggle('has-unread', unreadRuns > 0);
  $('#mark-runs-read').hidden = unreadRuns === 0;
  const visible = showAllRuns ? runs : runs.slice(0, ACTIVITY_PREVIEW);
  $('#runs-list').innerHTML = runs.length
    ? visible.map(run => {
      const unread = (run.state === 'completed' || run.state === 'failed') && !run.activity_read_at;
      const route = [run.actual_provider || run.provider_account_id, run.actual_model].filter(Boolean).join(' · ');
      const limited = run.outcome === 'usage_limit_waiting';
      const badge = limited ? statusBadge('wait', 'Usage limit') : statusBadge(run.state, title(run.state));
      const outcome = !limited && run.outcome && run.outcome !== run.state ? title(run.outcome) : '';
      const summary = run.summary || run.error || `${title(run.state)} run`;
      return `<div class="activity-shell ${unread ? 'unread' : ''}"><button type="button" class="activity activity-action" data-run="${escapeHTML(run.id)}"><span class="activity-body"><strong>${escapeHTML(taskNames.get(run.task_id) || run.task_id)}${unread ? '<em class="new-label">New</em>' : ''}</strong><span class="activity-desc result-summary">${escapeHTML(summary)}</span><span class="activity-meta">${escapeHTML([route, outcome].filter(Boolean).join(' · '))}</span></span><span class="activity-side">${badge}<time>${escapeHTML(relative(run.completed_at || run.started_at))}</time><span class="activity-open">View details →</span></span></button>${run.artifacts?.some(artifact => artifact.url) ? `<div class="activity-artifacts" data-artifacts-run="${escapeHTML(run.id)}">${artifactLinks(run.artifacts)}</div>` : ''}</div>`;
    }).join('') + showMoreButton(runs.length, 'runs', showAllRuns, 'runs')
    : '<p class="empty">No runs yet. Completed and failed runs will appear here.</p>';
  document.querySelectorAll('[data-run]').forEach(button => button.addEventListener('click', () => openLogs(button.dataset.run)));
  wireShowMore('runs', () => { showAllRuns = !showAllRuns; renderRuns(latestRuns, unreadRuns); });
}
function wireShowMore(kind, toggle) {
  const button = document.querySelector(`[data-show-more="${kind}"]`);
  if (button) button.addEventListener('click', () => keepingFocus(toggle));
}
function failureMessage(run,task) {
  if (run.error && run.error !== 'harness exited with code 1') return run.error;
  if (task?.harness_type === 'claude-code') {
    return 'Claude Code stopped unexpectedly. Open the logs for details. If its session expired, run `claude auth login`, then retry.';
  }
  if (task?.harness_type === 'codex-cli') {
    return 'Codex CLI stopped unexpectedly. Open the logs for details. If its session expired, run `codex login`, then retry.';
  }
  return run.error || 'The agent stopped unexpectedly. Open the run logs for details.';
}
async function retrySavedJob(id, pausedAccount) {
  // The service resumes the confirmed account and retries together, and refuses
  // both if the job has moved to another account.
  const body = JSON.stringify(pausedAccount ? {resume_account:pausedAccount} : {});
  try {
    await apiRequest(`/v1/tasks/${encodeURIComponent(id)}/retry`,{method:'POST',body});
  } catch (error) {
    if (!pausedAccount) throw error;
    const stale = await refresh() ? ' The dashboard could not refresh, so it may be out of date.' : '';
    if (error.status < 500) throw new Error(error.message + stale);
    // The response was lost or failed, so the change may still have been made.
    throw new Error(`Could not confirm the retry. Scheduling may have resumed for all jobs on ${pausedAccount}. ${error.message}${stale}`);
  }
}
function renderFailure(tasks,runs,providers) {
  const failure = runs.find(run => {
    if (run.state !== 'failed') return false;
    const task = tasks.find(item => item.id === run.task_id);
    return !task || task.state === 'failed';
  });
  const alert = $('#failure-alert');
  if (!failure) {
    alert.hidden = true;
    alert.innerHTML = '';
    return;
  }
  const task = tasks.find(item => item.id === failure.task_id);
  // A failed job can be moved to another account before it is retried, so the
  // retry follows the job's account, not the one the failed run used.
  const retryAccount = task?.provider_account_id || failure.provider_account_id;
  const providerPaused = providers.find(item => item.id === retryAccount)?.paused === true;
  const pausedNote = retryAccount === failure.provider_account_id ? 'scheduling paused' : `${retryAccount} scheduling paused`;
  const taskName = task?.name || failure.task_id;
  alert.innerHTML = `<span class="failure-icon" aria-hidden="true">!</span><span class="failure-copy"><span class="eyebrow">JOB NEEDS ATTENTION</span><strong>${escapeHTML(taskName)}</strong><span>${escapeHTML(failureMessage(failure,task))}</span><small>${escapeHTML(failure.provider_account_id)} · failed ${escapeHTML(relative(failure.completed_at || failure.started_at))}${providerPaused ? ` · ${escapeHTML(pausedNote)}` : ''}</small></span><span class="failure-actions"><button class="quiet-button" type="button" data-failure-logs="${escapeHTML(failure.id)}">View logs</button><button class="primary-button" type="button" data-failure-retry="${escapeHTML(failure.task_id)}">${providerPaused ? 'Resume & retry' : 'Retry job'}</button></span>`;
  alert.hidden = false;
  alert.querySelector('[data-failure-logs]').addEventListener('click',event => openLogs(event.currentTarget.dataset.failureLogs));
  alert.querySelector('[data-failure-retry]').addEventListener('click',async event => {
    const button = event.currentTarget;
    if (providerPaused && !confirm(`Resume scheduling for all jobs on ${retryAccount} and retry “${taskName}”?`)) return;
    button.disabled = true;
    try {
      await retrySavedJob(button.dataset.failureRetry, providerPaused && retryAccount);
      await refresh();
    } catch(error) {
      $('#error-banner').hidden = false;
      $('#error-banner').textContent = `Could not retry failed job: ${error.message}`;
      button.disabled = false;
    }
  });
}
function renderAttempts(attempts) {
  latestAttempts = attempts;
  $('#attempt-count').textContent = `${attempts.length} event${attempts.length === 1 ? '' : 's'}`;
  const visible = showAllAttempts ? attempts : attempts.slice(0, ACTIVITY_PREVIEW);
  $('#attempts-list').innerHTML = attempts.length
    ? visible.map(a => `<div class="activity"><i class="activity-dot ${escapeHTML(a.outcome)}"></i><div><strong>${escapeHTML(title(a.outcome))} · ${escapeHTML(a.provider_account_id)}</strong><p>${escapeHTML(a.reason || a.error || a.mode || 'Scheduler evaluated capacity')}</p></div><time>${escapeHTML(relative(a.completed_at))}</time></div>`).join('') + showMoreButton(attempts.length, 'attempts', showAllAttempts, 'events')
    : '<p class="empty">No scheduler decisions recorded yet.</p>';
  wireShowMore('attempts', () => { showAllAttempts = !showAllAttempts; renderAttempts(latestAttempts); });
}
function renderHealth(health, attempts) {
  const healthy = health.status === 'ok' || health.status === 'healthy';
  $('#health-pill').className = `health-pill ${healthy ? '' : 'bad'}`;
  $('#health-pill').innerHTML = `<i></i><span>${healthy ? 'healthy' : 'Recent errors'}</span>`;
  const latest = attempts[0], recentError = attempts.find(attempt => attempt.outcome === 'error');
  const latestState = latest
    ? `The newest scheduler check was ${latest.outcome}${latest.completed_at ? ` ${relative(latest.completed_at)}` : ''}.`
    : 'No recent scheduler check is available.';
  const cause = recentError ? ` Latest sampled cause: ${recentError.error || recentError.reason}.` : '';
  const failureParts = [];
  if (health.failed_runs) failureParts.push(`${health.failed_runs} job${health.failed_runs === 1 ? '' : 's'} failed`);
  if (health.dispatch_errors) failureParts.push(`${health.dispatch_errors} dispatch check${health.dispatch_errors === 1 ? '' : 's'} failed`);
  if (health.notification_failures) failureParts.push(`${health.notification_failures} notification${health.notification_failures === 1 ? '' : 's'} failed`);
  const detail = healthy
    ? (health.failed_runs
      ? `${health.failed_runs} agent job${health.failed_runs === 1 ? '' : 's'} failed during the last ${health.window}, but scheduler dispatch and notifications are healthy. Job failures remain visible in Recent work.`
      : `No scheduler dispatch or notification failures were recorded during the last ${health.window}.`)
    : `${failureParts.join(', ') || 'An operation failed'} during the rolling ${health.window}; this does not mean the service is currently offline. ${latestState}${cause}`;
  $('#health-explainer').innerHTML = `<strong>${healthy ? 'Operational health' : 'Recent failures'}</strong><p>${escapeHTML(detail)}</p>`;
}
// The live stream redraws lists every few seconds. A focused control is found again
// by what it acts on, so its replacement can take the keyboard focus back.
const focusAttributes = ['data-run','data-task','data-task-row','data-job','data-account','data-cursor','data-more','data-show-more','data-failure-logs','data-failure-retry'];
// The account panel is rebuilt on every update, and its controls carry no record ids.
const panelFocusAttributes = ['id','data-primer-configure','data-provider-concurrency-reset','data-help','aria-label','href'];
function focusSelector(element) {
  const container = element?.parentElement?.closest('[id]');
  if (!container) return '';
  const attributes = element.closest('#sheetBody') ? [...focusAttributes, ...panelFocusAttributes] : focusAttributes;
  const name = attributes.find(attribute => element.hasAttribute(attribute));
  const tile = element.matches('.provider-trigger') && element.closest('[data-provider-id]');
  let target = '';
  if (name) target = `[${name}="${CSS.escape(element.getAttribute(name))}"]`;
  else if (tile) target = `[data-provider-id="${CSS.escape(tile.dataset.providerId)}"] .provider-trigger`;
  // Two runs can link the same URL, so a result link is found within its own run.
  else if (element.matches('.activity-artifacts a')) target = `[data-artifacts-run="${CSS.escape(element.closest('[data-artifacts-run]').dataset.artifactsRun)}"] a[href="${CSS.escape(element.getAttribute('href'))}"]`;
  return target && `#${CSS.escape(container.id)} ${target}`;
}
function keepingFocus(draw) {
  const element = document.activeElement, selector = focusSelector(element);
  draw();
  if (selector && !element.isConnected) document.querySelector(selector)?.focus({preventScroll:true});
}
// A dialog hands focus back to its opener, which a redraw may have replaced meanwhile.
// The account panel is itself a dialog that opens further dialogs.
let pageFocus = null, panelFocus = null;
document.addEventListener('focusin', event => {
  const dialog = event.target.closest('dialog');
  const focused = {element: event.target, selector: focusSelector(event.target)};
  if (!dialog) pageFocus = focused;
  else if (dialog.id === 'accountSheet') panelFocus = focused;
});
document.addEventListener('close', () => {
  const open = document.querySelector('dialog[open]');
  if (open && open.id !== 'accountSheet') return;
  // Focus may still be reported inside the closed dialog, or already on the body or panel.
  const active = document.activeElement;
  if (active !== document.body && active !== open && !active.closest('dialog:not([open])')) return;
  const last = open ? panelFocus : pageFocus;
  if (last?.selector && !last.element.isConnected) document.querySelector(last.selector)?.focus({preventScroll:true});
}, true);
function render(data) { keepingFocus(() => draw(data)); applyDashboardRoute(); }
function draw(data) {
  const editing = layout?.beforeRender(data);
	 document.body.dataset.updatedAt = data.generated_at;
  latestDashboard = data;
  resets.dashboard(data);
  document.body.classList.toggle('demo-mode', Boolean(data.demo?.synthetic));
  const demoPill = $('#demo-pill');
  demoPill.hidden = !data.demo?.synthetic;
  if (data.demo?.synthetic) demoPill.querySelector('b').textContent = data.demo.scenario || 'synthetic';
  policyCatalog = data.policies || {};
  taskNames = new Map(data.tasks.map(task => [task.id, task.name]));
  providerCatalog = data.providers.map(catalogProvider);
  providerAccounts = providerCatalog.map(provider => provider.id);
  const openProviderID = document.querySelector('.provider-compact.open')?.dataset.providerId;
  const cursorWasOpen = document.querySelector('.cursor-compact.open') != null;
  $('#usage-strip').innerHTML = data.providers.map(providerCompact).join(''); wireProviderDetails();
  renderCursorCard(data.cursor_usage || null, cursorWasOpen);
  if (openProviderID) {
    document.querySelectorAll('.provider-compact').forEach(card => {
      if (card.dataset.providerId === openProviderID) { alignProviderDetail(card); card.classList.add('open'); loadCapacityEvidence(card); }
    });
  }
  const policies = new Set(data.providers.map(provider => provider.policy).filter(Boolean));
  $('#policy').textContent = policies.size > 1 ? 'per provider' : ([...policies][0] || data.active_policy || '—');
  $('#next-check').textContent = data.scheduler.next_cycle_at ? relative(data.scheduler.next_cycle_at) : data.scheduler.enabled ? 'starting' : 'disabled';
  $('#settings').hidden = false;
  settingsButton('notification-settings').hidden = !data.mac_alerts;
  const eligible = data.providers.filter(item => item.primer);
  settingsButton('primer-settings').hidden = !eligible.length;
  $('#primer-accounts').innerHTML = eligible.map(item => {
    const { settings, supported, antigravity_partner } = item.primer;
    const state = supported === false ? 'Unavailable' : !settings.enabled ? 'Off' : settings.mode === 'reset' ? 'After every reset' : settings.times.join(', ');
    const name = antigravity_partner ? 'Antigravity · Claude and GPT' : 'Claude Code';
    return `<button type="button" class="quiet-button" data-primer-account="${escapeHTML(item.id)}"><span>${escapeHTML(item.label || item.id)}<small>${name}</small></span><b>${escapeHTML(state)}</b></button>`;
  }).join('');
  renderResetAccounts(data.providers);
  if ($('#settings-nav [aria-pressed=true]').hidden) selectSettings('account-settings');
  $('#scheduling-state').classList.toggle('enabled', data.scheduler.enabled);
  $('#scheduling-state').textContent = data.scheduler.enabled ? 'on' : 'off';
  $('#scheduler-stop').hidden = !data.scheduler.enabled;
  $('#scheduler-banner').hidden = data.scheduler.enabled;
  $('#scheduler-banner-primer').hidden = !data.providers.some(provider => provider.primer?.settings?.enabled);
  $('#scheduler-banner span').textContent = data.tasks.some(task => task.enabled && task.state === 'queued')
    ? 'Automatic dispatch is off. Queued jobs will wait until you enable scheduling.'
    : 'Automatic dispatch is off. Configure jobs now, then review how to enable scheduling.';
  $('#active-runs').textContent = data.health.active_runs;
  $('#updated-at').textContent = `Updated ${shortTime(data.generated_at)}`;
  renderHealth(data.health,data.attempts); renderFailure(data.tasks,data.runs,data.providers); renderTasks(data.tasks); renderRuns(data.runs,data.unread_runs || 0); renderAttempts(data.attempts);
  $('#error-banner').hidden = !dashboardRouteError;
  if (dashboardRouteError) $('#error-banner').textContent = dashboardRouteError;
  layout?.afterRender(data, editing);
  // The first-run guide belongs to the control room, not the Efficiency page.
  if (!document.body.classList.contains('efficiency-page')) considerFirstRun(data).catch(() => {});
}
async function openLogs(runID, { isCurrent = () => true, acknowledge = true } = {}) {
  let run;
  try {
    run = latestRuns.find(item => item.id === runID) || await apiRequest(`/v1/runs/${encodeURIComponent(runID)}`);
  } catch (error) {
    if (isCurrent()) {
      $('#error-banner').hidden = false;
      $('#error-banner').textContent = `Could not open run: ${error.message}`;
    }
    return false;
  }
  if (!isCurrent()) return;
  currentRun = runID; currentLogView = 'formatted';
  $('#log-title').textContent = run ? (taskNames.get(run.task_id) || run.task_id) : runID;
  $('#log-context').textContent = run
    ? `${runID} · ${title(run.state)} · ${run.provider_account_id} · started ${relative(run.started_at)}`
    : runID;
  const result = $('#run-result');
  if (run && (run.summary || run.artifacts?.length || run.warnings?.length)) {
    const route = [run.actual_provider, run.actual_model].filter(Boolean).join(' · ');
    result.innerHTML = `${run.summary ? `<p>${escapeHTML(run.summary)}</p>` : ''}${route ? `<small>Actual route · ${escapeHTML(route)}</small>` : ''}${run.artifacts?.length ? `<div class="result-artifacts">${artifactLinks(run.artifacts)}${run.artifacts.filter(artifact => !artifact.url).map(artifact => `<span>${escapeHTML(artifact.label)}${artifact.path ? ` · ${escapeHTML(artifact.path)}` : ''}</span>`).join('')}</div>` : ''}${run.warnings?.length ? `<ul>${run.warnings.map(warning => `<li>${escapeHTML(warning)}</li>`).join('')}</ul>` : ''}`;
    result.hidden = false;
  } else {
    result.hidden = true; result.innerHTML = '';
  }
  $('#logs-dialog').showModal();
  document.querySelectorAll('.log-tabs button[data-stream]').forEach(b => setToggleActive(b,b.dataset.stream === 'stdout'));
  document.querySelectorAll('[data-log-view]').forEach(b => setToggleActive(b,b.dataset.logView === currentLogView));
  // A saved URL may be opened by another site, a reload, or browser history.
  // Only an explicit dashboard action should acknowledge shared activity.
  const mark = $('#mark-run-read');
  const unread = !run.activity_read_at && (run.state === 'completed' || run.state === 'failed');
  mark.hidden = !unread || acknowledge;
  mark.disabled = false;
  mark.textContent = 'Mark as Read';
  async function markRead() {
    if (mark.disabled || currentRun !== runID || !isCurrent()) return;
    mark.disabled = true;
    try {
      await apiRequest(`/v1/runs/${encodeURIComponent(runID)}/read`, {method:'POST'});
      run.activity_read_at = new Date().toISOString();
      if (currentRun === runID) mark.hidden = true;
      refresh();
    } catch {
      if (currentRun !== runID || !isCurrent()) return;
      mark.disabled = false;
      mark.hidden = false;
      mark.textContent = 'Could not mark as read. Retry';
    }
  }
  mark.onclick = markRead;
  if (unread && acknowledge) markRead();
  await loadLog('stdout');
}
function logUsage(usage = {}) {
  const parts = [];
  if (usage.input_tokens != null || usage.input != null) parts.push(`${tokenNumber(usage.input_tokens ?? usage.input)} input`);
  const cached = usage.cached_input_tokens ?? usage.cache_read_input_tokens ?? usage.cache_read_tokens;
  if (cached != null) parts.push(`${tokenNumber(cached)} cached`);
  if (usage.output_tokens != null || usage.output != null) parts.push(`${tokenNumber(usage.output_tokens ?? usage.output)} output`);
  const reasoning = usage.reasoning_output_tokens ?? usage.reasoning ?? usage.thinking_tokens;
  if (reasoning != null) parts.push(`${tokenNumber(reasoning)} reasoning`);
  return parts.join(' · ');
}
function contentText(content) {
  if (typeof content === 'string') return content;
  if (!Array.isArray(content)) return '';
  return content.filter(item => item?.type === 'text' && item.text).map(item => item.text).join('\n');
}
// A message's content is a plain string or an array of blocks.
function contentBlocks(content) { return Array.isArray(content) ? content : []; }
// Antigravity's agy names its stream records with "event", not "type".
function formattedAgyEvent(event) {
  if (event.event === 'init') return `SESSION STARTED\n${event.init?.model || ''}`.trim();
  if (event.event === 'step_update') {
    const step = event.step_update || {};
    if (step.step_type === 'tool') {
      const error = step.tool_info?.error?.message;
      return `TOOL · ${step.tool_name || step.tool_info?.name || 'call'}${error ? `\n${error}` : ''}`;
    }
    if (step.step_type === 'agent_response' && step.text_delta?.trim()) return `ASSISTANT\n${step.text_delta.trimEnd()}`;
    return `STEP · ${title(step.step_type || 'update')}`;
  }
  if (event.event === 'result') {
    const result = event.result || {};
    const refused = (result.denied_actions || []).map(item => item?.action).filter(Boolean);
    const text = [result.response?.trim(), result.error].filter(Boolean).join('\n') || '(no response)';
    const usage = logUsage(result.usage);
    return `RESULT · ${title(String(result.status || 'complete').toLowerCase())}\n${text}${refused.length ? `\nRefused: ${refused.join(' · ')}` : ''}${usage ? `\n${usage}` : ''}`;
  }
  return title(event.event);
}
function formattedLogLine(line) {
  let event;
  try { event = JSON.parse(line); } catch (_) { return line; }
  if (!event.type && typeof event.event === 'string') return formattedAgyEvent(event);
  const type = event.type || 'event';
  if (type === 'muse.result') return `RESULT · Muse\n${event.output || '(no response)'}`;
  if (type === 'hermes.result') {
    const usage = logUsage(event.usage);
    return `RESULT · ${event.provider || 'Hermes'} / ${event.model || 'default'}\n${event.output || '(no response)'}${usage ? `\n${usage}` : ''}`;
  }
  if (type === 'item.completed' && event.item?.type === 'agent_message') {
    return `ASSISTANT\n${event.item.text || '(empty response)'}`;
  }
  if (type === 'turn.completed') {
    const usage = logUsage(event.usage);
    return `COMPLETED${usage ? `\n${usage}` : ''}`;
  }
  if (type === 'assistant') {
    const text = contentText(event.message?.content);
    const tools = contentBlocks(event.message?.content).filter(item => item?.type === 'tool_use').map(item => item.name).filter(Boolean);
    return text ? `ASSISTANT\n${text}` : tools.length ? `TOOLS\n${tools.join(' · ')}` : 'ASSISTANT · response metadata';
  }
  if (type === 'user') {
    const text = contentText(event.message?.content);
    const toolResults = contentBlocks(event.message?.content).filter(item => item?.type === 'tool_result').length;
    return text ? `USER\n${text}` : toolResults ? `TOOL RESULTS · ${toolResults}` : 'USER · message metadata';
  }
  if (type === 'result') {
    const usage = logUsage(event.usage);
    // Claude's error results carry `errors` instead of `result`.
    const errors = Array.isArray(event.errors) ? event.errors.join('\n') : '';
    const result = typeof event.result === 'string' ? event.result : errors || event.subtype || 'complete';
    const cost = event.total_cost_usd != null ? ` · $${Number(event.total_cost_usd).toFixed(4)}` : '';
    return `RESULT · ${title(event.subtype || event.terminal_reason || 'complete')}\n${result}${usage ? `\n${usage}${cost}` : cost}`;
  }
  if (type === 'rate_limit_event') {
    const info = event.rate_limit_info || {};
    return `RATE LIMIT · ${title(info.status || 'update')}\n${title(info.rateLimitType || 'allowance')}${info.resetsAt ? ` · resets ${relative(new Date(info.resetsAt * 1000))}` : ''}`;
  }
  if (type === 'thread.started') return `SESSION STARTED\n${event.thread_id || ''}`.trim();
  if (type === 'turn.started') return 'TURN STARTED';
  if (type === 'system') return `SYSTEM · ${title(event.subtype || 'event')}`;
  return `${title(type)}${event.subtype ? ` · ${title(event.subtype)}` : ''}`;
}
// agy streams one reply as several text_delta records of the same step; join them into one record.
function joinedAgyDeltas(lines) {
  const joined = [];
  let reply = null;
  for (const line of lines) {
    let step = null;
    try { const event = JSON.parse(line); if (!event.type && event.event === 'step_update') step = event.step_update; } catch (_) {}
    const delta = step?.step_type === 'agent_response' && typeof step.text_delta === 'string';
    if (delta && reply && reply.step_index === step.step_index) { reply.text_delta += step.text_delta; continue; }
    reply = delta ? {...step} : null;
    joined.push(reply ? {event: 'step_update', step_update: reply} : line);
  }
  return joined.map(item => typeof item === 'string' ? item : JSON.stringify(item));
}
// A record with unexpected field types shows as written instead of hiding the whole log.
function safeFormattedLogLine(line) {
  try { return formattedLogLine(line); } catch (_) { return line; }
}
function formatLogContent(content) {
  if (!content) return '(empty log)';
  return joinedAgyDeltas(content.split(/\r?\n/).filter(line => line.trim())).map(safeFormattedLogLine).join('\n\n');
}
function renderLogContent() {
  $('#log-content').textContent = currentLogView === 'raw'
    ? (currentLogContent || '(empty log)')
    : formatLogContent(currentLogContent);
}
// Only the latest log request may write the pane, so a slow response for a stream or run the user
// has since left cannot replace the one whose button is pressed.
let logRequestID = 0;
async function loadLog(stream) {
  const requestID = ++logRequestID;
  const output = $('#log-content'); output.textContent = 'Loading…';
  const runID = currentRun;
  try {
    const response = await fetch(`/v1/runs/${encodeURIComponent(runID)}/logs?stream=${stream}&tail_bytes=100000`), data = await response.json();
    if (requestID !== logRequestID || currentRun !== runID || !$('#logs-dialog').open) return;
    if (!response.ok) throw new Error(data.error || `HTTP ${response.status}`);
    currentLogContent = data.content || '';
    renderLogContent();
  } catch (error) { if (requestID === logRequestID && currentRun === runID && $('#logs-dialog').open) output.textContent = `Log unavailable: ${error.message}`; }
}
function durationInput(nanos) {
  if (!nanos) return '';
  const hours = nanos / 3.6e12;
  if (hours >= 24 && hours % 24 === 0) return `${hours/24}d`;
  // Only whole hours read as hours: the server parses "1.0166666666666666h" as
  // 1h0m59.999999999s, so a saved 61m would drift by a nanosecond on re-save.
  if (hours >= 1 && Number.isInteger(hours)) return `${hours}h`;
  if (Number.isInteger(nanos / 6e10)) return `${nanos/6e10}m`;
  // Fractional minutes drift too ("60.016666666666666m" parses 1ns short of
  // 1h1s), so name the interval in the largest unit that divides it exactly.
  for (const [unit, size] of [['s', 1e9], ['ms', 1e6], ['us', 1e3]]) {
    if (nanos % size === 0) return `${nanos/size}${unit}`;
  }
  return `${nanos}ns`;
}
async function apiRequest(path,options={}) {
  const response = await fetch(path,{...options,headers:{Accept:'application/json','Content-Type':'application/json',...(options.headers || {})}});
  if (response.status === 204) return null;
  const data = await response.json().catch(() => ({}));
  if (!response.ok) throw Object.assign(new Error(data.error || `HTTP ${response.status}`),{status:response.status});
  return data;
}
async function loadTaskTemplates() {
  if (!taskTemplates.length) taskTemplates = await apiRequest('/v1/task-templates');
  return taskTemplates;
}
async function loadProfiles(force=false) {
  if (force || !profilesLoaded) {
    profiles = await apiRequest('/v1/profiles');
    profilesLoaded = true;
  }
  // A profile refresh must never silently change an open job's account.
  const editing = $('#task-dialog').open;
  const selected = $('#task-profile').value;
  $('#task-profile').innerHTML = profiles.map(profile => `<option value="${escapeHTML(profile.id)}">${escapeHTML(profile.id)} · ${escapeHTML(profile.provider_account_id)}${profile.model ? ` · ${escapeHTML(profile.model)}` : ''}</option>`).join('');
  if (editing) {
    $('#task-profile').value = selected;
    if ($('#task-profile').value !== selected) $('#task-profile').dispatchEvent(new Event('change', {bubbles:true}));
  }
  layout?.profilesLoaded();
}
async function loadProfileOptions(force=false) {
  const catalog = await apiRequest(`/v1/profile-options${force ? '?refresh=true' : ''}`);
  harnessCatalog = catalog.harnesses || [];
  const installed = harnessCatalog.filter(harness => harness.installed && harness.id !== 'command').length;
  $('#profile-discovery-status').textContent = `${installed} agent CLI${installed === 1 ? '' : 's'} found · checked ${relative(catalog.generated_at)}`;
}
async function loadRuntimeConfiguration() {
  [runtimeConnections,agentContexts] = await Promise.all([
    apiRequest('/v1/runtime-connections'), apiRequest('/v1/agent-contexts')
  ]);
  runtimeConnections ||= []; agentContexts ||= [];
  const hermesConnections = runtimeConnections.filter(item => item.runtime === 'hermes');
  $('#profile-runtime-connection').innerHTML = hermesConnections.length
    ? hermesConnections.map(item => `<option value="${escapeHTML(item.id)}">${escapeHTML(item.id)} · ${escapeHTML(item.url || item.transport)}</option>`).join('')
    : '<option value="">No Hermes connections configured</option>';
  $('#edit-runtime-connection').disabled = !$('#profile-runtime-connection').value;
  renderGrokConnections();
}
function renderGrokConnections(selected='') {
  const select = $('#profile-grok-connection');
  if (!select) return;
  const connections = runtimeConnections.filter(item => item.runtime === 'grok-bot');
  select.innerHTML = connections.length
    ? connections.map(item => `<option value="${escapeHTML(item.id)}">${escapeHTML(item.id)} · ${escapeHTML(item.url || item.transport)}</option>`).join('')
    : '<option value="">No Grok Bot connections configured</option>';
  if (selected && connections.some(item => item.id === selected)) select.value = selected;
  const status = $('#profile-grok-status');
  if (status) status.textContent = connections.length
    ? 'The workspace stays managed by Grok Bot.'
    : 'Create a Grok Bot runtime connection before saving this profile.';
}
function selectedHermesProfileOptions() {
  const profile = $('#profile-runtime-profile').value;
  return (hermesDiscovery?.profile_options || []).find(item => item.profile?.name === profile);
}
function renderHermesProjects(selected='') {
  const options = selectedHermesProfileOptions(), profile = options?.profile;
  const projects = options?.projects || [];
  const choices = [{id:'',name:'Profile default',path:profile?.path || ''}, ...projects.map(project => ({
    id:project.id || project.name,name:project.name || project.id,
    path:project.primary_path || project.folders?.[0] || ''
  }))];
  $('#profile-runtime-project').innerHTML = choices.map(item => `<option value="${escapeHTML(item.id)}" data-path="${escapeHTML(item.path)}">${escapeHTML(item.name)}${item.path ? ` · ${escapeHTML(item.path)}` : ''}</option>`).join('');
  $('#profile-runtime-project').value = choices.some(item => item.id === selected) ? selected : '';
}
function installHermesModels() {
  const options = selectedHermesProfileOptions(), provider = providerKind();
  const matching = (options?.providers || []).filter(item => item.authenticated && (
    (provider === 'codex' && item.slug === 'openai-codex') ||
    (provider === 'claude' && item.slug === 'anthropic')
  ));
  const models = matching.flatMap(item => (item.models || []).map(model => ({
    id:`${item.slug}/${model}`,label:model,source:'hermes_gateway',thinking:!!item.capabilities?.[model]?.reasoning
  })));
  const harness = harnessCatalog.find(item => item.id === 'hermes');
  if (harness) harness.models = {...(harness.models || {}),[provider]:models};
}
// Loading a different profile can fail. Keep the displayed form's discovery
// alive until we actually replace that form. Connection switches and refreshes
// within a form also supersede earlier discovery requests.
let profileFormSeq = 0, hermesDiscoverySeq = 0;
function clearHermesDiscovery() {
  ++hermesDiscoverySeq;
  hermesDiscovery = null;
  $('#profile-runtime-profile').replaceChildren();
  $('#profile-runtime-project').replaceChildren();
  $('#profile-hermes-status').textContent = '';
}
async function discoverSelectedHermes(selectedProfile='',selectedProject='',selectedModel='default') {
  clearHermesDiscovery();
  const connection = $('#profile-runtime-connection').value;
  if (!connection) {
    $('#profile-hermes-status').textContent = 'Import Hermes Desktop or configure a connection first.';
    return;
  }
  $('#profile-hermes-status').textContent = 'Connecting to Hermes Gateway…';
  const provider = providerKind(), providerSlug = provider === 'codex' ? 'openai-codex' : provider === 'claude' ? 'anthropic' : '';
  const token = hermesDiscoverySeq;
  const current = () => token === hermesDiscoverySeq && connection === $('#profile-runtime-connection').value &&
    provider === providerKind() && $('#profile-harness').value === 'hermes';
  const discovery = await apiRequest(`/v1/runtime-connections/${encodeURIComponent(connection)}/discover`,{
    method:'POST',
    body:JSON.stringify({provider:providerSlug,include_models:true,model_limit:200})
  }).catch(error => { if (!current()) return null; error.hermesDiscovery = true; throw error; });
  if (!current()) return;
  hermesDiscovery = discovery;
  $('#profile-runtime-profile').innerHTML = (hermesDiscovery.profiles || []).map(item =>
    `<option value="${escapeHTML(item.name)}">${escapeHTML(item.name)} · ${escapeHTML(item.provider || 'provider')} / ${escapeHTML(item.model || 'default')}</option>`
  ).join('');
  $('#profile-runtime-profile').value = (hermesDiscovery.profiles || []).some(item => item.name === selectedProfile) ? selectedProfile : hermesDiscovery.profiles?.[0]?.name || '';
  renderHermesProjects(selectedProject);
  installHermesModels();
  setModelControl('hermes',selectedModel);
  $('#profile-hermes-status').textContent = `Hermes ${hermesDiscovery.version || ''} · ${(hermesDiscovery.profiles || []).length} profile${(hermesDiscovery.profiles || []).length === 1 ? '' : 's'} discovered`;
  // A successful retry clears an earlier discovery failure, but not an unrelated profile error.
  if (profileDiscoveryError) showProfileError('',true);
}
async function importHermesDesktop() {
  const imports = (await apiRequest('/v1/runtime-connections/imports')) || [];
  if (!imports.length) throw new Error('Hermes Desktop does not have a remote Gateway configured.');
  const candidate = imports[0];
  if (!runtimeConnections.some(item => item.id === candidate.id)) {
    await apiRequest('/v1/runtime-connections',{method:'POST',body:JSON.stringify(candidate)});
  }
  await loadRuntimeConfiguration();
  $('#profile-runtime-connection').value = candidate.id;
  await discoverSelectedHermes();
}
function showRuntimeError(message) {
  $('#runtime-form-error').hidden = !message; $('#runtime-form-error').textContent = message || '';
}
function openRuntimeConnection(id='') {
  const item = runtimeConnections.find(connection => connection.id === id);
  editingRuntimeConnection = item?.id || '';
  $('#runtime-form').reset(); showRuntimeError('');
  $('#runtime-id').value = item?.id || ''; $('#runtime-id').disabled = !!item;
  $('#runtime-url').value = item?.url || '';
  $('#runtime-credential-source').value = item?.credential_source || '';
  $('#runtime-credential-ref').value = item?.credential_ref || '';
  $('#runtime-concurrency').value = item?.max_concurrent_runs || 1;
  $('#delete-runtime').hidden = !item;
  $('#runtime-dialog-title').textContent = item ? `Edit ${item.id}` : 'New Hermes connection';
  $('#runtime-dialog').showModal();
}
async function saveRuntimeConnection(event) {
  event.preventDefault(); showRuntimeError('');
  const payload = {
    id:$('#runtime-id').value.trim(),runtime:'hermes',transport:'gateway',
    url:$('#runtime-url').value.trim(),credential_source:$('#runtime-credential-source').value,
    credential_ref:$('#runtime-credential-ref').value.trim(),
    max_concurrent_runs:Number($('#runtime-concurrency').value || 1)
  };
  if (editingRuntimeConnection) delete payload.id;
  $('#save-runtime').disabled = true;
  try {
    const path=editingRuntimeConnection ? `/v1/runtime-connections/${encodeURIComponent(editingRuntimeConnection)}` : '/v1/runtime-connections';
    const saved=await apiRequest(path,{method:editingRuntimeConnection ? 'PATCH' : 'POST',body:JSON.stringify(payload)});
    await loadRuntimeConfiguration(); $('#profile-runtime-connection').value=saved.id;
    $('#runtime-dialog').close();
  } catch(error) { showRuntimeError(error.message); return; } finally { $('#save-runtime').disabled=false; }
  // The runtime dialog is closed now, so report discovery failures in the profile form.
  try { await discoverSelectedHermes(); } catch(error) { showProfileError(error.message,true); }
}
async function deleteRuntimeConnection() {
  if (!editingRuntimeConnection || !confirm(`Delete connection “${editingRuntimeConnection}”? Remove its execution profiles first.`)) return;
  try {
    await apiRequest(`/v1/runtime-connections/${encodeURIComponent(editingRuntimeConnection)}`,{method:'DELETE'});
    $('#runtime-dialog').close(); await loadRuntimeConfiguration(); hermesDiscovery=null;
    $('#profile-runtime-profile').innerHTML=''; $('#profile-runtime-project').innerHTML='';
    $('#profile-hermes-status').textContent='Choose or import a connection to discover profiles, projects, and models.';
  } catch(error) { showRuntimeError(error.message); }
}
const RESET_ACTIONS = { redeem:'Use automatically', notify:'Remind me', off:'Do nothing' };
const resetAction = values => `${RESET_ACTIONS[values.on_expiry] || values.on_expiry}${values.on_expiry === 'off' ? '' : ` ${values.redeem_lead} before`}`;
let editingReset = '', resetLoadSeq = 0, resetSettings = null, savingReset = false;
function renderResetAccounts(providers) {
  const accounts = providers.filter(item => item.banked_reset_settings);
  settingsButton('reset-settings').hidden = !accounts.length;
  $('#reset-accounts').innerHTML = accounts.map(item => {
    const settings = item.banked_reset_settings;
    const blocked = settings.on_expiry === 'redeem' && !settings.automatic_available;
    return `<button type="button" class="quiet-button" data-reset-account="${escapeHTML(item.id)}"><span>${escapeHTML(item.label || item.id)}<small>${escapeHTML(title(item.provider))}</small></span><b>${escapeHTML(blocked ? 'Automatic use unavailable' : resetAction(settings))}</b></button>`;
  }).join('');
}
function showResetError(message) {
  $('#reset-form-error').hidden = !message; $('#reset-form-error').textContent = message || '';
}
const selectedResetAction = () => document.querySelector('[name="reset-action"]:checked')?.value || '';
function syncResetAction() {
  const action = selectedResetAction();
  $('#reset-lead-field').hidden = action === 'off';
  $('#reset-lead-label').textContent = action === 'redeem' ? 'Use it this long before expiry' : 'Remind me this long before expiry';
  $('#reset-action-note').textContent = {
    redeem:'Redline uses the reset even if you have plenty of allowance left, and even if the account is paused. A reset already this close to expiry is used at the next usage check. Redline also plans around the earlier refill, so jobs may run sooner.',
    notify:'Redline tells you to use the reset yourself. It never uses it for you.',
    off:'The reset expires unless you use it. Early reminders are still sent.',
  }[action] || '';
}
function lockResetForm(locked) {
  document.querySelectorAll('#reset-form input, #save-reset, #clear-reset').forEach(control => { control.disabled = locked; });
}
function unlockResetForm() {
  lockResetForm(!resetSettings.editable);
  if (!resetSettings.automatic_available) document.querySelector('[name="reset-action"][value="redeem"]').disabled = true;
}
function fillResetForm(settings) {
  resetSettings = settings;
  const from = { override:'Saved here. This replaces the config file for this account.', config:'Set in the config file.', default:'Using the default.' };
  $('#reset-source').textContent = from[settings.source] || '';
  const choice = [...document.querySelectorAll('[name="reset-action"]')].find(input => input.value === settings.on_expiry);
  if (choice) choice.checked = true;
  $('#reset-lead').value = settings.redeem_lead;
  $('#reset-remind').value = settings.remind_before.join(', ');
  $('#reset-notifications-note').hidden = settings.reminders_enabled;
  $('#clear-reset').hidden = settings.source !== 'override';
  $('#clear-reset').textContent = `Go back to ${settings.configured.source === 'config' ? 'config file' : 'default'} (${resetAction(settings.configured)})`;
  unlockResetForm();
  $('#reset-unavailable').hidden = settings.automatic_available;
  $('#reset-unavailable').textContent = settings.automatic_available ? '' : `Automatic use is unavailable. ${settings.automatic_unavailable_reason}`;
  if (!settings.editable) showResetError('View only. To change this, open the dashboard on the computer running Redline from the Mac app or with "redline dashboard". If this is that computer, reopen it that way once.');
  syncResetAction();
}
const resetSettingsPath = id => `/v1/providers/${encodeURIComponent(id)}/banked-resets/settings`;
async function openResetSettings(providerID) {
  // As with the primer, nothing can be saved until this account has loaded.
  const token = ++resetLoadSeq;
  editingReset = providerID; showResetError(''); lockResetForm(true);
  $('#reset-form').reset();
  $('#reset-source').textContent = 'Loading…';
  $('#clear-reset').hidden = true; $('#reset-unavailable').hidden = true; $('#reset-notifications-note').hidden = true;
  syncResetAction();
  const account = latestDashboard?.providers.find(item => item.id === providerID);
  $('#reset-dialog-title').textContent = `Before a reset expires · ${account?.label || providerID}`;
  $('#reset-dialog').showModal();
  try {
    const settings = await apiRequest(resetSettingsPath(providerID));
    if (token === resetLoadSeq) fillResetForm(settings);
  } catch (error) {
    if (token !== resetLoadSeq) return;
    $('#reset-source').textContent = '';
    showResetError(`Could not load banked reset settings: ${error.message}`);
  }
}
async function changeResetSettings(options) {
  // A sent change can't be taken back, so Cancel waits for its result.
  const setSaving = saving => { savingReset = saving; $('#cancel-reset').disabled = saving; $('#close-reset').disabled = saving; };
  showResetError(''); lockResetForm(true); setSaving(true);
  try {
    await apiRequest(resetSettingsPath(editingReset), options);
  } catch (error) { showResetError(error.message); unlockResetForm(); return; }
  finally { setSaving(false); }
  $('#reset-dialog').close();
  await refresh();
}
function saveResetSettings(event) {
  event.preventDefault();
  // "Do nothing" hides this field, so keep the loaded value.
  const lead = selectedResetAction() === 'off' ? resetSettings.redeem_lead : $('#reset-lead').value.trim();
  if (!lead) { showResetError('Enter how long before expiry, for example 1h.'); return; }
  changeResetSettings({method:'PUT', body:JSON.stringify({
    on_expiry:selectedResetAction(), redeem_lead:lead,
    remind_before:$('#reset-remind').value.split(',').map(value => value.trim()).filter(Boolean),
  })});
}
const ACCOUNT_STATES = { ok:'On', stale:'Out of date', signed_out:'Signed out', error:"Can't read usage", no_data:'Waiting for first reading' };
const settingsButton = id => $(`#settings-nav [aria-controls="${id}"]`);
function selectSettings(id) {
  for (const button of document.querySelectorAll('#settings-nav button')) {
    const panel = document.getElementById(button.getAttribute('aria-controls'));
    panel.hidden = panel.id !== id;
    button.setAttribute('aria-pressed', String(!panel.hidden));
    if (!panel.hidden) panel.scrollTop = 0;
  }
  if (id === 'notification-settings') loadMacAlerts();
}
$('#settings-nav').addEventListener('click', event => {
  const target = event.target.closest('button');
  if (target) selectSettings(target.getAttribute('aria-controls'));
});

const alertGroups = [
  ['Jobs', [
    ['job_started', 'Jobs starting'],
    ['job_completed', 'Jobs completing', 'Includes pauses at a usage limit'],
    ['job_failed', 'Job failures'],
  ]],
  ['Usage and resets', [
    ['banked_resets', 'Banked resets', 'Expiring, redeemed or unsuccessful'],
    ['reset_announcements', 'Reset announcements', 'Changes to upcoming Codex resets'],
    ['firesales', 'Firesales', 'When a firesale starts or ends'],
  ]],
  ['Needs attention', [
    ['accounts', 'Account problems', 'Signed out or an expired session key'],
    ['scheduler_errors', 'Scheduler and primer errors', 'May repeat until resolved'],
  ]],
];
const alertPath = '/v1/notifications/mac';
let alertLoad = 0, savingAlert = false;
async function loadMacAlerts() {
  if (savingAlert) return;
  const seq = ++alertLoad;
  const options = $('#alert-options'), feedback = $('#alert-feedback');
  $('#notification-scope').textContent = latestDashboard?.demo?.synthetic
    ? 'Demo alerts only. Changes here won’t affect your Mac.'
    : 'Choose which alerts Redline shows on this Mac. Changes save automatically.';
  options.replaceChildren();
  feedback.textContent = 'Loading preferences…';
  try {
    const values = await apiRequest(alertPath);
    if (seq !== alertLoad) return;
    options.innerHTML = alertGroups.map(([group, rows]) =>
      `<fieldset><legend>${group}</legend>${rows.map(([key, name, detail]) =>
        `<label><span>${name}${detail ? `<small>${detail}</small>` : ''}</span><input type="checkbox" role="switch" aria-label="${name}" data-alert="${key}" ${values[key] ? 'checked' : ''}></label>`
      ).join('')}</fieldset>`
    ).join('');
    feedback.textContent = '';
  } catch (error) {
    if (seq === alertLoad) feedback.textContent = error.message;
  }
}
$('#alert-options').addEventListener('change', async event => {
  const input = event.target;
  if (!input.dataset.alert) return;
  const feedback = $('#alert-feedback');
  const inputs = document.querySelectorAll('#alert-options input');
  savingAlert = true;
  inputs.forEach(el => { el.disabled = true; });
  feedback.textContent = '';
  try {
    const values = await apiRequest(alertPath, {
      method:'PATCH', body:JSON.stringify({category:input.dataset.alert, enabled:input.checked}),
    });
    inputs.forEach(el => { el.checked = values[el.dataset.alert]; });
    feedback.textContent = '';
  } catch (error) {
    // A lost response does not tell us whether the preference was written.
    try {
      const current = await apiRequest(alertPath);
      const applied = current[input.dataset.alert] === input.checked;
      inputs.forEach(el => { el.checked = current[el.dataset.alert]; });
      feedback.textContent = applied ? 'Reloaded preferences. Your change is in effect.' : error.message;
    } catch {
      $('#alert-options').replaceChildren();
      feedback.textContent = 'Could not confirm the change or reload preferences. ';
      const retry = document.createElement('button');
      retry.type = 'button';
      retry.className = 'quiet-button';
      retry.textContent = 'Reload preferences';
      retry.onclick = loadMacAlerts;
      feedback.append(retry);
    }
    feedback.scrollIntoView({block:'nearest'});
  } finally {
    savingAlert = false;
    inputs.forEach(el => { el.disabled = false; });
    if (document.activeElement === document.body || document.activeElement === $('#settings-dialog')) input.focus({preventScroll:true});
  }
});

let accountsView = { accounts:[] }, accountsLoadSeq = 0, editingAccount = null, savingAccount = false, cardLoadSeq = 0, confirmedChange = null, confirmOpener = null;
const accountName = account => account.label || account.id;
function accountState(account) {
  if (account.pending) return 'Restart needed';
  return account.disabled ? 'Off' : ACCOUNT_STATES[account.status] || 'On';
}
function filterAccounts() {
  const query = $('#account-search').value.trim().toLowerCase();
  const rows = $('#account-list').children;
  let matches = 0;
  accountsView.accounts.forEach((account, index) => {
    const text = [account.label, account.id, account.provider, title(account.provider)].join(' ');
    rows[index].hidden = !text.toLowerCase().includes(query);
    if (!rows[index].hidden) matches++;
  });
  $('#accounts-empty').hidden = !query || matches > 0;
}
function renderAccountList(view) {
  $('#account-search').hidden = view.accounts.length < 4;
  if ($('#account-search').hidden) $('#account-search').value = '';
  $('#accounts-empty').hidden = true;
  accountsView = view;
  const note = $('#account-settings-note');
  note.textContent = view.restart_required ? 'The accounts file was changed outside Redline. Restart Redline to apply that.' : '';
  note.hidden = !note.textContent;
  $('#account-list').innerHTML = view.accounts.map(account => {
    const problem = !account.disabled && ['signed_out','error'].includes(account.status);
    return `<button type="button" class="quiet-button" data-settings-account="${escapeHTML(account.id)}"><span>${escapeHTML(accountName(account))}<small>${escapeHTML(title(account.provider))}${account.label ? ` · ${escapeHTML(account.id)}` : ''}</small></span><b class="${problem ? 'problem' : account.disabled ? 'off' : account.status === 'ok' ? 'on' : ''}">${escapeHTML(accountState(account))}</b></button>`;
  }).join('');
  filterAccounts();
}
async function showAccountSettings(id) {
  const dialog = $('#settings-dialog');
  selectSettings('account-settings');
  dialog.showModal();
  const token = ++accountsLoadSeq;
  renderAccountList({accounts: []});
  const note = $('#account-settings-note');
  note.hidden = false;
  note.textContent = 'Loading accounts…';
  try {
    const view = await apiRequest('/v1/accounts');
    if (token !== accountsLoadSeq || !dialog.open) return;
    renderAccountList(view);
    if (id === undefined || $('#account-settings').hidden) return;
    const row = id && accountRow(id);
    if (row) {
      row.focus();
      row.click();
    } else {
      if (id) {
        note.hidden = false;
        note.textContent = 'This account is unavailable in Settings. ' + note.textContent;
      }
      ($('#account-search').hidden ? $('#add-account') : $('#account-search')).focus();
    }
  } catch (error) {
    if (token !== accountsLoadSeq || !dialog.open) return;
    $('#account-settings-note').hidden = false;
    $('#account-settings-note').textContent = `Could not load accounts: ${error.message}`;
  }
}
function showAccountError(message) {
  $('#account-form-error').hidden = !message; $('#account-form-error').textContent = message || '';
}
function closeAccountConfirm() {
  confirmedChange = null; $('#account-confirm').hidden = true;
}
function openAccount(account) {
  editingAccount = account;
  const adding = !account, locked = !adding && account.origin !== 'managed';
  $('#account-form').reset(); showAccountError(''); closeAccountConfirm();
  $('#account-dialog-title').textContent = adding ? 'Add account' : accountName(account);
  document.querySelectorAll('.account-new').forEach(element => { element.hidden = !adding; });
  $('#account-status').hidden = $('#account-sign-in').hidden = adding;
  $('#toggle-account').hidden = $('#remove-account').hidden = adding || locked;
  $('#save-account').hidden = locked; $('#account-label').disabled = locked;
  $('#save-account').textContent = adding ? 'Add account' : 'Save';
  if (adding) loadAccountCards();
  else {
    $('#account-label').value = account.label || '';
    $('#toggle-account').textContent = account.disabled ? 'Turn on' : 'Turn off…';
    const error = !account.disabled && account.last_error ? ` · ${account.last_error}` : '';
    $('#account-status').textContent = `${title(account.provider)} · ${account.id} · ${accountState(account)}${error}`;
    $('#account-sign-in').textContent = account.sign_in || '';
    if (locked) showAccountError('View only. This account is still in the config file. The Redline service log says why it could not be moved.');
  }
  $('#account-dialog').showModal();
}
async function loadAccountCards() {
  const token = ++cardLoadSeq, provider = $('#account-provider').value, select = $('#account-card'), note = $('#account-card-note');
  const defaultLogin = `<option value="">Default ${escapeHTML(title(provider))} login</option>`;
  select.innerHTML = defaultLogin; note.textContent = 'Looking for more logins in OpenUsage…';
  let found;
  try { found = await apiRequest(`/v1/accounts/discover/${provider}`); }
  catch (error) { found = { error:error.message }; }
  if (token !== cardLoadSeq) return;
  const chosen = select.value;
  // OpenUsage's bare provider card is the default login, listed above.
  const cards = (found.cards || []).filter(card => card.id !== provider);
  select.innerHTML = defaultLogin + cards.map(card => `<option value="${escapeHTML(card.id)}"${card.linked_account ? ' disabled' : ''}>${escapeHTML(card.id)}${card.plan ? ` · ${escapeHTML(card.plan)}` : ''}${card.linked_account ? ` · used by ${escapeHTML(card.linked_account)}` : ''}</option>`).join('');
  select.value = chosen;
  note.textContent = found.error || (cards.length ? '' : found.hint || '');
}
async function changeAccount(path, options) {
  // A sent change can't be taken back, so closing waits for its result.
  const controls = document.querySelectorAll('#account-form button, #account-form input, #account-form select');
  const setSaving = saving => { savingAccount = saving; controls.forEach(control => { control.disabled = saving; }); };
  const account = editingAccount, focused = confirmedChange ? confirmOpener : document.activeElement;
  showAccountError(''); setSaving(true);
  let view;
  try { view = await apiRequest(path, options); }
  catch (error) { showAccountError(error.message); return; }
  finally {
    setSaving(false); closeAccountConfirm();
    if (!view) focused?.focus();
  }
  accountsLoadSeq++; // an older list must not replace this one
  renderAccountList(view);
  if (editingAccount === account) $('#account-dialog').close();
  // The list was rebuilt, so the button that opened the dialog is gone.
  if ($('#settings-dialog').open && !$('#account-dialog').open) {
    const id = account ? account.id : JSON.parse(options.body).id;
    const row = accountRow(id);
    if (row?.hidden) {
      $('#account-search').value = '';
      filterAccounts();
    }
    (row || $('#add-account')).focus();
  }
  await refresh();
}
const accountPath = () => `/v1/accounts/${encodeURIComponent(editingAccount.id)}`;
function saveAccount(event) {
  event.preventDefault();
  const label = $('#account-label').value.trim();
  if (editingAccount) { changeAccount(accountPath(), {method:'PATCH', body:JSON.stringify({label})}); return; }
  const id = $('#account-id').value.trim(), card = $('#account-card').value;
  if (!id) { showAccountError('Enter an ID, for example claude-work.'); return; }
  changeAccount('/v1/accounts', {method:'POST', body:JSON.stringify({
    id, provider:$('#account-provider').value, ...(label && {label}), ...(card && {openusage_card:card, usage_source:'openusage'}),
  })});
}
function confirmAccountChange(opener, text, action, change) {
  confirmedChange = change; confirmOpener = opener;
  $('#account-confirm-text').textContent = text; $('#account-confirm-yes').textContent = action;
  $('#account-confirm').hidden = false; $('#account-confirm-no').focus();
}
function lostResetsWarning() {
  const resets = latestDashboard?.providers.find(item => item.id === editingAccount.id)?.banked_reset_settings;
  return resets?.on_expiry === 'redeem' ? ' Banked resets on this account will expire unused unless you use them yourself.' : '';
}
function toggleAccount() {
  const path = accountPath(), send = disabled => changeAccount(path, {method:'PATCH', body:JSON.stringify({disabled})});
  if (editingAccount.disabled) { send(false); return; }
  confirmAccountChange($('#toggle-account'), `Redline will stop checking usage and starting jobs on this account.${lostResetsWarning()} Running jobs finish. You can turn it back on at any time.`, 'Turn off', () => send(true));
}
function removeAccount() {
  const path = accountPath();
  confirmAccountChange($('#remove-account'), `Redline will forget this account and its settings here.${lostResetsWarning()} Past jobs and usage history are kept, and you stay signed in to the provider.`, 'Remove account', () => changeAccount(path, {method:'DELETE'}));
}
let editingPrimer = '', editingPrimerZone = '', primerLoadSeq = 0;
const PRIMER_DAYS = ['mon','tue','wed','thu','fri','sat','sun'];
function showPrimerError(message) {
  $('#primer-form-error').hidden = !message; $('#primer-form-error').textContent = message || '';
}
function primerTimezones(selected) {
  const local = Intl.DateTimeFormat().resolvedOptions().timeZone;
  let zones = [];
  try { zones = Intl.supportedValuesOf('timeZone'); } catch { zones = []; }
  const choices = new Set([local, selected, 'UTC', ...zones].filter(Boolean));
  return [`<option value="">Service local time</option>`,
    ...[...choices].map(zone => `<option value="${escapeHTML(zone)}"${zone === selected ? ' selected' : ''}>${escapeHTML(zone)}${zone === local ? ' (this browser)' : ''}</option>`)].join('');
}
function syncPrimerMode() {
  const reset = $('#primer-mode-reset').checked;
  $('#primer-schedule-fields').hidden = reset;
  $('#primer-mode-note').textContent = reset
    ? 'Starts now if no window is open, then pings one minute after each reset, including overnight.'
    : 'Pings a minute after each time so a window starts then. Times that fall inside an open window are skipped.';
}
function renderPrimerTimes(times) {
  const rows = (times.length ? times : ['06:00']).map((value, index) =>
    `<span class="primer-time-row"><input type="time" value="${escapeHTML(value)}" data-primer-time aria-label="Ping time ${index + 1}" required><button type="button" class="quiet-button" data-primer-remove-time aria-label="Remove time"${times.length <= 1 ? ' disabled' : ''}>×</button></span>`
  ).join('');
  $('#primer-times').innerHTML = rows;
  $('#primer-times').querySelectorAll('[data-primer-remove-time]').forEach((button, index) => button.addEventListener('click', () => {
    renderPrimerTimes(primerTimeRows().filter((_, i) => i !== index));
  }));
}
// Rows keep blanks so indexes line up with what is on screen; saving drops them.
const primerTimeRows = () => [...document.querySelectorAll('[data-primer-time]')].map(input => input.value);
const currentPrimerTimes = () => primerTimeRows().filter(Boolean);
function renderPrimerHistory(attempts, zone) {
  $('#primer-history').innerHTML = attempts.length
    ? attempts.map(attempt => `<li class="${escapeHTML(attempt.outcome)} ${escapeHTML(attempt.verification || '')}"><b>${escapeHTML(primerClock(attempt.started_at, zone))}</b><span>${escapeHTML(title(attempt.trigger))} · ${escapeHTML(primerOutcome(attempt))}</span><small>${escapeHTML(attempt.reason || '')}</small></li>`).join('')
    : '<li class="empty">No pings yet.</li>';
}
async function openPrimer(providerID) {
  // Saving is only allowed once this provider's settings have loaded, so a
  // failed or stale load can never be written back as if it were real.
  const token = ++primerLoadSeq;
  editingPrimer = providerID; showPrimerError('');
  $('#save-primer').disabled = true; $('#run-primer').disabled = true;
  $('#primer-dialog-title').textContent = `Window primer · ${providerID}`;
  $('#primer-dialog').showModal();
  try {
    const [status, history] = await Promise.all([
      apiRequest(`/v1/providers/${encodeURIComponent(providerID)}/primer`),
      apiRequest(`/v1/providers/${encodeURIComponent(providerID)}/primer/history?limit=10`),
    ]);
    if (token !== primerLoadSeq) return;
    const settings = status.settings || {};
    editingPrimerZone = status.timezone || '';
    $('#primer-intro').textContent = (status.antigravity_partner
      ? 'Antigravity uses a Claude message to start the shared Claude and GPT window. First use can also start the weekly clock.'
      : 'Claude Code sends a small message to start your five-hour window.') +
      ' This uses allowance even when job scheduling is off. Redline skips open windows and active jobs.';
    $('#primer-prompt').readOnly = !!status.antigravity_partner;
    $('#primer-model').placeholder = status.antigravity_partner ? 'Claude model ID from agy models' : 'haiku';
    $('#primer-enabled').disabled = status.supported === false && !settings.enabled;
    $('#primer-enabled').checked = !!settings.enabled;
    $(settings.mode === 'reset' ? '#primer-mode-reset' : '#primer-mode-schedule').checked = true;
    renderPrimerTimes(settings.times || []);
    const days = settings.days?.length ? settings.days : PRIMER_DAYS;
    document.querySelectorAll('[data-primer-day]').forEach(box => { box.checked = days.includes(box.value); });
    $('#primer-timezone').innerHTML = primerTimezones(settings.timezone || '');
    $('#primer-prompt').value = settings.prompt || '';
    $('#primer-model').value = settings.model || '';
    $('#primer-catch-up').value = Math.round((settings.catch_up_seconds || 0) / 60);
    syncPrimerMode();
    renderPrimerHistory(history || [], status.timezone);
    if (status.supported === false) showPrimerError(status.unsupported_reason || 'The window primer is unsupported for this account.');
    $('#save-primer').disabled = false; $('#run-primer').disabled = status.supported === false;
  } catch (error) {
    if (token === primerLoadSeq) showPrimerError(`Could not load primer settings: ${error.message}`);
  }
}
function primerPayload() {
  const days = [...document.querySelectorAll('[data-primer-day]:checked')].map(box => box.value);
  return {
    enabled:$('#primer-enabled').checked,
    mode:$('#primer-mode-reset').checked ? 'reset' : 'schedule',
    times:currentPrimerTimes(), days,
    timezone:$('#primer-timezone').value,
    prompt:$('#primer-prompt').value, model:$('#primer-model').value,
    catch_up_seconds:Math.max(0,Math.round(Number($('#primer-catch-up').value || 0) * 60)),
  };
}
async function savePrimer(event) {
  event.preventDefault(); showPrimerError('');
  const payload = primerPayload();
  if (payload.mode === 'schedule' && !payload.days.length) { showPrimerError('Choose at least one day.'); return; }
  if (payload.mode === 'schedule' && !payload.times.length) { showPrimerError('Add at least one time.'); return; }
  // Requests belong to the dialog as opened; once it is reopened (token
  // changed) their results must not touch the new form.
  const token = primerLoadSeq, provider = editingPrimer;
  $('#save-primer').disabled = true;
  try {
    await apiRequest(`/v1/providers/${encodeURIComponent(provider)}/primer`, {method:'PATCH', body:JSON.stringify(payload)});
    if (token === primerLoadSeq) $('#primer-dialog').close();
    await refresh();
  } catch (error) { if (token === primerLoadSeq) showPrimerError(error.message); }
  finally { if (token === primerLoadSeq) $('#save-primer').disabled = false; }
}
async function runPrimerNow() {
  showPrimerError(''); $('#run-primer').disabled = true;
  const token = primerLoadSeq, provider = editingPrimer, zone = editingPrimerZone;
  try {
    const attempt = await apiRequest(`/v1/providers/${encodeURIComponent(provider)}/primer/run`, {method:'POST', body:'{}'});
    const history = await apiRequest(`/v1/providers/${encodeURIComponent(provider)}/primer/history?limit=10`);
    if (token === primerLoadSeq) {
      renderPrimerHistory(history || [], zone);
      if (attempt?.outcome === 'failed') showPrimerError(attempt.reason || 'The ping failed.');
    }
    await refresh();
  } catch (error) { if (token === primerLoadSeq) showPrimerError(error.message); }
  finally { if (token === primerLoadSeq) $('#run-primer').disabled = false; }
}
function showTaskError(message, field) {
  $('#task-form-error').hidden = !message; $('#task-form-error').textContent = message || '';
  for (const input of document.querySelectorAll('#task-form [aria-invalid="true"]')) input.removeAttribute('aria-invalid');
  if (message && field) field.setAttribute('aria-invalid', 'true');
}
function syncIntervalField() {
  const recurring = $('#task-type').value === 'recurring';
  $('#task-interval').disabled = !recurring;
  $('#task-firesale-interval').disabled = !recurring;
  // One-off jobs never re-run after success, so neither interval applies.
  // Values stay in the inputs so switching back to recurring keeps them.
  $('#task-interval-field').hidden = !recurring;
  $('#task-firesale-interval-field').hidden = !recurring;
  // An interval error no longer applies once the fields are disabled.
  const invalid = document.querySelector('#task-form [aria-invalid="true"]');
  if (!recurring && invalid && (invalid.id === 'task-interval' || invalid.id === 'task-firesale-interval')) showTaskError('');
}
function syncFiresaleWarning() {
  const profile = profiles.find(item => item.id === $('#task-profile').value);
  const provider = latestDashboard?.providers.find(item => item.id === profile?.provider_account_id);
  const policy = policyCatalog[provider?.policy];
  const hidden = $('#task-tier').value !== 'firesale' || policy?.firesale_trigger != null;
  $('#task-firesale-warning').hidden = hidden;
  if (hidden) $('#task-tier').removeAttribute('aria-describedby');
  else $('#task-tier').setAttribute('aria-describedby', 'task-firesale-warning');
}
function syncNewTaskActivation() {
  const creating = !$('#task-id').value;
  $('#task-enabled-field').hidden = !creating;
  $('#task-schedule-field').hidden = !creating || !firstJob() || !$('#task-enabled').checked;
  if (!$('#task-schedule-field').hidden && $('#task-schedule').checked) {
    $('#save-task').textContent = 'Create job & enable scheduling';
    return;
  }
  $('#save-task').textContent = creating ? ($('#task-enabled').checked ? 'Create enabled job' : 'Create disabled job') : 'Save changes';
}
// Only the latest call may fill the job list, so a slow host cannot replace the
// jobs of the profile now selected.
let runtimeJobsRequest=0;
function syncRuntimePrompt() {
  $('#runtime-prompt-note').hidden = $('#task-runtime-job-field').hidden || !$('#task-runtime-job').value;
}
$('#task-runtime-job').addEventListener('change', syncRuntimePrompt);
async function updateTaskRuntimeJobs(selected='') {
  const request=++runtimeJobsRequest;
  const profile=profiles.find(item => item.id === $('#task-profile').value);
  const field=$('#task-runtime-job-field'), select=$('#task-runtime-job'), status=$('#task-runtime-job-status');
  $('#runtime-prompt-note').hidden = true;
  if (profile?.harness_type !== 'hermes') {
    field.hidden=true; select.innerHTML='<option value="">Not a Hermes profile</option>'; return;
  }
  field.hidden=false;
  // Changing profiles clears the old host's jobs. Editing a saved job keeps
  // its binding even if this host cannot list jobs right now.
  select.replaceChildren(new Option('New Hermes session from prompt', ''));
  if (selected) select.add(new Option(selected + ' - unavailable', selected, false, true));
  syncRuntimePrompt();
  const context=agentContexts.find(item => item.id === profile.agent_context_id);
  if (!context?.runtime_connection_id) {
    status.textContent='This profile has no Hermes connection.';
    return;
  }
  status.textContent='Discovering existing Hermes jobs…';
  try {
    const jobs=await apiRequest(`/v1/runtime-connections/${encodeURIComponent(context.runtime_connection_id)}/jobs`);
    if (request !== runtimeJobsRequest) return;
    // The user can clear a saved binding while discovery is in flight.
    selected = select.value;
    select.innerHTML='<option value="">New Hermes session from prompt</option>' + jobs.map(job => {
      const details=[job.provider,job.model,job.enabled ? '' : 'disabled'].filter(Boolean).join(' · ');
      return `<option value="${escapeHTML(job.id)}">${escapeHTML(job.name || job.id)}${details ? ` - ${escapeHTML(details)}` : ''}</option>`;
    }).join('');
    if (selected && !jobs.some(job => job.id === selected)) {
      select.innerHTML += `<option value="${escapeHTML(selected)}">${escapeHTML(selected)} - unavailable</option>`;
    }
    select.value=selected || '';
    syncRuntimePrompt();
    status.textContent=`${jobs.length} existing job${jobs.length === 1 ? '' : 's'} available from ${context.runtime_connection_id}.`;
  } catch(error) {
    if (request !== runtimeJobsRequest) return;
    status.textContent=`Could not load Hermes jobs: ${error.message}`;
  }
}
async function openTask(id='', profileID='', isCurrent = () => true) {
  try {
    await Promise.all([loadProfiles(),loadTaskTemplates(),loadRuntimeConfiguration()]);
    if (!isCurrent()) return;
    let task = null;
    if (id) task = await apiRequest(`/v1/tasks/${encodeURIComponent(id)}`);
    if (!isCurrent()) return;
    showTaskError(''); $('#task-form').reset(); $('#task-id').value = id;
    $('#task-dialog-title').textContent = task ? 'Manage scheduled job' : 'New scheduled job';
    $('#task-template-field').hidden = !!task;
    $('#task-template').innerHTML = '<option value="">Blank job</option>' + taskTemplates.map(template => `<option value="${escapeHTML(template.id)}">${escapeHTML(template.name)}</option>`).join('');
    $('#task-template-description').textContent = 'Choose an editable starter prompt or begin from scratch.';
    $('#task-name').value = task?.name || '';
    $('#task-profile').value = task?.execution_profile_id || (layout ? profileID : profiles[0]?.id) || '';
    updateTaskRuntimeJobs(task?.runtime_job_id || '');
    $('#task-priority').value = task?.priority ?? 50;
    $('#task-tier').value = task?.dispatch_tier || 'behind';
    $('#task-type').value = task?.type || 'one_off';
    $('#task-interval').value = durationInput(task?.min_interval || 0);
    $('#task-firesale-interval').value = durationInput(task?.firesale_min_interval || 0);
    $('#task-firesale-interval').dataset.hadValue = task?.firesale_min_interval > 0 ? 'true' : '';
    syncIntervalField();
    syncFiresaleWarning();
    $('#task-prompt').value = task?.prompt || '';
    $('#task-prompt-file').value = task?.prompt_file || '';
    $('#task-repo-change').checked = !!task?.require_repo_change;
    $('#task-enabled').checked = task?.enabled ?? true;
    $('#task-schedule').checked = !task && firstJob();
    syncNewTaskActivation();
    $('#retry-task').hidden = task?.state !== 'failed';
    $('#delete-task').hidden = !task || task.state === 'running';
    $('#toggle-task').hidden = !task || task.state === 'running';
    $('#toggle-task').textContent = task?.enabled ? 'Disable' : 'Enable';
    $('#toggle-task').dataset.action = task?.enabled ? 'disable' : 'enable';
    $('#task-dialog').showModal();
    layout?.taskOpened(id);
  } catch (error) { if (isCurrent()) { $('#error-banner').hidden = false; $('#error-banner').textContent = `Could not open job: ${error.message}`; } return false; }
}
function applyTaskTemplate() {
  const template = taskTemplates.find(item => item.id === $('#task-template').value);
  if (!template) {
    $('#task-template-description').textContent = 'Choose an editable starter prompt or begin from scratch.';
    return;
  }
  $('#task-name').value = template.name || '';
  $('#task-priority').value = template.priority ?? 50;
  $('#task-tier').value = template.dispatch_tier || 'behind';
  $('#task-type').value = template.type || 'recurring';
  $('#task-interval').value = durationInput(template.min_interval || 0);
  $('#task-firesale-interval').value = durationInput(template.firesale_min_interval || 0);
  syncIntervalField();
  syncFiresaleWarning();
  $('#task-prompt').value = template.prompt || '';
  $('#task-prompt-file').value = '';
  $('#task-repo-change').checked = !!template.require_repo_change;
  const requirements = (template.requirements || []).join(' · ');
  $('#task-template-description').textContent = `${template.description || 'Editable starter prompt.'}${requirements ? ` Requires: ${requirements}.` : ''}`;
}
function validTaskDuration(value) {
  if (!value) return true;
  const maxNanos = 9223372036854775807n;
  if (value.endsWith('d')) {
    // The server's day suffix uses strconv.ParseFloat, including exponent and hex forms.
    const digits = '[0-9](?:_?[0-9])*', hex = '[0-9a-fA-F](?:_?[0-9a-fA-F])*';
    const decimal = new RegExp(`^\\+?(?:${digits}(?:\\.(?:${digits})?)?|\\.${digits})(?:[eE][+-]?${digits})?d$`);
    const hexadecimal = new RegExp(`^\\+?0[xX]_?(${hex}(?:\\.(?:${hex})?)?|\\.${hex})[pP]([+-]?${digits})d$`);
    let days = NaN;
    if (decimal.test(value)) days = Number(value.slice(0,-1).replaceAll('_',''));
    const parts = value.match(hexadecimal);
    if (parts) {
      const [whole, fraction=''] = parts[1].replaceAll('_','').split('.');
      days = (parseInt(whole || '0',16) + parseInt(fraction || '0',16) / 16 ** fraction.length) * 2 ** Number(parts[2].replaceAll('_',''));
    }
    return days > 0 && days <= Number(maxNanos) / 8.64e13;
  }
  const units = {ns:1n,us:1000n,'µs':1000n,'μs':1000n,ms:1000000n,s:1000000000n,m:60000000000n,h:3600000000000n};
  let rest = value.replace(/^\+/,''), nanos = 0n;
  while (rest) {
    const part = rest.match(/^(\d+(?:\.\d*)?|\.\d+)(ns|us|µs|μs|ms|s|m|h)/);
    if (!part) return false;
    const [whole, fraction=''] = part[1].split('.'), unit = units[part[2]];
    nanos += BigInt(whole || '0') * unit + BigInt(fraction || '0') * unit / (10n ** BigInt(fraction.length));
    rest = rest.slice(part[0].length);
  }
  return nanos > 0n && nanos <= maxNanos;
}
async function saveTask(event) {
  event.preventDefault(); showTaskError('');
  if (!$('#task-name').value.trim()) { showTaskError('Name the job before saving it.'); $('#task-name').focus(); return; }
  if (!$('#task-profile').value) { showTaskError('Create or choose an execution profile before saving this job.'); ($('#task-profileSearch') || $('#task-profile')).focus(); return; }
  const priorityInput = $('#task-priority').value.trim(), priority = Number(priorityInput);
  if (!priorityInput || !Number.isInteger(priority) || priority < 0 || priority > 100) { showTaskError('Priority must be a whole number between 0 and 100.'); $('#task-priority').focus(); return; }
  const recurring = $('#task-type').value === 'recurring';
  for (const [selector, label] of [['#task-interval','Minimum interval'],['#task-firesale-interval','Firesale interval']]) {
    if (recurring && !validTaskDuration($(selector).value.trim())) {
      showTaskError(`${label} must be a duration like 10m, 2h or 1d, or blank.`, $(selector));
      $(selector).focus(); return;
    }
  }
  const id = $('#task-id').value, payload = {
    name:$('#task-name').value.trim(), execution_profile_id:$('#task-profile').value,
    runtime_job_id:$('#task-runtime-job-field').hidden ? '' : $('#task-runtime-job').value,
    priority, type:$('#task-type').value,
    dispatch_tier:$('#task-tier').value,
    min_interval:recurring ? $('#task-interval').value.trim() : '', prompt:$('#task-prompt').value,
    prompt_file:$('#task-prompt-file').value.trim(), require_repo_change:$('#task-repo-change').checked
  };
  // Send the firesale interval only when set, or to clear an existing one, so
  // ordinary saves still work against daemons that predate the field.
  const firesaleInterval = recurring ? $('#task-firesale-interval').value.trim() : '';
  if (firesaleInterval || $('#task-firesale-interval').dataset.hadValue) payload.firesale_min_interval = firesaleInterval;
  if (!id) payload.enabled = $('#task-enabled').checked;
  const save = $('#save-task'); save.disabled = true;
  try {
    const start = !id && payload.enabled && !$('#task-schedule-field').hidden && $('#task-schedule').checked;
    if (!id && payload.enabled && !$('#task-schedule-field').hidden) payload.require_scheduler_off = true;
    const saved = await apiRequest(id ? `/v1/tasks/${encodeURIComponent(id)}` : '/v1/tasks',{method:id ? 'PATCH' : 'POST',body:JSON.stringify(payload)});
    if (!id) layout?.taskCreated();
    $('#task-dialog').close(); await finishJobCreation(saved,start);
  } catch (error) {
    if (!id && error.status === 409 && !(await refresh())) syncNewTaskActivation();
    showTaskError(error.message);
  } finally { save.disabled = false; }
}

const lines = (value) => String(value || '').split('\n').map(item => item.trim()).filter(Boolean);
// Discovery failures are kept apart from other profile errors so a successful retry clears only them.
// An empty non-discovery message resets the form and clears both.
function showProfileError(message,fromDiscovery=false) {
  if (fromDiscovery) profileDiscoveryError = message || '';
  else { profileFormError = message || ''; if (!message) profileDiscoveryError = ''; }
  const text = [profileFormError,profileDiscoveryError].filter(Boolean).join(' ');
  $('#profile-form-error').hidden = !text; $('#profile-form-error').textContent = text;
}
function renderProfiles() {
  $('#profiles-list').innerHTML = profiles.length ? profiles.map(profile => `<button type="button" class="profile-card ${profile.id === editingProfile ? 'active' : ''}" data-profile="${escapeHTML(profile.id)}"><strong>${escapeHTML(profile.id)}</strong><span>${escapeHTML(profile.provider_account_id)} · ${escapeHTML(profile.model || profile.harness_type)}</span><small>${escapeHTML(title(profile.workspace_provider))}</small></button>`).join('') : '<p class="empty">No profiles yet.</p>';
  document.querySelectorAll('[data-profile]').forEach(button => button.addEventListener('click',() => editProfile(button.dataset.profile)));
}
function selectedAccount() {
  return providerCatalog.find(item => item.id === $('#profile-provider').value);
}
function providerKind() {
  return selectedAccount()?.provider || '';
}
function modelLabel(model) {
  const detail = [model.context_window ? `${model.context_window} context` : '', model.max_output ? `${model.max_output} output` : ''].filter(Boolean).join(' · ');
  const identity = model.label && model.label !== model.id ? `${model.label} - ${model.id}` : model.id;
  return detail ? `${identity} · ${detail}` : identity;
}
// pi bills whichever provider its model names, and only openai/* (or, on a
// Claude credits account, anthropic/*) models bill the credits account's API
// key, so the server refuses anything else there.
function creditsPi(harness) {
  return harness === 'pi' && isAPICredits(providerKind());
}
const creditsPiPrefix = () => API_CREDITS_PI_PREFIX[String(providerKind()).toLowerCase()] || 'openai/';
const isCreditsPiModel = (model) => String(model || '').startsWith(creditsPiPrefix());
function creditsPiModels() {
  const all = Object.values(harnessCatalog.find(item => item.id === 'pi')?.models || {}).flat();
  return all.filter((model, index) => isCreditsPiModel(model.id) && all.findIndex(other => other.id === model.id) === index);
}
function creditsPiModelMessage() {
  const provider = String(providerKind()).toLowerCase();
  return `${isClaudeCredits(provider) ? 'A Claude' : 'An OpenAI'} API credits account bills only ${creditsPiPrefix()}… models: choose or enter one, for example ${API_CREDITS_PI_EXAMPLE[provider] || API_CREDITS_PI_EXAMPLE[API_CREDITS]}.`;
}
function suggestedModels(harness) {
  if (creditsPi(harness)) {
    const known = creditsPiModels().map(model => ({value:model.id,label:modelLabel(model)}));
    const values = new Set(known.map(option => option.value));
    profiles.filter(profile => profile.harness_type === 'pi' && isCreditsPiModel(profile.model) && !values.has(profile.model)).forEach(profile => {
      values.add(profile.model); known.push({value:profile.model,label:`${profile.model} · previously used`});
    });
    return known;
  }
  const discovered = harnessModelsFor(harnessCatalog.find(item => item.id === harness), selectedAccount());
  const known = [...(harness === 'antigravity' ? [] : [{value:'default',label:'Default model (harness decides)'}]), ...discovered.map(model => ({value:model.id,label:modelLabel(model)}))];
  const values = new Set(known.map(option => option.value));
  // An Antigravity profile's model must be from the account's pool.
  const fitsAccount = model => harness !== 'antigravity' || antigravityModelsFor(selectedAccount()?.antigravity_pool, [{id:model}]).length > 0;
  profiles.filter(profile => profile.harness_type === harness && profile.model && !values.has(profile.model) && fitsAccount(profile.model)).forEach(profile => {
    values.add(profile.model); known.push({value:profile.model,label:`${profile.model} · previously used`});
  });
  return known;
}
function setHarnessControl(selected='') {
  let options = harnessCatalog.length ? harnessCatalog : [{id:'command',label:'Custom command',installed:true}];
  const museAccount = providerKind() === 'muse';
  options = options.filter(option => (option.id === 'muse') === museAccount);
  if (museAccount || selected === 'muse') selected = preferredHarness();
  if (isAPICredits(providerKind())) {
    const allowed = API_CREDITS_HARNESSES[String(providerKind()).toLowerCase()];
    options = options.filter(option => allowed.includes(option.id));
    // An existing selection the credits account cannot use is replaced, not
    // kept as an "unavailable" choice.
    if (selected && !options.some(option => option.id === selected)) selected = preferredHarness();
  }
  const hasSelected = options.some(option => option.id === selected);
  $('#profile-harness').innerHTML = options.map(option => {
    const version = option.version ? ` · v${option.version}` : '', unavailable = !option.installed ? ' · not found' : '';
    return `<option value="${escapeHTML(option.id)}" ${!option.installed && option.id !== selected ? 'disabled' : ''}>${escapeHTML(option.label + version + unavailable)}</option>`;
  }).join('') + (!hasSelected && selected ? `<option value="${escapeHTML(selected)}">${escapeHTML(selected)} · unavailable</option>` : '');
  $('#profile-harness').value = selected || preferredHarness();
  if (!$('#profile-harness').value) $('#profile-harness').value = 'command';
}
// The form only sets up isolated sessions, but the API and MCP can also store
// "persistent". Listing the stored mode keeps a save from sending it back blank.
function setSessionModeControl(selected='isolated') {
  $('#profile-session-mode').innerHTML = '<option value="isolated">New isolated session per run</option>'
    + (selected === 'isolated' ? '' : `<option value="${escapeHTML(selected)}">${escapeHTML(selected)} session</option>`);
  $('#profile-session-mode').value = selected;
}
function setModelControl(harness, selected='default') {
  const options = suggestedModels(harness), known = options.some(option => option.value === selected);
  $('#profile-model-choice').innerHTML = options.map(option => `<option value="${escapeHTML(option.value)}">${escapeHTML(option.label)}</option>`).join('') + '<option value="__other__">Other model…</option>';
  $('#profile-model-choice').value = known ? selected : '__other__';
  $('#profile-model-custom').hidden = known; $('#profile-model-custom').value = known ? '' : selected;
  updateModelHint();
}
function updateModelHint() {
  const hint = $('#profile-model-hint');
  hint.hidden = !creditsPi($('#profile-harness').value) || isCreditsPiModel(selectedModel());
  if (!hint.hidden) hint.textContent = creditsPiModelMessage();
}
function selectedModel() {
  return $('#profile-model-choice').value === '__other__' ? $('#profile-model-custom').value.trim() : $('#profile-model-choice').value;
}
function populateRepositoryChoices(selected='') {
  const repositories = [...new Set(profiles.map(profile => profile.repository).filter(Boolean))];
  $('#profile-repository-recent').innerHTML = '<option value="">Recently used repositories…</option>' + repositories.map(repository => `<option value="${escapeHTML(repository)}">${escapeHTML(repository)}</option>`).join('');
  $('#profile-repository-recent').value = repositories.includes(selected) ? selected : '';
}
function preferredHarness() {
  const provider = providerCatalog.find(item => item.id === $('#profile-provider').value)?.provider;
  return provider === 'duet' ? 'duet' : provider === 'muse' ? 'muse' : provider === 'claude' ? 'claude-code' : provider === 'codex' ? 'codex-cli' : provider === 'cursor' ? 'cursor-agent' : provider === 'antigravity' ? 'antigravity' : isClaudeCredits(provider) ? 'claude-code' : isAPICredits(provider) ? 'pi' : 'command';
}
function preferredModel(harness) {
  if (creditsPi(harness)) return creditsPiModels()[0]?.id || '';
  return harnessModelsFor(harnessCatalog.find(item => item.id === harness), selectedAccount())[0]?.id || (harness === 'antigravity' ? '' : 'default');
}
function updateProfileExample() {
  if (!editingProfile) $('#profile-id').placeholder = `${providerKind() || 'agent'}-worktree`;
}
function updateHarnessFields(selectedModelValue) {
  const harness = $('#profile-harness').value, custom = harness === 'command';
  const hermes = harness === 'hermes', grok = harness === 'grok-bot';
  const runtimeOwned = hermes || grok;
  $('#profile-hermes-fields').hidden = !hermes;
  $('#profile-grok-fields').hidden = !grok;
  if (grok) renderGrokConnections($('#profile-grok-connection').value);
  // Usage-limit handling reads CLI transcripts, which remote runtime runs do not produce.
  // Hermes and Grok Bot own the workspace. An existing runtime-owned value otherwise
  // leaves the required local workspace selector empty and blocks saving.
  const workspace = $('#profile-workspace');
  workspace.disabled = runtimeOwned;
  const runtime = workspace.querySelector('option[value="runtime-owned"]');
  if (runtimeOwned) {
    const label = grok ? 'Managed by Grok Bot' : 'Managed by Hermes';
    if (!runtime) workspace.add(new Option(label, 'runtime-owned'));
    else runtime.textContent = label;
    workspace.value = 'runtime-owned';
  } else if (runtime) {
    runtime.remove();
    workspace.value = 'git-worktree';
  }
  $('#profile-on-usage-limit').disabled = runtimeOwned; $('#profile-retry-usage-limit').disabled = runtimeOwned;
  $('#profile-usage-limit-note').textContent = runtimeOwned ? `${grok ? 'Grok Bot' : 'Hermes'} runs do not support usage-limit handling.` : 'Leave empty to stop the job at the limit and keep its workspace so it can be resumed.';
  // A new Muse profile uses the existing directory. Undo that default on leaving
  // Muse so another harness is not silently left without an isolated workspace.
  if (!editingProfile) {
    if (harness === 'muse') {
      workspaceBeforeMuse ||= workspace.value;
      workspace.value = 'existing-directory';
    } else if (workspaceBeforeMuse) {
      if (workspace.value === 'existing-directory') workspace.value = workspaceBeforeMuse;
      workspaceBeforeMuse = '';
    }
  }
  $('#profile-model-field').hidden = custom || harness === 'muse'; $('#profile-command-field').hidden = !custom;
  if (creditsPi(harness)) setModelControl(harness, isCreditsPiModel(selectedModelValue) ? selectedModelValue : preferredModel(harness));
  else setModelControl(harness, selectedModelValue || 'default');
}
function resetProfileForm() {
  ++profileFormSeq; clearHermesDiscovery(); editingProfile = ''; workspaceBeforeMuse = ''; $('#profile-form').reset(); $('#profile-id').disabled = false; $('#profile-id').value = '';
  $('#profile-provider').innerHTML = providerAccounts.map(id => `<option value="${escapeHTML(id)}">${escapeHTML(id)}</option>`).join('');
  setHarnessControl(preferredHarness()); $('#profile-workspace').value = 'git-worktree'; $('#profile-budget-group').value = ''; $('#profile-context-concurrency').value = 1; setSessionModeControl();
  updateHarnessFields(preferredModel($('#profile-harness').value)); updateProfileExample(); populateRepositoryChoices(); $('#delete-profile').hidden = true; showProfileError(''); renderProfiles();
}
async function openProfiles() {
  try { await Promise.all([loadProfiles(true),loadProfileOptions(),loadRuntimeConfiguration()]); resetProfileForm(); $('#profiles-dialog').showModal(); }
  catch (error) { $('#error-banner').hidden = false; $('#error-banner').textContent = `Could not load profiles: ${error.message}`; }
}
async function editProfile(id) {
  const token = ++profileFormSeq;
  try {
    const profile = await apiRequest(`/v1/profiles/${encodeURIComponent(id)}`);
    if (token !== profileFormSeq) return;
    clearHermesDiscovery();
    editingProfile = id; showProfileError('');
    $('#profile-provider').innerHTML = providerAccounts.map(account => `<option value="${escapeHTML(account)}">${escapeHTML(account)}</option>`).join('');
    $('#profile-id').value = profile.id; $('#profile-id').disabled = true; $('#profile-provider').value = profile.provider_account_id;
    setHarnessControl(profile.harness_type || preferredHarness()); updateHarnessFields(profile.model || 'default'); $('#profile-budget-group').value = profile.budget_model_group || '';
    $('#profile-workspace').value = profile.workspace_provider || 'devx'; $('#profile-repository').value = profile.repository || ''; $('#profile-base-branch').value = profile.base_branch || '';
    populateRepositoryChoices(profile.repository || '');
    $('#profile-cleanup').value = profile.cleanup_policy || ''; $('#profile-require-clean').checked = !!profile.require_clean;
    $('#profile-harness-command').value = profile.harness_command || ''; $('#profile-harness-args').value = (profile.harness_args || []).join('\n'); $('#profile-workspace-args').value = (profile.workspace_args || []).join('\n');
    $('#profile-prepare').value = profile.prepare_command || ''; $('#profile-finalize').value = profile.finalize_command || ''; $('#profile-on-usage-limit').value = profile.on_usage_limit_command || ''; $('#profile-retry-usage-limit').checked = !!profile.retry_after_usage_limit; $('#delete-profile').hidden = false; renderProfiles();
    setSessionModeControl();
    if (profile.harness_type === 'hermes') {
      const context = agentContexts.find(item => item.id === profile.agent_context_id);
      if (context) {
        $('#profile-runtime-connection').value = context.runtime_connection_id;
        setSessionModeControl(context.session_mode || 'isolated');
        $('#profile-context-concurrency').value = context.max_concurrent_runs || 1;
        await discoverSelectedHermes(context.profile,context.project,profile.model || 'default');
      }
    }
    if (profile.harness_type === 'grok-bot') {
      const context = agentContexts.find(item => item.id === profile.agent_context_id);
      renderGrokConnections(context?.runtime_connection_id || '');
    }
  } catch (error) { if (token === profileFormSeq) showProfileError(error.message,!!error.hermesDiscovery); }
}
async function saveProfile(event) {
  event.preventDefault(); showProfileError('');
  if (creditsPi($('#profile-harness').value) && !isCreditsPiModel(selectedModel())) {
    const provider = String(providerKind()).toLowerCase();
    showProfileError(`A pi profile on ${isClaudeCredits(provider) ? 'a Claude' : 'an OpenAI'} API credits account needs an ${creditsPiPrefix()}… model, for example ${API_CREDITS_PI_EXAMPLE[provider] || API_CREDITS_PI_EXAMPLE[API_CREDITS]}.`);
    $('#profile-model-custom').hidden ? $('#profile-model-choice').focus() : $('#profile-model-custom').focus();
    return;
  }
  $('#save-profile').disabled = true;
  try {
    const id=$('#profile-id').value.trim(), harness=$('#profile-harness').value;
    let agentContextID='', repository=$('#profile-repository').value.trim(), workspaceProvider=$('#profile-workspace').value;
    if (harness === 'hermes') {
      const existing=profiles.find(item => item.id === editingProfile), context=agentContexts.find(item => item.id === existing?.agent_context_id);
      agentContextID=context?.id || `${id}-context`;
      const projectOption=$('#profile-runtime-project').selectedOptions[0];
      repository=projectOption?.dataset.path || '';
      if (!repository) throw new Error('The selected Hermes context does not provide a working directory.');
      const contextPayload={runtime_connection_id:$('#profile-runtime-connection').value,profile:$('#profile-runtime-profile').value,project:$('#profile-runtime-project').value,working_directory:repository,session_mode:$('#profile-session-mode').value,max_concurrent_runs:Number($('#profile-context-concurrency').value || 1)};
      // The update API rejects an id field. Send it only when creating the context.
      if (!context) contextPayload.id=agentContextID;
      const savedContext=await apiRequest(context ? `/v1/agent-contexts/${encodeURIComponent(agentContextID)}` : '/v1/agent-contexts',{method:context ? 'PATCH' : 'POST',body:JSON.stringify(contextPayload)});
      const contextIndex=agentContexts.findIndex(item => item.id === savedContext.id);
      if (contextIndex >= 0) agentContexts[contextIndex]=savedContext; else agentContexts.push(savedContext);
      workspaceProvider='runtime-owned';
    }
    if (harness === 'grok-bot') {
      const connectionID = $('#profile-grok-connection').value;
      if (!connectionID) throw new Error('Choose a Grok Bot connection before saving this profile.');
      if (!repository) throw new Error('Choose a repository path for the Grok Bot workspace label.');
      const existing=profiles.find(item => item.id === editingProfile), context=agentContexts.find(item => item.id === existing?.agent_context_id);
      agentContextID=context?.id || `${id}-context`;
      const contextPayload={runtime_connection_id:connectionID,working_directory:repository,session_mode:context?.session_mode || 'isolated',max_concurrent_runs:context?.max_concurrent_runs || 1};
      // The update API rejects an id field. Send it only when creating the context.
      if (!context) contextPayload.id=agentContextID;
      const savedContext=await apiRequest(context ? `/v1/agent-contexts/${encodeURIComponent(agentContextID)}` : '/v1/agent-contexts',{method:context ? 'PATCH' : 'POST',body:JSON.stringify(contextPayload)});
      const contextIndex=agentContexts.findIndex(item => item.id === savedContext.id);
      if (contextIndex >= 0) agentContexts[contextIndex]=savedContext; else agentContexts.push(savedContext);
      workspaceProvider='runtime-owned';
    }
    const remoteRuntime = harness === 'hermes' || harness === 'grok-bot';
    const payload = {id,provider_account_id:$('#profile-provider').value,agent_context_id:agentContextID,harness_type:harness,model:selectedModel(),budget_model_group:$('#profile-budget-group').value,workspace_provider:workspaceProvider,repository,base_branch:$('#profile-base-branch').value.trim(),cleanup_policy:$('#profile-cleanup').value,require_clean:$('#profile-require-clean').checked,harness_command:$('#profile-harness-command').value.trim(),harness_args:lines($('#profile-harness-args').value),workspace_args:lines($('#profile-workspace-args').value),prepare_command:remoteRuntime ? '' : $('#profile-prepare').value,finalize_command:remoteRuntime ? '' : $('#profile-finalize').value,on_usage_limit_command:remoteRuntime ? '' : $('#profile-on-usage-limit').value,retry_after_usage_limit:!remoteRuntime && $('#profile-retry-usage-limit').checked};
    if (editingProfile) delete payload.id;
    const saved = await apiRequest(editingProfile ? `/v1/profiles/${encodeURIComponent(editingProfile)}` : '/v1/profiles',{method:editingProfile ? 'PATCH' : 'POST',body:JSON.stringify(payload)});
    await loadProfiles(true); await editProfile(saved.id); await refresh();
  } catch (error) { showProfileError(error.message); } finally { $('#save-profile').disabled = false; }
}
async function deleteProfile() {
  if (!editingProfile || !confirm(`Delete profile “${editingProfile}”? Profiles assigned to jobs cannot be deleted.`)) return;
  try {
    const profile=profiles.find(item => item.id === editingProfile), contextID=profile?.agent_context_id || '';
    await apiRequest(`/v1/profiles/${encodeURIComponent(editingProfile)}`,{method:'DELETE'});
    if (contextID) {
      await apiRequest(`/v1/agent-contexts/${encodeURIComponent(contextID)}`,{method:'DELETE'});
      agentContexts=agentContexts.filter(item => item.id !== contextID);
    }
    await loadProfiles(true); resetProfileForm(); await refresh();
  }
  catch (error) { showProfileError(error.message); }
}
async function toggleTask() {
  const id = $('#task-id').value, action = $('#toggle-task').dataset.action;
  try { await apiRequest(`/v1/tasks/${encodeURIComponent(id)}/${action}`,{method:'POST',body:'{}'}); $('#task-dialog').close(); await refresh(); }
  catch (error) { showTaskError(error.message); }
}
async function deleteTask() {
  const id = $('#task-id').value;
  if (!confirm(`Delete “${$('#task-name').value}”? Jobs with run history cannot be deleted.`)) return;
  try { await apiRequest(`/v1/tasks/${encodeURIComponent(id)}`,{method:'DELETE'}); $('#task-dialog').close(); await refresh(); }
  catch (error) { showTaskError(error.message); }
}
async function refresh(poll = null) {
  const button = $('#refresh');
  if (!poll) button.disabled = true;
  try {
    const response = await fetch('/v1/dashboard',{headers:{Accept:'application/json'}}), data = await response.json();
    if (!response.ok) throw new Error(data.error || `HTTP ${response.status}`);
    if (!poll || poll === liveConnection) render(data);
    return '';
  } catch (error) {
    if (poll && poll !== liveConnection) return '';
    $('#error-banner').hidden = false; $('#error-banner').textContent = `Dashboard refresh failed: ${error.message}`;
    return error.message;
  } finally { if (!poll) button.disabled = false; }
}
// Hidden tabs must release their HTTP/1 connection. The server sends a
// fresh snapshot immediately on reconnect, including after a bfcache restore.
let liveConnection = null;
function disconnectLive() {
  const connection = liveConnection;
  liveConnection = null;
  connection?.stream?.close();
  clearTimeout(connection?.retry);
  connection?.release?.();
}
function connectLive() {
  if (document.hidden) return disconnectLive();
  if (liveConnection) return;
  const connection = liveConnection = {};
  // Several windows may all be visible. Reserve one streaming connection
  // per origin and use short requests elsewhere, leaving room for navigation.
  if (!navigator.locks) return startStream(connection);
  navigator.locks.request('redline-dashboard-live', { ifAvailable: true }, lock => {
    if (connection !== liveConnection) return;
    if (!lock) {
      const pill = $('#live-pill');
      pill.className = 'live-pill';
      pill.textContent = 'polling';
      connection.retry = setTimeout(async () => {
        if (connection !== liveConnection) return;
        await refresh(connection);
        if (connection !== liveConnection) return;
        disconnectLive();
        connectLive();
      }, 10000);
      return;
    }
    startStream(connection);
    return new Promise(resolve => { connection.release = resolve; });
  }).catch(() => {
    // Some browsing contexts expose the API but restrict lock access.
    if (connection === liveConnection && !connection.stream) startStream(connection);
  });
}
function startStream(connection) {
  const stream = new EventSource('/v1/dashboard/events'), pill = $('#live-pill');
  connection.stream = stream;
  stream.onopen = () => {
    if (liveConnection !== connection) return;
    pill.className = 'live-pill'; pill.innerHTML = '<i></i><span>live</span>';
  };
  stream.addEventListener('dashboard', event => {
    if (liveConnection !== connection) return;
    try { render(JSON.parse(event.data)); } catch (_) {}
  });
  stream.onerror = () => {
    if (liveConnection !== connection) return;
    pill.className = 'live-pill offline'; pill.innerHTML = '<i></i><span>reconnecting</span>';
    // EventSource retries transient disconnects itself. A terminal error
    // must also release the lock so another window can take over.
    if (stream.readyState === 2) {
      disconnectLive();
      const waiting = liveConnection = {};
      waiting.retry = setTimeout(() => {
        if (liveConnection !== waiting) return;
        disconnectLive();
        connectLive();
      }, 10000);
    }
  };
}
document.addEventListener('visibilitychange', connectLive);
window.addEventListener('pagehide', disconnectLive);
window.addEventListener('pageshow', connectLive);

$('#refresh').addEventListener('click',() => { refresh(); resets.load(); });
$('#new-task').addEventListener('click',async () => {
  try {
    await loadProfiles(true);
    if (!profiles.length) await openOnboarding(3);
    else await openTask();
  } catch (error) {
    $('#error-banner').hidden = false;
    $('#error-banner').textContent = `Could not open job: ${error.message}`;
  }
});
$('#manage-profiles').addEventListener('click',openProfiles);
$('#resume-onboarding').addEventListener('click',() => openOnboarding('resume'));
$('#onboarding-skip').addEventListener('click',() => { onboardingStorage.set('dismissed','true'); $('#onboarding-dialog').close(); if (latestDashboard) renderGettingStarted(latestDashboard); });
$('#onboarding-back').addEventListener('click',() => showOnboardingStep(onboardingStep - 1));
$('#queue-only').addEventListener('click',advanceOnboarding);
$('#onboarding-next').addEventListener('click',advanceOnboarding);
$('#onboarding-provider').addEventListener('change',() => setOnboardingDefaults(true));
$('#onboarding-harness').addEventListener('change',syncOnboardingHarness);
$('#onboarding-job-type').addEventListener('change',syncOnboardingJobType);
$('#onboarding-refresh-detection').addEventListener('click',async event => {
  // currentTarget is cleared once the handler yields, so keep the button for finally.
  const button = event.currentTarget;
  button.disabled = true;
  updateAccountStep();
  try {
    showOnboardingError('');
    const accountIDs = (latestDashboard?.providers || []).map(provider => provider.id);
    const [,usageResults] = await Promise.all([
      loadProfileOptions(true),
      Promise.allSettled(accountIDs.map(id => apiRequest(`/v1/providers/${encodeURIComponent(id)}/refresh`,{method:'POST',body:'{}'}))),
    ]);
    // The open setup dialog makes the page banner inert, so surface the failure here too.
    const refreshError = await refresh();
    if (refreshError) throw new Error(refreshError);
    renderOnboardingAccounts();
    const providerReady = latestDashboard?.providers?.some(item => item.snapshot && !item.snapshot_stale);
    if (providerReady && profiles.length && latestDashboard?.tasks?.length) {
      onboardingStorage.set('completed','true');
      onboardingStorage.remove('dismissed');
      $('#onboarding-dialog').close();
      return;
    }
    const existing = onboardingProfileID && profiles.find(profile => profile.id === onboardingProfileID);
    if (existing) useExistingOnboardingProfile(existing);
    else setOnboardingDefaults();
    const failures = accountIDs.filter((_,i) => usageResults[i].status === 'rejected');
    if (onboardingStep === 2 && failures.length && !providerReady) {
      showOnboardingError(`Could not refresh usage for ${failures.join(', ')}. Check the account details below and try again.`);
    }
  } catch (error) { if (onboardingStep === 2) showOnboardingError(`Detection refresh failed: ${error.message}`); }
  finally { button.disabled = false; if (onboardingStep === 2) updateAccountStep(); }
});
$('#mark-runs-read').addEventListener('click',async event => {
  const button = event.currentTarget; button.disabled = true;
  try { await apiRequest('/v1/runs/read-all',{method:'POST'}); await refresh(); }
  finally { button.disabled = false; }
});
$('#task-form').addEventListener('submit',saveTask);
$('#task-profile').addEventListener('change',() => { syncFiresaleWarning(); updateTaskRuntimeJobs(); });
$('#task-tier').addEventListener('change',syncFiresaleWarning);
$('#task-template').addEventListener('change',applyTaskTemplate);
$('#task-type').addEventListener('change',syncIntervalField);
$('#task-schedule').addEventListener('change',syncNewTaskActivation);
$('#task-enabled').addEventListener('change',syncNewTaskActivation);
$('#primer-form').addEventListener('submit', savePrimer);
$('#close-primer').addEventListener('click',() => $('#primer-dialog').close());
$('#cancel-primer').addEventListener('click',() => $('#primer-dialog').close());
$('#run-primer').addEventListener('click', runPrimerNow);
$('#add-primer-time').addEventListener('click',() => renderPrimerTimes([...primerTimeRows(), '']));
document.querySelectorAll('[name="primer-mode"]').forEach(input => input.addEventListener('change', syncPrimerMode));
$('#close-task').addEventListener('click',() => $('#task-dialog').close());
$('#cancel-task').addEventListener('click',() => $('#task-dialog').close());
$('#retry-task').addEventListener('click', async event => {
  const button = event.currentTarget, id = $('#task-id').value;
  const job = latestDashboard.tasks.find(item => item.id === id);
  if (job?.state !== 'failed') return showTaskError('This job is no longer awaiting retry.');
  const paused = latestDashboard.providers.find(item => item.id === job.provider_account_id && item.paused);
  const message = paused ? `Resume scheduling for all jobs on ${paused.label || paused.id} and retry` : 'Retry';
  if (!confirm(`${message} “${job.name}” with its saved settings? Unsaved edits will be discarded.`)) return;
  button.disabled = true;
  try {
    await retrySavedJob(id, paused?.id);
    if ($('#task-id').value === id) $('#task-dialog').close();
    await refresh();
  } catch (error) {
    if ($('#task-id').value === id) showTaskError(error.message);
  } finally { button.disabled = false; }
});
$('#toggle-task').addEventListener('click',toggleTask);
$('#delete-task').addEventListener('click',deleteTask);
$('#profile-form').addEventListener('submit',saveProfile);
$('#new-profile').addEventListener('click',resetProfileForm);
$('#reset-profile').addEventListener('click',resetProfileForm);
$('#delete-profile').addEventListener('click',deleteProfile);
$('#close-profiles').addEventListener('click',() => $('#profiles-dialog').close());
$('#profile-provider').addEventListener('change',() => { const model=selectedModel(), harness=$('#profile-harness').value; if (!editingProfile && harness !== 'pi' && harness !== 'command') setHarnessControl(preferredHarness()); else setHarnessControl(harness); const next=$('#profile-harness').value; updateHarnessFields(editingProfile && next === harness ? model : preferredModel(next)); updateProfileExample(); });
$('#profile-harness').addEventListener('change',() => updateHarnessFields(preferredModel($('#profile-harness').value)));
$('#profile-runtime-connection').addEventListener('change',() => { $('#edit-runtime-connection').disabled=!$('#profile-runtime-connection').value; discoverSelectedHermes().catch(error => showProfileError(`Hermes discovery failed: ${error.message}`,true)); });
$('#profile-runtime-profile').addEventListener('change',() => { renderHermesProjects(); installHermesModels(); setModelControl('hermes','default'); });
$('#import-hermes-desktop').addEventListener('click',() => importHermesDesktop().catch(error => showProfileError(`Hermes import failed: ${error.message}`,!!error.hermesDiscovery)));
$('#new-runtime-connection').addEventListener('click',() => openRuntimeConnection());
$('#edit-runtime-connection').addEventListener('click',() => openRuntimeConnection($('#profile-runtime-connection').value));
$('#runtime-form').addEventListener('submit',saveRuntimeConnection);
$('#delete-runtime').addEventListener('click',deleteRuntimeConnection);
$('#close-runtime').addEventListener('click',() => $('#runtime-dialog').close());
$('#cancel-runtime').addEventListener('click',() => $('#runtime-dialog').close());
$('#refresh-hermes-options').addEventListener('click',() => discoverSelectedHermes($('#profile-runtime-profile').value,$('#profile-runtime-project').value,selectedModel()).catch(error => showProfileError(`Hermes discovery failed: ${error.message}`,true)));
$('#refresh-profile-options').addEventListener('click',async () => { const button=$('#refresh-profile-options'), selected=$('#profile-harness').value, model=selectedModel(); button.disabled=true; try { await loadProfileOptions(true); setHarnessControl(selected); updateHarnessFields(model); } catch(error) { showProfileError(`Discovery failed: ${error.message}`); } finally { button.disabled=false; } });
$('#profile-model-choice').addEventListener('change',() => { $('#profile-model-custom').hidden = $('#profile-model-choice').value !== '__other__'; if (!$('#profile-model-custom').hidden) $('#profile-model-custom').focus(); updateModelHint(); });
$('#profile-model-custom').addEventListener('input',updateModelHint);
$('#profile-repository-recent').addEventListener('change',() => { if ($('#profile-repository-recent').value) $('#profile-repository').value = $('#profile-repository-recent').value; });
$('#close-logs').addEventListener('click',() => $('#logs-dialog').close());
document.querySelectorAll('.log-tabs button[data-stream]').forEach(button => button.addEventListener('click',async () => { document.querySelectorAll('.log-tabs button[data-stream]').forEach(b => setToggleActive(b,b === button)); await loadLog(button.dataset.stream); }));
document.querySelectorAll('[data-log-view]').forEach(button => button.addEventListener('click',() => { currentLogView=button.dataset.logView; document.querySelectorAll('[data-log-view]').forEach(b => setToggleActive(b,b === button)); renderLogContent(); }));
document.addEventListener('click',() => document.querySelectorAll('.provider-compact.open').forEach(card => card.classList.remove('open')));
document.addEventListener('keydown',event => {
  if (event.key !== 'Escape') return;
  document.querySelectorAll('.provider-compact.open').forEach(card => card.classList.remove('open'));
  if (document.activeElement?.closest('.provider-compact')) document.activeElement.blur();
});
function schedulerError(message) {
  $('#scheduler-error').textContent = message;
  $('#scheduler-error').hidden = !message;
}
$('#scheduler-enable').addEventListener('click',async () => {
  const button = $('#scheduler-enable');
  button.disabled = true;
  try {
    await apiRequest('/v1/scheduler/enable',{method:'POST'});
    $('#scheduler-setup-dialog').close();
    await refresh();
  } catch (error) { schedulerError(error.message); }
  finally { button.disabled = false; }
});
$('#primer-accounts').addEventListener('click', event => {
  const button = event.target.closest('[data-primer-account]');
  if (button) openPrimer(button.dataset.primerAccount);
});
$('#reset-accounts').addEventListener('click', event => {
  const button = event.target.closest('[data-reset-account]');
  if (button) openResetSettings(button.dataset.resetAccount);
});
$('#reset-form').addEventListener('submit', saveResetSettings);
$('#clear-reset').addEventListener('click',() => changeResetSettings({method:'DELETE'}));
$('#close-reset').addEventListener('click',() => $('#reset-dialog').close());
$('#cancel-reset').addEventListener('click',() => $('#reset-dialog').close());
$('#reset-dialog').addEventListener('cancel', event => { if (savingReset) event.preventDefault(); });
document.querySelectorAll('[name="reset-action"]').forEach(input => input.addEventListener('change', syncResetAction));
const accountRow = id => document.querySelector(`[data-settings-account="${CSS.escape(id)}"]`);
$('#settings').addEventListener('click', () => showAccountSettings());
$('#account-search').addEventListener('input', filterAccounts);
$('#account-search').addEventListener('keydown', event => {
  if (event.key === 'Escape' && event.target.value) {
    event.preventDefault();
    event.target.value = '';
    filterAccounts();
  }
  if (event.key === 'Enter') {
    event.preventDefault();
    $('#account-list button:not([hidden])')?.focus();
  }
});
$('#account-list').addEventListener('click', event => {
  const button = event.target.closest('[data-settings-account]');
  const account = button && accountsView.accounts.find(item => item.id === button.dataset.settingsAccount);
  if (account) openAccount(account);
});
$('#add-account').addEventListener('click',() => openAccount(null));
$('#account-form').addEventListener('submit', saveAccount);
$('#account-provider').addEventListener('change', loadAccountCards);
$('#toggle-account').addEventListener('click', toggleAccount);
$('#remove-account').addEventListener('click', removeAccount);
$('#account-confirm-yes').addEventListener('click',() => confirmedChange?.());
$('#account-confirm-no').addEventListener('click',() => { closeAccountConfirm(); confirmOpener?.focus(); });
$('#close-account').addEventListener('click',() => $('#account-dialog').close());
$('#cancel-account').addEventListener('click',() => $('#account-dialog').close());
$('#account-dialog').addEventListener('cancel', event => { if (savingAccount) event.preventDefault(); });
$('#scheduler-stop').addEventListener('click',() => {
  $('#settings-dialog').close();
  $('#scheduler-stop-dialog').returnValue = '';
  $('#scheduler-stop-dialog').showModal();
});
$('#scheduler-stop-dialog').addEventListener('close', async event => {
  if (event.target.returnValue !== 'disable') return;
  try {
    await apiRequest('/v1/scheduler/disable',{method:'POST'});
    await refresh();
  } catch (error) { $('#error-banner').hidden = false; $('#error-banner').textContent = error.message; }
});
function showSchedulerSetup(jobQueued=false) {
  schedulerError('');
  $('#scheduler-setup-dialog details').open = false;
  $('#scheduler-job-queued').hidden = !jobQueued;
  const configPath = latestDashboard?.config_path;
  $('#scheduler-config-path').textContent = configPath || 'Configuration path unavailable';
  $('#scheduler-config-fallback').hidden = Boolean(configPath);
  // Quote for the host shell, not the browser OS. This dialog never executes commands.
  const quote = value => "'" + String(value).replaceAll("'", latestDashboard?.host_os === 'windows' ? "''" : "'\"'\"'") + "'";
  const listen = latestDashboard?.listen_address;
  $('#scheduler-restart-command').textContent = configPath
    ? `redline --config ${quote(configPath)} serve${listen ? ` --listen ${quote(listen)}` : ''}`
    : 'redline --config /path/to/redline.yaml serve';
  $('#scheduler-setup-dialog').showModal();
}
$('#scheduler-setup').addEventListener('click', () => showSchedulerSetup());
$('#close-scheduler-setup').addEventListener('click', () => $('#scheduler-setup-dialog').close());

// Only the layout preference is stored locally. Both views use the same API.
const layoutKey = 'redline.dashboard.layout';
let classic = false;
try { classic = localStorage.getItem(layoutKey) === 'classic'; } catch {}
const layoutSwitch = $('#layout-switch');
layoutSwitch.textContent = classic ? 'Use new dashboard' : 'Switch to Classic';
layoutSwitch.addEventListener('click', () => {
  if ($('#draftPrompt')?.value && !confirm('Switch layouts and discard your unsaved job prompt?')) return;
  try {
    localStorage.setItem(layoutKey, classic ? 'new' : 'classic');
    location.reload();
  } catch {
    $('#error-banner').hidden = false;
    $('#error-banner').textContent = 'Allow site storage to save your dashboard preference.';
  }
});
$('#layout-style').media = classic ? 'not all' : 'all';
const layout = classic ? null : createDashboardLayout();
// Help icons ("?") are focusable but their text lives in a CSS tooltip that screen
// readers cannot reach. Expose each one as a named note carrying its help text, and
// keep a wrapped control's name to its field text.
function labelHelpIcons(root = document) {
  root.querySelectorAll('.help[data-help]:not([aria-label])').forEach(icon => {
    const owner = [...(icon.parentElement?.childNodes || [])].filter(n => n.nodeType === 3).map(n => n.textContent).join(' ').replace(/\s+/g, ' ').trim();
    icon.setAttribute('role', 'note');
    icon.setAttribute('aria-label', `${owner ? `${owner} help` : 'Help'}: ${icon.dataset.help}`);
    // A wrapping label would otherwise fold the icon's help text into its control's name.
    const control = icon.closest('label')?.control;
    if (owner && control && !control.hasAttribute('aria-label') && !control.hasAttribute('aria-labelledby')) control.setAttribute('aria-label', owner);
  });
}
labelHelpIcons();
new MutationObserver(() => labelHelpIcons()).observe(document.body, { childList: true, subtree: true });

window.addEventListener('hashchange', applyDashboardRoute);

// Resets is a page in both layouts, at #Resets or #Resets/<announcement key>.
const onEfficiency = location.pathname === '/efficiency';
const resets = window.createResets({
  root: $('#resets'), relative, shortTime, openSettings: openResetSettings,
  onChange(data) {
    const count = data?.announced.pending.length || 0;
    const tab = $('a[data-view=Resets]');
    if (tab) tab.dataset.unread = count ? String(count) : '';
    for (const nav of [tab, $('#nav-resets')]) nav?.setAttribute('aria-label', count ? `Resets, ${count} pending` : 'Resets');
  },
});
function showResetsPage() {
  const active = !onEfficiency && location.hash.split('/')[0] === '#Resets';
  $('#resets-view').hidden = !active;
  if (onEfficiency) return;
  $('#control-view').hidden = active;
  $(active ? '#nav-resets' : '#nav-control').setAttribute('aria-current', 'page');
  $(active ? '#nav-control' : '#nav-resets').removeAttribute('aria-current');
  if (!active) return;
  // An open dialog would cover the page an alert asked for.
  document.querySelectorAll('dialog[open]').forEach(dialog => dialog.close());
  resets.show(location.hash);
}
$('#reset-dialog').addEventListener('close', () => resets.load());
window.addEventListener('hashchange', showResetsPage);
showResetsPage();
refresh(); connectLive();
