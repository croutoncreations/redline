// Redline mobile PWA — Phase 4 mobile dashboard
'use strict';

// ── Utilities ────────────────────────────────────────────────────────────────
const $ = (sel) => document.querySelector(sel);
const esc = (v = '') => String(v).replace(/[&<>'"]/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;',"'":'&#39;','"':'&quot;'}[c]));
const title = (v) => String(v || '').replace(/[_-]/g, ' ').replace(/\b\w/g, c => c.toUpperCase());
const pct = (r) => Math.max(0, Math.min(100, Math.round((r || 0) * 100)));

function relative(value) {
  if (!value) return '—';
  const secs = Math.round((new Date(value) - Date.now()) / 1000), abs = Math.abs(secs);
  let n, u;
  if (abs < 60) { n = abs; u = 'sec'; }
  else if (abs < 3600) { n = Math.round(abs/60); u = 'min'; if (n >= 60) { n = 1; u = 'hr'; } }
  else if (abs < 86400) { n = Math.round(abs/3600); u = 'hr'; if (n >= 24) { n = 1; u = 'day'; } }
  // Days stay exact for the first two weeks (weekly resets live there); past
  // that, a count of days is hard to read, so step up to weeks, months, years.
  else if (abs < 14 * 86400) { n = Math.round(abs/86400); u = 'day'; if (n >= 14) { n = 2; u = 'week'; } }
  else if (abs < 56 * 86400) { n = Math.round(abs/(7*86400)); u = 'week'; }
  else if (abs < 365 * 86400) { n = Math.round(abs/(30.44*86400)); u = 'month'; if (n >= 12) { n = 1; u = 'year'; } }
  else { n = Math.round(abs/(365.25*86400)); u = 'year'; }
  return secs >= 0 ? `in ${n} ${u}${n===1?'':'s'}` : `${n} ${u}${n===1?'':'s'} ago`;
}
function shortTime(value) {
  return value ? new Intl.DateTimeFormat(undefined, {month:'short',day:'numeric',hour:'numeric',minute:'2-digit'}).format(new Date(value)) : '—';
}

// A publicly announced Codex reset with a deadline that has not passed. It is
// a tracker report of a global reset, not proof this account refills, so it is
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
  if (!p) return '';
  return `<div class="m-pending-reset" data-testid="pending-reset">${esc(pendingResetText(p))}</div>`;
}
function pendingResetDetail(item) {
  const p = pendingReset(item);
  if (!p) return '';
  const who = p.source ? `@${p.source}` : 'a public post';
  // Tracker data is untrusted: only an https link is ever made clickable.
  const link = /^https:\/\//i.test(p.url || '') ? ` · <a href="${esc(p.url)}" target="_blank" rel="noopener noreferrer" aria-label="View the announcement by ${esc(who)} (opens in a new tab)">view post</a>` : '';
  return `<div class="m-pending-reset-detail" data-testid="pending-reset-detail">
    <div class="m-meter-head"><span>Announced reset</span><b>unconfirmed</b></div>
    <div class="m-reset">${esc(p.kind === 'SCHEDULED' ? 'Scheduled' : 'Promised')} to land by ${esc(shortTime(p.expected_by))}${p.firesale ? ' · firesale running' : ''}</div>
    <div class="m-reset">Announced by ${esc(who)}${link} · not confirmed for this account</div>
  </div>`;
}

// Banked resets by kind, as Claude Code names them. Null unless the live
// details account for the whole aggregate count, so a partial or stale
// breakdown is never shown.
const RESET_KIND_LABELS = { full: 'Full', session: '5-hour', weekly: 'Weekly', fable: 'Fable', opus: 'Opus', sonnet: 'Sonnet' };
function resetExpiryText(value) {
  const date = new Date(value);
  const options = { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' };
  if (date.getFullYear() !== new Date().getFullYear()) options.year = 'numeric';
  return new Intl.DateTimeFormat(undefined, options).format(date);
}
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
function bankedResetGroups(snap, count) {
  const details = (snap.banked_reset_details || []).filter(d => d.resets_left > 0 && (!d.expires_at || new Date(d.expires_at) > Date.now()));
  // Held (paused or not yet started) resets are not in the count; list them
  // with their reason so they are not mistaken for usable ones.
  if (!details.length || details.filter(d => !resetHeld(d)).reduce((sum, d) => sum + d.resets_left, 0) !== count) return null;
  const groups = new Map();
  for (const d of details) {
    const kind = RESET_KIND_LABELS[d.kind] ? d.kind : '';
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
    return { ...group, lines: [...resetExpiryLines(group, expiries), ...[...group.reasons.entries()].map(([text, n]) => ({ soon: false, hint: true, text: group.count + group.held > 1 ? `${n} ${text}` : text.charAt(0).toUpperCase() + text.slice(1) }))], soonest, soon: soonest && new Date(soonest) - Date.now() < 3 * 86400000 };
  });
}
// One line per distinct expiry, so many dates never wrap into one long run.
// Beyond MAX_EXPIRY_LINES the rest collapse into a single "+N more" line.
const MAX_EXPIRY_LINES = 3;
function resetExpiryLines(group, expiries) {
  if (!expiries.length && !group.undated) return [];
  const isSoon = at => new Date(at) - Date.now() < 3 * 86400000;
  if (expiries.length === 1 && !group.undated) {
    return [{ soon: isSoon(expiries[0][0]), text: `${group.count === 1 ? 'Expires' : 'All expire'} ${resetExpiryText(expiries[0][0])}` }];
  }
  const lines = expiries.map(([at, n]) => ({ soon: isSoon(at), text: `Expires ${resetExpiryText(at)}${n > 1 ? ` ×${n}` : ''}` }));
  if (group.undated) lines.push({ soon: false, text: `No expiry reported${group.undated > 1 ? ` ×${group.undated}` : ''}` });
  if (lines.length <= MAX_EXPIRY_LINES + 1) return lines;
  const hidden = expiries.slice(MAX_EXPIRY_LINES);
  const hiddenResets = hidden.reduce((sum, [, n]) => sum + n, 0) + group.undated;
  const last = hidden.length ? `, last ${resetExpiryText(hidden[hidden.length - 1][0])}` : '';
  return [...lines.slice(0, MAX_EXPIRY_LINES), { soon: false, text: `+${hiddenResets} more${last}` }];
}

// One global 1-second clock (avoids multiple setIntervals).
const clockListeners = new Set();
setInterval(() => clockListeners.forEach(fn => fn()), 1000);

// ── State ────────────────────────────────────────────────────────────────────
let dashboard = null;
let taskNames = new Map();
let providerMap = new Map(); // id → dashboardProvider
let activeTab = 'usage';
let selectedQueueProvider = '';
let candidatesCache = new Map(); // provider → candidatesResponse
let openProviderIDs = new Set(); // independently collapsible usage cards
// Multi-account carousel: the page shown per provider family (0 = Overview),
// held by account id so a reorder or refresh keeps the same account.
let accountCarouselPage = new Map(); // provider → account id, or '' for Overview
let openBankedResetIDs = new Set(); // banked reset lists start collapsed
let usageInitialized = false;
let unreadRuns = 0;
let confirmPending = null; // {providerID, taskID, taskName}
let actionSheetCloser = null;
let currentRunID = null; // for detail view

// ── API ───────────────────────────────────────────────────────────────────────
async function apiFetch(path, opts = {}) {
  const resp = await fetch(path, {headers: {Accept: 'application/json', ...opts.headers}, ...opts});
  const data = await resp.json();
  if (!resp.ok) {
    const error = new Error(data.error || `HTTP ${resp.status}`);
    error.status = resp.status;
    throw error;
  }
  return data;
}

// ── SVG Ring (remaining arc) ──────────────────────────────────────────────────
// Renders an inline SVG progress ring. `remaining` ∈ [0,1]; falls back to weekly if short unavailable.
function ring(remaining, size = 40, stale = false) {
  const missing = remaining == null;
  const r = size > 50 ? 23 : 15, cx = size / 2, cy = size / 2;
  const circumference = 2 * Math.PI * r;
  const filled = stale || missing ? 0 : Math.max(0, Math.min(1, remaining));
  const dash = filled * circumference;
  const value = pct(filled);
  const tone = stale || missing ? '#91989e' : value < 15 ? '#ff7b72' : value < 35 ? '#efbd62' : '#72d9a4';
  const label = missing ? 'allowance unavailable' : stale ? 'stale' : value + '% remaining';
  return `<svg class="m-ring" data-testid="ring-svg" width="${size}" height="${size}" viewBox="0 0 ${size} ${size}" aria-label="${label}" role="img">
    <circle cx="${cx}" cy="${cy}" r="${r}" fill="none" stroke="#30363c" stroke-width="3.5"/>
    <circle cx="${cx}" cy="${cy}" r="${r}" fill="none" stroke="${esc(tone)}" stroke-width="3.5"
      stroke-dasharray="${dash.toFixed(2)} ${circumference.toFixed(2)}"
      stroke-linecap="round" transform="rotate(-90 ${cx} ${cy})"
      data-remaining="${filled}"/>
    <text x="${cx}" y="${cy + 4}" text-anchor="middle" fill="${esc(tone)}"
      font-size="9" font-family="ui-monospace,monospace" font-weight="600">${missing ? '—' : stale ? '?' : value}</text>
  </svg>`;
}

// ── Provider pressure label ───────────────────────────────────────────────────
// Stale because the provider's CLI signed out on the Mac -- the one stale
// cause a person fixes -- so it is named, with the command, not just "Stale".
function signedOut(item) {
  return Boolean(item.snapshot_stale && item.usage_source?.reason === 'signed_out');
}
// The Cursor CLI and the Cursor app are signed in to different accounts.
function accountMismatch(item) {
  return Boolean(item.snapshot_stale && item.usage_source?.reason === 'account_mismatch');
}
function loginCommand(provider) {
  return {claude: 'claude auth login', codex: 'codex login', cursor: 'agent login'}[String(provider || '').toLowerCase()] || '';
}
function isMonthly(snap) {
  return (snap?.weekly?.period_seconds || 0) > 8 * 86400;
}
// Cursor has no session window. Its tightest subscription pool is the one a
// queued job is most likely to hit, so the first ring shows that pool.
function cursorPoolRing(snap, stale) {
  const pools = (snap?.allowances || []).filter(a => a.scope === 'model' && a.role === 'monthly');
  const tightest = pools.reduce((low, pool) => (!low || pool.remaining < low.remaining ? pool : low), null);
  const label = tightest ? (tightest.source_label || title(tightest.key)).replace(/ Models$/, '') : 'Pool';
  return `<span class="m-ring-cell">${ring(tightest?.remaining ?? null, 58, stale)}<small>${esc(label)}</small><em>${tightest ? 'lowest pool' : 'not available'}</em></span>`;
}
function providerLabel(provider) {
  return {claude: 'Claude', codex: 'Codex', cursor: 'Cursor', [API_CREDITS]: 'OpenAI API credits', [CLAUDE_API_CREDITS]: 'Claude API credits'}[provider] || title(provider);
}

// ── API credits (OpenAI and Claude) ─────────────────────────────────────────────────────────────
// A dollar balance of promotional credit, not a subscription window: dollars
// and the grant's expiry, never session or weekly rings. Keys are never
// entered on a phone; a signed-out account says to re-paste on the computer.
const API_CREDITS = 'openai-api-credits';
const CLAUDE_API_CREDITS = 'anthropic-api-credits';
const isAPICredits = (provider) => [API_CREDITS, CLAUDE_API_CREDITS].includes(String(provider || '').toLowerCase());
const isClaudeCredits = (provider) => String(provider || '').toLowerCase() === CLAUDE_API_CREDITS;
const CREDITS_SIGNED_OUT = 'Session key expired · re-paste it on the computer running Redline';
const CLAUDE_CREDITS_SIGNED_OUT = 'Session key expired · re-paste it from platform.claude.com on the computer running Redline';
const creditsSignedOutText = (provider) => isClaudeCredits(provider) ? CLAUDE_CREDITS_SIGNED_OUT : CREDITS_SIGNED_OUT;
const CREDIT_GRANT_KINDS = {promo: 'ChatGPT subscription grant', auto_recharge: 'Auto recharge', purchase: 'Purchased credit', other: 'Credit grant'};
const CLAUDE_CREDIT_GRANT_KINDS = {...CREDIT_GRANT_KINDS, promo: 'Claude subscription credit', other: 'Other promotional credit'};
const creditGrantKinds = (provider) => isClaudeCredits(provider) ? CLAUDE_CREDIT_GRANT_KINDS : CREDIT_GRANT_KINDS;
function creditsSignedOut(item) {
  return item.account_status === 'signed_out' || signedOut(item);
}
// Grants lapse at 00:00 UTC, so the date is the UTC one: local time would
// show the day before everywhere west of Greenwich.
function creditsDate(value, year = false) {
  return new Intl.DateTimeFormat(undefined, {weekday: 'short', month: 'short', day: 'numeric', timeZone: 'UTC', ...(year ? {year: 'numeric'} : {})}).format(new Date(value));
}
function creditsPromoFraction(credits) {
  return credits?.promo_granted > 0 ? Math.max(0, Math.min(1, credits.promo_remaining / credits.promo_granted)) : 0;
}
function creditsTone(fraction) {
  const v = fraction * 100;
  return v < 15 ? 'danger' : v < 35 ? 'warn' : '';
}
function creditsExpiryLine(credits) {
  return credits?.promo_remaining > 0 && credits.expires_at ? `Expires ${relative(credits.expires_at)} · ${creditsDate(credits.expires_at)}` : 'No promotional credit';
}
function creditsRuleLine(credits) {
  const days = Math.round((credits.firesale_window_seconds || 259200) / 86400);
  const pacing = credits.pacing === 'even' ? 'Even pacing across the grant' : `Firesale: runs within ${days} day${days === 1 ? '' : 's'} of expiry`;
  return `Jobs start above ${money(credits.min_promo_balance || 0)} · ${pacing}`;
}
/** The card's headline and secondary line, shared by the card and the carousel. */
function creditsSummary(item) {
  const credits = item.snapshot?.credits, stale = Boolean(item.snapshot_stale);
  if (creditsSignedOut(item)) return {headline: 'Session key needed', secondary: creditsSignedOutText(item.provider), fraction: null};
  if (!credits) return {headline: stale ? 'Usage unavailable' : '—', secondary: item.error || 'Waiting for the balance', fraction: null};
  if (stale) return {headline: `Last known ${money(credits.promo_remaining)}`, secondary: `Last sample ${relative(item.snapshot.observed_at)}`, fraction: null};
  if (!(credits.promo_remaining > 0)) return {headline: `${money(0)} promo`, secondary: 'No promotional credit', fraction: 0};
  return {headline: `${money(credits.promo_remaining)} left`, secondary: creditsExpiryLine(credits), fraction: creditsPromoFraction(credits)};
}
/** The detail meters: promotional credit, rule line, paid row and grants. */
function creditsMeters(item) {
  const credits = item.snapshot?.credits;
  if (!credits || creditsSignedOut(item)) return '';
  const lastKnown = item.snapshot_stale ? 'Last known p' : 'P';
  const fraction = creditsPromoFraction(credits), v = Number((fraction * 100).toFixed(1));
  // A stale balance is a last-known figure: muted, never coloured as current.
  const tone = item.snapshot_stale ? 'muted' : creditsTone(fraction);
  const promo = credits.promo_remaining > 0
    ? `<div data-testid="credits-promo">
        <div class="m-meter-head"><span>${esc(lastKnown)}romotional credit</span><b>${esc(`${money(credits.promo_remaining)} of ${money(credits.promo_granted)} left`)}</b></div>
        <progress class="m-meter-bar ${esc(tone)}" max="100" value="${v}" aria-label="${v}% of promotional credit left"></progress>
        <div class="m-reset">${esc(creditsExpiryLine(credits))}</div>
      </div>`
    : `<div data-testid="credits-promo">
        <div class="m-meter-head"><span>${esc(lastKnown)}romotional credit</span><b>${esc(money(0))}</b></div>
        <progress class="m-meter-bar" max="100" value="0" aria-label="No promotional credit"></progress>
        <div class="m-reset">No promotional credit</div>
      </div>`;
  const rules = `<div class="m-credits-rules" data-testid="credits-rules">${esc(creditsRuleLine(credits))}</div>`;
  const paid = credits.paid_available > 0
    ? `<div class="m-credits-row" data-testid="credits-paid"><span>Other credit</span><b>${esc(`${money(credits.paid_available)} · shown only, never scheduled`)}</b></div>` : '';
  const thisYear = new Date().getUTCFullYear(), kinds = creditGrantKinds(item.provider);
  const grants = (credits.grants || []).filter(g => g.remaining > 0).map(g => `<div class="m-credits-row" data-testid="credits-grant">
      <span>${esc(kinds[g.kind] || kinds.other)}</span><b>${esc(`${money(g.remaining)} of ${money(g.amount)}`)}</b>
      ${g.expires_at ? `<em>expires ${esc(creditsDate(g.expires_at, new Date(g.expires_at).getUTCFullYear() !== thisYear))}</em>` : ''}
    </div>`).join('');
  return `<div class="m-meters">${promo}${rules}${paid}${grants ? `<div class="m-credits-grants"><div class="m-pools-label">GRANTS</div>${grants}</div>` : ''}</div>`;
}
/** The provider header for a credits account: a dollar headline, no rings. */
function creditsHeadline(item) {
  const summary = creditsSummary(item);
  // No promotional credit is a state, not an alarm: muted, like a stale figure.
  const tone = summary.fraction == null || !(item.snapshot?.credits?.promo_remaining > 0) ? 'muted' : creditsTone(summary.fraction);
  // Signed out, the fix is a sentence: it gets its own row under the name so
  // the name never squeezes into three lines.
  const secondary = `<em data-testid="credits-secondary">${esc(summary.secondary)}</em>`;
  return `<span class="m-credits-headline">
      <b class="${esc(tone)}" data-testid="credits-headline">${esc(summary.headline)}</b>
      ${creditsSignedOut(item) ? '' : secondary}
    </span>${creditsSignedOut(item) ? `<span class="m-credits-fix">${secondary}</span>` : ''}`;
}
// A credits balance is held by its floor or pacing, not a weekly surplus.
// The labels match dashboard.js creditsDecisionLabel, macOS and the phone core.
function creditsPressure(d) {
  if (!d) return {label: 'Evaluating', tone: 'neutral'};
  if (d.decision === 'RUN' || d.decision === 'ADMIT') return {label: d.unlocked_tier === 'firesale' ? 'Run now · firesale' : 'Run now', tone: 'triggered'};
  if (d.decision === 'UNKNOWN') return {label: 'Dispatch held', tone: 'near'};
  const reason = d.reason || '';
  return {label: /in flight/.test(reason) ? 'Held · run in flight' : /floor/.test(reason) ? 'Held · at the floor' : /no promotional/.test(reason) ? 'Held · no promotional credit' : 'Holding credit', tone: 'neutral'};
}
const creditsReasonText = (reason) => reason ? `${reason.charAt(0).toUpperCase()}${reason.slice(1)}` : '';
function providerPressure(item) {
  if (item.paused) return {label: 'Paused', tone: 'paused'};
  if (item.run_login_unknown) return {label: 'Held · login unknown', tone: 'near'};
  if (accountMismatch(item)) return {label: 'Accounts differ', tone: 'near'};
  if (isAPICredits(item.provider) && creditsSignedOut(item)) return {label: 'Session key needed', tone: 'near'};
  if (signedOut(item)) return {label: 'Signed out', tone: 'near'};
  if (item.snapshot_stale) return {label: 'Stale', tone: 'near'};
  if (item.error && !item.snapshot) return {label: 'No data', tone: 'paused'};
  if (isAPICredits(item.provider)) return creditsPressure(item.latest_decision);
  if (item.snapshot?.weekly_unavailable && !['RUN', 'ADMIT'].includes(item.latest_decision?.decision)) return {label: 'Held · weekly n/r', tone: 'neutral'};
  const d = item.latest_decision;
  if (!d) return {label: 'Evaluating', tone: 'neutral'};
  if (d.decision === 'RUN') return {label: 'Run now', tone: 'triggered'};
  const points = Math.max(0, Math.ceil((d.pace_gap || 0) * 100));
  if (d.projected_trigger_at && new Date(d.projected_trigger_at) > Date.now()) {
    return {label: `Eligible ${relative(d.projected_trigger_at)}`, tone: 'neutral'};
  }
  if (points > 0) return {label: `${points}% surplus`, tone: points >= 15 ? 'near' : 'neutral'};
  return {label: 'Watching', tone: 'neutral'};
}

