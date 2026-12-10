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
  return hours >= 1 ? `${Math.round(hours)}h minimum` : `${Math.round(nanos/6e10)}m minimum`;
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
let profiles = [], profilesLoaded = false, taskTemplates = [], providerAccounts = [], providerCatalog = [], harnessCatalog = [], editingProfile = '', policyCatalog = {};
let runtimeConnections = [], agentContexts = [], hermesDiscovery = null, editingRuntimeConnection = '';
let latestDashboard = null, onboardingStep = 1, onboardingEvaluated = false, onboardingProfileID = '';
const capacityCache = new Map();

const onboardingStorage = {
  get(key) { try { return localStorage.getItem(`redline.onboarding.${key}`); } catch (_) { return null; } },
  set(key,value) { try { localStorage.setItem(`redline.onboarding.${key}`,value); } catch (_) {} },
  remove(key) { try { localStorage.removeItem(`redline.onboarding.${key}`); } catch (_) {} },
};

function providerName(provider) {
  return provider === 'claude' ? 'Claude' : provider === 'codex' ? 'Codex' : provider === 'cursor' ? 'Cursor' : API_CREDITS_NAMES[provider] || title(provider);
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
  const id = provider === 'claude' ? 'claude-code' : provider === 'codex' ? 'codex-cli' : provider === 'cursor' ? 'cursor-agent' : isClaudeCredits(provider) ? 'claude-code' : isAPICredits(provider) ? 'pi' : '';
  return harnessCatalog.find(item => item.id === id);
}

// accountID names the account in commands that take one (an API credits
// account's session key is saved per account, from the local CLI only).
function providerSetupGuidance(provider, accountID = '<id>') {
  if (isAPICredits(provider)) return {label:'Pi',login:`redline account set-session-key ${accountID}`,url:'https://pi.dev'};
  if (provider === 'claude') return {label:'Claude Code',login:'claude auth login',url:'https://docs.anthropic.com/en/docs/claude-code/getting-started'};
  if (provider === 'codex') return {label:'Codex CLI',login:'codex login',url:'https://developers.openai.com/codex/cli/'};
  if (provider === 'cursor') return {label:'Cursor CLI',login:'agent login',url:'https://cursor.com/docs/cli/installation'};
  return {label:providerName(provider),login:'',url:''};
}

function installedHarnessesFor(provider) {
  const preferred = provider === 'claude' ? ['claude-code','pi'] : provider === 'codex' ? ['codex-cli','pi'] : provider === 'cursor' ? ['cursor-agent'] : [];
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
  if (!onboardingProfileID) $('#onboarding-workspace').value = 'git-worktree';
}

