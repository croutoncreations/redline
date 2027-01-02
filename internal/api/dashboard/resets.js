// The Resets page, shared by the desktop dashboard and the /m mobile page.
// Everything a tracker supplied is untrusted: it is escaped, and only https
// links are made clickable.
'use strict';

window.createResets = ({ root, relative, shortTime, openSettings = null, onChange = () => {} }) => {
  const esc = (v = '') => String(v ?? '').replace(/[&<>'"]/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', "'": '&#39;', '"': '&quot;' }[c]));
  const STATUS = {
    promised: ['Promised', 'info'], scheduled: ['Scheduled', 'info'], completed: ['Reported complete', 'good'],
    superseded: ['Later reset reported', 'good'], unconfirmed: ['Not confirmed', 'warn'], withdrawn: ['Withdrawn', ''],
    redeemed: ['Redeemed', 'good'], expired: ['Expired', 'warn'], gone: ['No longer available', ''],
  };
  const KINDS = { full: 'Full', weekly: 'Weekly', session: '5-hour', fable: 'Fable', opus: 'Opus', sonnet: 'Sonnet' };
  const providerNames = { claude: 'Claude', codex: 'Codex' };
  const open = new Set();
  let data = null, failure = '', target = '', marked = '', reread = '', settled = false, shown = false, markup = '', request = 0, working = false;
  root.dataset.tab = 'announced';

  const tag = status => { const [text, tone] = STATUS[status] || [status, '']; return `<span class="rs-tag ${tone}">${esc(text)}</span>`; };
  const link = (url, text, cls = '') => /^https:\/\//i.test(url || '') ? `<a class="${cls}" href="${esc(url)}" target="_blank" rel="noopener noreferrer">${esc(text)}<span class="rs-sr"> (opens in a new tab)</span></a>` : '';
  const timed = at => `${shortTime(at)} (${relative(at)})`;

  function quote(item) {
    if (!item.quote) return '';
    const posted = item.published_at ? `posted ${shortTime(item.published_at)}` : '';
    const from = item.quote_original
      ? [item.author ? `@${item.author}` : 'Original post', posted]
      : [`Summary from ${item.quote_feed || 'a tracker'}`, item.author ? `about a post by @${item.author}` : '', posted];
    return `<blockquote>${item.quote_original ? `“${esc(item.quote)}”` : esc(item.quote)}<small>${esc(from.filter(Boolean).join(' · '))}</small></blockquote>`;
  }
  function sources(item) {
    const links = (item.source_urls || []).map(url => { try { return link(url, new URL(url).host); } catch { return ''; } }).filter(Boolean);
    const feeds = (item.feeds || []).join(', ');
    return feeds || links.length ? `<p class="rs-sub">${feeds ? `Reported by ${esc(feeds)}` : ''}${links.length ? `${feeds ? ' · ' : ''}Data: ${links.join(', ')}` : ''}</p>` : '';
  }
  function effect(value) {
    return `<div class="rs-effect"><b>${value.affects_schedule ? 'Changing the schedule' : 'Not affecting scheduling'}</b>${value.at ? `<span>${esc(`${value.at_label || 'At'}: ${timed(value.at)}`)}</span>` : ''}${esc(value.detail || '')}</div>`;
  }

  function firesaleButton(item) {
    const running = item.effect.affects_schedule;
    return item.can_start_firesale || running
      ? `<button type="button" class="rs-button ${running ? '' : 'primary'}" data-firesale="${running ? 'stop' : 'start'}" data-key="${esc(item.key)}" ${working ? 'disabled' : ''}>${running ? 'Stop' : 'Start'} firesale</button>` : '';
  }
  // Between reads a deadline can pass; never show it as still ahead.
  const passed = at => at && new Date(at) <= Date.now();
  function pendingCard(item) {
    const late = passed(item.expected_by);
    return `<article class="rs-card" data-reset="${esc(item.key)}" tabindex="-1">
      <div class="rs-top"><span>${esc(item.product)}</span>${tag(item.status)}</div>
      <h4>${late ? 'Deadline passed' : item.expected_by ? `Expected by ${esc(shortTime(item.expected_by))}` : 'No time given'}</h4>
      <p class="rs-sub">${late ? `It was due ${esc(shortTime(item.expected_by))}. Checking for an update` : item.expected_by ? esc(relative(item.expected_by)) : ''}${item.expected_by ? ' · ' : ''}not confirmed for your account</p>
      ${quote(item)}${sources(item)}${effect(item.effect)}
      <div class="rs-actions">${firesaleButton(item)}${link(item.url, 'Read original post ↗', 'rs-button')}</div></article>`;
  }
  const EXPLAIN = {
    completed: 'Trackers reported this reset complete. That does not confirm it reached your accounts.',
    superseded: 'Trackers later reported a completed reset.',
    withdrawn: 'The announcement was withdrawn or corrected.',
  };
  function row(id, title, when, status, body) {
    return `<details data-reset="${esc(id)}" ${open.has(id) ? 'open' : ''}><summary><span>${esc(title)}<small>${esc(when)}</small></span>${tag(status)}</summary><div class="rs-more">${body}</div></details>`;
  }
  function pastAnnouncement(item) {
    const due = item.status === 'unconfirmed' && item.expected_by;
    const why = EXPLAIN[item.status] || (due ? 'The deadline passed without a completion report.' : 'No time was given, and no completion was reported.');
    const promised = item.expected_by && !due ? ` It was expected by ${shortTime(item.expected_by)}.` : '';
    return row(item.key, item.product, `${due ? 'Due ' : ''}${shortTime(due ? item.expected_by : item.resolved_at || item.first_seen_at)}`, item.status,
      `${quote(item)}<p>${esc(why + promised)}</p>${sources(item)}${item.can_start_firesale || item.effect.affects_schedule ? effect(item.effect) + firesaleButton(item) : ''}${link(item.url, 'Read original post ↗')}`);
  }
  const accountName = item => `${providerNames[item.provider] || item.provider} · ${item.label || item.account}`;
  function bankedCard(item) {
    const next = item.resets.find(reset => reset.expires_at)?.expires_at;
    const soon = next && new Date(next) - Date.now() < 72 * 3600e3;
    const lines = item.resets.map(reset => {
      const many = reset.count > 1 ? `${reset.count} × ` : '';
      const kind = KINDS[reset.kind] ? `${KINDS[reset.kind]} · ` : '';
      return `<li>${esc(`${many}${kind}${reset.expires_at ? `${passed(reset.expires_at) ? 'Expired' : 'Expires'} ${shortTime(reset.expires_at)}` : 'No expiry reported'}`)}${reset.note ? `<small>${esc(reset.note)}</small>` : ''}</li>`;
    }).join('');
    return `<article class="rs-card" data-banked="${esc(item.account)}">
      <div class="rs-top"><span>${esc(accountName(item))}</span>${next ? `<span class="rs-tag ${soon ? 'warn' : ''}">${passed(next) ? 'Expired' : 'Expires'} ${esc(relative(next))}</span>` : ''}</div>
      <h4>${esc(item.title)}</h4><ul>${lines}</ul>${item.stale ? '<p class="rs-sub">From an older usage reading</p>' : ''}${effect(item.effect)}
      ${openSettings ? `<div class="rs-actions"><button type="button" class="rs-button" data-settings="${esc(item.account)}">Change expiry action</button></div>` : ''}</article>`;
  }
  const empty = (title, text) => `<div class="rs-empty"><b>${esc(title)}</b>${esc(text)}</div>`;
  const list = rows => rows.length ? `<div class="rs-rows">${rows.join('')}</div>` : '<p class="rs-sub">Nothing in the recent history.</p>';

  function draw() {
    let next;
    if (!data) next = failure ? empty('Could not load resets', failure) : '<p class="rs-sub" role="status">Loading resets…</p>';
    else {
      const { announced, banked } = data;
      const held = banked.available.reduce((sum, item) => sum + item.count, 0);
      const none = data.check_failed
        ? empty('Could not check for announcements', data.last_checked_at ? `Last successful check ${relative(data.last_checked_at)}.` : 'No check has succeeded yet.')
        : data.monitoring ? empty('No announced resets pending', data.last_checked_at ? `Last checked ${relative(data.last_checked_at)}.` : 'Waiting for the first check.')
        : empty('Reset monitoring is off', 'Turn on reset_signals in the config file to see announcements.');
      const tab = (id, label, count) => `<button type="button" data-tab-button="${id}" aria-pressed="${root.dataset.tab === id}">${label}${count ? ` · ${count}` : ''}</button>`;
      next = `${failure ? `<p class="rs-error" role="alert">${esc(failure)}</p>` : ''}
        <div class="rs-tabs" role="group" aria-label="Kind of reset">${tab('announced', 'Announced', announced.pending.length)}${tab('banked', 'Banked', held)}</div>
        <div class="rs-columns"><section data-section="announced" aria-labelledby="rs-announced"><h2 id="rs-announced">Announced resets</h2><p class="rs-sub">Public posts about resets for everyone</p>
          <h3>Pending</h3>${announced.pending.map(pendingCard).join('') + (data.check_failed && announced.pending.length ? none : '') || none}<h3>Recent</h3>${list(announced.recent.map(pastAnnouncement))}</section>
        <section data-section="banked" aria-labelledby="rs-banked"><h2 id="rs-banked">Banked resets</h2><p class="rs-sub">One-time resets held by your accounts</p>
          <h3>Available</h3>${banked.available.map(bankedCard).join('') || empty('No banked resets available', 'Resets granted to your accounts will appear here.')}
          <h3>Recent · 30 days</h3>${list(banked.recent.map(item => row(item.id, accountName(item), shortTime(item.at), item.status, `<p>${esc(item.detail)}</p>`)))}</section></div>`;
    }
    if (next !== markup) {
      // A redraw replaces the focused control; give focus to its successor.
      const focused = root.contains(document.activeElement) ? document.activeElement : null;
      const owner = focused?.closest('[data-reset]')?.dataset.reset;
      const selector = focused?.dataset.tabButton ? `[data-tab-button="${focused.dataset.tabButton}"]`
        : focused?.dataset.settings ? `[data-settings="${CSS.escape(focused.dataset.settings)}"]`
        : owner ? `[data-reset="${CSS.escape(owner)}"]${focused.matches('summary') ? ' summary' : focused.matches('[data-firesale]') ? ' [data-firesale]' : focused.matches('a') ? ` a[href="${CSS.escape(focused.getAttribute('href'))}"]` : ''}` : '';
      root.innerHTML = markup = next;
      if (selector) root.querySelector(selector)?.focus({ preventScroll: true });
    }
    mark();
    reveal();
  }

  // Bring the reset a notification or link named into view. Data already on
  // the page can predate it, so the target is kept until a fresh read.
  function reveal() {
    if (!target || !data || root.closest('[hidden]')) return;
    // While reads fail, reveal what is on hand once rather than at every redraw.
    if (shown && !settled) return;
    shown = true;
    const wanted = target;
    if (settled) target = '';
    if (wanted === 'banked' || wanted === 'announced') {
      selectTab(wanted);
      // With one section at a time, switching already shows it from the top.
      if (wanted === 'banked' && !root.querySelector('.rs-tabs').offsetParent) root.querySelector('[data-section="banked"]').scrollIntoView({ block: 'nearest' });
      return;
    }
    selectTab('announced');
    const el = root.querySelector(`[data-section="announced"] [data-reset="${CSS.escape(wanted)}"]`);
    if (!el) return;
    if (el.tagName === 'DETAILS') { open.add(wanted); el.open = true; }
    marked = wanted; mark();
    el.scrollIntoView({ block: 'nearest' });
    (el.querySelector('summary') || el).focus({ preventScroll: true });
  }
  // A redraw replaces the element, so the highlight is kept by key.
  function mark() {
    root.querySelectorAll('.rs-target').forEach(el => el.classList.remove('rs-target'));
    if (marked) root.querySelector(`[data-section="announced"] [data-reset="${CSS.escape(marked)}"]`)?.classList.add('rs-target');
  }
  function selectTab(name) {
    root.dataset.tab = name;
    root.querySelectorAll('[data-tab-button]').forEach(b => b.setAttribute('aria-pressed', String(b.dataset.tabButton === name)));
  }

  const late = () => JSON.stringify([...(data?.announced.pending || []).map(item => item.expected_by), ...(data?.banked.available || []).flatMap(item => item.resets.map(reset => reset.expires_at))].filter(passed));
  async function read(response) {
    const body = await response.json().catch(() => null);
    if (!response.ok || !body) throw new Error(body?.error || `HTTP ${response.status}`);
    return body;
  }
  async function load() {
    const id = ++request;
    try {
      const response = await fetch('/v1/resets', { headers: { Accept: 'application/json' } });
      const body = await read(response);
      if (id !== request) return;
      data = body; failure = ''; settled = true; reread = late();
    } catch (error) {
      if (id !== request) return;
      failure = `Could not refresh resets: ${error.message}`;
    }
    draw(); onChange(data);
  }
  async function firesale(button) {
    if (working) return;
    const action = button.dataset.firesale;
    if (!window.confirm(action === 'start' ? 'Start a firesale? Queued jobs on the accounts this reset covers can start right away.' : 'Stop this firesale? Jobs already running will continue.')) return;
    working = true; button.disabled = true;
    let problem = '';
    try {
      const response = await fetch('/v1/reset-signals/firesale', { method: 'POST', headers: { 'Content-Type': 'application/json', Accept: 'application/json' }, body: JSON.stringify({ announcement_key: button.dataset.key, action }) });
      await read(response);
    } catch (error) { problem = `Could not ${action} the firesale: ${error.message}`; }
    working = false;
    await load();
    if (problem) failure = problem;
    draw();
  }

  root.addEventListener('click', event => {
    if (event.target.closest('summary')) target = '';
    const button = event.target.closest('button');
    if (!button) return;
    // Once the reader moves on, a late answer must not pull them back.
    if (button.dataset.tabButton) { target = ''; selectTab(button.dataset.tabButton); }
    else if (button.dataset.firesale) firesale(button);
    else if (button.dataset.settings) openSettings(button.dataset.settings);
  });
  // toggle does not bubble, so listen while it is captured.
  root.addEventListener('toggle', event => {
    const id = event.target.dataset?.reset;
    if (id) event.target.open ? open.add(id) : open.delete(id);
  }, true);

  let pendingKeys = '';
  draw(); load();
  setInterval(() => { if (!document.hidden) load(); }, 5 * 60e3);
  setInterval(() => {
    if (document.hidden || root.closest('[hidden]')) return;
    draw();
    // Reread until an answer covers each passed deadline, not on every tick after.
    const now = late();
    if (now !== '[]' && now !== reread) load();
  }, 30e3);
  document.addEventListener('visibilitychange', () => { if (!document.hidden) load(); });
  return {
    load,
    // Opens the part of the page named in "#Resets/<announcement key or banked>".
    show(hash) {
      const raw = hash.split('/').slice(1).join('/');
      try { target = decodeURIComponent(raw); } catch { target = ''; }
      settled = shown = false; marked = '';
      if (!target) selectTab('announced');
      draw(); load();
    },
    // Live dashboard updates are frequent; only a changed reset needs a read.
    dashboard(latest) {
      const keys = JSON.stringify((latest.providers || []).map(p => [p.id, p.pending_reset?.announcement_key, p.pending_reset?.expected_by, p.pending_reset?.firesale, p.snapshot?.banked_resets, p.snapshot?.banked_resets_expire_at]));
      if (pendingKeys && keys !== pendingKeys) load();
      pendingKeys = keys;
    },
  };
};