// ── Usage tab ────────────────────────────────────────────────────────────────
function renderUsageProvider(item) {
  const stale = Boolean(item.snapshot_stale);
  const errState = !item.snapshot && !stale;
  const paused = item.paused;
  const snap = item.snapshot;
  const provider = String(item.provider || item.id).toLowerCase();
  const icon = provider === 'claude' || isClaudeCredits(provider) ? '/assets/claude.svg' : provider === 'codex' ? '/assets/codex.svg' : '';
  const credits = isAPICredits(provider);
  const accountLabel = credits ? String(item.label || '').trim() : '';
  const accountAllowances = (snap?.allowances || []).filter(a => a.scope === 'account');
  const session = accountAllowances.find(a => a.role === 'session' || a.role === 'short') || snap?.short || null;
  // A source that reports no weekly limit (Team seats) has none to draw:
  // never a 0% ring, and never the 5-hour number standing in.
  const weekly = snap?.weekly_unavailable ? null : (accountAllowances.find(a => a.role === 'weekly') || snap?.weekly || null);
  // Cursor's subscription resets monthly and has no 5-hour session.
  const monthly = isMonthly(snap);
  const pressure = providerPressure(item);

  const cardClass = ['m-provider-card', stale ? 'stale' : '', paused ? 'paused' : '', errState ? 'error-state' : ''].filter(Boolean).join(' ');
  const isOpen = openProviderIDs.has(item.id);

  let detailHTML = '';
  if (isOpen) {
    detailHTML = renderUsageDetail(item);
  }

  return `<div class="${esc(cardClass)}" data-provider-id="${esc(item.id)}" data-testid="provider-card">
    <button class="m-provider-header" type="button"
            aria-expanded="${isOpen}"
            aria-controls="m-provider-detail-${esc(item.id)}"
            data-provider-toggle="${esc(item.id)}"
            aria-label="Show ${esc(credits ? [providerLabel(provider), accountLabel].filter(Boolean).join(' ') : title(provider))} usage details">
      <span class="m-provider-logo ${esc(provider)}">${icon
        ? `<img src="${esc(icon)}" alt="${esc(title(provider))} logo" width="18" height="18">`
        : `<span class="m-provider-fallback" aria-hidden="true">${esc(credits ? '$' : providerLabel(provider).charAt(0))}</span>`
      }</span>
      <span class="m-provider-summary">
        <span class="m-provider-name">${esc([providerLabel(provider), accountLabel].filter(Boolean).join(' · '))}</span>
        <span class="m-provider-status ${esc(pressure.tone)}">${esc(pressure.label)}</span>
      </span>
      ${credits ? creditsHeadline(item) : `<span class="m-rings" aria-label="Account allowances">
        ${monthly ? cursorPoolRing(snap, stale) : `<span class="m-ring-cell">${ring(session?.remaining ?? (snap?.short_window_not_started ? 1 : null), 58, stale)}<small>Session</small><em>${session ? relative(session.resets_at) : snap?.short_window_not_started ? 'on first use' : 'not available'}</em></span>`}
        <span class="m-ring-cell">${ring(weekly?.remaining ?? null, 58, stale)}<small>${monthly ? 'Monthly' : 'Weekly'}</small><em>${weekly ? `${weekly.reset_inferred ? '~ ' : ''}${relative(weekly.resets_at)}` : snap?.weekly_unavailable ? 'not reported' : 'not available'}</em></span>
      </span>`}
    </button>
    ${pendingResetNote(item)}
    <div id="m-provider-detail-${esc(item.id)}" class="m-provider-detail" ${isOpen ? '' : 'hidden'} data-testid="provider-detail-${esc(item.id)}">
      ${detailHTML}
    </div>
  </div>`;
}

// opts.accountPage: rendered as one account inside a multi-account carousel.
// Out-of-date numbers there read as last known with fixed reset times, never
// a countdown, and every credit deadline is listed.
function renderUsageDetail(item, opts = {}) {
  const outOfDate = Boolean(opts.accountPage) && accountState(item) !== 'ok';
  const snap = outOfDate && accountState(item) === 'signed_out' ? null : item.snapshot;
  const stale = Boolean(item.snapshot_stale);
  const resetLine = (window, {inferred = false, pool = false} = {}) => {
    if (!outOfDate) {
      // Exactly the lines this card has always shown: windows with their
      // clock time, pools with the inferred note.
      return pool
        ? `Resets ${relative(window.resets_at)}${inferred ? ' (inferred)' : ''}`
        : `Resets ${relative(window.resets_at)} · ${shortTime(window.resets_at)}`;
    }
    if (!window.resets_at) return 'Reset time unknown';
    const at = fixedTime(window.resets_at);
    return new Date(window.resets_at).getTime() <= Date.now()
      ? `Reset was due ${at} · awaiting fresh numbers`
      : `Last reported reset ${at}${inferred ? ' (estimated)' : ''}`;
  };
  const meter = (label, remaining, line) => {
    const v = pct(remaining), tone = v < 15 ? 'danger' : v < 35 ? 'warn' : '';
    const value = outOfDate ? `was ${v}% left` : `${v}% left`;
    // Out of date: no bar, which would read as a current level.
    const bar = outOfDate ? '' : `<progress class="m-meter-bar ${esc(tone)}" max="100" value="${v}" aria-label="${v}% remaining"></progress>`;
    return `<div${outOfDate ? ' class="m-acct-stale-window"' : ''}>
        <div class="m-meter-head"><span>${label}</span><b>${esc(value)}</b></div>
        ${bar}
        <div class="m-reset">${esc(line)}</div>
      </div>`;
  };
  const paused = item.paused;
  const provider = String(item.provider || item.id).toLowerCase();
  const pressure = providerPressure(item);

  const credits = isAPICredits(provider);
  let metersHTML = '';
  if (credits) {
    // Signed out is already said in the source line; don't repeat it.
    metersHTML = creditsMeters({...item, snapshot: snap}) || (creditsSignedOut(item) ? '' : `<p class="m-inline-muted">${esc(item.error || 'No usage data available.')}</p>`);
  } else if (snap) {
    // On an account page "was" already says it; elsewhere the label does.
    const lastKnown = stale && !outOfDate ? 'Last known ' : '';
    const windows = [];
    const accountPools = (snap.allowances || []).filter(a => a.scope === 'account');
    // The canonical `session` and `weekly` pools are the same data as
    // snap.short/snap.weekly — collectors populate both from a single source
    // line — so render them once here and skip them in the generic list below.
    const shortWindow = snap.short || accountPools.find(a => a.key === 'session') || null;
    const weeklyWindow = snap.weekly_unavailable ? null : (snap.weekly || accountPools.find(a => a.key === 'weekly') || null);
    if (shortWindow) {
      windows.push(meter(`${esc(lastKnown)}5-hour window`, shortWindow.remaining, resetLine(shortWindow)));
    } else if (snap.short_window_not_started && outOfDate) {
      windows.push(`<div class="m-acct-stale-window" data-testid="short-window-not-started">
        <div class="m-meter-head"><span>5-hour window</span><b>was 100% left</b></div>
        <div class="m-reset">Not started when last read</div>
      </div>`);
    } else if (snap.short_window_not_started) {
      // Full, with no reset yet: the provider starts the clock on first use,
      // so say that instead of inventing a time.
      windows.push(`<div data-testid="short-window-not-started">
        <div class="m-meter-head"><span>${esc(lastKnown)}5-hour window</span><b>100% left</b></div>
        <progress class="m-meter-bar" max="100" value="100" aria-label="100% remaining"></progress>
        <div class="m-reset">Starts on first use · resets 5h after</div>
      </div>`);
    }
    if (weeklyWindow) {
      windows.push(meter(`${esc(lastKnown)}${isMonthly(snap) ? 'Monthly subscription' : 'Weekly allowance'}`, weeklyWindow.remaining, resetLine(weeklyWindow)));
    } else if (snap.weekly_unavailable) {
      windows.push(`<div data-testid="weekly-not-reported">
        <div class="m-meter-head"><span>Weekly allowance</span><b>Not reported</b></div>
        <div class="m-reset">Weekly limit not reported for this account · dispatch holds</div>
      </div>`);
    }
    // Remaining account-level pools (extra allowances beyond session/weekly)
    accountPools.filter(a => a.key !== 'session' && a.key !== 'weekly').forEach(a => {
      const label = `${lastKnown}${esc(a.source_label || title(a.key))}${a.reset_inferred ? ' · reset inferred' : ''}`;
      windows.push(meter(label, a.remaining, resetLine(a, {inferred: a.reset_inferred, pool: true})));
    });
    // Model-level pools (allowances with scope="model")
    (snap.allowances || []).filter(a => a.scope === 'model').forEach(a => {
      const label = `${lastKnown}${esc(a.source_label || title(a.key))}${a.reset_inferred ? ' · reset inferred' : ''}`;
      windows.push(meter(label, a.remaining, resetLine(a, {inferred: a.reset_inferred, pool: true})));
    });
    // Banked resets: on-demand refills. Absent means not reported, not zero.
    // Out-of-date numbers keep the plainer account view: their per-reset
    // details may describe resets that have since been spent.
    const resetGroups = !outOfDate && snap.banked_resets > 0 ? bankedResetGroups(snap, snap.banked_resets) : null;
    if (resetGroups) {
      const rows = resetGroups.map(group => {
        const label = RESET_KIND_LABELS[group.kind];
        const name = label ? `${label} reset${group.count + group.held === 1 ? '' : 's'}` : `Reset${group.count + group.held === 1 ? '' : 's'}`;
        return `<div class="m-banked-reset-kind" data-reset-kind="${esc(group.kind || 'other')}">
          <div class="m-meter-head"><span>${esc(name)}</span><b>${esc(group.count)}${group.held ? ` <small>+${esc(group.held)} held</small>` : ''}</b></div>
          ${group.lines.map(line => `<div class="m-reset${line.soon ? ' soon' : ''}${line.hint ? ' hint' : ''}">${esc(line.text)}</div>`).join('')}
        </div>`;
      }).join('');
      // Collapsed by default: the summary keeps the counts by kind and the
      // soonest expiry in view, so nothing urgent hides behind the toggle.
      const soonest = resetGroups.map(group => group.soonest).filter(Boolean).sort((a, b) => new Date(a) - new Date(b))[0];
      const soon = resetGroups.some(group => group.soon);
      const summary = [
        resetGroups.filter(group => group.count).map(group => `${group.count} ${RESET_KIND_LABELS[group.kind] || 'other'}`).join(' · '),
        soonest ? `next ${relative(soonest)}` : '',
      ].filter(Boolean).join(' · ');
      windows.push(`<details class="m-banked-resets grouped${soon ? ' soon-summary' : ''}" data-testid="banked-resets" data-banked-resets-toggle="${esc(item.id)}"${openBankedResetIDs.has(item.id) ? ' open' : ''}>
        <summary aria-label="Banked resets: ${esc(snap.banked_resets)} available. Show details">
          <div class="m-meter-head"><span>Banked resets</span><b>${esc(snap.banked_resets)} available</b></div>
          <div class="m-reset m-banked-summary">${esc(summary)}</div>
        </summary>
        ${rows}
      </details>`);
    } else if (opts.accountPage && snap.banked_resets != null) {
      const credits = accountCredits(snap, {outOfDate});
      const soon = !outOfDate && credits.count > 0 && credits.soonest != null && credits.soonest - Date.now() < 3 * 86400000;
      const deadlines = credits.count > 0 && credits.deadlines.length
        ? `Credit deadlines: ${credits.deadlines.join(' · ')}`
        : credits.count > 0 ? 'Spend one to refill an exhausted limit' : 'None available right now';
      windows.push(`<div class="m-banked-resets${soon ? ' soon' : ''}" data-testid="banked-resets">
        <div class="m-meter-head"><span>Banked resets</span><b>${esc(credits.headline)}</b></div>
        <div class="m-reset">${esc(deadlines)}</div>
      </div>`);
    } else if (snap.banked_resets != null) {
      const count = snap.banked_resets;
      const expires = count > 0 && snap.banked_resets_expire_at && new Date(snap.banked_resets_expire_at) > Date.now() ? snap.banked_resets_expire_at : null;
      const soon = expires && new Date(expires) - Date.now() < 3 * 86400000;
      const detail = expires
        ? `${count === 1 ? 'Expires' : 'Next expires'} ${relative(expires)} · ${shortTime(expires)}`
        : count > 0 ? 'Spend one to refill an exhausted limit' : 'None available right now';
      windows.push(`<div class="m-banked-resets${soon ? ' soon' : ''}" data-testid="banked-resets">
        <div class="m-meter-head"><span>Banked resets</span><b>${esc(count)} available</b></div>
        <div class="m-reset">${esc(detail)}</div>
      </div>`);
    }
    const pendingDetail = pendingResetDetail(item);
    if (pendingDetail) windows.push(pendingDetail);
    metersHTML = `<div class="m-meters"${outOfDate ? ' data-testid="stale-meters"' : ''}>${windows.join('')}</div>`;
  } else {
    metersHTML = `<p class="m-inline-muted">${esc(item.error || 'No usage data available.')}</p>`;
  }

  // Decision block
  const d = item.latest_decision;
  let decisionHTML = '';
  if (item.run_login_unknown) {
    // Held whatever the last decision said: runs would start as another login.
    decisionHTML = `<details class="m-provider-decision ${esc(pressure.tone)}" data-testid="decision-detail" open>
      <summary><b>${esc(pressure.label)}</b></summary>
      <span>${esc(item.run_login_unknown)}</span>
    </details>`;
  } else if (d && outOfDate) {
    decisionHTML = '';
  } else if (credits && (creditsSignedOut(item) || item.snapshot_stale)) {
    // Signed out or stale, the last decision is about an old balance.
    decisionHTML = '';
  } else if (d && credits) {
    // The credits decision's reason already says why, in dollars.
    decisionHTML = `<details class="m-provider-decision ${esc(pressure.tone)}" data-testid="decision-detail">
      <summary><b>${esc(pressure.label)}</b></summary>
      <span>${esc(creditsReasonText(d.reason))}</span>
    </details>`;
  } else if (d) {
    const detail = d.projected_trigger_at && new Date(d.projected_trigger_at) > Date.now()
      ? `Likely eligible ${relative(d.projected_trigger_at)}.`
      : (d.reason || '');
    decisionHTML = `<details class="m-provider-decision ${esc(pressure.tone)}" data-testid="decision-detail">
      <summary><b>${esc(pressure.label)}</b></summary>
      <span>${esc(detail)}</span>
    </details>`;
  }

  // Pool concurrency
  let poolHTML = '';
  if (item.pool_concurrency && Object.keys(item.pool_concurrency).length > 0) {
    const rows = Object.entries(item.pool_concurrency).sort().map(([pool, limit]) =>
      `<div class="m-pool-row"><span>${esc(title(pool))}</span><b>${item.active_pool_claims?.[pool] || 0}/${limit}</b></div>`
    ).join('');
    poolHTML = `<div class="m-pools-label">POOLS</div>${rows}`;
  }

  const stateLabel = paused ? 'Paused' : `${item.active_runs || 0}/${item.max_concurrent_runs || 1} active`;
  // Inside a carousel the buttons name the account, not just the provider.
  const who = opts.accountPage ? accountName(item) : credits ? [providerLabel(provider), String(item.label || '').trim()].filter(Boolean).join(' ') : title(provider);

  return `
    ${decisionHTML}
    <div class="m-source-meta">
      ${esc(item.usage_source?.active || 'unknown')} source
      ${credits && creditsSignedOut(item)
        ? '' // the header already says to re-paste the key
        : accountMismatch(item)
        ? '<span class="m-source-error" data-testid="account-mismatch">Cursor CLI and app are on different accounts · sign both in to the same one on your Mac</span>'
        : signedOut(item)
        ? `<span class="m-source-error" data-testid="signed-out">${esc(loginCommand(item.provider) ? `Signed out on your Mac · run ${loginCommand(item.provider)}` : 'Signed out on your Mac · sign in again')}</span>`
        : item.usage_source?.last_error ? `<span class="m-source-error">${esc(item.usage_source.last_error)}</span>` : ''}
      · ${esc(stateLabel)}
      ${snap ? ` · sampled ${esc(relative(snap.observed_at))}` : ''}
    </div>
    ${metersHTML}
    ${poolHTML}
    <div class="m-provider-actions">
      <button class="m-btn m-view-queue-btn" type="button"
              data-action="view-queue" data-provider="${esc(item.id)}"
              aria-label="View queue for ${esc(who)}">View Queue</button>
      ${paused
        ? `<button class="m-btn" type="button" data-action="resume-provider" data-provider="${esc(item.id)}" aria-label="Resume ${esc(who)}">Resume</button>`
        : `<button class="m-btn danger" type="button" data-action="pause-provider" data-provider="${esc(item.id)}" aria-label="Pause ${esc(who)}">Pause</button>`
      }
    </div>
    <div class="m-refresh-usage">
      <button type="button" data-action="refresh-usage" data-provider="${esc(item.id)}"
              aria-label="Refresh usage for ${esc(who)}">Refresh usage ↻</button>
    </div>
  `;
}