function setOnboardingModels() {
  const provider = providerCatalog.find(item => item.id === $('#onboarding-provider').value)?.provider || '';
  const harness = harnessCatalog.find(item => item.id === $('#onboarding-harness').value);
  const models = harness?.models?.[provider] || [];
  $('#onboarding-model').innerHTML = models.length
    ? models.map(model => `<option value="${escapeHTML(model.id)}">${escapeHTML(modelLabel(model))}</option>`).join('') + '<option value="default">Default model (harness decides)</option>'
    : '<option value="default">Default model (harness decides)</option>';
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

function showOnboardingStep(step) {
  onboardingStep = Math.max(1,Math.min(4,step));
  document.querySelectorAll('[data-onboarding-step]').forEach(section => { section.hidden = Number(section.dataset.onboardingStep) !== onboardingStep; });
  const profileID = $('#onboarding-profile-id');
  if (onboardingStep === 3 && onboardingProfileID) profileID.value = onboardingProfileID;
  profileID.disabled = onboardingStep === 3 && Boolean(onboardingProfileID);
  $('#onboarding-progress').textContent = `${onboardingStep} of 4`;
  $('#onboarding-back').hidden = onboardingStep === 1;
  $('#onboarding-next').textContent = onboardingStep === 4 ? 'Create enabled job' : 'Continue';
  if (onboardingStep === 4) renderOnboardingReview();
}

function showOnboardingError(message) {
  $('#onboarding-error').hidden = !message;
  $('#onboarding-error').textContent = message || '';
}

function renderOnboardingReview() {
  const schedulerOn = Boolean(latestDashboard?.scheduler?.enabled);
  const provider = providerCatalog.find(item => item.id === $('#onboarding-provider').value);
  const harness = harnessCatalog.find(item => item.id === $('#onboarding-harness').value);
  const selectedModel = $('#onboarding-model').value || 'default';
  const model = harness?.models?.[provider?.provider || '']?.find(item => item.id === selectedModel);
  $('#onboarding-review').innerHTML = `
    <div><span>Route</span><strong>${escapeHTML(providerName(provider?.provider || ''))} · ${escapeHTML(harness?.label || $('#onboarding-harness').value)} · ${escapeHTML(model ? modelLabel(model) : selectedModel)}</strong></div>
    <div><span>Workspace</span><strong>${escapeHTML(title($('#onboarding-workspace').value))} · ${escapeHTML($('#onboarding-repository').value)}</strong></div>
    <div><span>Activation</span><strong>Enabled · ${schedulerOn ? 'Scheduler is on; eligible work may run' : 'Scheduler is off; job will wait'}</strong></div>`;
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

async function saveOnboardingJob() {
  showOnboardingError('');
  const name = $('#onboarding-job-name').value.trim(), prompt = $('#onboarding-job-prompt').value.trim();
  if (!name) throw new Error('Name the job before creating it.');
  if (!prompt) throw new Error('Give the job a bounded prompt before creating it.');
  if ($('#onboarding-job-type').value === 'recurring' && !$('#onboarding-job-interval').value.trim()) throw new Error('Choose a minimum interval for the recurring job.');
  await apiRequest('/v1/tasks',{method:'POST',body:JSON.stringify({
    name, execution_profile_id:onboardingProfileID || $('#onboarding-profile-id').value.trim(), runtime_job_id:'',
    priority:50, type:$('#onboarding-job-type').value, dispatch_tier:$('#onboarding-job-tier').value,
    min_interval:$('#onboarding-job-type').value === 'recurring' ? $('#onboarding-job-interval').value.trim() : '', prompt, prompt_file:'', require_repo_change:false,
    enabled:true,
  })});
  onboardingStorage.set('completed','true');
  onboardingStorage.remove('dismissed');
  $('#onboarding-dialog').close();
  await refresh();
}

async function advanceOnboarding() {
  const button = $('#onboarding-next');
  const back = $('#onboarding-back');
  button.disabled = true;
  back.disabled = true;
  try {
    if (onboardingStep === 3) { await saveOnboardingProfile(); showOnboardingStep(4); }
    else if (onboardingStep === 4) await saveOnboardingJob();
    else showOnboardingStep(onboardingStep + 1);
  } catch (error) { showOnboardingError(error.message); }
  finally { button.disabled = false; back.disabled = false; }
}

async function openOnboarding(step=1) {
  try {
    const [, , currentDashboard] = await Promise.all([
      loadProfiles(true), loadProfileOptions(), step === 'resume' ? apiRequest('/v1/dashboard') : Promise.resolve(latestDashboard),
    ]);
    if (currentDashboard) {
      latestDashboard = currentDashboard;
      providerCatalog = currentDashboard.providers.map(provider => ({id:provider.id,provider:provider.provider}));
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
  if (!data.tasks.length && !profiles.length && !onboardingStorage.get('dismissed') && !onboardingStorage.get('completed')) await openOnboarding(1);
}
function meter(label, remaining, reset) {
  const value = percent(remaining), tone = value < 15 ? "danger" : value < 35 ? "warn" : "";
  return `<div><div class="meter-head"><span>${escapeHTML(label)}</span><b>${value}% left</b></div><progress class="meter-progress ${tone}" max="100" value="${value}" aria-label="${value}% remaining"></progress><div class="reset">Resets ${escapeHTML(relative(reset))} · ${escapeHTML(shortTime(reset))}</div></div>`;
}
// A window whose clock has not started: full, with no reset time yet because
// the provider starts the countdown on first use. Says how the clock runs
// rather than showing a made-up reset.
function notStartedMeter(label) {
  return `<div data-testid="short-window-not-started"><div class="meter-head"><span>${escapeHTML(label)}</span><b>100% left</b></div><progress class="meter-progress" max="100" value="100" aria-label="100% remaining"></progress><div class="reset">Starts on first use · resets 5h after</div></div>`;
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
  return `<div class="pending-reset-detail" data-testid="pending-reset-detail"><div class="meter-head"><span>Announced reset</span><b>unconfirmed</b></div><div class="reset">${p.kind === 'SCHEDULED' ? 'Scheduled' : 'Promised'} to land by ${escapeHTML(shortTime(p.expected_by))} (${escapeHTML(relative(p.expected_by))})${p.firesale ? ' · firesale running' : ''}</div><div class="reset">Announced by ${escapeHTML(who)}${link} · not confirmed for this account</div></div>`;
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
  const configured = policyCatalog[item.policy] || {};
  const reserve = configured.rolling_reserve == null ? '' : ` · preserves ${percent(configured.rolling_reserve)}% of the current window`;
  return `<span class="policy-control"><label><span>Dispatch policy <i class="help" tabindex="0" data-help="Policies control how early Redline admits background work and how much short-window capacity it protects. Choose Default to follow YAML configuration.">?</i></span><select data-provider-policy="${escapeHTML(item.id)}" aria-label="${escapeHTML(title(provider))} dispatch policy"><option value=""${selected === '' ? ' selected' : ''}>Default · ${escapeHTML(title(defaultPolicy))}</option>${options}</select></label><small>Using ${escapeHTML(title(item.policy))} via ${escapeHTML(item.policy_source)}${escapeHTML(reserve)}</small></span>`;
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
  return {claude:'claude auth login', codex:'codex login', cursor:'agent login'}[String(provider || '').toLowerCase()] || '';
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
    detail:`${item.usage_source?.last_error || 'The Cursor CLI and the Cursor app are signed in to different accounts.'} Scheduling is paused until they match.`,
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
function creditsRuleLine(credits) {
  const days = Math.round((credits.firesale_window_seconds || 259200) / 86400);
  const pacing = credits.pacing === 'even' ? 'Even pacing across the grant' : `Firesale: runs within ${days} day${days === 1 ? '' : 's'} of expiry`;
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
  const icon = provider === 'claude' ? 'claude.svg' : provider === 'cursor' ? '' : 'codex.svg';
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
  const label = String(item.label || '').trim();
  const plan = String(snap?.plan || '').trim();
  // Cursor's subscription resets monthly; its account window is not a week.
  const monthly = (weekly?.period_seconds || 0) > 8 * 86400;
  const periodWord = monthly ? 'monthly' : 'weekly';
  const pressure = providerPressure(item);
  const weeklyReset = stale ? `Last sample ${relative(snap?.observed_at)}` : notReported ? 'Weekly not reported' : weekly ? `${monthly ? 'Month' : 'Week'} resets ${relative(weekly.resets_at)}` : 'Weekly reset unavailable';
  // An untouched window has no reset yet: the provider starts its clock on
  // first use. It is full, not absent, and no reset time is invented for it.
  const login = loginCommand(item.provider);
  const shortWindow = accountMismatch(item) ? 'CLI and app accounts differ' : signedOut(item) ? (login ? `Signed out · run ${login}` : 'Signed out') : stale ? 'Fresh usage required' : snap?.short
    ? `5h ${percent(snap.short.remaining)}% · resets ${relative(snap.short.resets_at)}`
    : snap?.short_window_not_started ? '5h 100% · starts on first use'
    : snap?.short_window_unavailable ? '5h unavailable · dispatch held'
    : 'No 5h limit';
  let details = `<p class="no-data">${escapeHTML(item.error || 'Waiting for usage data.')}</p>`;
  if (snap) {
    const windows = [];
    const lastKnown = stale ? 'Last known ' : '';
    if (snap.short) windows.push(meter(`${lastKnown}5-hour window`,snap.short.remaining,snap.short.resets_at));
    else if (snap.short_window_not_started) windows.push(notStartedMeter(`${lastKnown}5-hour window`));
    else if (snap.short_window_unavailable) windows.push('<div data-testid="short-window-unavailable"><div class="meter-head"><span>5-hour window</span><b>unavailable</b></div><div class="reset">Reset time unavailable · dispatch holds until readable</div></div>');
    if (snap.weekly) windows.push(meter(`${lastKnown}${monthly ? 'monthly subscription' : 'weekly allowance'}`,snap.weekly.remaining,snap.weekly.resets_at));
    else if (snap.weekly_unavailable) windows.push(`<div data-testid="weekly-not-reported"><div class="meter-head"><span>weekly allowance</span><b>not reported</b></div><div class="reset">Weekly limit not reported for this account · ${item.weekly_policy === 'session_only' ? 'session-only scheduling' : 'dispatch holds'}</div></div>`);
    (snap.allowances || []).filter(window => window.scope === 'model').forEach(window => {
      const label = `${lastKnown}${window.source_label || title(window.key)}${window.reset_inferred ? ' · reset inferred' : ''}`;
      windows.push(meter(label,window.remaining,window.resets_at));
    });
    const resets = bankedResets(snap);
    if (resets) windows.push(resets);
    const pending = pendingResetDetail(item);
    if (pending) windows.push(pending);
    const decisionDetail = `<span class="decision-detail ${escapeHTML(pressure.tone)}"><b>${escapeHTML(pressure.label)}</b><span>${escapeHTML(pressure.detail)}${item.latest_decision_at ? ` · checked ${escapeHTML(relative(item.latest_decision_at))}` : ''}</span></span>`;
    details = `${decisionDetail}${policyControl(item, provider)}${concurrencyStatus(item)}<div class="meters">${windows.join('')}</div>`;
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
// Re-render once the report crosses its expiry, even if no new data arrives.
setInterval(() => {
  const report = latestDashboard?.cursor_usage;
  if (report && cursorStale(report) !== cursorRenderedStale) renderCursorCard(report);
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
  document.querySelectorAll('[data-provider-policy]').forEach(select => {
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
        $('#error-banner').hidden = false;
        $('#error-banner').textContent = `Could not update provider policy: ${error.message}`;
        control.disabled = false;
      }
    });
  });
  document.querySelectorAll('[data-provider-concurrency]').forEach(input => {
    input.addEventListener('click', event => event.stopPropagation());
    input.addEventListener('change', async event => {
      event.stopPropagation();
      const control = event.currentTarget, providerID = control.dataset.providerConcurrency;
      const limit = Number(control.value);
      if (!Number.isInteger(limit) || limit < 1 || limit > 32) {
        $('#error-banner').hidden = false;
        $('#error-banner').textContent = 'Provider parallel runs must be between 1 and 32.';
        return;
      }
      control.disabled = true;
      try {
        await apiRequest(`/v1/providers/${encodeURIComponent(providerID)}/concurrency`, {
          method:'PATCH', body:JSON.stringify({max_concurrent_runs:limit})
        });
        await refresh();
      } catch (error) {
        $('#error-banner').hidden = false;
        $('#error-banner').textContent = `Could not update provider concurrency: ${error.message}`;
        control.disabled = false;
      }
    });
  });
  document.querySelectorAll('[data-provider-concurrency-reset]').forEach(button => {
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
        $('#error-banner').hidden = false;
        $('#error-banner').textContent = `Could not reset provider concurrency: ${error.message}`;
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
function renderTasks(tasks) {
  const byState = (state) => tasks.filter(task => task.state === state).length;
  const running = byState('running'), failed = byState('failed'), disabled = byState('disabled');
  const summary = [`${tasks.length} job${tasks.length === 1 ? '' : 's'}`];
  if (running) summary.push(`${running} running`);
  if (failed) summary.push(`${failed} failed`);
  if (disabled) summary.push(`${disabled} disabled`);
  $('#task-count').textContent = summary.join(' · ');
  $('#task-count').classList.toggle('count-attention', failed > 0);
  $('#tasks-body').innerHTML = tasks.length ? tasks.map(task => {
    const schedulerOff = !latestDashboard?.scheduler?.enabled && task.enabled && task.state === 'queued';
    const firesaleInterval = task.type === 'recurring' && task.firesale_min_interval > 0
      ? ` · ${duration(task.firesale_min_interval).replace(' minimum','')} in firesale` : '';
    // One-off jobs never re-run after success, so an interval has no effect on them.
    const interval = task.type === 'recurring' ? duration(task.min_interval) : 'Runs once';
    const discovery = task.suggestion_schedule ? `Suggestions · ${task.suggestion_schedule === 'once' ? 'once' : task.suggestion_schedule === 'interval' ? 'regular interval' : 'after previous suggestions resolved'}` : '';
    const suggestionWait = discovery ? task.suggestion_wait_reason || '' : '';
    const recurrence = (schedulerOff ? 'Waiting for global scheduling' : interval) + firesaleInterval;
    const continuing = task.state === 'queued' && !!task.continuation_run_id;
    const held = !continuing && task.state === 'queued' && task.retry_not_before && new Date(task.retry_not_before) > new Date();
    const status = schedulerOff ? (continuing ? 'Resume · scheduler off' : 'Ready · scheduler off') : continuing ? 'Waiting to resume' : held ? `Retry after ${shortTime(task.retry_not_before)}` : task.state;
    const routes = task.fallback_execution_profile_ids || [];
    const accountLabel = routes.length ? `Any of ${routes.length + 1} profiles` : task.provider_account_id;
    const modelLabel = routes.length ? 'Uses eligible spare capacity' : task.model || task.harness_type;
    // Jobs queued from a follow-up carry a marker instead of the "Follow-up:" name prefix.
    const fromFollowup = String(task.id).startsWith('followup-');
    const jobName = fromFollowup ? String(task.name || '').replace(/^Follow-up:\s*/,'') : task.name;
    const jobNote = discovery ? `${discovery}${task.repository ? ` · ${task.repository}` : ''}` : fromFollowup ? `from ${followupSourceName(task.id) || 'a follow-up'} · ${task.type === 'one_off' ? 'one-off' : task.type}` : task.id;
    return `<tr class="task-row" data-task-row="${escapeHTML(task.id)}" tabindex="0"><td><span class="priority">P${task.priority}</span></td><td><span class="job-name">${escapeHTML(jobName)}${fromFollowup ? '<span class="from-chip" title="Queued from a follow-up">↳ follow-up</span>' : ''}</span><span class="subtle">${escapeHTML(jobNote)}</span></td><td><span class="tier tier-${escapeHTML(task.dispatch_tier || 'behind')}">${escapeHTML(dispatchTierLabel(task.dispatch_tier || 'behind'))}</span></td><td><span class="tag">${escapeHTML(accountLabel)}</span><span class="tag">${escapeHTML(modelLabel)}</span></td><td><span class="job-name">${escapeHTML(task.type === 'one_off' ? 'One-off' : title(task.type))}</span><span class="subtle">${escapeHTML(recurrence)}${task.require_repo_change ? ' · repo change required' : ''}</span></td><td><span class="status ${schedulerOff || held || continuing ? 'wait' : escapeHTML(task.state)}"${held ? ' data-testid="usage-limit-hold"' : ''}>${escapeHTML(status)}</span>${suggestionWait ? `<span class="subtle" data-testid="suggestion-wait-reason">${escapeHTML(suggestionWait)}</span>` : ''}</td><td><button class="manage-button" type="button" data-task="${escapeHTML(task.id)}">Manage</button></td></tr>`;
  }).join('') : '<tr><td colspan="7" class="empty">No jobs are queued yet. Create one to start using spare capacity.</td></tr>';
  syncFollowupSources(tasks);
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
function runStatusLabel(run, stateOnly = false) {
  return run.outcome === 'waiting_for_capacity' ? 'Paused for quota' : title(stateOnly ? run.state : run.outcome || run.state);
}
function runStatusClass(run) {
  return run.outcome === 'waiting_for_capacity' ? 'wait' : run.state;
}
function renderRuns(runs, unreadRuns = 0) {
  latestRuns = runs;
  $('#run-count').textContent = unreadRuns
    ? `${unreadRuns} new · ${runs.length} total`
    : `${runs.length} run${runs.length === 1 ? '' : 's'}`;
  $('#run-count').classList.toggle('count-attention', unreadRuns > 0);
  $('#mark-runs-read').hidden = unreadRuns === 0;
  const visible = showAllRuns ? runs : runs.slice(0, ACTIVITY_PREVIEW);
  $('#runs-list').innerHTML = runs.length
    ? visible.map(run => {
      const unread = (run.state === 'completed' || run.state === 'failed') && !run.activity_read_at;
      const route = [run.actual_provider || run.provider_account_id, run.actual_model].filter(Boolean).join(' · ');
      const summary = run.summary || run.error || `${runStatusLabel(run)} run`;
      return `<div class="activity-shell ${unread ? 'unread' : ''}"><button type="button" class="activity activity-action" data-run="${escapeHTML(run.id)}"><i class="activity-dot ${escapeHTML(runStatusClass(run))}"></i><span class="activity-body"><strong>${escapeHTML(taskNames.get(run.task_id) || run.task_id)}${unread ? '<em class="new-label">New</em>' : ''}</strong><span class="activity-desc result-summary">${escapeHTML(summary)}</span><span class="activity-meta">${escapeHTML(route)} · ${escapeHTML(runStatusLabel(run))}</span></span><span class="activity-side"><time>${escapeHTML(relative(run.completed_at || run.started_at))}</time><span class="activity-open">View details →</span></span></button>${run.artifacts?.some(artifact => artifact.url) ? `<div class="activity-artifacts">${artifactLinks(run.artifacts)}</div>` : ''}</div>`;
    }).join('') + showMoreButton(runs.length, 'runs', showAllRuns, 'runs')
    : '<p class="empty">No runs yet. Completed and failed runs will appear here.</p>';
  document.querySelectorAll('[data-run]').forEach(button => button.addEventListener('click', () => openLogs(button.dataset.run)));
  wireShowMore('runs', () => { showAllRuns = !showAllRuns; renderRuns(latestRuns, unreadRuns); });
  decorateRunChips();
}
function wireShowMore(kind, toggle) {
  const button = document.querySelector(`[data-show-more="${kind}"]`);
  if (button) button.addEventListener('click', toggle);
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
function renderFailure(tasks,runs,providers) {
  const failure = runs.find(run => {
    if (run.state !== 'failed' || run.outcome === 'waiting_for_capacity') return false;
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
  const providerPaused = providers.find(item => item.id === failure.provider_account_id)?.paused === true;
  const taskName = task?.name || failure.task_id;
  alert.innerHTML = `<span class="failure-icon" aria-hidden="true">!</span><span class="failure-copy"><span class="eyebrow">JOB NEEDS ATTENTION</span><strong>${escapeHTML(taskName)}</strong><span>${escapeHTML(failureMessage(failure,task))}</span><small>${escapeHTML(failure.provider_account_id)} · failed ${escapeHTML(relative(failure.completed_at || failure.started_at))}${providerPaused ? ' · scheduling paused' : ''}</small></span><span class="failure-actions"><button class="quiet-button" type="button" data-failure-logs="${escapeHTML(failure.id)}">View logs</button><button class="primary-button" type="button" data-failure-retry="${escapeHTML(failure.task_id)}">${providerPaused ? 'Resume & retry' : 'Retry job'}</button></span>`;
  alert.hidden = false;
  alert.querySelector('[data-failure-logs]').addEventListener('click',event => openLogs(event.currentTarget.dataset.failureLogs));
  alert.querySelector('[data-failure-retry]').addEventListener('click',async event => {
    const button = event.currentTarget;
    button.disabled = true;
    try {
      if (providerPaused) {
        await apiRequest(`/v1/providers/${encodeURIComponent(failure.provider_account_id)}/resume`,{method:'POST',body:'{}'});
      }
      await apiRequest(`/v1/tasks/${encodeURIComponent(button.dataset.failureRetry)}/retry`,{method:'POST',body:'{}'});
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
function render(data) {
	 document.body.dataset.updatedAt = data.generated_at;
  latestDashboard = data;
  document.body.classList.toggle('demo-mode', Boolean(data.demo?.synthetic));
  const demoPill = $('#demo-pill');
  demoPill.hidden = !data.demo?.synthetic;
  if (data.demo?.synthetic) demoPill.querySelector('b').textContent = data.demo.scenario || 'synthetic';
  policyCatalog = data.policies || {};
  taskNames = new Map(data.tasks.map(task => [task.id, task.name]));
  providerCatalog = data.providers.map(provider => ({id:provider.id,provider:provider.provider}));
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
  $('#scheduler-banner').hidden = data.scheduler.enabled;
  $('#active-runs').textContent = data.health.active_runs;
  $('#updated-at').textContent = `Updated ${shortTime(data.generated_at)}`;
  renderHealth(data.health,data.attempts); renderFailure(data.tasks,data.runs,data.providers); renderTasks(data.tasks); renderRuns(data.runs,data.unread_runs || 0); renderAttempts(data.attempts);
  $('#error-banner').hidden = true;
  // The first-run guide belongs to the control room, not the Efficiency page.
  if (!document.body.classList.contains('efficiency-page')) considerFirstRun(data).catch(() => {});
}
async function openLogs(runID) {
  const run = latestRuns.find(item => item.id === runID) || digestSnapshot?.runs?.find(item => item.id === runID);
  currentRun = runID; currentLogView = 'formatted';
  $('#log-title').textContent = run ? (run.task_name || taskNames.get(run.task_id) || run.task_id) : runID;
  $('#log-context').textContent = run
    ? `${runID} · ${runStatusLabel(run, true)} · ${run.provider_account_id} · started ${relative(run.started_at)}`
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
  document.querySelectorAll('.log-tabs button[data-stream]').forEach(b => b.classList.toggle('active',b.dataset.stream === 'stdout'));
  document.querySelectorAll('[data-log-view]').forEach(b => b.classList.toggle('active',b.dataset.logView === currentLogView));
  if (run && !run.activity_read_at && (run.state === 'completed' || run.state === 'failed')) {
    apiRequest(`/v1/runs/${encodeURIComponent(runID)}/read`,{method:'POST'}).then(() => {
      run.activity_read_at = new Date().toISOString();
      refresh();
    }).catch(() => {});
  }
  await loadLog('stdout');
}
function logUsage(usage = {}) {
  const parts = [];
  if (usage.input_tokens != null || usage.input != null) parts.push(`${tokenNumber(usage.input_tokens ?? usage.input)} input`);
  if (usage.cached_input_tokens != null || usage.cache_read_input_tokens != null) parts.push(`${tokenNumber(usage.cached_input_tokens ?? usage.cache_read_input_tokens)} cached`);
  if (usage.output_tokens != null || usage.output != null) parts.push(`${tokenNumber(usage.output_tokens ?? usage.output)} output`);
  if (usage.reasoning_output_tokens != null || usage.reasoning != null) parts.push(`${tokenNumber(usage.reasoning_output_tokens ?? usage.reasoning)} reasoning`);
  return parts.join(' · ');
}
function contentText(content) {
  if (typeof content === 'string') return content;
  if (!Array.isArray(content)) return '';
  return content.filter(item => item?.type === 'text' && item.text).map(item => item.text).join('\n');
}
function formattedLogLine(line) {
  let event;
  try { event = JSON.parse(line); } catch (_) { return line; }
  const type = event.type || 'event';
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
    const tools = (event.message?.content || []).filter(item => item?.type === 'tool_use').map(item => item.name).filter(Boolean);
    return text ? `ASSISTANT\n${text}` : tools.length ? `TOOLS\n${tools.join(' · ')}` : 'ASSISTANT · response metadata';
  }
  if (type === 'user') {
    const text = contentText(event.message?.content);
    const toolResults = (event.message?.content || []).filter(item => item?.type === 'tool_result').length;
    return text ? `USER\n${text}` : toolResults ? `TOOL RESULTS · ${toolResults}` : 'USER · message metadata';
  }
  if (type === 'result') {
    const usage = logUsage(event.usage);
    const result = typeof event.result === 'string' ? event.result : event.subtype || 'complete';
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
function formatLogContent(content) {
  if (!content) return '(empty log)';
  return content.split(/\r?\n/).filter(line => line.trim()).map(formattedLogLine).join('\n\n');
}
function renderLogContent() {
  $('#log-content').textContent = currentLogView === 'raw'
    ? (currentLogContent || '(empty log)')
    : formatLogContent(currentLogContent);
}
async function loadLog(stream) {
  const output = $('#log-content'); output.textContent = 'Loading…';
  try {
    const response = await fetch(`/v1/runs/${encodeURIComponent(currentRun)}/logs?stream=${stream}&tail_bytes=100000`), data = await response.json();
    if (!response.ok) throw new Error(data.error || `HTTP ${response.status}`);
    currentLogContent = data.content || '';
    renderLogContent();
  } catch (error) { output.textContent = `Log unavailable: ${error.message}`; }
}
function durationInput(nanos) {
  if (!nanos) return '';
  const hours = nanos / 3.6e12;
  if (hours >= 24 && hours % 24 === 0) return `${hours/24}d`;
  if (hours >= 1) return `${hours}h`;
  return `${nanos/6e10}m`;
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
  $('#task-profile').innerHTML = profiles.map(profile => `<option value="${escapeHTML(profile.id)}">${escapeHTML(profile.id)} · ${escapeHTML(profile.provider_account_id)}${profile.model ? ` · ${escapeHTML(profile.model)}` : ''}</option>`).join('');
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
  $('#profile-runtime-connection').innerHTML = runtimeConnections.length
    ? runtimeConnections.filter(item => item.runtime === 'hermes').map(item => `<option value="${escapeHTML(item.id)}">${escapeHTML(item.id)} · ${escapeHTML(item.url || item.transport)}</option>`).join('')
    : '<option value="">No Hermes connections configured</option>';
  $('#edit-runtime-connection').disabled = !$('#profile-runtime-connection').value;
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
async function discoverSelectedHermes(selectedProfile='',selectedProject='',selectedModel='default') {
  const connection = $('#profile-runtime-connection').value;
  if (!connection) {
    $('#profile-hermes-status').textContent = 'Import Hermes Desktop or configure a connection first.';
    return;
  }
  $('#profile-hermes-status').textContent = 'Connecting to Hermes Gateway…';
  const provider = providerKind(), providerSlug = provider === 'codex' ? 'openai-codex' : provider === 'claude' ? 'anthropic' : '';
  hermesDiscovery = await apiRequest(`/v1/runtime-connections/${encodeURIComponent(connection)}/discover`,{
    method:'POST',
    body:JSON.stringify({provider:providerSlug,include_models:true,model_limit:200})
  });
  $('#profile-runtime-profile').innerHTML = (hermesDiscovery.profiles || []).map(item =>
    `<option value="${escapeHTML(item.name)}">${escapeHTML(item.name)} · ${escapeHTML(item.provider || 'provider')} / ${escapeHTML(item.model || 'default')}</option>`
  ).join('');
  $('#profile-runtime-profile').value = (hermesDiscovery.profiles || []).some(item => item.name === selectedProfile) ? selectedProfile : hermesDiscovery.profiles?.[0]?.name || '';
  renderHermesProjects(selectedProject);
  installHermesModels();
  setModelControl('hermes',selectedModel);
  $('#profile-hermes-status').textContent = `Hermes ${hermesDiscovery.version || ''} · ${(hermesDiscovery.profiles || []).length} profile${(hermesDiscovery.profiles || []).length === 1 ? '' : 's'} discovered`;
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
    $('#runtime-dialog').close(); await discoverSelectedHermes();
  } catch(error) { showRuntimeError(error.message); } finally { $('#save-runtime').disabled=false; }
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
function showTaskError(message, field) {
  $('#task-form-error').hidden = !message; $('#task-form-error').textContent = message || '';
  for (const input of document.querySelectorAll('#task-form [aria-invalid="true"]')) input.removeAttribute('aria-invalid');
  if (message && field) field.setAttribute('aria-invalid', 'true');
}
function isSuggestionTask() { return !$('#task-suggestion-schedule-field').hidden; }
function localSuggestionProfiles() {
  return profiles.filter(profile => profile.repository?.trim() && !profile.agent_context_id && profile.harness_type !== 'hermes' && !profile.unavailable && ['git-worktree','devx','existing-directory'].includes(profile.workspace_provider) && !profile.prepare_command && !profile.finalize_command && !profile.on_usage_limit_command);
}
function renderSuggestionRepository(preserveProfile = false) {
  const local = localSuggestionProfiles();
  const selected = $('#task-profile').value;
  const current = profiles.find(profile => profile.id === selected);
  const repositories = [...new Set(local.map(profile => profile.repository))];
  if (preserveProfile && current?.repository && !repositories.includes(current.repository)) repositories.push(current.repository);
  $('#task-repository').innerHTML = repositories.map(repo => `<option value="${escapeHTML(repo)}">${escapeHTML(repo)}</option>`).join('');
  $('#task-repository').value = current?.repository || repositories[0] || '';
  if (!$('#task-repository').value && repositories.length) $('#task-repository').value = repositories[0];
  $('#task-repository-note').textContent = repositories.length ? 'Suggestions stay in this repository. Choose a local profile without lifecycle commands below.' : 'No local repositories configured. Add an execution profile with a repository in Profiles, then create this job.';
  filterSuggestionProfiles();
  if (preserveProfile && $('#task-profile').value !== selected) {
    $('#task-profile').insertAdjacentHTML('afterbegin', '<option value="">Choose a compatible local profile</option>');
    $('#task-profile').value = '';
    $('#task-repository-note').textContent = 'The saved profile is no longer suitable for discovery. Choose a local profile without lifecycle commands, or add one in Profiles.';
  }
}
function filterSuggestionProfiles() {
  const selected = $('#task-profile').value;
  const choices = isSuggestionTask() ? localSuggestionProfiles().filter(profile => profile.repository === $('#task-repository').value) : profiles;
  $('#task-profile').innerHTML = choices.map(profile => `<option value="${escapeHTML(profile.id)}">${escapeHTML(profile.id)} · ${escapeHTML(profile.provider_account_id)}</option>`).join('');
  if (choices.some(profile => profile.id === selected)) $('#task-profile').value = selected;
}
function syncSuggestionSchedule() {
  const suggestion = isSuggestionTask(), mode = $('#task-suggestion-schedule').value;
  $('#task-type-field').hidden = suggestion;
  $('#task-repository-field').hidden = !suggestion;
  $('#task-suggestion-resolution-field').hidden = !suggestion || mode !== 'after_resolved';
  if (suggestion) {
    $('#task-type').value = mode === 'once' ? 'one_off' : 'recurring';
    if (mode !== 'once' && !$('#task-interval').value.trim()) $('#task-interval').value = '24h';
    $('#task-firesale-interval').value = '';
  }
  $('#task-interval-label').textContent = suggestion && mode === 'after_resolved' ? 'Check again no sooner than' : 'Minimum interval';
  syncIntervalField();
}
function syncIntervalField() {
  const recurring = $('#task-type').value === 'recurring';
  $('#task-interval').disabled = !recurring;
  $('#task-firesale-interval').disabled = !recurring;
  // One-off jobs never re-run after success, so neither interval applies.
  // Values stay in the inputs so switching back to recurring keeps them.
  $('#task-interval-field').hidden = !recurring;
  $('#task-firesale-interval-field').hidden = !recurring || isSuggestionTask();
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
  $('#save-task').textContent = creating ? ($('#task-enabled').checked ? 'Create enabled job' : 'Create disabled job') : 'Save changes';
}
function taskFallbackProfileIDs() {
  return Array.from(document.querySelectorAll('#task-fallback-profiles input:checked'), input => input.value);
}
function syncTaskFallbackActions() {
  $('#task-fallback-select-all').disabled = !document.querySelector('#task-fallback-profiles input[data-compatible="true"]:not(:disabled):not(:checked)');
  $('#task-fallback-clear-all').disabled = !document.querySelector('#task-fallback-profiles input:checked');
}
function selectAllTaskFallbackProfiles() {
  document.querySelectorAll('#task-fallback-profiles input[data-compatible="true"]:not(:disabled)').forEach(input => { input.checked = true; });
  syncTaskFallbackActions();
}
function cleanProfileRepository(value) {
  let path = String(value || '');
  const windows = latestDashboard?.host_os === 'windows';
  if (windows) path = path.replace(/\\/g, '/');
  const volume = windows ? (path.match(/^[a-zA-Z]:/) || [''])[0] : '';
  path = path.slice(volume.length);
  const prefix = windows && path.startsWith('//') ? '//' : path.startsWith('/') ? '/' : '';
  const parts = [];
  for (const part of path.split('/')) {
    if (!part || part === '.') continue;
    if (part === '..' && parts.length && parts[parts.length - 1] !== '..') parts.pop();
    else if (part !== '..' || !prefix) parts.push(part);
  }
  return volume + prefix + parts.join('/') || '.';
}
function taskProfileCompatibility(primary, candidate) {
  if (!primary || candidate.unavailable) return 'Unavailable';
  if (primary.agent_context_id || candidate.agent_context_id || primary.harness_type === 'hermes' || candidate.harness_type === 'hermes') return 'Requires a local execution profile';
  const fields = ['workspace_provider', 'base_branch', 'cleanup_policy', 'prepare_command', 'finalize_command', 'on_usage_limit_command'];
  if (cleanProfileRepository(primary.repository) !== cleanProfileRepository(candidate.repository) ||
      fields.some(key => (primary[key] || '') !== (candidate[key] || '')) ||
      !!primary.require_clean !== !!candidate.require_clean ||
      !!primary.retry_after_usage_limit !== !!candidate.retry_after_usage_limit ||
      JSON.stringify(primary.workspace_args || []) !== JSON.stringify(candidate.workspace_args || [])) return 'Different repository or workspace settings';
  return '';
}
function renderTaskFallbackProfiles(selected = taskFallbackProfileIDs()) {
  const primary = $('#task-profile').value;
  const primaryProfile = profiles.find(profile => profile.id === primary);
  $('#task-fallback-field').hidden = (primaryProfile?.harness_type === 'hermes' || !!primaryProfile?.agent_context_id) && !selected.length;
  const choices = profiles.filter(profile => profile.id !== primary);
  // Retain unavailable selections on edits: never silently remove an account
  // just because it was missing from a refreshed list of profiles.
  for (const id of selected) {
    if (id !== primary && !choices.some(profile => profile.id === id)) choices.push({ id, unavailable: true });
  }
  $('#task-fallback-profiles').innerHTML = choices.length ? choices.map(profile => {
    const details = profile.unavailable ? 'Unavailable — remove before saving' : [profile.provider_account_id, profile.harness_type, profile.model].filter(Boolean).join(' · ');
    const reason = taskProfileCompatibility(primaryProfile, profile);
    const checked = selected.includes(profile.id);
    return `<label class="check-field"><input type="checkbox" value="${escapeHTML(profile.id)}" data-compatible="${!reason}" ${checked ? 'checked' : ''} ${reason && !checked ? 'disabled' : ''}><span>${escapeHTML(profile.id)}<small class="field-note"> ${escapeHTML(details)}${reason ? ` · ${escapeHTML(reason)}` : ''}</small></span></label>`;
  }).join('') : '<p class="field-note">Create another execution profile to use capacity from another account.</p>';
  syncTaskFallbackActions();
}
async function updateTaskRuntimeJobs(selected='') {
  const profile=profiles.find(item => item.id === $('#task-profile').value);
  const field=$('#task-runtime-job-field'), select=$('#task-runtime-job'), status=$('#task-runtime-job-status');
  if (profile?.harness_type !== 'hermes') {
    field.hidden=true; select.innerHTML='<option value="">Not a Hermes profile</option>'; return;
  }
  field.hidden=false;
  const context=agentContexts.find(item => item.id === profile.agent_context_id);
  if (!context?.runtime_connection_id) {
    select.innerHTML='<option value="">New Hermes session from prompt</option>';
    status.textContent='This profile has no Hermes connection.';
    return;
  }
  status.textContent='Discovering existing Hermes jobs…';
  try {
    const jobs=await apiRequest(`/v1/runtime-connections/${encodeURIComponent(context.runtime_connection_id)}/jobs`);
    select.innerHTML='<option value="">New Hermes session from prompt</option>' + jobs.map(job => {
      const details=[job.provider,job.model,job.enabled ? '' : 'disabled'].filter(Boolean).join(' · ');
      return `<option value="${escapeHTML(job.id)}">${escapeHTML(job.name || job.id)}${details ? ` - ${escapeHTML(details)}` : ''}</option>`;
    }).join('');
    if (selected && !jobs.some(job => job.id === selected)) {
      select.innerHTML += `<option value="${escapeHTML(selected)}">${escapeHTML(selected)} - unavailable</option>`;
    }
    select.value=selected || '';
    status.textContent=`${jobs.length} existing job${jobs.length === 1 ? '' : 's'} available from ${context.runtime_connection_id}.`;
  } catch(error) {
    select.innerHTML='<option value="">New Hermes session from prompt</option>';
    status.textContent=`Could not load Hermes jobs: ${error.message}`;
  }
}
async function openTask(id='') {
  try {
    await Promise.all([loadProfiles(),loadTaskTemplates(),loadRuntimeConfiguration()]); showTaskError(''); $('#task-form').reset(); $('#task-id').value = id;
    let task = null;
    if (id) task = await apiRequest(`/v1/tasks/${encodeURIComponent(id)}`);
    $('#task-dialog-title').textContent = task ? 'Manage scheduled job' : 'New scheduled job';
    $('#task-template-field').hidden = !!task;
    $('#task-template').innerHTML = '<option value="">Blank job</option>' + taskTemplates.map(template => `<option value="${escapeHTML(template.id)}">${escapeHTML(template.name)}</option>`).join('');
    $('#task-template-description').textContent = 'Choose an editable starter prompt or begin from scratch.';
    $('#task-name').value = task?.name || '';
    $('#task-profile').value = task?.execution_profile_id || profiles[0]?.id || '';
    $('#task-suggestion-schedule-field').hidden = !task?.suggestion_schedule;
    $('#task-suggestion-schedule').value = task?.suggestion_schedule || 'once';
    $('#task-suggestion-resolution').value = task?.suggestion_resolution || 'completed';
    if (isSuggestionTask()) renderSuggestionRepository(true);
    renderTaskFallbackProfiles(task?.fallback_execution_profile_ids || []);
    await updateTaskRuntimeJobs(task?.runtime_job_id || '');
    $('#task-priority').value = task?.priority ?? 50;
    $('#task-tier').value = task?.dispatch_tier || 'behind';
    $('#task-type').value = task?.type || 'one_off';
    $('#task-interval').value = durationInput(task?.min_interval || 0);
    $('#task-firesale-interval').value = durationInput(task?.firesale_min_interval || 0);
    $('#task-firesale-interval').dataset.hadValue = task?.firesale_min_interval > 0 ? 'true' : '';
    syncSuggestionSchedule();
    syncFiresaleWarning();
    $('#task-prompt').value = task?.prompt || '';
    $('#task-prompt-file').value = task?.prompt_file || '';
    $('#task-repo-change').checked = !!task?.require_repo_change;
    $('#task-enabled').checked = task?.enabled ?? true;
    syncNewTaskActivation();
    await fillTaskFollowupTTL(id);
    $('#delete-task').hidden = !task || task.state === 'running';
    $('#toggle-task').hidden = !task || task.state === 'running';
    $('#toggle-task').textContent = task?.enabled ? 'Disable' : 'Enable';
    $('#toggle-task').dataset.action = task?.enabled ? 'disable' : 'enable';
    $('#task-dialog').showModal();
  } catch (error) { $('#error-banner').hidden = false; $('#error-banner').textContent = `Could not open job: ${error.message}`; }
}
function applyTaskTemplate() {
  const template = taskTemplates.find(item => item.id === $('#task-template').value);
  $('#task-suggestion-schedule-field').hidden = !template?.suggestion_schedule;
  $('#task-suggestion-schedule').value = template?.suggestion_schedule || 'once';
  $('#task-suggestion-resolution').value = template?.suggestion_resolution || 'completed';
  if (isSuggestionTask()) renderSuggestionRepository();
  else filterSuggestionProfiles();
  renderTaskFallbackProfiles([]);
  updateTaskRuntimeJobs();
  syncSuggestionSchedule();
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
  syncSuggestionSchedule();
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
  if (!$('#task-profile').value) { showTaskError('Create or choose an execution profile before saving this job.'); $('#task-profile').focus(); return; }
  const priorityInput = $('#task-priority').value.trim(), priority = Number(priorityInput);
  if (!priorityInput || !Number.isInteger(priority) || priority < 0 || priority > 100) { showTaskError('Priority must be a whole number between 0 and 100.'); $('#task-priority').focus(); return; }
  const recurring = $('#task-type').value === 'recurring';
  if (isSuggestionTask() && recurring && !$('#task-interval').value.trim()) { showTaskError('Choose a positive minimum interval for discovery.', $('#task-interval')); $('#task-interval').focus(); return; }
  for (const [selector, label] of [['#task-interval','Minimum interval'],['#task-firesale-interval','Firesale interval']]) {
    if (recurring && !validTaskDuration($(selector).value.trim())) {
      showTaskError(`${label} must be a duration like 10m, 2h or 1d, or blank.`, $(selector));
      $(selector).focus(); return;
    }
  }
  const id = $('#task-id').value, payload = {
    name:$('#task-name').value.trim(), execution_profile_id:$('#task-profile').value,
    fallback_execution_profile_ids:taskFallbackProfileIDs(),
    runtime_job_id:$('#task-runtime-job-field').hidden ? '' : $('#task-runtime-job').value,
    priority, type:$('#task-type').value,
    suggestion_schedule:isSuggestionTask() ? $('#task-suggestion-schedule').value : '',
    suggestion_resolution:isSuggestionTask() && $('#task-suggestion-schedule').value === 'after_resolved' ? $('#task-suggestion-resolution').value : '',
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
    const saved = await apiRequest(id ? `/v1/tasks/${encodeURIComponent(id)}` : '/v1/tasks',{method:id ? 'PATCH' : 'POST',body:JSON.stringify(payload)});
    const savedID = saved?.id || id;
    if (savedID) $('#task-id').value = savedID;
    // The expiry lives in follow-up settings, keyed by the job id, so it is saved once the job exists.
    try { await saveTaskFollowupTTL(savedID); }
    catch (error) { showTaskError(`Saved the job, but could not save its follow-up expiry: ${error.message}`); await refresh(); return; }
    $('#task-dialog').close(); await refresh();
  } catch (error) { showTaskError(error.message); } finally { save.disabled = false; }
}

const lines = (value) => String(value || '').split('\n').map(item => item.trim()).filter(Boolean);
function showProfileError(message) {
  $('#profile-form-error').hidden = !message; $('#profile-form-error').textContent = message || '';
}
function renderProfiles() {
  $('#profiles-list').innerHTML = profiles.length ? profiles.map(profile => `<button type="button" class="profile-card ${profile.id === editingProfile ? 'active' : ''}" data-profile="${escapeHTML(profile.id)}"><strong>${escapeHTML(profile.id)}</strong><span>${escapeHTML(profile.provider_account_id)} · ${escapeHTML(profile.model || profile.harness_type)}</span><small>${escapeHTML(title(profile.workspace_provider))}</small></button>`).join('') : '<p class="empty">No profiles yet.</p>';
  document.querySelectorAll('[data-profile]').forEach(button => button.addEventListener('click',() => editProfile(button.dataset.profile)));
}
function providerKind() {
  return providerCatalog.find(item => item.id === $('#profile-provider').value)?.provider || '';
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
  const discovered = harnessCatalog.find(item => item.id === harness)?.models?.[providerKind()] || [];
  const known = [{value:'default',label:'Default model (harness decides)'}, ...discovered.map(model => ({value:model.id,label:modelLabel(model)}))];
  const values = new Set(known.map(option => option.value));
  profiles.filter(profile => profile.harness_type === harness && profile.model && !values.has(profile.model)).forEach(profile => {
    values.add(profile.model); known.push({value:profile.model,label:`${profile.model} · previously used`});
  });
  return known;
}
function setHarnessControl(selected='') {
  let options = harnessCatalog.length ? harnessCatalog : [{id:'command',label:'Custom command',installed:true}];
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
  return provider === 'claude' ? 'claude-code' : provider === 'codex' ? 'codex-cli' : provider === 'cursor' ? 'cursor-agent' : isClaudeCredits(provider) ? 'claude-code' : isAPICredits(provider) ? 'pi' : 'command';
}
function preferredModel(harness) {
  if (creditsPi(harness)) return creditsPiModels()[0]?.id || '';
  return harnessCatalog.find(item => item.id === harness)?.models?.[providerKind()]?.[0]?.id || 'default';
}
function updateProfileExample() {
  if (!editingProfile) $('#profile-id').placeholder = `${providerKind() || 'agent'}-worktree`;
}
function updateHarnessFields(selectedModelValue) {
  const harness = $('#profile-harness').value, custom = harness === 'command';
  $('#profile-hermes-fields').hidden = harness !== 'hermes';
  // Usage-limit handling reads CLI transcripts, which Hermes runs do not produce.
  const hermes = harness === 'hermes';
  $('#profile-on-usage-limit').disabled = hermes; $('#profile-retry-usage-limit').disabled = hermes;
  $('#profile-usage-limit-note').textContent = hermes ? 'Hermes runs do not support usage-limit handling.' : 'Leave empty to stop the job at the limit and keep its workspace so it can be resumed.';
  $('#profile-model-field').hidden = custom; $('#profile-command-field').hidden = !custom;
  if (creditsPi(harness)) setModelControl(harness, isCreditsPiModel(selectedModelValue) ? selectedModelValue : preferredModel(harness));
  else setModelControl(harness, selectedModelValue || 'default');
}
function resetProfileForm() {
  editingProfile = ''; $('#profile-form').reset(); $('#profile-id').disabled = false; $('#profile-id').value = '';
  $('#profile-provider').innerHTML = providerAccounts.map(id => `<option value="${escapeHTML(id)}">${escapeHTML(id)}</option>`).join('');
  setHarnessControl(preferredHarness()); $('#profile-workspace').value = 'git-worktree'; $('#profile-budget-group').value = ''; $('#profile-context-concurrency').value = 1;
  updateHarnessFields(preferredModel($('#profile-harness').value)); updateProfileExample(); populateRepositoryChoices(); $('#delete-profile').hidden = true; showProfileError(''); renderProfiles();
}
async function openProfiles() {
  try { await Promise.all([loadProfiles(true),loadProfileOptions(),loadRuntimeConfiguration()]); resetProfileForm(); $('#profiles-dialog').showModal(); }
  catch (error) { $('#error-banner').hidden = false; $('#error-banner').textContent = `Could not load profiles: ${error.message}`; }
}
async function editProfile(id) {
  try {
    const profile = await apiRequest(`/v1/profiles/${encodeURIComponent(id)}`); editingProfile = id; showProfileError('');
    $('#profile-provider').innerHTML = providerAccounts.map(account => `<option value="${escapeHTML(account)}">${escapeHTML(account)}</option>`).join('');
    $('#profile-id').value = profile.id; $('#profile-id').disabled = true; $('#profile-provider').value = profile.provider_account_id;
    setHarnessControl(profile.harness_type || preferredHarness()); updateHarnessFields(profile.model || 'default'); $('#profile-budget-group').value = profile.budget_model_group || '';
    if (profile.harness_type === 'hermes') {
      const context = agentContexts.find(item => item.id === profile.agent_context_id);
      if (context) {
        $('#profile-runtime-connection').value = context.runtime_connection_id;
        $('#profile-session-mode').value = context.session_mode || 'isolated';
        $('#profile-context-concurrency').value = context.max_concurrent_runs || 1;
        await discoverSelectedHermes(context.profile,context.project,profile.model || 'default');
      }
    }
    $('#profile-workspace').value = profile.workspace_provider || 'devx'; $('#profile-repository').value = profile.repository || ''; $('#profile-base-branch').value = profile.base_branch || '';
    populateRepositoryChoices(profile.repository || '');
    $('#profile-cleanup').value = profile.cleanup_policy || ''; $('#profile-require-clean').checked = !!profile.require_clean;
    $('#profile-harness-command').value = profile.harness_command || ''; $('#profile-harness-args').value = (profile.harness_args || []).join('\n'); $('#profile-workspace-args').value = (profile.workspace_args || []).join('\n');
    $('#profile-prepare').value = profile.prepare_command || ''; $('#profile-finalize').value = profile.finalize_command || ''; $('#profile-on-usage-limit').value = profile.on_usage_limit_command || ''; $('#profile-retry-usage-limit').checked = !!profile.retry_after_usage_limit; $('#delete-profile').hidden = false; renderProfiles();
  } catch (error) { showProfileError(error.message); }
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
      const contextPayload={id:agentContextID,runtime_connection_id:$('#profile-runtime-connection').value,profile:$('#profile-runtime-profile').value,project:$('#profile-runtime-project').value,working_directory:repository,session_mode:$('#profile-session-mode').value,max_concurrent_runs:Number($('#profile-context-concurrency').value || 1)};
      const savedContext=await apiRequest(context ? `/v1/agent-contexts/${encodeURIComponent(agentContextID)}` : '/v1/agent-contexts',{method:context ? 'PATCH' : 'POST',body:JSON.stringify(contextPayload)});
      const contextIndex=agentContexts.findIndex(item => item.id === savedContext.id);
      if (contextIndex >= 0) agentContexts[contextIndex]=savedContext; else agentContexts.push(savedContext);
      workspaceProvider='runtime-owned';
    }
    const payload = {id,provider_account_id:$('#profile-provider').value,agent_context_id:agentContextID,harness_type:harness,model:selectedModel(),budget_model_group:$('#profile-budget-group').value,workspace_provider:workspaceProvider,repository,base_branch:$('#profile-base-branch').value.trim(),cleanup_policy:$('#profile-cleanup').value,require_clean:$('#profile-require-clean').checked,harness_command:$('#profile-harness-command').value.trim(),harness_args:lines($('#profile-harness-args').value),workspace_args:lines($('#profile-workspace-args').value),prepare_command:harness === 'hermes' ? '' : $('#profile-prepare').value,finalize_command:harness === 'hermes' ? '' : $('#profile-finalize').value,on_usage_limit_command:harness === 'hermes' ? '' : $('#profile-on-usage-limit').value,retry_after_usage_limit:harness !== 'hermes' && $('#profile-retry-usage-limit').checked};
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
let digestSnapshot = null, digestBusy = false;
function renderDigest(data) {
  digestSnapshot = data;
  const runs = data.runs || [];
  $('#digest-meta').textContent = data.total
    ? `${data.completed} completed runs · ${data.failed} failed${data.waiting ? ` · ${data.waiting} paused for quota` : ''} · ${data.in_progress} in progress${data.more ? ` · showing oldest ${runs.length} of ${data.total} results` : ''}`
    : `You're caught up.${data.in_progress ? ` ${data.in_progress} run${data.in_progress === 1 ? ' is' : 's are'} still in progress.` : ' New results will appear here.'}`;
  const button = $('#digest-check');
  button.hidden = runs.length === 0;
  button.textContent = data.more ? `Mark these ${runs.length} checked & show next` : 'Mark these checked';
  $('#digest-runs').innerHTML = runs.map(run => `<article class="digest-result">
    <div class="digest-result-head"><h3>${escapeHTML(run.task_name || run.task_id)}</h3><span class="status ${escapeHTML(runStatusClass(run))}">${escapeHTML(run.outcome === 'waiting_for_capacity' ? 'Paused for quota' : title(run.state))}</span></div>
    <p>${escapeHTML(run.summary || run.error || 'Open the run for its output and verification evidence.')}</p>
    <p class="digest-meta">${escapeHTML(run.actual_provider || run.provider_account_id)}${run.actual_model ? ` · ${escapeHTML(run.actual_model)}` : ''} · ${escapeHTML(relative(run.completed_at))}${run.task_state ? ` · job ${escapeHTML(run.task_state)}` : ''}</p>
    <div class="digest-result-actions"><button class="link-button" type="button" data-digest-run="${escapeHTML(run.id)}">${run.outcome === 'waiting_for_capacity' ? 'Review paused attempt' : run.state === 'failed' ? 'Inspect failure' : 'Review result'} →</button>${artifactLinks(run.artifacts)}${run.open_followups ? `<button class="link-button" type="button" data-digest-followups="${escapeHTML(run.id)}">Review ${run.open_followups} follow-up${run.open_followups === 1 ? '' : 's'} →</button>` : ''}</div>
  </article>`).join('');
  $('#digest-runs').querySelectorAll('[data-digest-run]').forEach(button => button.addEventListener('click', () => openLogs(button.dataset.digestRun)));
  $('#digest-runs').querySelectorAll('[data-digest-followups]').forEach(button => button.addEventListener('click', async () => {
    await loadFollowups(); showRunInInbox(button.dataset.digestFollowups);
  }));
}
async function loadDigest() {
  if (digestBusy) return;
  digestBusy = true;
  $('#digest-refresh').disabled = true;
  $('#digest-check').disabled = true;
  try {
    const data = await apiRequest('/v1/digest');
    renderDigest(data);
    $('#digest-error').hidden = true;
  } catch(error) {
    $('#digest-error').textContent = `Could not load results: ${error.message}. Try Refresh results.`;
    $('#digest-error').hidden = false;
  } finally {
    digestBusy = false;
    $('#digest-refresh').disabled = false;
    $('#digest-check').disabled = false;
  }
}
$('#digest-refresh').addEventListener('click', loadDigest);
$('#digest-check').addEventListener('click', async () => {
  if (digestBusy || !digestSnapshot?.runs?.length) return;
  const through = digestSnapshot.through_sequence;
  digestBusy = true;
  $('#digest-check').disabled = true;
  $('#digest-refresh').disabled = true;
  let checked = false;
  try {
    await apiRequest('/v1/digest/check', {method:'POST',body:JSON.stringify({through_sequence:through})});
    checked = true;
  } catch(error) {
    $('#digest-error').textContent = `Could not mark results checked: ${error.message}. Your results are still here.`;
    $('#digest-error').hidden = false;
  } finally {
    digestBusy = false;
    $('#digest-check').disabled = false;
    $('#digest-refresh').disabled = false;
  }
  if (checked) await loadDigest();
});

async function refresh() {
  const button = $('#refresh'); button.disabled = true;
  try {
    const response = await fetch('/v1/dashboard',{headers:{Accept:'application/json'}}), data = await response.json();
    if (!response.ok) throw new Error(data.error || `HTTP ${response.status}`);
    render(data);
    if (!digestSnapshot) await loadDigest();
  } catch (error) {
    $('#error-banner').hidden = false; $('#error-banner').textContent = `Dashboard refresh failed: ${error.message}`;
  } finally { button.disabled = false; }
}
function connectLive() {
  const stream = new EventSource('/v1/dashboard/events'), pill = $('#live-pill');
  stream.onopen = () => { pill.className = 'live-pill'; pill.innerHTML = '<i></i><span>live</span>'; };
  stream.addEventListener('dashboard', event => { try { render(JSON.parse(event.data)); } catch (_) {} scheduleFollowups(); if (digestSnapshot && !digestSnapshot.runs?.length) loadDigest(); });
  stream.onerror = () => { pill.className = 'live-pill offline'; pill.innerHTML = '<i></i><span>reconnecting</span>'; };
}

$('#refresh').addEventListener('click',async () => { await refresh(); await loadDigest(); });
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
$('#onboarding-next').addEventListener('click',advanceOnboarding);
$('#onboarding-provider').addEventListener('change',() => setOnboardingDefaults(true));
$('#onboarding-harness').addEventListener('change',syncOnboardingHarness);
for (const selector of ['#onboarding-job-name','#onboarding-job-prompt','#onboarding-job-tier']) {
  $(selector).addEventListener('input',renderOnboardingReview);
  $(selector).addEventListener('change',renderOnboardingReview);
}
$('#onboarding-job-type').addEventListener('change',syncOnboardingJobType);
$('#onboarding-refresh-detection').addEventListener('click',async event => {
  // currentTarget is cleared once the handler yields, so keep the button for finally.
  const button = event.currentTarget;
  button.disabled = true;
  try {
    showOnboardingError('');
    const accountIDs = (latestDashboard?.providers || []).map(provider => provider.id);
    const [,usageResults] = await Promise.all([
      loadProfileOptions(true),
      Promise.allSettled(accountIDs.map(id => apiRequest(`/v1/providers/${encodeURIComponent(id)}/refresh`,{method:'POST',body:'{}'}))),
    ]);
    await refresh();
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
    const failures = usageResults.filter(result => result.status === 'rejected');
    if (failures.length) showOnboardingError(`Could not refresh usage for ${failures.length} account${failures.length === 1 ? '' : 's'}. Check the sign-in guidance above and try again.`);
  } catch (error) { showOnboardingError(`Detection refresh failed: ${error.message}`); }
  finally { button.disabled = false; }
});
$('#mark-runs-read').addEventListener('click',async event => {
  const button = event.currentTarget; button.disabled = true;
  try { await apiRequest('/v1/runs/read-all',{method:'POST'}); await refresh(); }
  finally { button.disabled = false; }
});
$('#task-form').addEventListener('submit',saveTask);
$('#task-fallback-select-all').addEventListener('click',selectAllTaskFallbackProfiles);
$('#task-fallback-clear-all').addEventListener('click',() => renderTaskFallbackProfiles([]));
$('#task-fallback-profiles').addEventListener('change',syncTaskFallbackActions);
$('#task-profile').addEventListener('change',() => { syncFiresaleWarning(); renderTaskFallbackProfiles(); updateTaskRuntimeJobs(); });
$('#task-tier').addEventListener('change',syncFiresaleWarning);
$('#task-template').addEventListener('change',applyTaskTemplate);
$('#task-suggestion-schedule').addEventListener('change',syncSuggestionSchedule);
$('#task-repository').addEventListener('change',() => { filterSuggestionProfiles(); renderTaskFallbackProfiles([]); syncFiresaleWarning(); updateTaskRuntimeJobs(); });
$('#task-type').addEventListener('change',syncIntervalField);
$('#task-enabled').addEventListener('change',syncNewTaskActivation);
$('#close-task').addEventListener('click',() => $('#task-dialog').close());
$('#cancel-task').addEventListener('click',() => $('#task-dialog').close());
$('#toggle-task').addEventListener('click',toggleTask);
$('#delete-task').addEventListener('click',deleteTask);
$('#profile-form').addEventListener('submit',saveProfile);
$('#new-profile').addEventListener('click',resetProfileForm);
$('#reset-profile').addEventListener('click',resetProfileForm);
$('#delete-profile').addEventListener('click',deleteProfile);
$('#close-profiles').addEventListener('click',() => $('#profiles-dialog').close());
$('#profile-provider').addEventListener('change',() => { const model=selectedModel(), harness=$('#profile-harness').value; if (!editingProfile && harness !== 'pi' && harness !== 'command') setHarnessControl(preferredHarness()); else setHarnessControl(harness); const next=$('#profile-harness').value; updateHarnessFields(editingProfile && next === harness ? model : preferredModel(next)); updateProfileExample(); });
$('#profile-harness').addEventListener('change',() => updateHarnessFields(preferredModel($('#profile-harness').value)));
$('#profile-runtime-connection').addEventListener('change',() => { $('#edit-runtime-connection').disabled=!$('#profile-runtime-connection').value; discoverSelectedHermes().catch(error => showProfileError(`Hermes discovery failed: ${error.message}`)); });
$('#profile-runtime-profile').addEventListener('change',() => { renderHermesProjects(); installHermesModels(); setModelControl('hermes','default'); });
$('#import-hermes-desktop').addEventListener('click',() => importHermesDesktop().catch(error => showProfileError(`Hermes import failed: ${error.message}`)));
$('#new-runtime-connection').addEventListener('click',() => openRuntimeConnection());
$('#edit-runtime-connection').addEventListener('click',() => openRuntimeConnection($('#profile-runtime-connection').value));
$('#runtime-form').addEventListener('submit',saveRuntimeConnection);
$('#delete-runtime').addEventListener('click',deleteRuntimeConnection);
$('#close-runtime').addEventListener('click',() => $('#runtime-dialog').close());
$('#cancel-runtime').addEventListener('click',() => $('#runtime-dialog').close());
$('#refresh-hermes-options').addEventListener('click',() => discoverSelectedHermes($('#profile-runtime-profile').value,$('#profile-runtime-project').value,selectedModel()).catch(error => showProfileError(`Hermes discovery failed: ${error.message}`)));
$('#refresh-profile-options').addEventListener('click',async () => { const button=$('#refresh-profile-options'), selected=$('#profile-harness').value, model=selectedModel(); button.disabled=true; try { await loadProfileOptions(true); setHarnessControl(selected); updateHarnessFields(model); } catch(error) { showProfileError(`Discovery failed: ${error.message}`); } finally { button.disabled=false; } });
$('#profile-model-choice').addEventListener('change',() => { $('#profile-model-custom').hidden = $('#profile-model-choice').value !== '__other__'; if (!$('#profile-model-custom').hidden) $('#profile-model-custom').focus(); updateModelHint(); });
$('#profile-model-custom').addEventListener('input',updateModelHint);
$('#profile-repository-recent').addEventListener('change',() => { if ($('#profile-repository-recent').value) $('#profile-repository').value = $('#profile-repository-recent').value; });
$('#close-logs').addEventListener('click',() => $('#logs-dialog').close());
document.querySelectorAll('.log-tabs button[data-stream]').forEach(button => button.addEventListener('click',async () => { document.querySelectorAll('.log-tabs button[data-stream]').forEach(b => b.classList.remove('active')); button.classList.add('active'); await loadLog(button.dataset.stream); }));
document.querySelectorAll('[data-log-view]').forEach(button => button.addEventListener('click',() => { currentLogView=button.dataset.logView; document.querySelectorAll('[data-log-view]').forEach(b => b.classList.toggle('active',b === button)); renderLogContent(); }));
document.addEventListener('click',() => document.querySelectorAll('.provider-compact.open').forEach(card => card.classList.remove('open')));
document.addEventListener('keydown',event => {
  if (event.key !== 'Escape') return;
  document.querySelectorAll('.provider-compact.open').forEach(card => card.classList.remove('open'));
  if (document.activeElement?.closest('.provider-compact')) document.activeElement.blur();
});
$('#scheduler-setup').addEventListener('click', () => {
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
});
$('#close-scheduler-setup').addEventListener('click', () => $('#scheduler-setup-dialog').close());

// ── Follow-ups ────────────────────────────────────────────────────────────
// Finished runs propose follow-up jobs. The topbar Inbox button carries the
// unread count; the Inbox panel above the queue lists open items grouped by
// source run. Nothing is queued without a click.
const SEVERITIES = ['critical','high','medium','low'];
const FU_REFRESH_MS = 60000, FU_MIN_GAP_MS = 10000, FU_ACTED_MS = 10000;
const fuStorage = {
  get(key) { try { return localStorage.getItem(`redline.followups.${key}`); } catch (_) { return null; } },
  set(key,value) { try { localStorage.setItem(`redline.followups.${key}`,value); } catch (_) {} },
};
let fuItems = [], fuSummary = null, fuSettings = null, fuAvailable = false, fuLoaded = false;
let fuFilterRun = '', fuShowSnoozed = false, fuLastFetch = 0, fuTimer = null, fuInflight = null;
const fuActed = new Map(), fuTargets = new Map(), fuRunCache = new Map();
let fuReview = null, fuToastTimer = null, fuMenuClose = null, fuMenuAnchor = null, fuPendingRender = false;
// 'open' lists proposed and snoozed items; 'done' lists queued, dismissed and expired ones.
let fuView = 'open', fuDoneItems = [], fuListKey = '', fuReasonFor = '', fuErrorKind = '';
// Queued follow-up jobs ("followup-<hex>") → the name of the job that proposed them.
const fuTaskSources = new Map(), fuSourceTried = new Set();
let fuSourcesPending = false;

const plural = (count, noun) => `${count} ${noun}${count === 1 ? '' : 's'}`;
const severityLabel = (severity) => title(severity || 'low');
const repoName = (repository) => String(repository || '').replace(/\/+$/,'').split('/').pop();
const openFollowup = (item) => item.state === 'proposed' || item.state === 'snoozed';
const snoozedNow = (item) => item.state === 'snoozed' && item.snoozed_until && new Date(item.snoozed_until) > Date.now();
const runFor = (runID) => latestRuns.find(run => run.id === runID);
const runTitle = (item) => item.task_name || taskNames.get(item.task_id) || item.task_id || 'Run';
function targetLabel(target) {
  return target ? (target.account_label || target.account_id || target.profile_id) : '';
}
function defaultTargetName(setting = fuSettings?.default_target) {
  if (!setting || setting === 'any') return 'Any account with surplus';
  if (setting === 'source') return 'Same account as the source run';
  const provider = latestDashboard?.providers?.find(item => item.id === setting);
  return provider?.label || setting;
}

// Expiry shows only when it is close: the last 20% of the item's time, or 3 days.
function expiryNote(item) {
  if (!item.expires_at) return '';
  const end = new Date(item.expires_at).getTime(), left = end - Date.now();
  if (left <= 0) return '';
  const span = end - new Date(item.updated_at || item.created_at).getTime();
  if (left > Math.max(span * .2, 0) && left > 3 * 86400000) return '';
  return `expires ${relative(item.expires_at)}`;
}

async function loadFollowups() {
  if (fuInflight) return fuInflight;
  fuLastFetch = Date.now();
  fuInflight = (async () => {
    try {
      const data = await apiRequest('/v1/followups');
      const wasAvailable = fuAvailable;
      fuAvailable = true; fuLoaded = true;
      if (fuErrorKind === 'refresh') followupError('');
      // A periodic refresh with nothing new leaves the inbox alone, so focus and reading position stay put.
      const key = JSON.stringify([data.items || [], data.summary || null]);
      if (wasAvailable && key === fuListKey) return;
      fuListKey = key;
      fuItems = data.items || []; fuSummary = data.summary || null;
      invalidateRunChips();
      // An open picker or snooze menu points at an inbox row; redraw once it closes.
      if (!$('#fu-menu').hidden) fuPendingRender = true;
      else renderFollowups();
    } catch (error) {
      // An older service without follow-ups keeps the dashboard as it was.
      if (error.status === 404) fuAvailable = false;
      else if (fuAvailable) followupError("Couldn't refresh follow-ups", () => loadFollowups(), 'refresh');
    } finally { fuInflight = null; }
  })();
  return fuInflight;
}
async function loadFollowupSettings() {
  try { fuSettings = await apiRequest('/v1/settings/followups'); } catch (_) { /* defaults */ }
}
// Live dashboard events can arrive in bursts; fetch at most once per gap.
function scheduleFollowups() {
  if (!fuAvailable || fuTimer) return;
  const wait = Math.max(300, fuLastFetch + FU_MIN_GAP_MS - Date.now());
  fuTimer = setTimeout(() => { fuTimer = null; loadFollowups(); }, wait);
}

function renderFollowups() {
  renderInboxButton();
  renderInboxPanel();
  if (!$('#inbox-popover').hidden) renderInboxPopover();
  decorateRunChips();
}

function renderInboxButton() {
  const button = $('#inbox-button'), badge = $('#inbox-badge');
  button.hidden = !fuAvailable;
  $('#open-settings').hidden = !fuAvailable;
  const unread = fuSummary?.unread || 0;
  badge.hidden = unread === 0;
  badge.textContent = unread > 99 ? '99+' : String(unread);
  button.classList.toggle('hot', unread > 0);
  button.setAttribute('aria-label', unread ? `Inbox, ${plural(unread,'unread follow-up')}` : 'Inbox, no unread follow-ups');
}

function renderInboxPopover() {
  const open = fuItems.filter(item => !snoozedNow(item));
  const unread = fuSummary?.unread || 0;
  $('#inbox-pop-count').textContent = open.length ? `${unread} unread · ${open.length} open` : '';
  const newest = [...open].sort((a,b) => new Date(b.created_at) - new Date(a.created_at)).slice(0,6);
  $('#inbox-pop-list').innerHTML = newest.length ? newest.map(item => `<button type="button" class="pop-item ${item.read ? '' : 'unread'}" data-fu-open="${escapeHTML(item.id)}"><i class="sev-dot ${escapeHTML(item.severity)}" aria-hidden="true"></i><span><b>${escapeHTML(item.title)}</b><small>${escapeHTML(runTitle(item))} · ${escapeHTML(relative(item.created_at))}</small></span><span class="sev sev-${escapeHTML(item.severity)}">${escapeHTML(severityLabel(item.severity))}</span></button>`).join('')
    + (open.length > newest.length ? `<p class="pop-more">${open.length - newest.length} more in the inbox</p>` : '')
    : '<p class="pop-empty"><b>Nothing to decide</b><br>Follow-ups from your audit jobs show up here.</p>';
  $('#inbox-pop-read').disabled = unread === 0;
  $('#inbox-pop-list').querySelectorAll('[data-fu-open]').forEach(button => button.addEventListener('click', () => { closeInboxPopover(); openReview(button.dataset.fuOpen); }));
}
function openInboxPopover() {
  renderInboxPopover();
  $('#inbox-popover').hidden = false;
  $('#inbox-button').setAttribute('aria-expanded','true');
  ($('#inbox-pop-list button') || $('#inbox-pop-open')).focus();
}
function closeInboxPopover(returnFocus = false) {
  if ($('#inbox-popover').hidden) return;
  $('#inbox-popover').hidden = true;
  $('#inbox-button').setAttribute('aria-expanded','false');
  if (returnFocus) $('#inbox-button').focus();
}

function followupTags(item) {
  return [repoName(item.repository), item.kind, item.size ? `${item.size} job` : ''].filter(Boolean).map(tag => `<span class="tag">${escapeHTML(tag)}</span>`).join('');
}
function followupActions(item) {
  const id = escapeHTML(item.id), name = escapeHTML(item.title);
  const queue = fuSettings?.require_review
    ? `<button class="primary-button" type="button" data-fu-review="${id}">Review</button>`
    : `<span class="split-button"><button class="primary-button" type="button" data-fu-queue="${id}" aria-label="Queue “${name}” on ${escapeHTML(defaultTargetName())}">Queue</button><button class="primary-button caret" type="button" data-fu-pick="${id}" aria-haspopup="menu" aria-expanded="false" aria-label="Choose an account for “${name}”">▾</button></span><button class="quiet-button" type="button" data-fu-review="${id}">Review</button>`;
  if (fuReasonFor === item.id) return `<div class="fu-reason-form" role="group" aria-label="Dismiss with a reason"><input type="text" data-fu-reason-input="${id}" aria-label="Reason" maxlength="200" placeholder="Reason (optional)" autocomplete="off"><button class="quiet-button" type="button" data-fu-reason-dismiss="${id}">Dismiss</button><button class="ghost-button" type="button" data-fu-reason-cancel="${id}">Cancel</button></div>`;
  return `${queue}<button class="quiet-button" type="button" data-fu-snooze="${id}" aria-haspopup="menu" aria-expanded="false">Snooze</button><button class="ghost-button" type="button" data-fu-dismiss="${id}">Dismiss</button><button class="ghost-button more-button" type="button" data-fu-more="${id}" aria-haspopup="menu" aria-expanded="false" aria-label="More actions for “${name}”">⋯</button>`;
}
function doneStatus(item) {
  if (item.state === 'queued') {
    const target = (fuTargets.get(item.id)?.targets || []).find(entry => entry.profile_id === item.queued_profile_id);
    const label = targetLabel(target) || item.queued_profile_id;
    return `Queued${label ? ` on ${label}` : ''}`;
  }
  if (item.state === 'dismissed') return `Dismissed${item.dismissed_reason ? ` · ${item.dismissed_reason}` : ''}`;
  return title(item.state);
}
function doneRow(item) {
  const id = escapeHTML(item.id), when = item.acted_at || item.updated_at;
  const restore = item.state === 'dismissed' || item.state === 'expired'
    ? `<button class="quiet-button" type="button" data-fu-restore="${id}" aria-label="Restore “${escapeHTML(item.title)}”">Restore</button>` : '';
  return `<article class="fu-row read done" data-fu-row="${id}" aria-label="${escapeHTML(severityLabel(item.severity))}: ${escapeHTML(item.title)}"><span class="sev sev-${escapeHTML(item.severity)}">${escapeHTML(severityLabel(item.severity))}</span><div class="fu-main"><h3 class="fu-title">${escapeHTML(item.title)}</h3><p class="fu-reason">${escapeHTML(item.finding?.summary || '')}</p></div><div class="fu-actions"><span class="via done-status">${escapeHTML(doneStatus(item))}${when ? ` · ${escapeHTML(relative(when))}` : ''}</span>${restore}</div></article>`;
}
function followupRow(item) {
  const acted = fuActed.get(item.id);
  const seen = item.seen_count > 1 ? `<span class="seen">seen ${item.seen_count}×</span>` : '';
  const expiry = expiryNote(item), snoozed = snoozedNow(item);
  const flags = `${seen}${expiry ? `<span class="expiry">${escapeHTML(expiry)}</span>` : ''}${snoozed ? `<span class="seen">snoozed · back ${escapeHTML(relative(item.snoozed_until))}</span>` : ''}`;
  const side = acted
    ? `<span class="acted-chip ${acted.kind}">${acted.kind === 'queued' ? `Queued${acted.label ? ` · ${escapeHTML(acted.label)}` : ''}` : acted.kind === 'snoozed' ? 'Snoozed' : 'Dismissed'}</span><span class="via">just now${acted.undo ? ` · <button class="link-button" type="button" data-fu-undo="${escapeHTML(item.id)}">Undo</button>` : ''}</span>`
    : followupActions(item);
  return `<article class="fu-row ${item.read || acted ? 'read' : 'unread'} ${acted ? 'acted' : ''} ${snoozed ? 'snoozed' : ''}" data-fu-row="${escapeHTML(item.id)}" aria-label="${escapeHTML(severityLabel(item.severity))}: ${escapeHTML(item.title)}"><span class="sev sev-${escapeHTML(item.severity)}">${escapeHTML(severityLabel(item.severity))}</span><div class="fu-main"><h3 class="fu-title">${item.read || acted ? '' : '<span class="sr-only">Unread: </span>'}${escapeHTML(item.title)}${flags}</h3><p class="fu-reason">${escapeHTML(item.finding?.summary || '')}</p><div class="fu-meta">${followupTags(item)}</div></div><div class="fu-actions">${side}</div></article>`;
}

function inboxGroups(items) {
  const groups = new Map();
  for (const item of items) {
    if (!groups.has(item.run_id)) groups.set(item.run_id, []);
    groups.get(item.run_id).push(item);
  }
  return [...groups.entries()];
}
function groupHead(runID, items) {
  const first = items[0], run = runFor(runID);
  const actionable = items.filter(item => !fuActed.has(item.id) && item.state === 'proposed');
  const worst = items.reduce((best, item) => Math.min(best, SEVERITIES.indexOf(item.severity)), 3);
  const meta = [first.source_account_id, relative(run?.completed_at || first.created_at), run?.summary].filter(Boolean).join(' · ');
  const report = items.find(item => item.report_url)?.report_url;
  const bulk = actionable.length > 1 && !fuSettings?.require_review
    ? `<button class="quiet-button compact-button" type="button" data-fu-queue-all="${escapeHTML(runID)}">Queue all ${actionable.length}</button><button class="ghost-button compact-button" type="button" data-fu-dismiss-all="${escapeHTML(runID)}">Dismiss all</button>` : '';
  return `<div class="group-head"><div class="group-src"><i class="src-dot ${SEVERITIES[worst]}" aria-hidden="true"></i><h3>${escapeHTML(runTitle(first))}</h3><span class="group-meta">${escapeHTML(meta)}</span></div><div class="group-actions">${report && /^https?:\/\//i.test(report) ? `<a class="via-link" href="${escapeHTML(report)}" target="_blank" rel="noreferrer">Open report ↗</a>` : ''}${run ? `<button class="link-button muted-link" type="button" data-fu-run-logs="${escapeHTML(runID)}">Run details</button>` : ''}${bulk}</div></div>`;
}

function renderInboxPanel() {
  const panel = $('#inbox-panel');
  const acted = [...fuActed.values()].map(entry => entry.item).filter(item => !fuItems.some(open => open.id === item.id));
  // Same order as the API (most severe, then newest), so an acted row stays where it was.
  let all = [...fuItems, ...acted].sort((a, b) => SEVERITIES.indexOf(a.severity) - SEVERITIES.indexOf(b.severity) || new Date(b.created_at) - new Date(a.created_at));
  if (fuFilterRun) all = all.filter(item => item.run_id === fuFilterRun);
  const visible = all.filter(item => fuShowSnoozed || !snoozedNow(item) || fuActed.has(item.id));
  const snoozedCount = all.filter(item => snoozedNow(item) && !fuActed.has(item.id)).length;
  const open = fuItems.filter(item => !snoozedNow(item));
  const done = fuView === 'done';
  panel.hidden = !fuAvailable || (!open.length && !acted.length && !fuFilterRun && !done);
  if (panel.hidden) return;
  const unread = fuSummary?.unread || 0, collapsed = fuStorage.get('collapsed') === 'true' && !fuFilterRun && !done;
  $('#inbox-count').textContent = done ? plural(fuDoneItems.length, 'done follow-up') : `${unread} unread · ${open.length} open`;
  $('#inbox-count').classList.toggle('count-attention', !done && unread > 0);
  $('#inbox-read-all').hidden = done || unread === 0 || collapsed;
  document.querySelectorAll('[data-fu-view]').forEach(chip => chip.setAttribute('aria-pressed', String(chip.dataset.fuView === fuView)));
  panel.classList.toggle('collapsed', collapsed);
  const toggle = $('#inbox-collapse');
  toggle.textContent = collapsed ? 'Show ▾' : 'Collapse ▴';
  toggle.setAttribute('aria-expanded', String(!collapsed));
  toggle.setAttribute('aria-label', collapsed ? `Show ${plural(open.length,'open follow-up')}` : 'Collapse the inbox');
  $('#inbox-body').hidden = collapsed;
  const filter = $('#inbox-filter');
  filter.hidden = !fuFilterRun;
  if (fuFilterRun) {
    const name = all[0] ? runTitle(all[0]) : (taskNames.get(runFor(fuFilterRun)?.task_id) || 'this run');
    filter.innerHTML = `<span>Showing follow-ups from <b>${escapeHTML(name)}</b></span><button class="link-button" type="button" id="inbox-clear-filter">Show all</button>`;
    filter.querySelector('#inbox-clear-filter').addEventListener('click', () => { fuFilterRun = ''; renderInboxPanel(); });
  }
  if (collapsed) return;
  if (done) {
    $('#inbox-filter').hidden = true;
    $('#inbox-body').innerHTML = fuDoneItems.length
      ? inboxGroups(fuDoneItems).map(([runID, items]) => `<section class="fu-group" aria-label="${escapeHTML(runTitle(items[0]))}">${groupHead(runID, items)}${items.map(doneRow).join('')}</section>`).join('')
      : '<p class="empty">Nothing done yet. Queued, dismissed and expired follow-ups show up here.</p>';
    wireInboxBody();
    return;
  }
  const closed = fuFilterRun ? closedSummary(fuFilterRun) : '';
  // Periodic refreshes redraw the list; keep keyboard focus on the same control.
  const active = document.activeElement?.closest?.('#inbox-body') ? document.activeElement : null;
  const focusAttr = active && [...active.attributes].find(attr => attr.name.startsWith('data-fu-'));
  $('#inbox-body').innerHTML = (visible.length
    ? inboxGroups(visible).map(([runID, items]) => `<section class="fu-group" aria-label="${escapeHTML(runTitle(items[0]))}">${groupHead(runID, items)}${items.map(followupRow).join('')}</section>`).join('')
    : `<p class="empty">Nothing open from this run.${closed ? ` ${escapeHTML(closed)}` : ''}</p>`)
    + (snoozedCount ? `<button class="show-more" type="button" id="inbox-snoozed">${fuShowSnoozed ? 'Hide snoozed' : `Show ${snoozedCount} snoozed`}</button>` : '');
  wireInboxBody();
  if (focusAttr) {
    const target = $('#inbox-body').querySelector(`[${focusAttr.name}="${CSS.escape(focusAttr.value)}"]`)
      || $('#inbox-body').querySelector(`[data-fu-row="${CSS.escape(focusAttr.value)}"] button`);
    (target || $('#inbox-body button'))?.focus({ preventScroll: true });
  }
}
function closedSummary(runID) {
  const items = fuRunCache.get(runID)?.items;
  if (!items) return '';
  const count = (state) => items.filter(item => item.state === state).length;
  return [['queued','queued'],['dismissed','dismissed'],['expired','expired']].map(([state,label]) => count(state) ? `${count(state)} ${label}` : '').filter(Boolean).join(', ');
}
function wireInboxBody() {
  const body = $('#inbox-body');
  body.querySelectorAll('[data-fu-queue]').forEach(button => button.addEventListener('click', () => queueFollowup(button.dataset.fuQueue, {}, button)));
  body.querySelectorAll('[data-fu-pick]').forEach(button => button.addEventListener('click', () => openAccountPicker(button)));
  body.querySelectorAll('[data-fu-review]').forEach(button => button.addEventListener('click', () => openReview(button.dataset.fuReview)));
  body.querySelectorAll('[data-fu-snooze]').forEach(button => button.addEventListener('click', () => openSnoozeMenu(button, button.dataset.fuSnooze)));
  body.querySelectorAll('[data-fu-dismiss]').forEach(button => button.addEventListener('click', () => dismissFollowup(button.dataset.fuDismiss, button)));
  body.querySelectorAll('[data-fu-undo]').forEach(button => button.addEventListener('click', () => undoFollowup(button.dataset.fuUndo)));
  body.querySelectorAll('[data-fu-queue-all]').forEach(button => button.addEventListener('click', () => runBulk(button.dataset.fuQueueAll, 'queue-all', button)));
  body.querySelectorAll('[data-fu-dismiss-all]').forEach(button => button.addEventListener('click', () => runBulk(button.dataset.fuDismissAll, 'dismiss-all', button)));
  body.querySelectorAll('[data-fu-run-logs]').forEach(button => button.addEventListener('click', () => openLogs(button.dataset.fuRunLogs)));
  body.querySelector('#inbox-snoozed')?.addEventListener('click', () => { fuShowSnoozed = !fuShowSnoozed; renderInboxPanel(); });
  body.querySelectorAll('[data-fu-restore]').forEach(button => button.addEventListener('click', () => restoreFollowup(button.dataset.fuRestore, button)));
  body.querySelectorAll('[data-fu-more]').forEach(button => button.addEventListener('click', () => openMoreMenu(button, button.dataset.fuMore)));
  body.querySelectorAll('[data-fu-reason-input]').forEach(input => input.addEventListener('keydown', event => {
    if (event.key === 'Enter') { event.preventDefault(); submitReason(input.dataset.fuReasonInput); }
    else if (event.key === 'Escape') { event.preventDefault(); event.stopPropagation(); cancelReason(input.dataset.fuReasonInput); }
  }));
  body.querySelectorAll('[data-fu-reason-dismiss]').forEach(button => button.addEventListener('click', () => submitReason(button.dataset.fuReasonDismiss)));
  body.querySelectorAll('[data-fu-reason-cancel]').forEach(button => button.addEventListener('click', () => cancelReason(button.dataset.fuReasonCancel)));
}
function submitReason(id) {
  const input = $('#inbox-body').querySelector(`[data-fu-reason-input="${CSS.escape(id)}"]`);
  const reason = input?.value.trim() || '';
  fuReasonFor = '';
  dismissFollowup(id, null, reason);
}
function cancelReason(id) {
  fuReasonFor = '';
  renderInboxPanel();
  $('#inbox-body').querySelector(`[data-fu-more="${CSS.escape(id)}"]`)?.focus();
}
function openMoreMenu(anchor, id) {
  const item = itemByID(id);
  const read = item?.read ? '' : '<button type="button" role="menuitem" class="menu-item" data-value="read">Mark read</button>';
  openMenu(anchor, `${read}<button type="button" role="menuitem" class="menu-item" data-value="reason">Dismiss with reason…</button>`, `More actions for “${item?.title || 'follow-up'}”`, async value => {
    if (value === 'read') { await markAllFollowupsRead({ ids: [id] }); return; }
    fuReasonFor = id;
    renderInboxPanel();
    $('#inbox-body').querySelector(`[data-fu-reason-input="${CSS.escape(id)}"]`)?.focus();
  });
}
async function setInboxView(view) {
  if (fuView === view && view === 'open') return;
  // Leaving Done with nothing open would hide the whole panel and drop focus;
  // stay put and say so instead.
  if (view === 'open' && fuView === 'done' && !fuItems.length) {
    $('#inbox-count').textContent = 'Nothing to decide';
    return;
  }
  fuView = view; fuReasonFor = '';
  if (view === 'done') { fuFilterRun = ''; await loadDoneFollowups(); }
  renderInboxPanel();
}
async function loadDoneFollowups() {
  try {
    const data = await apiRequest('/v1/followups?state=queued,dismissed,expired');
    fuDoneItems = data.items || [];
    if (fuErrorKind === 'done') followupError('');
    // Name the account each queued item went to; the targets call knows the labels.
    await Promise.all(fuDoneItems.filter(item => item.state === 'queued' && item.queued_profile_id).slice(0, 20).map(item => loadTargets(item.id).catch(() => null)));
  } catch (error) { followupError(`Couldn't load done follow-ups: ${error.message}`, () => setInboxView('done'), 'done'); }
}
async function restoreFollowup(id, button) {
  if (button) button.disabled = true;
  try {
    await apiRequest(`/v1/followups/${encodeURIComponent(id)}/restore`, { method:'POST', body:'{}' });
    fuDoneItems = fuDoneItems.filter(item => item.id !== id);
    showToast('Restored to the inbox');
    renderInboxPanel();
    $('#inbox-view-done').focus();
    await loadFollowups();
  } catch (error) {
    followupError(`Could not restore follow-up: ${error.message}`);
    if (button) button.disabled = false;
  }
}

// Queued follow-up jobs show which job proposed them. The queued list maps
// each "followup-<hex>" task back to the follow-up and its source job.
function followupSourceName(taskID) { return fuTaskSources.get(taskID) || ''; }
function syncFollowupSources(tasks) {
  const missing = (tasks || []).filter(task => String(task.id).startsWith('followup-') && !fuTaskSources.has(task.id) && !fuSourceTried.has(task.id));
  if (!missing.length || fuSourcesPending) return;
  fuSourcesPending = true;
  missing.forEach(task => fuSourceTried.add(task.id));
  apiRequest('/v1/followups?state=queued&limit=200').then(data => {
    let found = false;
    for (const item of data.items || []) if (item.queued_task_id && !fuTaskSources.has(item.queued_task_id)) { fuTaskSources.set(item.queued_task_id, runTitle(item)); found = true; }
    if (found && latestDashboard) renderTasks(latestDashboard.tasks || []);
  }).catch(() => {}).finally(() => { fuSourcesPending = false; });
}

// Errors show inside the Inbox panel, next to what failed. With the panel
// hidden (nothing open), the page banner is the only place left.
function followupError(message, retry = null, kind = 'action') {
  const box = $('#inbox-error');
  fuErrorKind = message ? kind : '';
  if (!message) { box.hidden = true; box.innerHTML = ''; return; }
  if ($('#inbox-panel').hidden) {
    $('#error-banner').hidden = false;
    $('#error-banner').textContent = message;
    return;
  }
  box.innerHTML = `<span>${escapeHTML(message)}</span>${retry ? ' · <button class="link-button" type="button" data-fu-retry>Retry</button>' : ''}<button class="close-button" type="button" data-fu-error-close aria-label="Dismiss message">×</button>`;
  box.hidden = false;
  box.querySelector('[data-fu-retry]')?.addEventListener('click', () => retry());
  box.querySelector('[data-fu-error-close]').addEventListener('click', () => followupError(''));
}
// The toast waits while the pointer or keyboard focus is on it.
function startToastTimer() {
  clearTimeout(fuToastTimer);
  const toast = $('#fu-toast');
  if (toast.hidden || toast.matches(':hover') || toast.contains(document.activeElement)) return;
  fuToastTimer = setTimeout(hideToast, FU_ACTED_MS);
}
function showToast(message, undo) {
  const toast = $('#fu-toast');
  toast.innerHTML = `<span>${escapeHTML(message)}</span>${undo ? '<button class="link-button" type="button" id="fu-toast-undo">Undo</button>' : ''}<button class="close-button" type="button" id="fu-toast-close" aria-label="Dismiss message">×</button>`;
  toast.hidden = false;
  if (undo) toast.querySelector('#fu-toast-undo').addEventListener('click', () => { hideToast(); undo(); });
  toast.querySelector('#fu-toast-close').addEventListener('click', hideToast);
  startToastTimer();
}
function hideToast() { clearTimeout(fuToastTimer); $('#fu-toast').hidden = true; }

// Acted items stay in place with an Undo for a few seconds, then leave.
function markActed(item, kind, label = '', undo = true) {
  fuActed.set(item.id, { item, kind, label, undo });
  staleRun(item.run_id);
  const expire = () => {
    if (fuActed.get(item.id)?.kind !== kind) return;
    // The inline Undo stays while it is hovered or focused.
    const row = $('#inbox-body').querySelector(`[data-fu-row="${CSS.escape(item.id)}"]`);
    if (row?.matches(':hover, :focus-within')) { setTimeout(expire, 2000); return; }
    fuActed.delete(item.id); renderFollowups();
  };
  setTimeout(expire, FU_ACTED_MS);
}
function itemByID(id) {
  return fuItems.find(item => item.id === id) || fuActed.get(id)?.item || (fuReview?.item?.id === id ? fuReview.item : null);
}
let fuLastQueueError = '';
async function queueFollowup(id, body = {}, button = null, fromReview = false) {
  const item = itemByID(id);
  if (button) button.disabled = true;
  fuLastQueueError = '';
  try {
    const result = await apiRequest(`/v1/followups/${encodeURIComponent(id)}/queue`, { method:'POST', body: JSON.stringify(body) });
    const profile = result.followup?.queued_profile_id || result.task?.execution_profile_id || '';
    // Show the account name, not the profile id; one-tap Queue hasn't loaded the targets yet.
    let targets = fuTargets.get(id);
    if (!targets && profile) targets = await loadTargets(id).catch(() => null);
    const target = (targets?.targets || []).find(entry => entry.profile_id === profile);
    const label = targetLabel(target) || profile;
    if (item) markActed({ ...item, ...result.followup }, 'queued', label);
    if (result.task?.id || result.followup?.queued_task_id) fuTaskSources.set(result.task?.id || result.followup.queued_task_id, runTitle(result.followup || item || {}));
    showToast(`Queued${label ? ` on ${label}` : ''}${result.dispatch_error ? " · couldn't start now" : ''}`, () => undoFollowup(id, 'queued'));
    await Promise.all([loadFollowups(), refresh()]);
    return true;
  } catch (error) {
    if (button) button.disabled = false;
    fuLastQueueError = `Could not queue follow-up: ${error.message}`;
    // Review became required since this page loaded its settings: open the review instead.
    if (error.status === 409 && /review required/i.test(error.message) && !fromReview) {
      await loadFollowupSettings();
      renderFollowups();
      await openReview(id);
      showReviewError('Review is required before queueing. Read the prompt, then queue it here.');
      return false;
    }
    if (!fromReview) followupError(fuLastQueueError);
    return false;
  }
}
async function dismissFollowup(id, button = null, reason = '') {
  const item = itemByID(id);
  if (button) button.disabled = true;
  try {
    await apiRequest(`/v1/followups/${encodeURIComponent(id)}/dismiss`, { method:'POST', body: JSON.stringify(reason ? { reason } : {}) });
    if (item) markActed(item, 'dismissed');
    showToast('Dismissed', () => undoFollowup(id, 'dismissed'));
    await loadFollowups();
    return true;
  } catch (error) {
    followupError(`Could not dismiss follow-up: ${error.message}`);
    if (button) button.disabled = false;
    return false;
  }
}
async function snoozeFollowup(id, period) {
  const item = itemByID(id);
  try {
    await apiRequest(`/v1/followups/${encodeURIComponent(id)}/snooze`, { method:'POST', body: JSON.stringify({ for: period }) });
    if (item) markActed(item, 'snoozed', '', false);
    showToast(`Snoozed for ${{'1d':'1 day','3d':'3 days','7d':'1 week'}[period] || period}`);
    await loadFollowups();
    return true;
  } catch (error) { followupError(`Could not snooze follow-up: ${error.message}`); return false; }
}
async function undoFollowup(id, fallbackKind = 'queued') {
  const acted = fuActed.get(id), kind = acted?.kind || fallbackKind;
  try {
    await apiRequest(`/v1/followups/${encodeURIComponent(id)}/${kind === 'queued' ? 'undo' : 'restore'}`, { method:'POST', body:'{}' });
    fuActed.delete(id);
    if (acted) staleRun(acted.item.run_id);
    hideToast();
    await Promise.all([loadFollowups(), kind === 'queued' ? refresh() : null]);
  } catch (error) {
    followupError(error.status === 409 ? 'Too late to undo: the follow-up job has already started.' : `Could not undo: ${error.message}`);
  }
}
async function runBulk(runID, action, button) {
  const items = fuItems.filter(item => item.run_id === runID && item.state === 'proposed' && !fuActed.has(item.id));
  button.disabled = true;
  try {
    const result = await apiRequest(`/v1/runs/${encodeURIComponent(runID)}/followups/${action}`, { method:'POST', body:'{}' });
    const kind = action === 'queue-all' ? 'queued' : 'dismissed';
    const ids = kind === 'queued' ? result.queued || [] : items.filter(item => !(result.failed || []).some(fail => fail.id === item.id)).map(item => item.id);
    for (const item of items) if (ids.includes(item.id)) markActed(item, kind, '', false);
    const failed = (result.failed || []).length;
    showToast(`${kind === 'queued' ? 'Queued' : 'Dismissed'} ${plural(ids.length,'follow-up')}.${failed ? ` ${failed} could not be ${kind}.` : ''}`, async () => {
      for (const id of ids) {
        try { await apiRequest(`/v1/followups/${encodeURIComponent(id)}/${kind === 'queued' ? 'undo' : 'restore'}`, { method:'POST', body:'{}' }); fuActed.delete(id); } catch (_) {}
      }
      staleRun(runID);
      await Promise.all([loadFollowups(), refresh()]);
    });
    await Promise.all([loadFollowups(), kind === 'queued' ? refresh() : null]);
  } catch (error) {
    button.disabled = false;
    if (error.status === 409 && /review required/i.test(error.message)) {
      await loadFollowupSettings();
      renderFollowups();
      followupError('Review is required before queueing: open each follow-up and queue it from its review.');
      return;
    }
    followupError(`Could not ${action === 'queue-all' ? 'queue' : 'dismiss'} these follow-ups: ${error.message}`);
  }
}
async function markAllFollowupsRead(body = { all: true }) {
  try {
    fuSummary = await apiRequest('/v1/followups/read', { method:'POST', body: JSON.stringify(body) });
    await loadFollowups();
  } catch (error) { followupError(`Could not mark follow-ups as read: ${error.message}`); }
}

// One small floating menu serves the account picker and snooze choices. It
// lives inside an open modal dialog when opened from one, so it stays on top.
function closeMenu(returnFocus = false) {
  const menu = $('#fu-menu');
  if (menu.hidden) return;
  menu.hidden = true; menu.innerHTML = '';
  const close = fuMenuClose; fuMenuClose = null; fuMenuAnchor = null;
  close?.(returnFocus);
  if (fuPendingRender) { fuPendingRender = false; renderFollowups(); }
}
function openMenu(anchor, html, label, onPick) {
  closeMenu();
  const menu = $('#fu-menu');
  (anchor.closest('dialog') || document.body).appendChild(menu);
  menu.innerHTML = html;
  menu.setAttribute('aria-label', label);
  menu.hidden = false;
  anchor.setAttribute('aria-expanded','true');
  fuMenuAnchor = anchor;
  fuMenuClose = (returnFocus) => { anchor.setAttribute('aria-expanded','false'); if (returnFocus && anchor.isConnected) anchor.focus(); };
  const rect = anchor.getBoundingClientRect(), width = menu.offsetWidth, height = menu.offsetHeight;
  const left = Math.max(8, Math.min(rect.right - width, window.innerWidth - width - 8));
  const below = rect.bottom + 6 + height <= window.innerHeight;
  menu.style.left = `${left}px`;
  menu.style.top = `${below ? rect.bottom + 6 : Math.max(8, rect.top - height - 6)}px`;
  const items = [...menu.querySelectorAll('[role^=menuitem]:not([aria-disabled=true])')];
  menu.querySelectorAll('[role^=menuitem]').forEach(item => item.addEventListener('click', event => {
    if (item.getAttribute('aria-disabled') === 'true') { event.preventDefault(); return; }
    const value = item.dataset.value;
    closeMenu(true); onPick(value);
  }));
  menu.onkeydown = (event) => {
    const index = items.indexOf(document.activeElement);
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault();
      const next = items[(index + (event.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length];
      next?.focus();
    } else if (event.key === 'Escape') { event.preventDefault(); event.stopPropagation(); closeMenu(true); }
    else if (event.key === 'Tab') closeMenu();
  };
  items[0]?.focus();
}
function openSnoozeMenu(anchor, id, onDone) {
  const options = [['1d','1 day'],['3d','3 days'],['7d','1 week']];
  openMenu(anchor, `<div class="menu-head">SNOOZE FOR</div>${options.map(([value,label]) => `<button type="button" role="menuitem" class="menu-item" data-value="${value}">${label}</button>`).join('')}<div class="menu-foot">It comes back unread.</div>`, 'Snooze for', async value => { if (await snoozeFollowup(id, value)) onDone?.(); });
}
async function loadTargets(id, force = false) {
  if (!force && fuTargets.has(id)) return fuTargets.get(id);
  const data = await apiRequest(`/v1/followups/${encodeURIComponent(id)}/targets`);
  fuTargets.set(id, data);
  return data;
}
function targetState(target) {
  if (!target.available) return { text: target.reason || 'unavailable', tone: 'off' };
  if (!target.known) return { text: 'usage unknown', tone: '' };
  return { text: `${percent(target.weekly_remaining)}% left`, tone: target.weekly_remaining >= .5 ? 'ok' : 'warn' };
}
function pickerHTML(item, data) {
  const chosen = data.targets.find(target => target.profile_id === data.default_profile_id);
  const defaultName = defaultTargetName(data.default_target);
  const defaultSub = data.default_error ? data.default_error : chosen ? `${targetLabel(chosen)} right now` : '';
  // Each pick queues right away, so the items are named for what they do.
  const rows = data.targets.map(target => {
    const state = targetState(target), label = targetLabel(target);
    return `<button type="button" role="menuitem" aria-label="${escapeHTML(`Queue on ${label} · ${state.text}`)}" class="menu-item pick" data-value="${escapeHTML(target.profile_id)}" ${target.available ? '' : 'aria-disabled="true"'}><i class="radio" aria-hidden="true"></i><span><b>${escapeHTML(label)}</b>${target.source ? '<small>source run</small>' : ''}</span><small class="pick-state ${state.tone}">${escapeHTML(state.text)}</small></button>`;
  }).join('');
  return `<div class="menu-head">RUN ON${item.repository ? ` (${escapeHTML(repoName(item.repository).toUpperCase())})` : ''}</div><button type="button" role="menuitem" aria-label="${escapeHTML(`Queue on ${defaultName}${defaultSub ? ` · ${defaultSub}` : ''}`)}" class="menu-item pick current" data-value="" ${data.default_error ? 'aria-disabled="true"' : ''}><i class="radio" aria-hidden="true"></i><span><b>${escapeHTML(defaultName)}</b><small>${escapeHTML(defaultSub || 'default')}</small></span><small></small></button>${rows}<div class="menu-foot"><span>Applies to this follow-up only</span><button type="button" role="menuitem" class="link-button" data-value="__review">Review prompt…</button></div>`;
}
async function openAccountPicker(anchor) {
  const id = anchor.dataset.fuPick, item = itemByID(id);
  anchor.disabled = true;
  try {
    const data = await loadTargets(id, true);
    openMenu(anchor, pickerHTML(item, data), `Queue “${item?.title || 'follow-up'}” on`, value => {
      if (value === '__review') openReview(id);
      else queueFollowup(id, value ? { profile_id: value } : {});
    });
  } catch (error) { followupError(`Could not load accounts for this follow-up: ${error.message}`); }
  finally { anchor.disabled = false; }
}

// ── Review dialog ──
function lineDiff(before, after) {
  const a = before.split('\n'), b = after.split('\n');
  const rows = a.length + 1, cols = b.length + 1, table = Array.from({ length: rows }, () => new Uint16Array(cols));
  for (let i = a.length - 1; i >= 0; i--) for (let j = b.length - 1; j >= 0; j--) table[i][j] = a[i] === b[j] ? table[i+1][j+1] + 1 : Math.max(table[i+1][j], table[i][j+1]);
  const out = []; let i = 0, j = 0;
  while (i < a.length && j < b.length) {
    if (a[i] === b[j]) { out.push([' ', a[i]]); i++; j++; }
    else if (table[i+1][j] >= table[i][j+1]) out.push(['-', a[i++]]);
    else out.push(['+', b[j++]]);
  }
  while (i < a.length) out.push(['-', a[i++]]);
  while (j < b.length) out.push(['+', b[j++]]);
  return out;
}
function provenanceText(item, note) {
  const sections = [];
  if (note.trim()) sections.push(`## Note from the owner\n${note.trim()}`);
  const lines = [`Proposed by Redline job "${runTitle(item)}" (run ${item.run_id}).`, `Finding: ${item.finding?.summary || ''}`];
  if (item.report_url) lines.push(`Report: ${item.report_url}`);
  sections.push(`---\n${lines.join('\n')}`);
  return sections.join('\n\n');
}
function syncReviewPrompt() {
  if (!fuReview) return;
  const item = fuReview.item, text = $('#fu-prompt').value, edited = text !== item.proposed_prompt;
  $('#fu-edited').hidden = !edited;
  if (!edited) { $('#fu-diff').hidden = true; $('#fu-toggle-diff').setAttribute('aria-expanded','false'); }
  if (!$('#fu-diff').hidden) renderDiff();
  $('#fu-provenance').textContent = provenanceText(item, $('#fu-note').value);
}
function renderDiff() {
  const changes = lineDiff(fuReview.item.proposed_prompt || '', $('#fu-prompt').value).filter((row, index, all) => row[0] !== ' ' || all.slice(Math.max(0,index-1), index+2).some(near => near[0] !== ' '));
  $('#fu-diff').innerHTML = changes.length ? changes.map(([kind, text]) => `<div class="diff-${kind === '+' ? 'add' : kind === '-' ? 'del' : 'ctx'}"><span aria-hidden="true">${kind === ' ' ? ' ' : kind}</span>${kind === '+' ? '<span class="sr-only">added: </span>' : kind === '-' ? '<span class="sr-only">removed: </span>' : ''}${escapeHTML(text) || ' '}</div>`).join('') : '<div class="diff-ctx">No changes.</div>';
}
// Blur, close and next can all ask to save at once; saves run one at a time.
async function saveReviewDraft() {
  const review = fuReview;
  if (!review) return;
  review.chain = (review.chain || Promise.resolve()).then(() => saveDraftNow(review));
  return review.chain;
}
async function saveDraftNow(review) {
  const item = review.item, text = fuReview === review ? $('#fu-prompt').value : review.saved;
  if (text === review.saved) return;
  try {
    const updated = text === item.proposed_prompt
      ? await apiRequest(`/v1/followups/${encodeURIComponent(item.id)}/reset-prompt`, { method:'POST', body:'{}' })
      : await apiRequest(`/v1/followups/${encodeURIComponent(item.id)}`, { method:'PATCH', body: JSON.stringify({ prompt: text }) });
    review.saved = text;
    if (updated) Object.assign(item, updated);
    const listed = fuItems.find(entry => entry.id === item.id);
    if (listed && updated) Object.assign(listed, updated);
  } catch (error) { showReviewError(`Could not save the draft: ${error.message}`); }
}
function showReviewError(message) {
  $('#fu-dialog-error').hidden = !message;
  $('#fu-dialog-error').textContent = message || '';
}
function reviewSiblings(item) {
  return fuItems.filter(entry => entry.run_id === item.run_id && !snoozedNow(entry));
}
function renderReviewFinding(item) {
  const finding = item.finding || {}, run = runFor(item.run_id);
  const evidence = (finding.evidence || []).map(line => `<li>${escapeHTML(line)}</li>`).join('');
  const expiry = item.expires_at ? `expires ${relative(item.expires_at)}` : 'never expires';
  $('#fu-finding').innerHTML = `<div class="fu-meta"><span class="sev sev-${escapeHTML(item.severity)}">${escapeHTML(severityLabel(item.severity))}</span>${followupTags(item)}</div>
    <p class="fu-summary">${escapeHTML(finding.summary || '')}</p>
    ${evidence ? `<h3 class="fu-sub">EVIDENCE</h3><ul class="fu-evidence">${evidence}</ul>` : ''}
    ${finding.impact ? `<h3 class="fu-sub">IMPACT</h3><p class="fu-impact">${escapeHTML(finding.impact)}</p>` : ''}
    <div class="fu-links">${item.report_url && /^https?:\/\//i.test(item.report_url) ? `<a href="${escapeHTML(item.report_url)}" target="_blank" rel="noreferrer">Full report ↗</a>` : ''}${run ? `<button class="link-button" type="button" data-fu-source-run>Source run ${escapeHTML(item.run_id.slice(0,10))}</button>` : `<span>Source run ${escapeHTML(item.run_id.slice(0,10))}</span>`}<span class="subtle">seen ${item.seen_count || 1}× · ${escapeHTML(expiry)}</span></div>`;
  $('#fu-finding [data-fu-source-run]')?.addEventListener('click', async () => { await closeReview(); openLogs(item.run_id); });
}
function renderReviewTargets(data) {
  const select = $('#fu-target');
  if (!data) { select.innerHTML = `<option value="">${escapeHTML(defaultTargetName())}</option>`; return; }
  const chosen = data.targets.find(target => target.profile_id === data.default_profile_id);
  select.innerHTML = `<option value="">${escapeHTML(defaultTargetName(data.default_target))}${chosen ? ` (${escapeHTML(targetLabel(chosen))} right now)` : ''}</option>` + data.targets.map(target => {
    const state = targetState(target);
    return `<option value="${escapeHTML(target.profile_id)}" ${target.available ? '' : 'disabled'}>${escapeHTML(targetLabel(target))}${target.source ? ' · source run' : ''} · ${escapeHTML(state.text)}</option>`;
  }).join('');
}
async function openReview(id) {
  closeMenu(); closeInboxPopover();
  if (fuReview) await saveReviewDraft();
  let item = itemByID(id);
  try { item = await apiRequest(`/v1/followups/${encodeURIComponent(id)}`); }
  catch (error) { if (!item) { followupError(`Could not open follow-up: ${error.message}`); return; } }
  fuReview = { item, saved: item.prompt };
  showReviewError('');
  const siblings = reviewSiblings(item), index = siblings.findIndex(entry => entry.id === item.id);
  $('#fu-dialog-eyebrow').textContent = `FOLLOW-UP${index >= 0 && siblings.length > 1 ? ` · ${index + 1} OF ${siblings.length}` : ''} FROM ${runTitle(item).toUpperCase()}`;
  $('#fu-dialog-title').textContent = item.title;
  $('#fu-prev').disabled = index <= 0; $('#fu-next').disabled = index < 0 || index >= siblings.length - 1;
  $('#fu-prev').parentElement.hidden = siblings.length < 2;
  renderReviewFinding(item);
  $('#fu-prompt').value = item.prompt || item.proposed_prompt || '';
  $('#fu-note').value = '';
  $('#fu-diff').hidden = true; $('#fu-toggle-diff').setAttribute('aria-expanded','false');
  const open = openFollowup(item);
  for (const selector of ['#fu-queue','#fu-queue-now','#fu-dismiss','#fu-snooze','#fu-save']) $(selector).disabled = !open;
  $('#fu-prompt').readOnly = !open;
  if (!open) showReviewError(`This follow-up is ${item.state}; it can no longer be changed.`);
  syncReviewPrompt();
  renderReviewTargets(fuTargets.get(id));
  if (!$('#followup-dialog').open) $('#followup-dialog').showModal();
  // Start on the title: the finding comes first, and stray keys can't edit the prompt.
  $('#fu-prompt').setSelectionRange(0,0); $('#fu-prompt').scrollTop = 0;
  $('#fu-dialog-title').focus();
  if (open) loadTargets(id, true).then(data => { if (fuReview?.item.id === id) renderReviewTargets(data); }).catch(() => {});
}
async function closeReview() {
  closeMenu();
  await saveReviewDraft();
  fuReview = null;
  if ($('#followup-dialog').open) $('#followup-dialog').close();
}
async function queueFromReview(now) {
  if (!fuReview) return;
  const item = fuReview.item, button = now ? $('#fu-queue-now') : $('#fu-queue');
  const body = { prompt: $('#fu-prompt').value, note: $('#fu-note').value.trim(), reviewed: true };
  if ($('#fu-target').value) body.profile_id = $('#fu-target').value;
  if (now) body.now = true;
  if (body.prompt === item.proposed_prompt && !item.edited) delete body.prompt;
  if (!body.note) delete body.note;
  button.disabled = true;
  fuReview.saved = $('#fu-prompt').value;
  if (await queueFollowup(item.id, body, null, true)) { fuReview = null; $('#followup-dialog').close(); }
  else { button.disabled = false; showReviewError(fuLastQueueError); }
}
async function stepReview(delta) {
  if (!fuReview) return;
  const siblings = reviewSiblings(fuReview.item), index = siblings.findIndex(entry => entry.id === fuReview.item.id);
  const next = siblings[index + delta];
  if (next) openReview(next.id);
}

// ── Activity chips ──
function invalidateRunChips() {
  for (const [runID, entry] of fuRunCache) {
    if (!entry.items) continue;
    const cachedOpen = entry.items.filter(openFollowup).map(item => `${item.id}:${item.read}`).sort().join();
    const nowOpen = fuItems.filter(item => item.run_id === runID).map(item => `${item.id}:${item.read}`).sort().join();
    if (cachedOpen !== nowOpen) staleRun(runID);
  }
}
// A stale entry keeps showing its chip until fresh numbers arrive, so chips don't flicker.
function staleRun(runID) {
  const entry = fuRunCache.get(runID);
  if (entry) entry.stale = true;
}
async function fetchRunFollowups(runID) {
  const previous = fuRunCache.get(runID);
  fuRunCache.set(runID, { items: previous?.items || null, loading: true });
  try {
    const data = await apiRequest(`/v1/followups?state=proposed,snoozed,queued,dismissed,expired&run=${encodeURIComponent(runID)}`);
    fuRunCache.set(runID, { items: data.items || [] });
  } catch (_) { fuRunCache.set(runID, { items: [] }); }
  decorateRunChips();
}
function decorateRunChips() {
  if (!fuAvailable) return;
  document.querySelectorAll('#runs-list .activity-shell').forEach(shell => {
    const runID = shell.querySelector('[data-run]')?.dataset.run, run = runFor(runID);
    if (!run || (run.state !== 'completed' && run.state !== 'failed')) return;
    const entry = fuRunCache.get(runID);
    if (!entry || (entry.stale && !entry.loading)) fetchRunFollowups(runID);
    if (!entry?.items) return;
    shell.querySelector('.fu-chip-row')?.remove();
    if (!entry.items?.length) return;
    const items = entry.items, fresh = items.filter(item => item.state === 'proposed' && !item.read).length;
    const queued = items.filter(item => item.state === 'queued').length, open = items.filter(openFollowup).length;
    const detail = fresh ? `${fresh} new` : queued ? `${queued} queued` : open ? `${open} open` : 'none open';
    const row = document.createElement('div');
    row.className = 'fu-chip-row';
    row.innerHTML = `<button type="button" class="fu-chip ${fresh ? 'hot' : ''}" data-fu-chip="${escapeHTML(runID)}" aria-label="${escapeHTML(`${plural(items.length,'follow-up')}, ${detail}. Show them in the inbox`)}"><b>${items.length}</b> follow-up${items.length === 1 ? '' : 's'} · ${escapeHTML(detail)}</button>`;
    const button = shell.querySelector('[data-run]');
    button.after(row);
    row.querySelector('button').addEventListener('click', () => showRunInInbox(runID));
  });
}
function showRunInInbox(runID) {
  fuView = 'open'; fuFilterRun = runID; fuShowSnoozed = true;
  renderInboxPanel();
  const panel = $('#inbox-panel');
  panel.scrollIntoView({ block:'start', behavior: matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth' });
  ($('#inbox-body button') || $('#inbox-clear-filter'))?.focus({ preventScroll: true });
}

// ── Per-job follow-up expiry (job dialog) ──
async function fillTaskFollowupTTL(id) {
  const field = $('#task-followup-ttl-field'), select = $('#task-followup-ttl');
  field.hidden = !fuAvailable;
  select.dataset.initial = '';
  if (!fuAvailable) return;
  try { fuSettings = await apiRequest('/v1/settings/followups'); } catch (_) { /* last known */ }
  const days = fuSettings?.ttl_days ?? 30;
  select.innerHTML = `<option value="">Default (${days ? `${days} days` : 'never'})</option>` + [7,14,30,90,0].map(value => `<option value="${value}">${value === 0 ? 'Never' : `${value} days`}</option>`).join('');
  const current = id ? fuSettings?.task_ttl_days?.[id] : undefined;
  select.value = current == null ? '' : String(current);
  select.dataset.initial = select.value;
}
async function saveTaskFollowupTTL(id) {
  const select = $('#task-followup-ttl');
  if ($('#task-followup-ttl-field').hidden || !id || select.value === select.dataset.initial) return;
  fuSettings = await apiRequest('/v1/settings/followups', { method:'PATCH', body: JSON.stringify({ task_ttl_days: { [id]: select.value === '' ? null : Number(select.value) } }) });
  select.dataset.initial = select.value;
}

// ── Settings ──
function ttlOptions(includeDefault, defaultDays) {
  const label = (days) => days === 0 ? 'Never' : `${days} days`;
  return (includeDefault ? [`<option value="">Default (${defaultDays ? `${defaultDays}d` : 'never'})</option>`] : []).concat([7,14,30,90,0].map(days => `<option value="${days}">${label(days)}</option>`)).join('');
}
function fillSettingsForm(settings) {
  const accounts = (latestDashboard?.providers || []).filter(provider => provider.provider !== 'cursor');
  const target = $('#fu-set-target');
  target.innerHTML = `<option value="any">Any account with surplus</option><option value="source">Same account as the source run</option>${accounts.map(provider => `<option value="${escapeHTML(provider.id)}">${escapeHTML(provider.label ? `${provider.label} · ${provider.id}` : provider.id)}</option>`).join('')}`;
  if (settings.default_target && ![...target.options].some(option => option.value === settings.default_target)) target.insertAdjacentHTML('beforeend', `<option value="${escapeHTML(settings.default_target)}">${escapeHTML(settings.default_target)}</option>`);
  target.value = settings.default_target || 'any';
  $('#fu-set-ttl').value = String(settings.ttl_days ?? 30);
  document.querySelectorAll('[data-severity]').forEach(select => {
    select.innerHTML = ttlOptions(true, Number($('#fu-set-ttl').value));
    const value = settings.ttl_days_by_severity?.[select.dataset.severity];
    select.value = value == null ? '' : String(value);
  });
  $('#fu-set-push').value = settings.push || 'high';
  $('#fu-set-review').checked = Boolean(settings.require_review);
}
async function openSettings() {
  closeInboxPopover();
  $('#settings-error').hidden = true; $('#settings-status').textContent = '';
  try { fuSettings = await apiRequest('/v1/settings/followups'); }
  catch (error) { $('#settings-error').hidden = false; $('#settings-error').textContent = `Could not load follow-up settings: ${error.message}`; }
  fillSettingsForm(fuSettings || { default_target:'any', ttl_days:30, push:'high', ttl_days_by_severity:{critical:0,high:0} });
  $('#settings-dialog').showModal();
  $('#fu-set-target').focus();
}
async function saveSettings(event) {
  event.preventDefault();
  const bySeverity = {};
  document.querySelectorAll('[data-severity]').forEach(select => { if (select.value !== '') bySeverity[select.dataset.severity] = Number(select.value); });
  const body = { default_target: $('#fu-set-target').value, ttl_days: Number($('#fu-set-ttl').value), ttl_days_by_severity: bySeverity, push: $('#fu-set-push').value, require_review: $('#fu-set-review').checked };
  const button = $('#save-settings'); button.disabled = true;
  try {
    fuSettings = await apiRequest('/v1/settings/followups', { method:'PATCH', body: JSON.stringify(body) });
    $('#settings-dialog').close();
    fuTargets.clear();
    renderFollowups();
  } catch (error) {
    $('#settings-error').hidden = false; $('#settings-error').textContent = `Could not save settings: ${error.message}`;
  } finally { button.disabled = false; }
}

$('#inbox-button').addEventListener('click', event => { event.stopPropagation(); if ($('#inbox-popover').hidden) openInboxPopover(); else closeInboxPopover(); });
$('#inbox-popover').addEventListener('click', event => event.stopPropagation());
$('#inbox-pop-read').addEventListener('click', () => markAllFollowupsRead());
$('#inbox-pop-settings').addEventListener('click', openSettings);
$('#inbox-pop-open').addEventListener('click', async () => {
  closeInboxPopover();
  if ($('#control-view').hidden) { location.href = '/'; return; }
  fuFilterRun = '';
  if (fuStorage.get('collapsed') === 'true') fuStorage.set('collapsed','false');
  // With nothing open, the inbox opens on Done so restoring stays reachable.
  if (!fuItems.length) await setInboxView('done'); else { fuView = 'open'; renderInboxPanel(); }
  if (!$('#inbox-panel').hidden) { $('#inbox-panel').scrollIntoView({ block:'start' }); $('#inbox-title').setAttribute('tabindex','-1'); $('#inbox-title').focus(); }
});
$('#inbox-read-all').addEventListener('click', () => markAllFollowupsRead());
document.querySelectorAll('[data-fu-view]').forEach(chip => chip.addEventListener('click', () => setInboxView(chip.dataset.fuView)));
$('#fu-toast').addEventListener('mouseenter', () => clearTimeout(fuToastTimer));
$('#fu-toast').addEventListener('focusin', () => clearTimeout(fuToastTimer));
$('#fu-toast').addEventListener('mouseleave', () => setTimeout(startToastTimer));
$('#fu-toast').addEventListener('focusout', () => setTimeout(startToastTimer));
$('#inbox-collapse').addEventListener('click', () => {
  fuFilterRun = '';
  fuStorage.set('collapsed', String(fuStorage.get('collapsed') !== 'true'));
  renderInboxPanel();
});
$('#open-settings').addEventListener('click', openSettings);
$('#settings-form').addEventListener('submit', saveSettings);
$('#close-settings').addEventListener('click', () => $('#settings-dialog').close());
$('#cancel-settings').addEventListener('click', () => $('#settings-dialog').close());
$('#fu-set-ttl').addEventListener('change', () => document.querySelectorAll('[data-severity]').forEach(select => { const value = select.value; select.innerHTML = ttlOptions(true, Number($('#fu-set-ttl').value)); select.value = value; }));
$('#fu-prompt').addEventListener('input', syncReviewPrompt);
$('#fu-prompt').addEventListener('blur', saveReviewDraft);
$('#fu-note').addEventListener('input', syncReviewPrompt);
$('#fu-toggle-diff').addEventListener('click', () => {
  const hidden = !$('#fu-diff').hidden;
  $('#fu-diff').hidden = hidden; $('#fu-toggle-diff').setAttribute('aria-expanded', String(!hidden));
  $('#fu-toggle-diff').textContent = hidden ? 'view diff' : 'hide diff';
  if (!hidden) renderDiff();
});
$('#fu-reset').addEventListener('click', async () => {
  if (!fuReview) return;
  try {
    const updated = await apiRequest(`/v1/followups/${encodeURIComponent(fuReview.item.id)}/reset-prompt`, { method:'POST', body:'{}' });
    Object.assign(fuReview.item, updated || {});
    $('#fu-prompt').value = fuReview.item.proposed_prompt; fuReview.saved = fuReview.item.proposed_prompt;
    syncReviewPrompt(); $('#fu-prompt').focus();
  } catch (error) { showReviewError(`Could not reset the prompt: ${error.message}`); }
});
$('#fu-save').addEventListener('click', async () => { await saveReviewDraft(); await closeReview(); });
$('#fu-queue').addEventListener('click', () => queueFromReview(false));
$('#fu-queue-now').addEventListener('click', () => queueFromReview(true));
$('#fu-dismiss').addEventListener('click', async () => { if (!fuReview) return; const id = fuReview.item.id; await saveReviewDraft(); if (await dismissFollowup(id)) { fuReview = null; $('#followup-dialog').close(); } });
$('#fu-snooze').addEventListener('click', event => { if (!fuReview) return; const id = fuReview.item.id; openSnoozeMenu(event.currentTarget, id, () => { fuReview = null; $('#followup-dialog').close(); }); });
$('#fu-prev').addEventListener('click', () => stepReview(-1));
$('#fu-next').addEventListener('click', () => stepReview(1));
$('#close-followup').addEventListener('click', closeReview);
$('#followup-dialog').addEventListener('cancel', event => { event.preventDefault(); if (!$('#fu-menu').hidden) closeMenu(true); else closeReview(); });
document.addEventListener('click', event => {
  if (!$('#fu-menu').hidden && !event.target.closest('#fu-menu') && !(fuMenuAnchor && fuMenuAnchor.contains(event.target))) closeMenu();
  if (!event.target.closest('.inbox-wrap')) closeInboxPopover();
});
document.addEventListener('keydown', event => {
  if (event.key !== 'Escape') return;
  // Escape closes the innermost layer only: a menu inside the review dialog leaves the dialog open.
  if (!$('#fu-menu').hidden) { event.preventDefault(); closeMenu(true); return; }
  if (!$('#inbox-popover').hidden) closeInboxPopover(true);
});
window.addEventListener('resize', () => closeMenu());
setInterval(() => { if (fuAvailable && !document.hidden) loadFollowups(); }, FU_REFRESH_MS);

// Follow-ups render after the first dashboard snapshot so source runs have names and summaries.
const firstRefresh = refresh(); connectLive();
Promise.all([firstRefresh, loadFollowupSettings()]).finally(loadFollowups);