// ── Cursor usage (display only) ───────────────────────────────────────────────
// Cursor's model pools, Grok Bot and on-demand spend are shown for reference.
// They are never scheduled, so this card has no Pause, Queue or Refresh controls.
function fullDate(value) {
  return new Intl.DateTimeFormat(undefined, {
    weekday: 'short', month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit', timeZoneName: 'short',
  }).format(new Date(value));
}
function money(value) {
  return new Intl.NumberFormat(undefined, {style: 'currency', currency: 'USD'}).format(value);
}
function amount(value, unit) {
  if (unit === 'usd') return money(value);
  if (unit === 'percent') return `${Math.round(value)}%`;
  const n = Number.isInteger(value) ? String(value) : value.toFixed(1);
  return unit ? `${n} ${unit}` : n;
}
// Out of date only once the source has missed its refresh: expires_at plus the
// same 2-minute grace the server uses (OpenUsage rotates a few seconds late).
const CURSOR_STALE_GRACE_MS = 2 * 60 * 1000;
function cursorStale(report) {
  if (!report?.fetched_at) return false;
  return !report.expires_at || new Date(report.expires_at).getTime() + CURSOR_STALE_GRACE_MS <= Date.now();
}
function cursorState(report) {
  const hasData = (report.meters || []).length || (report.balances || []).length;
  if (!hasData) return {label: 'No data', tone: 'paused'};
  if (cursorStale(report)) return {label: 'Out of date', tone: 'near'};
  if ((report.errors || []).length) return {label: 'Partial', tone: 'near'};
  return {label: 'Up to date', tone: 'healthy'};
}

function renderCursorMeter(meter, lastKnown) {
  const label = `${lastKnown ? 'Last known ' : ''}${meter.label}`;
  const reset = meter.resets_at
    ? `Resets ${relative(meter.resets_at)} · ${fullDate(meter.resets_at)}`
    : 'Reset date not reported';
  const limit = meter.limit > 0 ? meter.limit : null;
  if (limit == null) {
    // No denominator: report what was spent, never a bar or a percentage.
    const spent = meter.unit === 'usd' ? `${money(meter.used)} spent` : `${amount(meter.used, meter.unit)} used`;
    return `<div class="m-cursor-meter" data-testid="cursor-meter-${esc(meter.key)}">
      <div class="m-meter-head"><span>${esc(label)}</span><b>${esc(spent)}</b></div>
      <div class="m-reset">${esc(meter.resets_at ? reset : 'No limit reported')}</div>
    </div>`;
  }
  // What is left, like every provider meter: a full bar is plenty, and the
  // tone thresholds are the same 35% / 15% left.
  const leftPct = Math.max(0, Math.min(100, (limit - meter.used) / limit * 100));
  const exhausted = meter.used >= limit;
  const left = Math.round(leftPct);
  const tone = exhausted || left < 15 ? 'danger' : left < 35 ? 'warn' : '';
  const value = exhausted ? 'Used up'
    : meter.unit === 'percent' && limit === 100 ? `${left}% left`
    : `${amount(limit - meter.used, meter.unit)} of ${amount(limit, meter.unit)} left`;
  const detail = exhausted && meter.resets_at
    ? `Available again ${relative(meter.resets_at)} · ${fullDate(meter.resets_at)}`
    : reset;
  return `<div class="m-cursor-meter${exhausted ? ' exhausted' : ''}" data-testid="cursor-meter-${esc(meter.key)}">
    <div class="m-meter-head"><span>${esc(label)}</span><b>${esc(value)}</b></div>
    <progress class="m-meter-bar ${esc(tone)}" max="100" value="${leftPct.toFixed(1)}" aria-label="${esc(meter.label)} ${left}% remaining"></progress>
    <div class="m-reset">${esc(detail)}</div>
  </div>`;
}

function renderCursorBalance(balance, lastKnown) {
  const label = `${lastKnown ? 'Last known ' : ''}${balance.label}`;
  const upcoming = (balance.expires_at || []).filter(value => new Date(value) > Date.now()).sort();
  const detail = upcoming.length ? `Next expires ${relative(upcoming[0])} · ${fullDate(upcoming[0])}` : '';
  return `<div class="m-cursor-meter" data-testid="cursor-balance-${esc(balance.key)}">
    <div class="m-meter-head"><span>${esc(label)}</span><b>${esc(amount(balance.available, balance.unit))} available</b></div>
    ${detail ? `<div class="m-reset">${esc(detail)}</div>` : ''}
  </div>`;
}

const cursorGroups = [
  ['monthly', 'Monthly'],
  ['weekly', 'Weekly'],
  ['on_demand', 'On-demand'],
];

function renderCursorUsage(report) {
  if (!report) return '';
  const stale = cursorStale(report);
  const state = cursorState(report);
  const meters = report.meters || [];
  const groups = cursorGroups.map(([group, heading]) => {
    const rows = meters.filter(meter => meter.group === group);
    if (!rows.length) return '';
    return `<div class="m-cursor-group" data-testid="cursor-group-${esc(group)}">
      <div class="m-pools-label">${esc(heading)}</div>
      <div class="m-meters">${rows.map(meter => renderCursorMeter(meter, stale)).join('')}</div>
    </div>`;
  }).join('');
  const balances = (report.balances || []).length
    ? `<div class="m-cursor-group" data-testid="cursor-group-balances"><div class="m-pools-label">Credits</div>
        <div class="m-meters">${report.balances.map(balance => renderCursorBalance(balance, stale)).join('')}</div></div>`
    : '';
  const source = report.source === 'openusage' ? 'from OpenUsage' : report.source === 'cursor' ? 'from Cursor' : '';
  const updated = report.fetched_at
    ? `Updated ${relative(report.fetched_at)}${source ? ` · ${source}` : ''}`
    : 'Not read yet';
  const errors = (report.errors || []).slice(0, 2).map(error => `<span class="m-source-error">${esc(error)}</span>`).join('');
  const partial = meters.length && (report.errors || []).length
    ? '<span class="m-cursor-note">Some Cursor usage could not be read; the rest is shown.</span>' : '';
  const notReported = (report.not_reported || []).length && (meters.length || (report.balances || []).length)
    ? `<span class="m-cursor-note" data-testid="cursor-not-reported">Not reported: ${esc(report.not_reported.join(', '))}</span>` : '';
  const refreshError = report.refresh_error ? `<span class="m-source-error">${esc(report.refresh_error)}</span>` : '';
  return `<div class="m-provider-card m-cursor-card${stale ? ' stale' : ''}" data-testid="cursor-card" data-stale="${stale}">
    <div class="m-provider-header m-cursor-header">
      <span class="m-provider-logo cursor"><span class="m-provider-fallback" aria-hidden="true">C</span></span>
      <span class="m-provider-summary">
        <span class="m-provider-name">Cursor${report.plan ? ` <small class="m-cursor-plan">${esc(report.plan)}</small>` : ''}</span>
        <span class="m-provider-status ${esc(state.tone)}" data-testid="cursor-state">${esc(state.label)}</span>
      </span>
    </div>
    <div class="m-provider-detail">
      <div class="m-source-meta" data-testid="cursor-meta">${esc(updated)} · ${(dashboard?.providers || []).some(p => p.provider === 'cursor') ? 'monthly pools schedule Cursor jobs; Grok Bot, on-demand and credits never do' : 'not used for scheduling'}${partial}${errors}${refreshError}${notReported}</div>
      ${groups}${balances}
    </div>
  </div>`;
}

let cursorRenderedStale = null;
clockListeners.add(() => {
  // Re-render once when the report crosses its expiry, even without new data.
  const report = dashboard?.cursor_usage;
  if (!report || activeTab !== 'usage') return;
  if (cursorStale(report) !== cursorRenderedStale) renderUsage(dashboard.providers || []);
});


// ── Multi-account carousel (mirrors the Android app) ────────────────────────
// A provider family with two or more accounts shows one fixed-height card:
// page 0 is the Overview (a compact row per account), pages 1..N are one
// account each, reusing the single-account detail. Rules shared with Android
// and the Mac tray: accounts stand alone (no averaged or summed percentages),
// the service's order is kept, out-of-date numbers read "was N%" with a fixed
// last-reported reset and never a countdown, and missing numbers are "—".

/** Groups providers into single cards and multi-account families, in order. */
function usageGroups(providers) {
  const families = new Map();
  for (const item of providers) {
    const key = String(item.provider || item.id).toLowerCase();
    if (!families.has(key)) families.set(key, []);
    families.get(key).push(item);
  }
  const groups = [];
  const seen = new Set();
  for (const item of providers) {
    const key = String(item.provider || item.id).toLowerCase();
    if (seen.has(key)) continue;
    seen.add(key);
    const members = families.get(key);
    groups.push(members.length >= 2 ? {kind: 'family', provider: key, accounts: members} : {kind: 'single', item: members[0]});
  }
  return groups;
}

function accountName(item) {
  const label = String(item.label || '').trim();
  return label || item.id;
}

/** The one word every surface uses for an account's collection state. */
function accountState(item) {
  const status = item.account_status;
  if (status === 'signed_out' || signedOut(item)) return 'signed_out';
  if (status === 'error') return 'error';
  if (status === 'no_data' || (!item.snapshot && !status)) return 'no_data';
  if (status === 'stale' || item.snapshot_stale) return 'stale';
  return 'ok';
}

function accountDispatching(item) {
  const d = item.latest_decision?.decision;
  return accountState(item) === 'ok' && !item.paused && !item.run_login_unknown && (d === 'RUN' || d === 'ADMIT');
}

function accountStateLine(item) {
  if (item.paused) return {text: 'Paused', tone: 'paused'};
  switch (accountState(item)) {
    case 'signed_out': return {text: isAPICredits(item.provider) ? creditsSignedOutText(item.provider) : loginCommand(item.provider) ? `Signed out · run ${loginCommand(item.provider)}` : 'Signed out', tone: 'danger'};
    case 'stale': return {text: 'Out of date · dispatch held', tone: 'near'};
    case 'error': return {text: 'Usage unavailable · dispatch held', tone: 'danger'};
    case 'no_data': return {text: 'No usage yet · dispatch held', tone: 'near'};
  }
  if (item.run_login_unknown) return {text: 'Dispatch held · login unknown', tone: 'near'};
  const d = item.latest_decision?.decision;
  if (isAPICredits(item.provider) && d !== 'RUN' && d !== 'ADMIT') return {text: creditsPressure(item.latest_decision).label, tone: 'neutral'};
  if (item.snapshot?.weekly_unavailable && item.weekly_policy === 'session_only') return {text: 'Weekly not reported · session-only scheduling', tone: 'neutral'};
  if (item.snapshot?.weekly_unavailable && d !== 'RUN' && d !== 'ADMIT') return {text: 'Dispatch held · weekly not reported', tone: 'neutral'};
  if (d === 'RUN' || d === 'ADMIT') return {text: 'Dispatching', tone: 'healthy'};
  if (d === 'WAIT') return {text: 'Waiting', tone: 'neutral'};
  if (d === 'UNKNOWN') return {text: 'Dispatch held', tone: 'near'};
  return {text: 'No scheduler decision yet', tone: 'neutral'};
}

/** "today 10:07 AM", "tomorrow 9:00 AM", "Wed 9:00 AM", "Oct 20": fixed, never a countdown. */
function fixedTime(value, now = Date.now()) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return '';
  const day = (d) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
  const today = new Date(now);
  const days = Math.round((day(date) - day(today)) / 86400000);
  const time = new Intl.DateTimeFormat(undefined, {hour: 'numeric', minute: '2-digit'}).format(date);
  if (days === 0) return `today ${time}`;
  if (days === 1) return `tomorrow ${time}`;
  if (days === -1) return `yesterday ${time}`;
  if (days > 1 && days < 7) return `${new Intl.DateTimeFormat(undefined, {weekday: 'short'}).format(date)} ${time}`;
  const sameYear = date.getFullYear() === today.getFullYear();
  return new Intl.DateTimeFormat(undefined, sameYear ? {month: 'short', day: 'numeric'} : {month: 'short', day: 'numeric', year: 'numeric'}).format(date);
}

/** The compact form of a fixed time for a narrow column: "10:07 AM" today, else "Wed", else "Oct 20". */
function compactFixedTime(value, now = Date.now()) {
  const full = fixedTime(value, now);
  if (full.startsWith('today ')) return full.slice(6);
  if (full.startsWith('tomorrow ') || full.startsWith('yesterday ')) {
    return new Intl.DateTimeFormat(undefined, {weekday: 'short'}).format(new Date(value));
  }
  const m = full.match(/^(\S{2,4}) \d{1,2}:\d{2}/);
  return m ? m[1] : full;
}

/** One window's compact cell: value, reset words and the spoken sentence. */
function accountWindow(name, window, {notStarted = false, notReported = false, outOfDate = false, now = Date.now()} = {}) {
  if (notReported) return {value: 'n/r', reset: 'not reported', spoken: `${name}, not reported for this account`, percent: null};
  if (notStarted) {
    return outOfDate
      ? {value: 'was 100%', reset: 'not started', spoken: `${name}, last known: not started`, percent: null}
      : {value: '100%', reset: 'on first use', spoken: `${name}, 100 percent left, starts on first use`, percent: 100};
  }
  if (!window) return {value: '—', reset: '', spoken: `${name}, unknown`, percent: null};
  const v = pct(window.remaining);
  if (outOfDate) {
    if (!window.resets_at) return {value: `was ${v}%`, reset: '', spoken: `${name}, last known and out of date: was ${v} percent left`, percent: null};
    const at = fixedTime(window.resets_at, now);
    const due = new Date(window.resets_at).getTime() <= now;
    const short = compactFixedTime(window.resets_at, now);
    return {
      value: `was ${v}%`,
      reset: due ? `was due ${at}` : `last reported ${at}`,
      compactReset: due ? `due ${short}` : short,
      spoken: `${name}, last known and out of date: was ${v} percent left, ${due ? `reset was due ${at}` : `last reported reset ${at}`}`,
      percent: null,
    };
  }
  const reset = window.resets_at ? relative(window.resets_at) : '';
  return {value: `${v}%`, reset, spoken: `${name}, ${v} percent left${reset ? `, resets ${reset}` : ''}`, percent: v};
}

/** Banked resets with the soonest deadline; null when not reported. */
function accountCredits(snapshot, {outOfDate = false, now = Date.now()} = {}) {
  if (!snapshot || snapshot.banked_resets == null) return null;
  const count = snapshot.banked_resets;
  let deadlines = (snapshot.banked_resets_expiries || []).slice();
  if (!deadlines.length && snapshot.banked_resets_expire_at) deadlines = [snapshot.banked_resets_expire_at];
  deadlines = deadlines.map(d => new Date(d)).filter(d => !Number.isNaN(d.getTime())).sort((a, b) => a - b);
  const upcoming = deadlines.filter(d => d.getTime() > now);
  const expired = deadlines.length - upcoming.length;
  const prefix = outOfDate ? 'Last known: ' : '';
  // headline: the count, and for old numbers how many have since lapsed.
  let headline = `${prefix}${count} available`;
  if (outOfDate && expired > 0) headline += ` · ${expired} since expired`;
  const text = count > 0 && upcoming.length ? `${headline} · soonest expires ${fixedTime(upcoming[0], now)}` : headline;
  return {count, headline, text, soonest: upcoming[0]?.getTime() ?? null, deadlines: upcoming.map(d => fixedTime(d, now))};
}

function familyOverview(accounts) {
  const dispatching = accounts.filter(accountDispatching).length;
  const attention = accounts.filter(a => accountState(a) !== 'ok').length;
  const parts = [`${accounts.length} accounts`, `${dispatching} dispatching`];
  if (attention) parts.push(attention === 1 ? '1 needs attention' : `${attention} need attention`);
  return parts.join(' · ');
}

/** A credits account's overview row: its balance and expiry, not windows. */
function renderCreditsOverviewRow(item) {
  const state = accountStateLine(item), summary = creditsSummary(item), credits = item.snapshot?.credits;
  const signedOut = creditsSignedOut(item);
  // Signed out shows only the fix: no last-known balance or expiry.
  const promo = signedOut || !credits ? '—' : money(credits.promo_remaining || 0);
  // A stale (last-known) balance makes no claim about when it lapses.
  const expires = !signedOut && !item.snapshot_stale && credits?.promo_remaining > 0 && credits.expires_at ? relative(credits.expires_at) : '—';
  const compactState = accountState(item) === 'signed_out' ? 'Session key needed' : state.text;
  return `<button type="button" class="m-acct-row" data-account-open="${esc(item.id)}" data-testid="overview-row"
      aria-label="${esc([accountName(item), state.text, summary.headline, summary.secondary].join('. '))}. Open ${esc(accountName(item))}">
    <span class="m-acct-name">
      <span class="m-acct-title">${esc(accountName(item))}</span>
      <span class="m-acct-sub"><span class="m-acct-state ${esc(state.tone)}">${esc(compactState)}</span></span>
    </span>
    <span class="m-acct-cell${summary.fraction == null || promo === '—' ? ' muted' : ''}"><b>${esc(promo)}</b><em>promo</em></span>
    <span class="m-acct-cell${expires === '—' ? ' muted' : ''}"><b>${esc(expires)}</b><em>${expires === '—' ? ' ' : 'expires'}</em></span>
    <span class="m-acct-go" aria-hidden="true">›</span>
  </button>`;
}

function renderOverviewRow(item, index) {
  if (isAPICredits(item.provider)) return renderCreditsOverviewRow(item);
  const outOfDate = accountState(item) !== 'ok';
  const snap = accountState(item) === 'signed_out' ? null : item.snapshot;
  const pools = (snap?.allowances || []).filter(a => a.scope === 'account');
  const shortWindow = snap?.short || pools.find(a => a.role === 'session' || a.role === 'short') || null;
  const weeklyWindow = snap?.weekly_unavailable ? null : (snap?.weekly || pools.find(a => a.role === 'weekly') || null);
  const session = accountWindow('5-hour', shortWindow, {notStarted: Boolean(snap?.short_window_not_started && !shortWindow), outOfDate});
  const weekly = accountWindow(isMonthly(snap) ? 'Monthly' : 'Weekly', weeklyWindow, {outOfDate, notReported: Boolean(snap?.weekly_unavailable)});
  const credits = accountCredits(snap, {outOfDate});
  const state = accountStateLine(item);
  // The row carries one word for a problem; the page and the spoken label
  // carry the whole sentence.
  const compactState = outOfDate && !item.paused
    ? {signed_out: 'Signed out', stale: 'Out of date', error: 'Usage unavailable', no_data: 'No usage yet'}[accountState(item)]
    : state.text;
  const plan = snap?.plan || item.snapshot?.plan || '';
  const pending = pendingReset(item);
  const spoken = [accountName(item), plan ? `${plan} plan` : '', state.text, session.spoken, weekly.spoken, credits?.text || '', pending ? pendingResetText(pending) : '']
    .filter(Boolean).join('. ');
  const cell = (w) => `<span class="m-acct-cell${w.percent == null ? ' muted' : ''}">
      <b>${esc(w.value)}</b><em>${esc(w.compactReset || w.reset || ' ')}</em></span>`;
  return `<button type="button" class="m-acct-row" data-account-open="${esc(item.id)}" data-testid="overview-row"
      aria-label="${esc(spoken)}. Open ${esc(accountName(item))}">
    <span class="m-acct-name">
      <span class="m-acct-title">${esc(accountName(item))}</span>
      <span class="m-acct-sub">${plan ? `<span class="m-acct-plan">${esc(plan)}</span>` : ''}<span class="m-acct-state ${esc(state.tone)}">${esc(compactState)}</span>${pending ? '<span class="m-acct-pending" data-testid="overview-pending-reset">reset announced</span>' : ''}</span>
    </span>
    ${cell(session)}${cell(weekly)}
    <span class="m-acct-go" aria-hidden="true">›</span>
  </button>`;
}

function renderAccountPage(item) {
  const plan = item.snapshot?.plan || '';
  const state = accountStateLine(item);
  return `<div class="m-acct-page-head">
      <span class="m-acct-title">${esc(accountName(item))}</span>
      <span class="m-acct-sub">${plan ? `<span class="m-acct-plan">${esc(plan)}</span>` : ''}<span class="m-acct-id">ID ${esc(item.id)}</span></span>
      <span class="m-acct-state ${esc(state.tone)}">${esc(state.text)}</span>
    </div>${pendingResetNote(item)}${renderUsageDetail(item, {accountPage: true})}`;
}

function renderFamily(group) {
  const {provider, accounts} = group;
  const selected = accountCarouselPage.get(provider) || '';
  const index = selected ? accounts.findIndex(a => a.id === selected) : -1;
  const page = index >= 0 ? index + 1 : 0;
  if (index < 0 && selected) accountCarouselPage.set(provider, '');
  const name = providerLabel(provider);
  const icon = provider === 'claude' || isClaudeCredits(provider) ? '/assets/claude.svg' : provider === 'codex' ? '/assets/codex.svg' : '';
  // Keep the overview cue compact enough to stay on one line at large text
  // sizes. The adjacent arrow buttons already expose the non-swipe path.
  const position = page === 0 ? 'Overview · swipe' : `Account ${page} of ${accounts.length}`;
  const pages = [
    `<div class="m-acct-page" data-page="0" ${page === 0 ? '' : 'hidden'} data-testid="carousel-page-0"
        role="group" aria-roledescription="slide" aria-label="Overview">
      <div class="m-acct-columns" aria-hidden="true"><span>Account</span>${isAPICredits(provider) ? '<span>Promo</span><span>Expires</span>' : '<span>5-hour</span><span>Weekly</span>'}<span></span></div>
      ${accounts.map(renderOverviewRow).join('')}
    </div>`,
    ...accounts.map((item, i) => `<div class="m-acct-page" data-page="${i + 1}" ${page === i + 1 ? '' : 'hidden'} data-testid="carousel-page-${i + 1}"
        role="group" aria-roledescription="slide" aria-label="Account ${i + 1} of ${accounts.length}">
      ${renderAccountPage(item)}
    </div>`),
  ];
  return `<section class="m-provider-card m-acct-carousel" data-family="${esc(provider)}" data-testid="account-carousel"
      aria-roledescription="carousel" aria-label="${esc(name)} accounts">
    <div class="m-acct-head">
      <span class="m-provider-logo ${esc(provider)}">${icon ? `<img src="${esc(icon)}" alt="" width="18" height="18">` : isAPICredits(provider) ? '<span class="m-provider-fallback" aria-hidden="true">$</span>' : ''}</span>
      <span class="m-provider-summary">
        <span class="m-provider-name">${esc(name)} · ${esc(familyOverview(accounts))}</span>
      </span>
    </div>
    <div class="m-acct-strip">
      <button type="button" class="m-acct-overview${page === 0 ? ' current' : ''}" data-carousel-go="0" ${page === 0 ? 'aria-current="true"' : ''}>${page === 0 ? 'Overview' : '‹ Overview'}</button>
      <span class="m-acct-dots" aria-hidden="true">${[0, ...accounts.map((_, i) => i + 1)].map(p => `<i class="${p === page ? 'on' : ''}"></i>`).join('')}</span>
      <button type="button" class="m-acct-step" data-carousel-step="-1" ${page === 0 ? 'disabled' : ''} aria-label="${page === 1 ? 'Overview' : 'Previous account'}">‹</button>
      <button type="button" class="m-acct-step" data-carousel-step="1" ${page === accounts.length ? 'disabled' : ''} aria-label="Next account">›</button>
    </div>
    <div class="m-acct-position" data-testid="carousel-position" tabindex="-1">${esc(position)}</div>
    <div class="m-acct-pages" data-testid="carousel-pages">${pages.join('')}</div>
  </section>`;
}

/** Sizes every carousel to its tallest page, so the cards below never jump. */
function fixCarouselHeights(root) {
  root.querySelectorAll('.m-acct-pages').forEach(container => {
    // A hidden tab measures every page as 0; leave its last height alone and
    // measure again when the tab is shown.
    if (!container.offsetParent || container.getBoundingClientRect().width === 0) return;
    const pages = [...container.querySelectorAll('.m-acct-page')];
    const visible = pages.find(page => !page.hidden);
    container.style.minHeight = '';
    // The page on screen is measured as it is; it is never hidden, so focus
    // inside it (a summary, Pause) survives. Each other page is shown
    // invisibly in the same flow at the same width, measured, and hidden
    // again: an absolutely positioned copy would wrap differently.
    const style = getComputedStyle(container);
    const padding = parseFloat(style.paddingTop) + parseFloat(style.paddingBottom);
    let tallest = visible ? visible.getBoundingClientRect().height : 0;
    for (const page of pages) {
      if (page === visible) continue;
      page.hidden = false;
      page.style.visibility = 'hidden';
      tallest = Math.max(tallest, page.getBoundingClientRect().height);
      page.style.visibility = '';
      page.hidden = true;
    }
    container.style.minHeight = `${Math.ceil(tallest + padding)}px`;
  });
}

let carouselResizeTimer = null;
window.addEventListener('resize', () => {
  clearTimeout(carouselResizeTimer);
  carouselResizeTimer = setTimeout(() => fixCarouselHeights(document), 100);
});
document.fonts?.ready?.then(() => fixCarouselHeights(document));

/** The one carousel announcement, outside the re-rendered list so it is
 *  spoken on page changes only, never on a data refresh. */
function carouselAnnouncer() {
  let region = document.getElementById('m-carousel-announcer');
  if (!region) {
    region = document.createElement('div');
    region.id = 'm-carousel-announcer';
    region.className = 'm-sr-only';
    region.setAttribute('aria-live', 'polite');
    region.dataset.testid = 'carousel-announcement';
    document.body.appendChild(region);
  }
  return region;
}
// Present and empty from the start: a live region that appears with its
// text already in it is often not read.
if (document.body) carouselAnnouncer();
else document.addEventListener('DOMContentLoaded', carouselAnnouncer);

function announceCarousel(text) {
  carouselAnnouncer().textContent = text;
}

/** Which carousel control had focus, so a re-render can give it back. */
function carouselFocusKey() {
  const el = document.activeElement;
  const section = el?.closest?.('.m-acct-carousel');
  if (!section) return null;
  const family = section.dataset.family;
  for (const attr of ['data-carousel-step', 'data-carousel-go', 'data-account-open', 'data-action']) {
    if (el.hasAttribute(attr)) {
      const extra = attr === 'data-action' ? `[data-provider="${CSS.escape(el.dataset.provider || '')}"]` : '';
      return {family, selector: `[${attr}="${CSS.escape(el.getAttribute(attr))}"]${extra}`};
    }
  }
  return {family, selector: '.m-acct-position'};
}

function restoreCarouselFocus(key) {
  if (!key) return;
  const section = document.querySelector(`.m-acct-carousel[data-family="${CSS.escape(key.family)}"]`);
  if (!section) return;
  let target = [...section.querySelectorAll(key.selector)].find(el => !el.closest('[hidden]') && !el.disabled);
  if (!target) target = section.querySelector('.m-acct-position');
  target?.focus({preventScroll: true});
}

function wireCarousels(root) {
  root.querySelectorAll('.m-acct-carousel').forEach(section => {
    const provider = section.dataset.family;
    const accounts = (dashboard?.providers || []).filter(p => String(p.provider || p.id).toLowerCase() === provider);
    const go = (page) => {
      const target = Math.max(0, Math.min(accounts.length, page));
      if (target === current() && page !== target) return;  // already at an end
      accountCarouselPage.set(provider, target === 0 ? '' : accounts[target - 1].id);
      // renderUsage gives focus back to the control that was used.
      renderUsage(dashboard?.providers || []);
      const name = providerLabel(provider);
      announceCarousel(target === 0
        ? `${name} overview, ${accounts.length} accounts`
        : `${name} account ${target} of ${accounts.length}, ${accountName(accounts[target - 1])}`);
    };
    // Opening details inside a page can grow it; re-measure so the stable
    // height stays the tallest page.
    section.querySelectorAll('details').forEach(d => d.addEventListener('toggle', () => fixCarouselHeights(section)));
    const current = () => {
      const id = accountCarouselPage.get(provider) || '';
      const index = accounts.findIndex(a => a.id === id);
      return index >= 0 ? index + 1 : 0;
    };
    section.querySelectorAll('[data-carousel-go]').forEach(b => b.addEventListener('click', () => go(Number(b.dataset.carouselGo))));
    section.querySelectorAll('[data-carousel-step]').forEach(b => b.addEventListener('click', () => go(current() + Number(b.dataset.carouselStep))));
    section.querySelectorAll('[data-account-open]').forEach(b => b.addEventListener('click', () => {
      go(accounts.findIndex(a => a.id === b.dataset.accountOpen) + 1);
    }));
    section.addEventListener('keydown', (event) => {
      if (event.target.closest('input, textarea, select')) return;
      if (event.key === 'ArrowRight') { event.preventDefault(); go(current() + 1); }
      else if (event.key === 'ArrowLeft') { event.preventDefault(); go(current() - 1); }
      else if (event.key === 'Escape' && current() > 0) { event.preventDefault(); go(0); }
    });
    // Horizontal swipe on the pages; vertical scrolling is left alone.
    const pagesEl = section.querySelector('.m-acct-pages');
    let start = null;
    pagesEl.addEventListener('touchstart', (e) => { const t = e.touches[0]; start = {x: t.clientX, y: t.clientY}; }, {passive: true});
    pagesEl.addEventListener('touchend', (e) => {
      if (!start) return;
      const t = e.changedTouches[0];
      const dx = t.clientX - start.x, dy = t.clientY - start.y;
      start = null;
      if (Math.abs(dx) > 48 && Math.abs(dx) > Math.abs(dy) * 1.5) go(current() + (dx < 0 ? 1 : -1));
    }, {passive: true});
  });
}

function renderUsage(providers) {
  const list = $('#m-usage-list');
  const cursor = dashboard?.cursor_usage || null;
  cursorRenderedStale = cursor ? cursorStale(cursor) : null;
  if (!providers || !providers.length) {
    list.innerHTML = '<p class="m-empty">No providers configured.</p>' + renderCursorUsage(cursor);
    return;
  }
  if (!usageInitialized) {
    openProviderIDs = new Set(providers.map(provider => provider.id));
    usageInitialized = true;
  }
  const focusKey = carouselFocusKey();
  // A <details> fires "toggle" asynchronously, so a live update right after
  // a tap could re-render before it ran; read the open lists from the page.
  list.querySelectorAll('[data-banked-resets-toggle]').forEach(el => {
    if (el.open) openBankedResetIDs.add(el.dataset.bankedResetsToggle);
    else openBankedResetIDs.delete(el.dataset.bankedResetsToggle);
  });
  list.innerHTML = usageGroups(providers)
    .map(group => group.kind === 'family' ? renderFamily(group) : renderUsageProvider(group.item))
    .join('') + renderCursorUsage(cursor);
  fixCarouselHeights(list);
  wireCarousels(list);
  restoreCarouselFocus(focusKey);
  // Wire provider toggle
  list.querySelectorAll('[data-provider-toggle]').forEach(btn => {
    btn.addEventListener('click', () => {
      const id = btn.dataset.providerToggle;
      if (openProviderIDs.has(id)) openProviderIDs.delete(id);
      else openProviderIDs.add(id);
      renderUsage(dashboard?.providers || []);
    });
  });
  // Re-renders replace the markup, so remember which reset lists are open.
  list.querySelectorAll('[data-banked-resets-toggle]').forEach(el => {
    el.addEventListener('toggle', () => {
      if (el.open) openBankedResetIDs.add(el.dataset.bankedResetsToggle);
      else openBankedResetIDs.delete(el.dataset.bankedResetsToggle);
    });
  });
  // Wire actions in detail panels
  list.querySelectorAll('[data-action]').forEach(btn => wireProviderAction(btn));
}

function wireProviderAction(btn) {
  const action = btn.dataset.action, providerID = btn.dataset.provider;
  btn.addEventListener('click', async () => {
    if (action === 'view-queue') {
      selectedQueueProvider = providerID;
      switchTab('queue');
      return;
    }
    if (action === 'pause-provider' || action === 'resume-provider') {
      const control = action === 'pause-provider' ? 'pause' : 'resume';
      btn.disabled = true;
      try {
        await apiFetch(`/v1/providers/${encodeURIComponent(providerID)}/${control}`, {method: 'POST', body: '{}'});
        await refreshDashboard();
      } catch (err) {
        showError(`Could not ${control} provider: ${err.message}`);
        btn.disabled = false;
      }
      return;
    }
    if (action === 'refresh-usage') {
      btn.disabled = true;
      try {
        await apiFetch(`/v1/providers/${encodeURIComponent(providerID)}/refresh`, {method: 'POST', body: '{}'});
        await refreshDashboard();
      } catch (err) {
        showError(`Could not refresh usage: ${err.message}`);
        btn.disabled = false;
      }
    }
  });
}

// ── Queue tab ─────────────────────────────────────────────────────────────────
function renderQueueSelector(providers) {
  const sel = $('#m-queue-provider');
  const prev = sel.value;
  sel.innerHTML = (providers || []).map(p =>
    `<option value="${esc(p.id)}">${esc(p.id)} · ${esc(isAPICredits(p.provider) ? providerLabel(String(p.provider).toLowerCase()) : p.provider)}</option>`
  ).join('');
  // Restore or set initial selection
  if (prev && providers.some(p => p.id === prev)) {
    sel.value = prev;
  } else if (selectedQueueProvider && providers.some(p => p.id === selectedQueueProvider)) {
    sel.value = selectedQueueProvider;
  }
  selectedQueueProvider = sel.value;
}

async function loadCandidates(providerID) {
  $('#m-snapshot-meta').textContent = 'Loading…';
  $('#m-candidates-list').innerHTML = '';
  $('#m-next-up').hidden = true;
  $('#m-queue-empty').hidden = true;
  try {
    const data = await apiFetch(`/v1/providers/${encodeURIComponent(providerID)}/candidates`);
    candidatesCache.set(providerID, data);
    renderCandidates(data, providerID);
  } catch (err) {
    $('#m-snapshot-meta').textContent = `Error: ${err.message}`;
    $('#m-snapshot-meta').className = 'm-snapshot-meta stale';
  }
}

function renderCandidates(data, providerID) {
  const snapshotAt = data.snapshot_observed_at;
  const stale = Boolean(data.snapshot_stale);
  const ready = data.dispatch_available && !stale;
  const metaEl = $('#m-snapshot-meta');
  metaEl.className = `m-snapshot-meta${stale ? ' stale' : ''}`;
  if (snapshotAt) {
    metaEl.textContent = `Snapshot ${relative(snapshotAt)}${stale ? ' · stale' : ''}${ready ? '' : ` · ${data.provider_reason || 'not ready'}`}`;
  } else {
    metaEl.textContent = data.provider_reason || 'No snapshot';
  }

  const candidates = data.candidates || [];
  const selectedID = data.selected_task_id;
  const readyCount = candidates.filter(candidate => candidate.eligible).length;
  const blockedCount = candidates.length - readyCount;

  // Next Up banner
  const nextUp = $('#m-next-up');
  if (ready && selectedID) {
    const task = candidates.find(c => c.task_id === selectedID);
    nextUp.hidden = false;
    nextUp.innerHTML = `<div class="m-next-up-banner" data-testid="next-up">
      <div>
        <strong>${esc(task?.name || selectedID)}</strong>
        <span>Next up · P${task?.priority ?? '—'} · ${readyCount} ready · ${blockedCount} blocked</span>
      </div>
      <button class="m-btn primary" type="button"
              data-action="run-now" data-provider="${esc(providerID)}" data-task="${esc(selectedID)}"
              data-task-name="${esc(task?.name || selectedID)}"
              aria-label="Dispatch ${esc(task?.name || selectedID)}">Run</button>
    </div>`;
    nextUp.querySelector('[data-action="run-now"]').addEventListener('click', openRunConfirm);
  } else {
    nextUp.hidden = true;
  }

  if (!candidates.length) {
    $('#m-candidates-list').innerHTML = '';
    $('#m-queue-empty').hidden = false;
    return;
  }
  $('#m-queue-empty').hidden = true;

  $('#m-candidates-list').innerHTML = candidates.map(c => {
    const eligible = c.eligible;
    const cardClass = `m-candidate-card${eligible ? ' eligible' : ''}`;
    const reasonClass = `m-candidate-reason${eligible ? ' eligible' : ''}`;
    const reason = eligible
      ? (ready ? 'Eligible - will dispatch next' : `Eligible (provider not ready: ${data.provider_reason || 'unknown'})`)
      : (c.reason || 'Not eligible');
    return `<div class="${esc(cardClass)}" data-testid="candidate-${esc(c.task_id)}">
      <div class="m-candidate-header">
        <span class="m-candidate-priority">P${c.priority}</span>
        <div>
          <div class="m-candidate-name">${esc(c.name)}</div>
          <div class="m-candidate-sub">${esc(c.task_id)}</div>
        </div>
        <button class="m-btn candidate-run ${eligible ? 'primary' : 'muted'}" type="button"
                data-action="candidate-run"
                data-provider="${esc(providerID)}"
                data-task="${esc(c.task_id)}"
                data-task-name="${esc(c.name)}"
                aria-label="Dispatch ${esc(c.name)}">Run</button>
        <button class="m-btn m-overflow-button" type="button"
                data-action="candidate-overflow"
                data-provider="${esc(providerID)}"
                data-task="${esc(c.task_id)}"
                data-task-name="${esc(c.name)}"
                data-eligible="${eligible}"
                aria-label="Actions for ${esc(c.name)}"
                title="More actions">⋯</button>
      </div>
      <div class="${esc(reasonClass)}" data-testid="candidate-reason-${esc(c.task_id)}">${esc(reason)}</div>
    </div>`;
  }).join('');

  $('#m-candidates-list').querySelectorAll('[data-action="candidate-run"]').forEach(btn => {
    btn.addEventListener('click', openRunConfirm);
  });
  $('#m-candidates-list').querySelectorAll('[data-action="candidate-overflow"]').forEach(btn => {
    btn.addEventListener('click', () => openCandidateOverflow(btn));
  });
}

function openRunConfirm(event) {
  const btn = event.currentTarget;
  const providerID = btn.dataset.provider;
  const taskID = btn.dataset.task;
  const taskName = btn.dataset.taskName;
  confirmPending = {providerID, taskID, taskName};

  const provider = providerMap.get(providerID);
  $('#m-run-confirm-title').textContent = `Run "${taskName}"?`;
  $('#m-run-confirm-body').textContent = `Provider: ${providerID}`;
  $('#m-run-confirm').hidden = false;
}

function openCandidateOverflow(btn) {
  const providerID = btn.dataset.provider;
  const taskID = btn.dataset.task;
  const taskName = btn.dataset.taskName;
  const eligible = btn.dataset.eligible === 'true';

  openActionSheet(taskName, [
    eligible ? {label: 'Run now', action: () => {
      closeActionSheet();
      // simulate click via confirmPending
      confirmPending = {providerID, taskID, taskName};
      const body = `Provider: ${providerID}`;
      $('#m-run-confirm-title').textContent = `Run "${taskName}"?`;
      $('#m-run-confirm-body').textContent = body;
      $('#m-run-confirm').hidden = false;
    }} : null,
    {label: 'Enable', action: async () => { closeActionSheet(); await taskControl(taskID, 'enable'); }},
    {label: 'Disable', action: async () => { closeActionSheet(); await taskControl(taskID, 'disable'); }},
    {label: 'Retry', action: async () => { closeActionSheet(); await taskControl(taskID, 'retry'); }},
    {label: 'Cancel', cancel: true, action: closeActionSheet},
  ].filter(Boolean));
}

async function taskControl(taskID, control) {
  try {
    await apiFetch(`/v1/tasks/${encodeURIComponent(taskID)}/${control}`, {method: 'POST', body: '{}'});
    await refreshDashboard();
    if (selectedQueueProvider) await loadCandidates(selectedQueueProvider);
  } catch (err) {
    showError(`Could not ${control} task: ${err.message}`);
  }
}

function openActionSheet(label, items) {
  const sheet = $('#m-action-sheet');
  $('#m-action-sheet-title').textContent = label;
  const btns = document.createElement('div');
  items.forEach(item => {
    const b = document.createElement('button');
    b.type = 'button';
    b.textContent = item.label;
    if (item.cancel) b.className = 'cancel';
    if (item.danger) b.className = 'danger';
    b.addEventListener('click', item.action);
    btns.appendChild(b);
  });
  $('#m-action-sheet-buttons').innerHTML = '';
  $('#m-action-sheet-buttons').appendChild(btns);
  sheet.hidden = false;
  actionSheetCloser = closeActionSheet;
  sheet.addEventListener('click', handleActionSheetBackdrop);
}

function handleActionSheetBackdrop(e) {
  if (e.target === $('#m-action-sheet')) closeActionSheet();
}

function closeActionSheet() {
  const sheet = $('#m-action-sheet');
  sheet.hidden = true;
  sheet.removeEventListener('click', handleActionSheetBackdrop);
  actionSheetCloser = null;
}

// ── Runs tab ──────────────────────────────────────────────────────────────────
function runStatusLabel(run, stateOnly = false) {
  return run.outcome === 'waiting_for_capacity' ? 'Paused for quota' : title(stateOnly ? run.state : run.outcome || run.state);
}
function runStatusClass(run) {
  return run.outcome === 'waiting_for_capacity' ? 'wait' : run.state;
}
function renderRuns(runs, unread) {
  unreadRuns = unread || 0;
  const badge = $('#m-runs-badge');
  badge.hidden = unreadRuns === 0;
  badge.textContent = unreadRuns > 99 ? '99+' : String(unreadRuns);
  badge.setAttribute('aria-label', `${unreadRuns} unread runs`);

  const list = $('#m-runs-list');
  const empty = $('#m-runs-empty');

  if (!runs || !runs.length) {
    list.innerHTML = '';
    empty.hidden = false;
    return;
  }
  empty.hidden = true;
  list.innerHTML = runs.map(run => {
    const isUnread = (run.state === 'completed' || run.state === 'failed') && !run.activity_read_at;
    const taskName = taskNames.get(run.task_id) || run.task_id;
    const route = [run.actual_provider || run.provider_account_id, run.actual_model].filter(Boolean).join(' · ');
    const desc = run.summary || run.error || runStatusLabel(run);
    return `<button class="m-run-item${isUnread ? ' unread' : ''}" type="button"
                    data-run="${esc(run.id)}" data-testid="run-item-${esc(run.id)}"
                    aria-label="View run: ${esc(taskName)}">
      <span class="m-run-dot ${esc(runStatusClass(run))}${isUnread ? ' unread-glow' : ''}" aria-hidden="true"></span>
      <span class="m-run-body">
        <span class="m-run-name">${esc(taskName)}</span>
        <span class="m-run-desc">${esc(desc)}</span>
        <span class="m-run-meta">${esc(route)} · ${esc(runStatusLabel(run))}</span>
      </span>
      <time class="m-run-time">${esc(relative(run.completed_at || run.started_at))}</time>
    </button>`;
  }).join('');

  list.querySelectorAll('[data-run]').forEach(btn =>
    btn.addEventListener('click', () => openRunDetail(btn.dataset.run))
  );
}

async function openRunDetail(runID) {
  currentRunID = runID;
  mobileBriefing.visibilityChanged();
  let run = (dashboard?.runs || []).find(r => r.id === runID) || digestSnapshot?.runs?.find(r => r.id === runID);
  const taskName = run ? (run.task_name || taskNames.get(run.task_id) || run.task_id) : runID;

  // Show detail panel over list
  $('#m-run-detail').classList.add('visible');
  $('#m-runs-list').classList.add('m-runs-obscured');
  $('#m-runs-empty').classList.add('m-runs-obscured');
  $('#m-run-detail-title').textContent = taskName;

  const body = $('#m-run-detail-body');
  body.innerHTML = '<p class="m-inline-muted">Loading…</p>';
  if (!run) {
    try {
      run = await apiFetch(`/v1/runs/${encodeURIComponent(runID)}`);
      if (currentRunID !== runID) return;
      $('#m-run-detail-title').textContent = run.task_name || taskNames.get(run.task_id) || run.task_id || runID;
    } catch (err) {
      if (err.status === 401) handleExpiredSession();
      if (currentRunID === runID) body.textContent = `Could not load run data: ${err.message}`;
      return;
    }
  }

  // Mark read — only for runs that are actually still unread, so reopening an
  // already-read run can't decrement the badge for other genuinely unread runs.
  if (run && !run.activity_read_at && (run.state === 'completed' || run.state === 'failed')) {
    try {
      await apiFetch(`/v1/runs/${encodeURIComponent(runID)}/read`, {method: 'POST'});
      // Update unread count locally
      if (dashboard) {
        const r = dashboard.runs.find(x => x.id === runID);
        if (r) r.activity_read_at = new Date().toISOString();
        dashboard.unread_runs = Math.max(0, (dashboard.unread_runs || 0) - 1);
        renderRuns(dashboard.runs, dashboard.unread_runs);
      }
    } catch (_) {}
  }

  // Load events
  try {
    const [events, logs] = await Promise.all([
      apiFetch(`/v1/runs/${encodeURIComponent(runID)}/events`).catch(() => []),
      apiFetch(`/v1/runs/${encodeURIComponent(runID)}/logs?stream=stderr`).catch(() => null),
    ]);
    if (currentRunID === runID) renderRunDetail(run, events, logs?.content);
  } catch (err) {
    body.innerHTML = `<p class="m-inline-error">Could not load run data: ${esc(err.message)}</p>`;
  }
}

function renderRunDetail(run, events, stderr) {
  if (!run) {
    $('#m-run-detail-body').innerHTML = '<p class="m-inline-muted">Run not found in current data.</p>';
    return;
  }
  const taskName = taskNames.get(run.task_id) || run.task_id;
  const route = [run.actual_provider || run.provider_account_id, run.actual_model].filter(Boolean).join(' · ');
  const artifacts = (run.artifacts || []).filter(a => /^https?:\/\//i.test(a.url || ''))
    .map(a => `<a class="m-run-artifact" href="${esc(a.url)}" target="_blank" rel="noreferrer">${esc(a.label || title(a.type || 'link'))} ↗</a>`).join('');

  const eventsHTML = Array.isArray(events) && events.length
    ? `<div class="m-run-events"><div class="m-run-events-head">Events</div>${events.map(ev =>
        `<div class="m-run-event"><span class="m-run-event-time">${esc(shortTime(ev.occurred_at || ev.created_at))}</span><span>${esc(ev.type || ev.kind || title(ev.state || 'event'))}${ev.message ? `: ${esc(ev.message)}` : ''}</span></div>`
      ).join('')}</div>`
    : '';

  // stderr — no wrapping, horizontal scroll
  const stderrHTML = stderr
    ? `<div class="m-stderr-wrap"><div class="m-stderr-head">stderr tail</div><pre class="m-stderr-content" data-testid="stderr-content">${esc(stderr)}</pre></div>`
    : '';

  $('#m-run-detail-body').innerHTML = `
    ${run.summary ? `<p class="m-run-summary">${esc(run.summary)}</p>` : ''}
    <div class="m-run-info">${esc(run.id)} · ${esc(runStatusLabel(run, true))} · ${esc(route)}</div>
    <div class="m-run-info">${run.completed_at ? `${run.outcome === 'waiting_for_capacity' ? 'Paused' : 'Completed'} ${esc(shortTime(run.completed_at))}` : `Started ${esc(shortTime(run.started_at))}`}</div>
    ${artifacts ? `<div class="m-run-artifacts">${artifacts}</div>` : ''}
    ${eventsHTML}
    ${stderrHTML}
  `;
}

function closeRunDetail() {
  currentRunID = null;
  mobileBriefing.visibilityChanged();
  $('#m-run-detail').classList.remove('visible');
  $('#m-runs-list').classList.remove('m-runs-obscured');
  $('#m-runs-empty').classList.remove('m-runs-obscured');
}

// ── Inbox tab: follow-ups proposed by finished runs ───────────────────────────
// Each follow-up is a finding (for the person) and an agent prompt (for the
// job). Queue / Snooze / Dismiss are one tap; Review opens both parts. The badge
// is the unread count, which opening the inbox does not clear.
const FU_SEVERITY = {critical: 'Critical', high: 'High', medium: 'Medium', low: 'Low'};
const FU_FILTER_STATES = {open: 'proposed', snoozed: 'snoozed', done: 'queued,dismissed,expired'};
const FU_REFRESH_MS = 15000;
const fu = {
  items: [], summary: null, filter: 'open', loadedFilter: '', settings: null,
  targets: new Map(), // follow-up id → GET /targets response
  lastFetch: 0, lastSummary: 0, listKey: '',
  review: null,       // {id, profileID, saveTimer, saving}
  sheet: null,        // {id, mode: 'queue'|'pick', opener}
  snackTimer: null,
};

async function fuFetch(path, body, method = 'POST') {
  try {
    return await apiFetch(path, body === undefined ? {method} : {
      method, headers: {'Content-Type': 'application/json'}, body: JSON.stringify(body),
    });
  } catch (err) {
    if (err.status === 401) handleExpiredSession();
    throw err;
  }
}
const fuPath = (id, action = '') => `/v1/followups/${encodeURIComponent(id)}${action ? `/${action}` : ''}`;
const fuItem = id => fu.items.find(item => item.id === id);

// "expires in 3 days" once an item is inside the last 20% of its time to live.
// The window is the configured time to live for the item's severity, or the
// span since it was last proposed when the settings are unavailable.
function fuExpiry(item) {
  if (!item.expires_at || item.state !== 'proposed') return '';
  const end = new Date(item.expires_at).getTime(), left = end - Date.now();
  const days = fu.settings?.ttl_days_by_severity?.[item.severity] || fu.settings?.ttl_days;
  const span = days > 0 ? days * 86400000 : end - new Date(item.updated_at || item.created_at).getTime();
  if (left <= 0 || !(span > 0) || left > span * 0.2) return '';
  return `expires ${relative(item.expires_at)}`;
}

function fuSetError(message) {
  const el = $('#m-inbox-error');
  el.textContent = message || '';
  el.hidden = !message;
}

function fuRenderBadge() {
  const unread = fu.summary?.unread || 0;
  const badge = $('#m-inbox-badge');
  badge.hidden = unread === 0;
  badge.textContent = unread > 99 ? '99+' : String(unread);
  badge.setAttribute('aria-label', `${unread} unread follow-up${unread === 1 ? '' : 's'}`);
  $('#m-inbox-read-all').disabled = unread === 0;
  const counts = {open: fu.summary?.open, snoozed: fu.summary?.snoozed};
  document.querySelectorAll('[data-fu-filter]').forEach(chip => {
    const name = chip.dataset.fuFilter, count = counts[name];
    chip.querySelector('span').textContent = `${title(name)}${count ? ` · ${count}` : ''}`;
    chip.setAttribute('aria-pressed', String(name === fu.filter));
  });
}

async function refreshFollowupSummary() {
  fu.lastSummary = Date.now();
  try {
    fu.summary = await fuFetch('/v1/followups/summary', undefined, 'GET');
    fuRenderBadge();
  } catch (_) { /* the badge keeps its last value */ }
}

async function loadInbox({force = false} = {}) {
  const filter = fu.filter;
  fu.lastFetch = fu.lastSummary = Date.now();
  // Settings shape the cards (expiry hint, require review), so load them first.
  const settings = fu.settings ? null : fuFetch('/v1/settings/followups', undefined, 'GET').catch(() => null);
  try {
    const [data, loaded] = await Promise.all([fuFetch(`/v1/followups?state=${FU_FILTER_STATES[filter]}`, undefined, 'GET'), settings]);
    if (loaded) fu.settings = loaded;
    if (filter !== fu.filter) return;  // the filter changed while loading
    fu.items = data.items || [];
    fu.summary = data.summary || fu.summary;
    fuRenderBadge();
    fuSetError('');
    // A periodic refresh leaves an unchanged list alone, so focus and scroll stay put.
    const key = JSON.stringify(fu.items);
    if (force || key !== fu.listKey || fu.loadedFilter !== filter) renderInbox();
    fu.listKey = key;
    fu.loadedFilter = filter;
  } catch (err) {
    if (err.status !== 401) fuSetError(`Could not load follow-ups: ${err.message}`);
  }
}

// Follows the dashboard's own refresh cadence (each stream update), at most
// once per FU_REFRESH_MS: the list while the Inbox is showing, else the badge.
function refreshFollowupsOnTick() {
  const now = Date.now();
  if (activeTab === 'inbox') {
    if (now - fu.lastFetch >= FU_REFRESH_MS && !fu.review) loadInbox();
  } else if (now - fu.lastSummary >= FU_REFRESH_MS) {
    refreshFollowupSummary();
  }
}

function fuGroups(items) {
  const groups = new Map();
  for (const item of items) {
    if (!groups.has(item.run_id)) groups.set(item.run_id, {run: item.run_id, task: item.task_name || item.task_id, at: item.created_at, items: []});
    groups.get(item.run_id).items.push(item);
  }
  return [...groups.values()];
}
const fuOrdered = () => fuGroups(fu.items).flatMap(group => group.items);

function fuDoneLabel(item) {
  if (item.state === 'queued') return 'Queued';
  if (item.state === 'dismissed') return `Dismissed${item.dismissed_reason ? ` · ${item.dismissed_reason}` : ''}`;
  return title(item.state);
}

function renderFollowupCard(item) {
  const sev = FU_SEVERITY[item.severity] ? item.severity : 'low';
  const open = item.state === 'proposed' || item.state === 'snoozed';
  const unread = item.state === 'proposed' && !item.read;
  const expiry = fuExpiry(item);
  const reviewOnly = Boolean(fu.settings?.require_review);
  const status = item.state === 'snoozed'
    ? `<span class="m-fu-status">Snoozed until ${esc(shortTime(item.snoozed_until))}</span>`
    : !open ? `<span class="m-fu-status">${esc(fuDoneLabel(item))}</span>` : '';
  const queue = reviewOnly
    ? `<button class="m-btn primary m-fu-queue" type="button" data-fu-review>Review</button>`
    : `<span class="m-fu-split"><button class="m-btn primary m-fu-queue" type="button" data-fu-queue>Queue</button><button class="m-btn primary m-fu-caret" type="button" data-fu-account aria-label="Choose account" aria-haspopup="dialog"><span aria-hidden="true">&#9662;</span></button></span>`;
  const actions = open
    ? `<div class="m-fu-acts">${queue}${item.state === 'proposed' ? '<button class="m-btn" type="button" data-fu-snooze>Snooze</button>' : ''}<button class="m-btn muted" type="button" data-fu-dismiss>Dismiss</button></div>`
    : (item.state === 'dismissed' || item.state === 'expired')
      ? '<div class="m-fu-acts done"><button class="m-btn" type="button" data-fu-restore>Restore</button></div>' : '';
  return `<article class="m-fu-card sev-${sev}${unread ? ' unread' : ''}" data-fu-id="${esc(item.id)}" data-testid="followup-${esc(item.id)}">
    <div class="m-fu-src"><span class="m-fu-sev ${sev}">${esc(FU_SEVERITY[sev])}</span></div>
    <h3 class="m-fu-title"><button type="button" data-fu-review aria-label="Review ${esc(item.title)}">${esc(item.title)}</button></h3>
    <p class="m-fu-summary">${esc(item.finding?.summary || '')}${expiry ? ` <span class="m-fu-expiry">${esc(expiry)}</span>` : ''}${item.seen_count > 1 ? ` <span class="m-fu-seen">seen ${item.seen_count}×</span>` : ''}</p>
    ${status}
    ${actions}
  </article>`;
}

function renderInbox() {
  const list = $('#m-inbox-list');
  const empty = !fu.items.length;
  $('#m-inbox-empty').hidden = !empty;
  $('#m-inbox-empty-title').textContent = fu.filter === 'open' ? 'Nothing to decide' : fu.filter === 'snoozed' ? 'Nothing snoozed' : 'Nothing done yet';
  $('#m-inbox-empty-text').textContent = fu.filter === 'open'
    ? 'Follow-ups from your audit jobs show up here.'
    : fu.filter === 'snoozed' ? 'Snoozed follow-ups come back unread when the snooze ends.' : 'Queued, dismissed and expired follow-ups show up here.';
  list.innerHTML = fuGroups(fu.items).map(group => `<section class="m-fu-group" aria-label="${esc(group.task)}">
    <div class="m-fu-group-head"><span>${esc(group.task)}</span><small>${esc(group.items.length)} · ${esc(relative(group.at))}</small></div>
    ${group.items.map(renderFollowupCard).join('')}
  </section>`).join('');
  list.querySelectorAll('.m-fu-card').forEach(card => {
    const id = card.dataset.fuId;
    const on = (sel, fn) => card.querySelectorAll(sel).forEach(btn => btn.addEventListener('click', event => {
      if (card.dataset.swiped) { delete card.dataset.swiped; return; }
      fn(event.currentTarget);
    }));
    on('[data-fu-queue]', () => queueFollowup(id));
    on('[data-fu-account]', btn => openFollowupSheet(id, 'queue', btn));
    on('[data-fu-snooze]', () => openSnoozeSheet(id));
    on('[data-fu-dismiss]', () => dismissFollowup(id));
    on('[data-fu-restore]', () => restoreFollowup(id));
    on('[data-fu-review]', () => openFollowupReview(id));
    if (card.querySelector('[data-fu-dismiss]')) wireFollowupSwipe(card, id);
  });
}

// Swipe right to queue (on the default account), left to dismiss. The
// buttons do the same; the swipe is a shortcut and leaves vertical scroll alone.
function wireFollowupSwipe(card, id) {
  const canQueue = Boolean(card.querySelector('[data-fu-queue]'));
  let start = null, dx = 0, horizontal = null;
  const reset = () => { card.style.transform = ''; card.classList.remove('swiping', 'swipe-queue', 'swipe-dismiss'); };
  card.addEventListener('touchstart', e => {
    const t = e.touches[0];
    start = {x: t.clientX, y: t.clientY}; dx = 0; horizontal = null;
  }, {passive: true});
  card.addEventListener('touchmove', e => {
    if (!start) return;
    const t = e.touches[0], mx = t.clientX - start.x, my = t.clientY - start.y;
    if (horizontal === null && Math.abs(mx) + Math.abs(my) > 8) horizontal = Math.abs(mx) > Math.abs(my) * 1.5;
    if (!horizontal) return;
    e.preventDefault();
    dx = mx > 0 && !canQueue ? 0 : mx;
    card.classList.add('swiping');
    card.classList.toggle('swipe-queue', dx > 0);
    card.classList.toggle('swipe-dismiss', dx < 0);
    card.style.transform = `translateX(${dx}px)`;
  }, {passive: false});
  card.addEventListener('touchend', () => {
    if (!start) return;
    start = null;
    if (!horizontal) return;
    card.dataset.swiped = '1';
    setTimeout(() => delete card.dataset.swiped, 400);
    const threshold = Math.min(120, card.offsetWidth * 0.3);
    if (dx > threshold) queueFollowup(id);
    else if (dx < -threshold) dismissFollowup(id);
    else reset();
  }, {passive: true});
  card.addEventListener('touchcancel', () => { start = null; reset(); }, {passive: true});
}

function fuRemoveLocally(id) {
  fu.items = fu.items.filter(item => item.id !== id);
  renderInbox();
}

async function fuAct(id, action, body, done, onError) {
  let result;
  fuSetError('');
  try {
    result = await fuFetch(fuPath(id, action), body);
    await done?.(result);
  } catch (err) {
    if (onError) { onError(err); return; }
    if (err.status === 401) return;
    if (err.status === 409 && action === 'queue' && /review required/i.test(err.message) && !body?.reviewed) {
      // Review became required since the settings were loaded: open the review instead.
      fu.settings = null;
      await loadInbox({force: true});
      await openFollowupReview(id);
      fuSetReviewError('Review is required before queueing. Read the prompt, then queue it here.');
      return;
    }
    fuSetError(err.status === 409 ? 'That follow-up was already handled elsewhere. The inbox is up to date.' : `Could not ${action} the follow-up: ${err.message}`);
  }
  await loadInbox({force: true});
  return result;
}

function fuProfileLabel(id, profileID) {
  const target = (fu.targets.get(id)?.targets || []).find(t => t.profile_id === profileID);
  return target ? (target.account_label || target.account_id) : profileID;
}

async function fuTargets(id) {
  if (!fu.targets.has(id)) fu.targets.set(id, await fuFetch(fuPath(id, 'targets'), undefined, 'GET'));
  return fu.targets.get(id);
}

async function queueFollowup(id, options = {}) {
  const body = {};
  if (options.profileID) body.profile_id = options.profileID;
  if (options.prompt !== undefined) body.prompt = options.prompt;
  if (options.note) body.note = options.note;
  if (options.reviewed) body.reviewed = true;
  return fuAct(id, 'queue', body, async result => {
    fuRemoveLocally(id);
    const profile = result.followup?.queued_profile_id || body.profile_id;
    if (profile && !fu.targets.has(id)) await fuTargets(id).catch(() => null);
    const routes = result.task?.fallback_execution_profile_ids || [];
    const where = routes.length ? ` · any of ${routes.length + 1} profiles` : profile ? ` on ${fuProfileLabel(id, profile)}` : '';
    showSnackbar(`Queued${where}${result.dispatch_error ? " · couldn't start now" : ''}`, () => fuAct(id, 'undo', undefined, () => showSnackbar('Back in the inbox')));
  }, options.onError);
}

async function dismissFollowup(id) {
  await fuAct(id, 'dismiss', {}, () => {
    fuRemoveLocally(id);
    showSnackbar('Dismissed', () => fuAct(id, 'restore', undefined, () => showSnackbar('Back in the inbox')));
  });
}

async function restoreFollowup(id) {
  await fuAct(id, 'restore', undefined, () => { fuRemoveLocally(id); showSnackbar('Back in the inbox'); });
}

function openSnoozeSheet(id) {
  const item = fuItem(id);
  const snooze = (span, label) => ({label, action: async () => {
    closeActionSheet();
    await fuAct(id, 'snooze', {for: span}, () => { fuRemoveLocally(id); showSnackbar(`Snoozed for ${label}`); });
  }});
  openActionSheet(`Snooze · ${item?.title || ''}`, [
    snooze('1d', '1 day'), snooze('3d', '3 days'), snooze('7d', '1 week'),
    {label: 'Cancel', cancel: true, action: closeActionSheet},
  ]);
  $('#m-action-sheet-buttons button')?.focus();
}

async function markAllFollowupsRead() {
  const btn = $('#m-inbox-read-all');
  btn.disabled = true;
  try {
    fu.summary = await fuFetch('/v1/followups/read', {all: true});
    fu.items.forEach(item => { item.read = true; });
    renderInbox();
    fuRenderBadge();
  } catch (err) {
    if (err.status !== 401) fuSetError(`Could not mark follow-ups read: ${err.message}`);
    fuRenderBadge();
  }
}

// ── Snackbar (undo) ──
function showSnackbar(text, undo) {
  const bar = $('#m-snackbar'), btn = $('#m-snackbar-undo');
  clearTimeout(fu.snackTimer);
  $('#m-snackbar-text').textContent = text;
  btn.hidden = !undo;
  btn.onclick = undo ? () => { hideSnackbar(); undo(); } : null;
  bar.hidden = false;
  fu.snackDelay = undo ? 8000 : 4000;
  startSnackTimer();
}
// The snackbar waits while it is touched, hovered or focused.
function startSnackTimer() {
  const bar = $('#m-snackbar');
  clearTimeout(fu.snackTimer);
  // Touch browsers can retain :hover after a finger is lifted. Only a
  // hover-capable device should keep the timer paused for that CSS state.
  const hovered = matchMedia('(any-hover: hover)').matches && bar.matches(':hover');
  if (bar.hidden || fu.snackTouching || hovered || bar.contains(document.activeElement)) return;
  fu.snackTimer = setTimeout(hideSnackbar, fu.snackDelay || 4000);
}
function hideSnackbar() {
  clearTimeout(fu.snackTimer);
  $('#m-snackbar').hidden = true;
}

// ── Account sheet ──
// mode 'queue' queues on the chosen account; mode 'pick' only chooses it for
// the review screen's Queue button.
function fuDefaultName(targets) {
  const t = targets.default_target;
  if (!t || t === 'any') return 'Any account with surplus';
  if (t === 'source') return 'Same account as the source run';
  return 'Default account';
}

// The default can remain eligible across several profiles; it is not a promise
// that its preferred account will run the job immediately.
function fuDefaultRouteLabel(id, targets) {
  if (!targets) return '';
  if (targets.default_error) return targets.default_error;
  if (targets.fallback_profile_ids?.length) return `any of ${targets.fallback_profile_ids.length + 1} profiles`;
  return targets.default_profile_id ? fuProfileLabel(id, targets.default_profile_id) : 'no account available';
}

function fuTargetState(target) {
  if (!target.available) return {text: target.reason || 'unavailable', tone: 'muted'};
  if (!target.known) return {text: 'usage unknown', tone: 'muted'};
  const left = pct(target.weekly_remaining);
  return {text: `${left}% left`, tone: left >= 50 ? 'ok' : left >= 20 ? 'warn' : 'danger'};
}

async function openFollowupSheet(id, mode, opener) {
  const item = fuItem(id) || (fu.review?.item?.id === id ? fu.review.item : null);
  fu.sheet = {id, mode, opener};
  $('#m-fu-sheet-sub').textContent = item?.title || '';
  $('#m-fu-sheet-ok').textContent = mode === 'pick' ? 'Use this account' : 'Queue job';
  const options = $('#m-fu-sheet-options');
  options.innerHTML = '<p class="m-inline-muted">Loading accounts…</p>';
  $('#m-fu-sheet').hidden = false;
  let targets;
  try {
    targets = await fuTargets(id);
  } catch (err) {
    options.innerHTML = `<p class="m-inline-error">Could not load accounts: ${esc(err.message)}</p>`;
    return;
  }
  if (fu.sheet?.id !== id) return;
  const current = mode === 'pick' ? (fu.review?.profileID || '') : '';
  const row = (value, name, sub, state, disabled, checked) => `<label class="m-fu-option${disabled ? ' disabled' : ''}">
      <input type="radio" name="m-fu-target" value="${esc(value)}"${disabled ? ' disabled' : ''}${checked ? ' checked' : ''}>
      <span class="m-fu-option-name"><b>${esc(name)}</b>${sub ? `<small>${esc(sub)}</small>` : ''}</span>
      ${state ? `<span class="m-fu-option-state ${esc(state.tone)}">${esc(state.text)}</span>` : ''}
    </label>`;
  options.innerHTML = [
    row('', fuDefaultName(targets), fuDefaultRouteLabel(id, targets),
      null, !targets.default_profile_id, !current),
    ...(targets.targets || []).map(t => row(t.profile_id, t.account_label || t.account_id,
      t.source ? 'source run' : '', fuTargetState(t), !t.available, current === t.profile_id)),
  ].join('');
  if (!options.querySelector('input:checked')) options.querySelector('input:not(:disabled)')?.click();
  $('#m-fu-sheet-ok').disabled = !options.querySelector('input:checked');
  options.querySelectorAll('input').forEach(input => input.addEventListener('change', () => { $('#m-fu-sheet-ok').disabled = false; }));
  (options.querySelector('input:checked') || $('#m-fu-sheet-cancel')).focus();
}

function closeFollowupSheet() {
  const opener = fu.sheet?.opener;
  fu.sheet = null;
  $('#m-fu-sheet').hidden = true;
  if (opener?.isConnected) opener.focus();
}

async function confirmFollowupSheet() {
  if (!fu.sheet) return;
  const {id, mode} = fu.sheet;
  const choice = $('#m-fu-sheet-options input:checked');
  if (!choice) return;
  const profileID = choice.value;
  closeFollowupSheet();
  if (mode === 'pick') {
    if (fu.review?.id === id) { fu.review.profileID = profileID; renderReviewQueueLabel(); }
    return;
  }
  await queueFollowup(id, {profileID});
}

// ── Review screen ──
async function openFollowupReview(id) {
  const item = fuItem(id);
  if (!item) return;
  if (fu.review?.busy) return;
  const review = fu.review = {id, item, profileID: '', saveTimer: null, editVersion: 0, opener: document.activeElement};
  const order = fuOrdered();
  $('#m-fu-review-pos').textContent = `${order.findIndex(x => x.id === id) + 1} of ${order.length}`;
  $('#m-fu-note').value = '';
  renderReview(item);
  fuSetReviewError('');
  selectReviewTab('finding');
  $('#m-fu-review').hidden = false;
  document.body.classList.add('m-fu-reviewing');
  $('#m-fu-review-back').focus();
  const open = item.state === 'proposed' || item.state === 'snoozed';
  $('#m-fu-review-queue').disabled = $('#m-fu-review-account').disabled = !open;
  setReviewBusy(false);
  try {
    const fresh = await fuFetch(fuPath(id), undefined, 'GET');
    if (fu.review === review && !review.editVersion && !review.busy) { review.item = fresh; renderReview(fresh); }
  } catch (_) { /* the list copy is shown */ }
  if (open) await fuTargets(id).catch(() => null);
  if (fu.review === review) renderReviewQueueLabel();
}

function renderReview(item) {
  const sev = FU_SEVERITY[item.severity] ? item.severity : 'low';
  const sevEl = $('#m-fu-review-sev');
  sevEl.className = `m-fu-sev ${sev}`;
  sevEl.textContent = FU_SEVERITY[sev];
  $('#m-fu-review-title').textContent = item.title;
  $('#m-fu-review-read').hidden = item.read || item.state !== 'proposed';
  const finding = item.finding || {};
  const evidence = (finding.evidence || []).map(line => `<li>${esc(line)}</li>`).join('');
  const report = /^https:\/\//i.test(item.report_url || '')
    ? `<a class="m-run-artifact" href="${esc(item.report_url)}" target="_blank" rel="noopener noreferrer">Full report ↗</a>` : '';
  const facts = [item.kind && title(item.kind), item.size && `${item.size} job`, item.repository].filter(Boolean).join(' · ');
  const expiry = fuExpiry(item);
  $('#m-fu-finding').innerHTML = `
    <p class="m-fu-finding-summary">${esc(finding.summary || '')}</p>
    ${evidence ? `<div class="m-run-events-head">Evidence</div><ul class="m-fu-evidence">${evidence}</ul>` : ''}
    ${finding.impact ? `<div class="m-run-events-head">Impact</div><p class="m-fu-impact">${esc(finding.impact)}</p>` : ''}
    <div class="m-run-info">${esc(item.task_name || item.task_id)} · ${esc(relative(item.created_at))}${item.seen_count > 1 ? ` · seen ${esc(item.seen_count)}×` : ''}</div>
    ${facts ? `<div class="m-run-info">${esc(facts)}</div>` : ''}
    ${expiry ? `<div class="m-run-info m-fu-expiry-line">${esc(title(expiry.charAt(0)) + expiry.slice(1))}</div>` : ''}
    ${report}`;
  const editor = $('#m-fu-prompt-text');
  if (document.activeElement !== editor) editor.value = item.prompt || item.proposed_prompt || '';
  renderReviewEdited();
}

function fuSetReviewError(message) {
  const el = $('#m-fu-review-error');
  el.textContent = message || '';
  el.hidden = !message;
}

async function markReviewRead() {
  const review = fu.review;
  if (!review || review.busy) return;
  try {
    fu.summary = await fuFetch('/v1/followups/read', {ids: [review.id]});
    review.item.read = true;
    const listed = fuItem(review.id);
    if (listed) listed.read = true;
    fuRenderBadge();
    renderInbox();
    if (fu.review === review) {
      $('#m-fu-review-read').hidden = true;
      if (!review.busy) $('#m-fu-review-back').focus();
    }
  } catch (err) {
    if (fu.review === review && err.status !== 401) fuSetReviewError(`Could not mark it read: ${err.message}`);
  }
}

function renderReviewEdited() {
  const item = fu.review?.item;
  if (!item) return;
  const edited = $('#m-fu-prompt-text').value !== (item.proposed_prompt || '');
  $('#m-fu-review-edited').hidden = !edited;
  $('#m-fu-reset').disabled = !edited || $('#m-fu-prompt-text').readOnly;
}

function renderReviewQueueLabel() {
  const review = fu.review;
  if (!review) return;
  const targets = fu.targets.get(review.id);
  const routeLabel = review.profileID ? fuProfileLabel(review.id, review.profileID) : fuDefaultRouteLabel(review.id, targets);
  $('#m-fu-review-queue').textContent = routeLabel ? `Queue job · ${routeLabel}` : 'Queue job';
}

function selectReviewTab(name) {
  [['finding', '#m-fu-tab-finding', '#m-fu-finding'], ['prompt', '#m-fu-tab-prompt', '#m-fu-prompt']].forEach(([key, tab, panel]) => {
    const on = key === name;
    $(tab).setAttribute('aria-selected', String(on));
    $(tab).tabIndex = on ? 0 : -1;
    $(panel).hidden = !on;
  });
}

// Prompt edits are saved in order so an older request cannot overwrite a newer draft.
function scheduleReviewSave() {
  const review = fu.review;
  if (!review || review.busy) return;
  review.editVersion++;
  review.dirty = true;
  clearTimeout(review.saveTimer);
  $('#m-fu-save-state').textContent = '';
  review.saveTimer = setTimeout(() => { if (fu.review === review) saveReviewPrompt(); }, 600);
}

async function saveReviewPrompt() {
  const review = fu.review;
  if (!review || review.busy || !review.dirty) return;
  clearTimeout(review.saveTimer);
  review.dirty = false;
  const prompt = $('#m-fu-prompt-text').value;
  const request = Promise.resolve(review.saving).then(() => fuFetch(fuPath(review.id), {prompt}, 'PATCH'));
  review.saving = request.catch(() => null);
  try {
    review.item = await request;
    if (fu.review === review && !review.busy && !review.dirty && $('#m-fu-prompt-text').value === prompt) {
      $('#m-fu-save-state').textContent = 'Draft saved';
    }
  } catch (err) {
    if (fu.review === review) {
      review.dirty = true;
      if (!review.busy) $('#m-fu-save-state').textContent = err.status === 401 ? '' : `Not saved: ${err.message}`;
    }
  }
}

function setReviewBusy(busy) {
  const review = fu.review;
  if (!review) return;
  review.busy = busy;
  const open = ['proposed', 'snoozed'].includes(review.item.state);
  $('#m-fu-review-back').disabled = $('#m-fu-review-read').disabled = busy;
  $('#m-fu-review-queue').disabled = $('#m-fu-review-account').disabled = busy || !open;
  $('#m-fu-prompt-text').readOnly = $('#m-fu-note').readOnly = busy || !open;
  $('#m-fu-review').setAttribute('aria-busy', String(busy));
  renderReviewEdited();
}

async function resetReviewPrompt() {
  const review = fu.review;
  if (!review || review.busy) return;
  clearTimeout(review.saveTimer);
  review.editVersion++;
  setReviewBusy(true);
  fuSetReviewError('');
  await review.saving;  // a draft save still in flight must not land after the reset
  try {
    review.item = await fuFetch(fuPath(review.id, 'reset-prompt'));
    review.dirty = false;
    if (fu.review === review) {
      $('#m-fu-prompt-text').value = review.item.proposed_prompt || '';
      $('#m-fu-save-state').textContent = 'Back to the proposed prompt';
    }
  } catch (err) {
    if (fu.review === review && err.status !== 401) fuSetReviewError(`Could not reset: ${err.message}`);
  } finally {
    if (fu.review === review) setReviewBusy(false);
  }
}

async function queueFromReview() {
  const review = fu.review;
  if (!review || review.busy) return;
  clearTimeout(review.saveTimer);
  const prompt = $('#m-fu-prompt-text').value;
  const note = $('#m-fu-note').value.trim();
  if (!prompt.trim()) {
    fuSetReviewError('Enter an agent prompt before queueing.');
    selectReviewTab('prompt');
    $('#m-fu-prompt-text').focus();
    return;
  }
  setReviewBusy(true);
  fuSetReviewError('');
  // Finish earlier draft writes before queueing. Always send the displayed prompt,
  // including when the owner reverted a saved edit to the original proposal.
  await review.saving;
  const result = await queueFollowup(review.id, {
    profileID: review.profileID, prompt, note, reviewed: true,
    onError: err => {
      if (fu.review === review && err.status !== 401) fuSetReviewError(`Could not queue the follow-up: ${err.message}`);
    },
  });
  if (fu.review !== review) return;
  setReviewBusy(false);
  if (result) {
    review.dirty = false;
    closeFollowupReview();
  } else {
    review.dirty = prompt !== (review.item.prompt || review.item.proposed_prompt || '');
  }
}

function closeFollowupReview() {
  const review = fu.review;
  if (!review || review.busy) return;
  clearTimeout(review.saveTimer);
  if (review.dirty) saveReviewPrompt();
  fu.review = null;
  $('#m-fu-review').hidden = true;
  $('#m-fu-save-state').textContent = '';
  document.body.classList.remove('m-fu-reviewing');
  const back = document.querySelector(`.m-fu-card[data-fu-id="${CSS.escape(review.id)}"] [data-fu-review]`);
  (back || $('#m-inbox-heading')).focus();
}

// ── Tab switching ─────────────────────────────────────────────────────────────
function switchTab(name) {
  if (fu.review?.busy && name !== 'inbox') return;
  activeTab = name;
  document.querySelectorAll('.m-tab').forEach(btn => {
    const active = btn.dataset.tab === name;
    btn.classList.toggle('active', active);
    btn.setAttribute('aria-selected', String(active));
    btn.tabIndex = active ? 0 : -1;
  });
  document.querySelectorAll('.m-panel').forEach(panel => {
    const active = panel.id === `m-${name}-panel`;
    panel.classList.toggle('active', active);
    panel.hidden = !active;
  });

  if (name === 'queue' && selectedQueueProvider) {
    loadCandidates(selectedQueueProvider);
  }
  mobileBriefing.visibilityChanged();
  if (name === 'usage') fixCarouselHeights(document);
  if (name === 'inbox') loadInbox();
  else closeFollowupReview();
  if (name === 'runs') {
    apiFetch('/v1/runs/read-all', {method: 'POST', body: '{}'}).then(refreshDashboard).catch(err => {
      showError(`Could not mark runs read: ${err.message}`);
    });
  } else {
    closeRunDetail();
  }
}

// The briefing owns its stable display and automatic, visibility-gated checkpoint.
let digestSnapshot = null;
let briefingAuthenticated = false;
const mobileBriefing = window.RedlineBriefing.create({
  root: $('#m-digest'),
  request: async (path, options) => {
    try { return await apiFetch(path, options); }
    catch (err) { if (err.status === 401) handleExpiredSession(); throw err; }
  },
  scope: () => location.origin,
  isActive: () => briefingAuthenticated && !sessionExpired && activeTab === 'runs' && !currentRunID,
  onRun: openRunDetail,
  onInbox: () => switchTab('inbox'),
  onSnapshot: data => { digestSnapshot = data; },
});

// ── Dashboard data render ─────────────────────────────────────────────────────
function render(data) {
  dashboard = data;
  taskNames = new Map((data.tasks || []).map(t => [t.id, t.name]));
  providerMap = new Map((data.providers || []).map(p => [p.id, p]));

  if (activeTab === 'usage') renderUsage(data.providers || []);
  renderQueueSelector(data.providers || []);
  if (activeTab === 'queue' && selectedQueueProvider) {
    const cached = candidatesCache.get(selectedQueueProvider);
    if (cached) renderCandidates(cached, selectedQueueProvider);
  }
  renderRuns(data.runs || [], data.unread_runs || 0);
  renderHealth(data);
  refreshFollowupsOnTick();

  // Update live pill updated time
  if (data.generated_at) {
    document.body.dataset.updatedAt = data.generated_at;
  }
}

function renderHealth(data) {
  const healthy = data.health?.status === 'ok' || data.health?.status === 'healthy';
  const pill = $('#m-health-pill');
  pill.className = `m-health-pill${healthy ? '' : ' bad'}`;
  pill.innerHTML = `<i aria-hidden="true"></i><span>${healthy ? 'healthy' : 'degraded'}</span>`;
  pill.setAttribute('aria-label', healthy ? 'Scheduler health: healthy' : 'Scheduler health: degraded');
}

// ── Error display ─────────────────────────────────────────────────────────────
function showError(msg) {
  const banner = $('#m-error-banner');
  banner.textContent = msg;
  banner.hidden = !msg;
}

// ── Session expiry ────────────────────────────────────────────────────────────
// The server slides the session cookie forward on every authenticated request,
// so this is the fallback for a genuinely lapsed device (unused past the TTL,
// cookie cleared, or the API token rotated). The cached PWA shell still loads,
// so without this the only symptom is a generic refresh error.
let sessionExpired = false;

function handleExpiredSession() {
  if (sessionExpired) return;
  sessionExpired = true;
  briefingAuthenticated = false;
  mobileBriefing.clear();
  digestSnapshot = null;
  if (eventSource) { eventSource.close(); eventSource = null; }
  setLivePill('offline');
  // Drop the cached shell so a device that re-pairs later cannot render markup
  // cached under the previous session.
  if (navigator.serviceWorker && navigator.serviceWorker.controller) {
    navigator.serviceWorker.controller.postMessage({type: 'redline-clear-cache'});
  }
  showError('Session expired. Run `redline pair --qr` on your Mac and scan the code to pair this device again.');
}

// ── Dashboard refresh ─────────────────────────────────────────────────────────
async function refreshDashboard() {
  try {
    const data = await apiFetch('/v1/dashboard');
    sessionExpired = false;
    render(data);
    briefingAuthenticated = true;
    if (!digestSnapshot) await mobileBriefing.load();
    showError('');
  } catch (err) {
    if (err.status === 401) {
      handleExpiredSession();
      return;
    }
    showError(`Dashboard refresh failed: ${err.message}`);
  }
}

// ── SSE connection (one global EventSource) ───────────────────────────────────
let eventSource = null;
let sseConnected = false;

function setLivePill(state) {
  const pill = $('#m-live-pill');
  pill.className = `m-live-pill ${state}`;
  const labels = {live: 'Live', connecting: 'Connecting', offline: 'Reconnecting'};
  pill.innerHTML = `<i aria-hidden="true"></i><span>${labels[state] || state}</span>`;
  pill.setAttribute('aria-label', `Connection: ${labels[state] || state}`);
  const stale = $('#m-stale-banner');
  stale.hidden = state !== 'offline';
}

function connectSSE() {
  if (eventSource) { eventSource.close(); eventSource = null; }
  if (sessionExpired) return;
  setLivePill('connecting');
  const es = new EventSource('/v1/dashboard/events');
  eventSource = es;

  // Expose for tests
  if (typeof window !== 'undefined') {
    window.__redlineEventSources = window.__redlineEventSources || [];
    window.__redlineEventSources.push(es);
  }

  es.onopen = () => {
    sseConnected = true;
    sessionProbeDone = false;
    setLivePill('live');
  };
  es.addEventListener('dashboard', event => {
    try {
      const data = JSON.parse(event.data);
      render(data);
      setLivePill('live');
      showError('');
    } catch (_) {}
  });
  es.onerror = () => {
    sseConnected = false;
    setLivePill('offline');
    // EventSource never exposes the HTTP status, so a stream that dropped
    // because the session lapsed is indistinguishable from a network blip.
    // Probe with a real request: a 401 routes into handleExpiredSession(),
    // and anything else leaves the reconnecting state alone. Without this a
    // tab left open shows "Reconnecting" forever and never offers re-pairing.
    probeSessionAfterStreamFailure();
  };
}

let sessionProbePending = false;
let sessionProbeDone = false;

// EventSource reconnects on its own timer and fires onerror on every failed
// attempt, so probing on each one would add a second request per retry cycle
// against a server that is already down. One probe per disconnection answers
// the only question we have — did the session lapse — and connectSSE() resets
// this when a stream opens again.
function probeSessionAfterStreamFailure() {
  if (sessionProbePending || sessionProbeDone || sessionExpired) return;
  sessionProbePending = true;
  sessionProbeDone = true;
  apiFetch('/v1/dashboard').then(data => {
    // Only adopt the probe snapshot while the stream is still down; a
    // reconnected stream owns the view and may already have rendered newer data.
    if (!sseConnected) render(data);
  }).catch(err => {
    if (err.status === 401) handleExpiredSession();
  }).finally(() => {
    sessionProbePending = false;
  });
}

// Visibility API: close when hidden, force GET + reconnect when visible.
document.addEventListener('visibilitychange', () => {
  mobileBriefing.visibilityChanged();
  if (document.hidden) {
    if (eventSource) { eventSource.close(); eventSource = null; }
  } else {
    fu.lastFetch = fu.lastSummary = 0;  // catch up on follow-ups too
    refreshDashboard().then(connectSSE);
  }
});

// ── Queue selector wiring ─────────────────────────────────────────────────────
$('#m-queue-refresh').addEventListener('click', async event => {
  if (!selectedQueueProvider) return;
  const button = event.currentTarget;
  button.disabled = true;
  try {
    await apiFetch(`/v1/providers/${encodeURIComponent(selectedQueueProvider)}/refresh`, {method: 'POST', body: '{}'});
    await refreshDashboard();
    await loadCandidates(selectedQueueProvider);
  } catch (err) {
    showError(`Could not refresh usage: ${err.message}`);
  } finally {
    button.disabled = false;
  }
});

$('#m-queue-provider').addEventListener('change', () => {
  selectedQueueProvider = $('#m-queue-provider').value;
  loadCandidates(selectedQueueProvider);
});

// ── Tab wiring ────────────────────────────────────────────────────────────────
const tabs = [...document.querySelectorAll('.m-tab')];
tabs.forEach((btn, index) => {
  btn.addEventListener('click', () => switchTab(btn.dataset.tab));
  btn.addEventListener('keydown', event => {
    let target;
    if (event.key === 'ArrowRight') target = tabs[(index + 1) % tabs.length];
    else if (event.key === 'ArrowLeft') target = tabs[(index - 1 + tabs.length) % tabs.length];
    else if (event.key === 'Home') target = tabs[0];
    else if (event.key === 'End') target = tabs[tabs.length - 1];
    if (!target) return;
    event.preventDefault();
    switchTab(target.dataset.tab);
    target.focus();
  });
});

// ── Run confirm sheet ─────────────────────────────────────────────────────────
$('#m-run-confirm-cancel').addEventListener('click', () => {
  $('#m-run-confirm').hidden = true;
  confirmPending = null;
});
$('#m-run-confirm').addEventListener('click', e => {
  if (e.target === $('#m-run-confirm')) {
    $('#m-run-confirm').hidden = true;
    confirmPending = null;
  }
});
$('#m-run-confirm-ok').addEventListener('click', async () => {
  if (!confirmPending) return;
  const {providerID, taskID} = confirmPending;
  const btn = $('#m-run-confirm-ok');
  btn.disabled = true;
  try {
    const resp = await fetch(`/v1/tasks/${encodeURIComponent(taskID)}/dispatch`, {
      method: 'POST',
      headers: {Accept: 'application/json'},
    });
    const data = await resp.json();
    if (resp.status === 401) {
      handleExpiredSession();
    } else if (resp.status === 409) {
      showError(data.error || 'Provider is paused.');
    } else if (!resp.ok) {
      showError(data.error || `HTTP ${resp.status}`);
    } else if (resp.status === 202) {
      await refreshDashboard();
      switchTab('runs');
    } else {
      showError(data.result?.reason || 'Task was not admitted. Refreshing its eligibility.');
      await loadCandidates(providerID);
    }
  } catch (err) {
    showError(`Dispatch failed: ${err.message}`);
  } finally {
    btn.disabled = false;
    $('#m-run-confirm').hidden = true;
    confirmPending = null;
  }
});

// ── Inbox wiring ──────────────────────────────────────────────────────────────
$('#m-inbox-read-all').addEventListener('click', markAllFollowupsRead);
document.querySelectorAll('[data-fu-filter]').forEach(chip => chip.addEventListener('click', () => {
  if (fu.filter === chip.dataset.fuFilter) return;
  fu.filter = chip.dataset.fuFilter;
  fu.items = [];
  fuRenderBadge();
  renderInbox();
  loadInbox({force: true});
}));
$('#m-fu-sheet-cancel').addEventListener('click', closeFollowupSheet);
$('#m-fu-sheet-ok').addEventListener('click', confirmFollowupSheet);
$('#m-fu-sheet').addEventListener('click', e => { if (e.target === $('#m-fu-sheet')) closeFollowupSheet(); });
$('#m-fu-review-back').addEventListener('click', closeFollowupReview);
$('#m-fu-review-read').addEventListener('click', markReviewRead);
$('#m-snackbar').addEventListener('mouseenter', () => {
  if (matchMedia('(any-hover: hover)').matches) clearTimeout(fu.snackTimer);
});
$('#m-snackbar').addEventListener('focusin', () => clearTimeout(fu.snackTimer));
['mouseleave', 'focusout'].forEach(name => $('#m-snackbar').addEventListener(name, () => setTimeout(startSnackTimer)));
$('#m-snackbar').addEventListener('touchstart', () => {
  fu.snackTouching = true;
  clearTimeout(fu.snackTimer);
}, {passive: true});
['touchend', 'touchcancel'].forEach(name => $('#m-snackbar').addEventListener(name, event => {
  fu.snackTouching = event.touches.length > 0;
  setTimeout(startSnackTimer);
}, {passive: true}));
$('#m-fu-review-queue').addEventListener('click', queueFromReview);
$('#m-fu-review-account').addEventListener('click', e => openFollowupSheet(fu.review?.id, 'pick', e.currentTarget));
$('#m-fu-reset').addEventListener('click', resetReviewPrompt);
$('#m-fu-prompt-text').addEventListener('input', () => { renderReviewEdited(); scheduleReviewSave(); });
$('#m-fu-prompt-text').addEventListener('blur', () => saveReviewPrompt());
$('#m-fu-tab-finding').addEventListener('click', () => selectReviewTab('finding'));
$('#m-fu-tab-prompt').addEventListener('click', () => selectReviewTab('prompt'));
$('#m-fu-review').querySelector('[role="tablist"]').addEventListener('keydown', e => {
  if (e.key !== 'ArrowRight' && e.key !== 'ArrowLeft') return;
  e.preventDefault();
  const next = $('#m-fu-tab-finding').getAttribute('aria-selected') === 'true' ? 'prompt' : 'finding';
  selectReviewTab(next);
  $(`#m-fu-tab-${next}`).focus();
});
document.addEventListener('keydown', e => {
  if (e.key !== 'Escape') return;
  if (!$('#m-fu-sheet').hidden) { e.preventDefault(); closeFollowupSheet(); }
  else if (actionSheetCloser) { e.preventDefault(); actionSheetCloser(); }
  else if (fu.review) { e.preventDefault(); closeFollowupReview(); }
});

// ── Run back button ───────────────────────────────────────────────────────────
$('#m-run-back').addEventListener('click', closeRunDetail);

// ── Service worker registration ───────────────────────────────────────────────
if ('serviceWorker' in navigator) {
  navigator.serviceWorker.register('/sw.js').catch(() => {});
}

// ── Initial load ──────────────────────────────────────────────────────────────
refreshDashboard().then(() => {
  // After first data, initialise queue selector
  const providers = dashboard?.providers || [];
  if (providers.length) selectedQueueProvider = providers[0].id;
  renderQueueSelector(providers);
  connectSSE();
});
