// Efficiency page: how much paid allowance each account used, how much
// expired unused at reset, and how much Redline jobs put to work. Served at
// /efficiency from the same page as the control room; reads
// GET /v1/metrics/efficiency through the dashboard's apiRequest helper.
//
// The dashboard CSP allows no inline styles, so every chart is SVG drawn at
// measured pixel sizes (re-drawn on resize) and bars use SVG percentages.
(() => {
  const view = document.getElementById('efficiency-view');
  if (!view) return;
  const isEfficiency = location.pathname === '/efficiency';
  if (!isEfficiency) return;
  document.getElementById('nav-control').removeAttribute('aria-current');
  document.getElementById('nav-efficiency').setAttribute('aria-current', 'page');
  document.body.classList.add('efficiency-page');
  document.title = 'Redline efficiency';
  const brandNote = document.querySelector('.brand small');
  if (brandNote) brandNote.textContent = 'allowance efficiency';
  view.hidden = false;
  document.getElementById('control-view').hidden = true;

  const RANGES = ['last', '4', '12', 'all'];
  // "4" and "12" count each account's own windows: weeks, or months for a
  // monthly quota. rangeLabel(range, 'mo') names a monthly section's range.
  const rangeLabel = (range, unit) => ({ last: 'last window', all: 'all time' }[range] || `last ${range} ${unit === 'mo' ? 'months' : 'weeks'}`);
  const COLOR = { you: '#5d8fbf', total: '#7d8790', redline: '#72d9a4', lostText: '#ff8b86', youText: '#8ec5ff', muted: '#91989e', early: '#efbd62', grid: '#20262b' };
  const HATCH = 'url(#eff-hatch)';
  const body = document.getElementById('eff-body'), status = document.getElementById('eff-status');
  // Screen readers get one line per load; the report itself is not a live region.
  const announce = text => { if (status && status.textContent !== text) status.textContent = text; };
  const esc = value => String(value ?? '').replace(/[&<>'"]/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', "'": '&#39;', '"': '&quot;' }[c]));
  const pct = x => Math.round((x || 0) * 100);
  const tone = used => used >= .8 ? 'good' : used >= .6 ? 'mid' : 'bad';
  const fixed = (x, digits) => (x || 0).toFixed(digits);
  // 0.49 wk · 4.2 wk · 13 wk
  const amount = (x, unit) => `${x < 10 ? x.toFixed(x < 1 ? 2 : 1) : Math.round(x)} ${unit}`;
  const longUnit = unit => unit === 'mo' ? 'months' : 'weeks';
  const date = value => new Date(value).toLocaleDateString('en-US', { month: 'short', day: 'numeric' });
  const providerName = provider => provider ? provider.charAt(0).toUpperCase() + provider.slice(1) : 'Account';
  const known = value => value !== null && value !== undefined;

  // `account` is the provider_account_id open in the detail view, or null
  // for the list. The all-time report backs "vs. its all-time average" and,
  // for the last window, an account's history; it is kept per early setting.
  let state = readURL(), report = null, requestID = 0, loading = false, failure = null;
  let allTime = null, allTimeState = 'idle', allTimeEarly = state.early, allTimeID = 0, opener = null;

  function readURL() {
    const params = new URLSearchParams(location.search);
    const range = RANGES.includes(params.get('range')) ? params.get('range') : 'last';
    return { range, early: params.get('early') !== 'off', account: params.get('account') || null };
  }
  function urlFor(target) {
    const params = new URLSearchParams();
    if (target.range !== 'last') params.set('range', target.range);
    if (!target.early) params.set('early', 'off');
    if (target.account) params.set('account', target.account);
    const query = params.toString();
    return `/efficiency${query ? `?${query}` : ''}`;
  }
  function writeURL() { history.pushState(null, '', urlFor(state)); }

  // ---------- data ----------
  function endpoint(range) {
    const params = new URLSearchParams({ range });
    if (!state.early) params.set('exclude_early', 'true');
    return `/v1/metrics/efficiency?${params}`;
  }
  async function load(force) {
    const id = ++requestID;
    loading = true; failure = null;
    if (force === true || allTimeEarly !== state.early || allTimeState === 'failed') {
      allTime = null; allTimeState = 'idle'; allTimeEarly = state.early; allTimeID++;
    }
    syncControls(); render();
    try {
      const data = await apiRequest(endpoint(state.range));
      if (id !== requestID) return;
      report = data;
      if (state.range === 'all') { allTime = data; allTimeState = 'ready'; allTimeID++; }
    } catch (error) {
      if (id !== requestID) return;
      report = null; failure = error;
    }
    loading = false;
    render();
    loadAllTime();
  }
  // One account (or an open detail) compares its range with its all-time
  // average; the detail also draws its all-time history for the last window.
  const needsAllTime = () => report && state.range !== 'all' && (state.account || weeklyGroup()?.accounts.length === 1);
  async function loadAllTime() {
    if (!needsAllTime() || allTimeState === 'loading' || allTimeState === 'ready') return;
    const id = ++allTimeID;
    allTimeState = 'loading';
    try {
      const data = await apiRequest(endpoint('all'));
      if (id !== allTimeID) return;
      allTime = data; allTimeState = 'ready';
    } catch (_) {
      if (id !== allTimeID) return;
      allTimeState = 'failed'; // the comparison card stays a plain summary
    }
    if (loading) return;
    // Re-rendering replaces the list; keep focus on the account link it was on.
    const focused = document.activeElement?.closest?.('a[data-eff-account]');
    const keep = focused && body.contains(focused) ? { id: focused.dataset.effAccount, list: focused.dataset.effList } : null;
    render();
    if (keep) body.querySelector(`a[data-eff-account="${CSS.escape(keep.id)}"][data-eff-list="${CSS.escape(keep.list)}"]`)?.focus({ preventScroll: true });
  }
  const weeklyGroup = () => report?.groups?.find(group => group.period === 'weekly') || null;
  const monthlyGroup = () => report?.groups?.find(group => group.period === 'monthly') || null;
  function findAccount(data, id) {
    for (const group of data?.groups || []) {
      const account = group.accounts.find(item => item.provider_account_id === id);
      if (account) return { group, account: { ...account, unit: group.unit } };
    }
    return null;
  }

  // ---------- controls ----------
  // Title, eyebrow and back link for the list or the open account.
  function syncHeading() {
    const last = state.range === 'last', title = document.getElementById('eff-title'), back = document.getElementById('eff-back');
    const within = `${state.range === 'all' ? 'since tracking began' : `in the ${rangeLabel(state.range)} (${state.range} months for monthly quotas)`}, read just before it reset.`;
    back.hidden = !state.account;
    back.href = urlFor({ ...state, account: null });
    if (state.account) {
      const found = findAccount(report, state.account) || findAccount(allTime, state.account);
      title.textContent = found ? found.account.label : 'Account';
      document.getElementById('eff-sub').textContent = last ? 'Its most recently completed window, read just before it reset, and every window before it.' : `Every completed window ${within}`;
      document.getElementById('eff-eyebrow').textContent = found && !loading
        ? `EFFICIENCY · ${found.group.period === 'monthly' ? 'MONTHLY' : 'WEEKLY'} · ${providerName(found.account.provider).toUpperCase()}` : 'EFFICIENCY';
      document.title = found ? `${found.account.label} · Redline efficiency` : 'Redline efficiency';
      return;
    }
    const accounts = (report?.groups || []).reduce((sum, group) => sum + group.accounts.length, 0);
    title.textContent = last ? 'How much of the last window did you use?' : 'How much allowance have you lost?';
    document.getElementById('eff-sub').textContent = last ? 'Each account’s most recently completed window, read just before it reset.' : `Every completed window ${within}`;
    document.getElementById('eff-eyebrow').textContent = report && !loading && accounts ? `EFFICIENCY · ${accounts} ACCOUNT${accounts === 1 ? '' : 'S'}` : 'EFFICIENCY';
    document.title = 'Redline efficiency';
  }
  function syncControls() {
    syncHeading();
    const toggle = document.getElementById('eff-early');
    toggle.setAttribute('aria-checked', String(state.early));
    for (const button of document.querySelectorAll('#eff-range [data-range]')) {
      const on = button.dataset.range === state.range;
      button.setAttribute('aria-checked', String(on));
      button.tabIndex = on ? 0 : -1;
    }
  }
  function setRange(range) {
    if (range === state.range) return;
    state.range = range; writeURL(); load();
  }
  document.getElementById('eff-range').addEventListener('click', event => {
    const button = event.target.closest('[data-range]');
    if (button) setRange(button.dataset.range);
  });
  document.getElementById('eff-range').addEventListener('keydown', event => {
    const step = { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 }[event.key];
    if (!step) return;
    event.preventDefault();
    const next = RANGES[(RANGES.indexOf(state.range) + step + RANGES.length) % RANGES.length];
    setRange(next);
    document.querySelector(`#eff-range [data-range="${next}"]`).focus();
  });
  document.getElementById('eff-early').addEventListener('click', () => {
    state.early = !state.early; writeURL(); load();
  });
  // ---------- account detail navigation ----------
  const focusTitle = () => { const title = document.getElementById('eff-title'); title.tabIndex = -1; title.focus({ preventScroll: true }); };
  // Back on the list, focus returns to the row that opened the detail.
  function restoreFocus(id) {
    const links = [...body.querySelectorAll('a[data-eff-account]')].filter(link => link.dataset.effAccount === id);
    (links.find(link => opener && opener.id === id && link.dataset.effList === opener.list) || links[0])?.focus();
  }
  function openAccount(link) {
    opener = { id: link.dataset.effAccount, list: link.dataset.effList };
    state.account = opener.id; writeURL();
    render(); loadAllTime();
    window.scrollTo(0, 0); focusTitle();
  }
  function closeAccount() {
    const id = state.account;
    state.account = null; writeURL();
    render(); restoreFocus(id);
  }
  const plainClick = event => event.button === 0 && !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey;
  view.addEventListener('click', event => {
    if (!plainClick(event)) return;
    if (event.target.closest('a[data-eff-back]')) { event.preventDefault(); closeAccount(); return; }
    let link = event.target.closest('a[data-eff-account]');
    // A whole row is a target; its link carries the name for keyboard and screen readers.
    if (!link) {
      const row = event.target.closest('[data-eff-row]');
      if (!row || String(window.getSelection?.() || '')) return;
      link = row.querySelector('a[data-eff-account]');
    }
    if (!link) return;
    event.preventDefault();
    openAccount(link);
  });
  window.addEventListener('popstate', () => {
    const previous = state;
    state = readURL();
    if (state.range !== previous.range || state.early !== previous.early || loading || failure || !report) { load(); return; }
    syncControls(); render(); loadAllTime();
    if (previous.account && !state.account) restoreFocus(previous.account);
    else if (state.account && state.account !== previous.account) focusTitle();
  });
  document.getElementById('refresh')?.addEventListener('click', () => load(true));
  body.addEventListener('click', event => { if (event.target.closest('[data-eff-retry]')) load(true); });
  let lastWidth = 0, resizeTimer = 0;
  window.addEventListener('resize', () => {
    clearTimeout(resizeTimer);
    resizeTimer = setTimeout(() => { if (Math.abs(body.clientWidth - lastWidth) > 8) render(); }, 120);
  });

  // ---------- pieces ----------
  const logo = (account, small) => {
    const cls = `provider-logo eff-logo${small ? ' small' : ''} ${esc(account.provider)}`;
    return account.provider === 'claude' || account.provider === 'codex'
      ? `<span class="${cls}" aria-hidden="true"><img src="/assets/${account.provider}.svg" alt=""></span>`
      : `<span class="${cls}" aria-hidden="true">${esc(providerName(account.provider).charAt(0))}</span>`;
  };
  // Rows open an account's detail: the name is a real link (keyboard and
  // screen readers), the whole row is a click target, a chevron says so.
  const CHEVRON = '<svg class="eff-chev" width="8" height="12" viewBox="0 0 8 12" aria-hidden="true" focusable="false"><path d="M1.75 1.5 6.25 6l-4.5 4.5" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/></svg>';
  const accountLink = (account, list, content, cls = 'eff-row-link') => `<a class="${cls}" href="${esc(urlFor({ ...state, account: account.provider_account_id }))}" data-eff-account="${esc(account.provider_account_id)}" data-eff-list="${list}">${content}</a>`;
  const rlShare = account => known(account.redline) && account.windows ? Math.min(account.used, account.redline / account.windows) : 0;
  // One stacked bar: used by you, used by Redline jobs, lost (hatched). An
  // unmeasured Redline share shows total usage in neutral grey, not split.
  function stack(used, redline, measured = true) {
    const you = Math.max(0, used - redline);
    return `<svg class="eff-stack" width="100%" height="100%" aria-hidden="true" focusable="false">
      <rect class="track" width="100%" height="100%"/>
      <rect x="0" width="${(you * 100).toFixed(2)}%" height="100%" fill="${measured ? COLOR.you : COLOR.total}" data-part="${measured ? 'you' : 'used'}"/>
      <rect x="${(you * 100).toFixed(2)}%" width="${(redline * 100).toFixed(2)}%" height="100%" fill="${COLOR.redline}"/>
      <rect x="${(used * 100).toFixed(2)}%" width="${((1 - used) * 100).toFixed(2)}%" height="100%" fill="${HATCH}"/></svg>`;
  }
  // `unmeasured`: some account's Redline share is unknown, so say what its dash means.
  // Accounts with no measured Redline share show total usage in grey; when
  // none is measured, the you/Redline keys are left out.
  const legend = (early, unmeasured, noneMeasured = false) => `<div class="eff-legend">${noneMeasured ? '' : '<span><i class="you"></i>Used by you</span><span><i class="rl"></i>Used by Redline jobs</span>'}${unmeasured ? '<span><i class="total"></i>Used (not split)</span>' : ''}<span><i class="lost"></i>Lost at reset</span>${early ? '<span><i class="early"></i>Reset came early</span>' : ''}${unmeasured ? '<span class="eff-unknown-key">— not measured (no calibrated allowance yet)</span>' : ''}</div>`;
  // How many accounts the Redline figure covers, when it covers some but not all.
  const coverage = list => { const measured = list.filter(account => known(account.redline)).length; return measured && measured < list.length ? `measured on ${measured} of ${list.length} accounts` : ''; };
  const unmeasured = list => list.some(account => !known(account.redline));
  const noneMeasured = list => list.every(account => !known(account.redline));
  // Timelines draw each window; an account's total is unknown if any window
  // is, so their legend follows the windows instead.
  const windowsOf = list => list.flatMap(account => account.history || []);
  const timelineLegend = (early, list) => {
    const windows = windowsOf(list);
    return legend(early, windows.some(window => !known(window.redline)), windows.every(window => !known(window.redline)));
  };
  const redlineCell = (value, lastWindow, unit) => !known(value) ? '<span class="eff-unknown" title="Not measured: Redline needs a calibrated allowance to price its jobs">—</span>'
    : value > .005 ? `<span class="good">+${lastWindow ? `${pct(value)}%` : amount(value, unit)}</span>` : (lastWindow ? '0%' : `0 ${unit}`);

  // Last-window fill-up chart from last_window.curve: blue (you) and green
  // (Redline jobs) rise toward the dashed 100% line; the gap at the reset
  // expired. A right-hand column repeats the final split.
  function fillChart(account, width, height, mini) {
    const window = account.last_window, curve = window?.curve?.length ? window.curve : [{ at: window.started_at, used: 0, redline: 0 }, { at: window.ended_at, used: window.used, redline: window.redline || 0 }];
    const L = mini ? 0 : 34, R = mini ? 0 : (width < 420 ? 96 : 118), T = mini ? 2 : 14, B = mini ? 2 : 22;
    const cw = width - L - R, ch = height - T - B;
    const start = new Date(window.started_at).getTime(), end = new Date(window.ended_at).getTime(), span = Math.max(1, end - start);
    const points = curve.map(point => {
      const used = Math.min(1, Math.max(0, point.used)), redline = Math.min(used, Math.max(0, point.redline || 0));
      return { t: Math.min(1, Math.max(0, (new Date(point.at).getTime() - start) / span)), used, you: used - redline };
    });
    const x = t => L + t * cw, y = v => T + (1 - v) * ch;
    const area = (top, bottom) => points.map((p, i) => `${i ? 'L' : 'M'}${x(p.t).toFixed(1)},${y(top(p)).toFixed(1)}`).join('') +
      points.slice().reverse().map(p => `L${x(p.t).toFixed(1)},${y(bottom(p)).toFixed(1)}`).join('') + 'Z';
    const final = points[points.length - 1], left = 1 - final.used, unit = account.unit;
    // Without a measured Redline share the split is unknown: show total usage.
    const measured = known(window.redline);
    const label = measured
      ? `${account.label}: ${pct(final.used)}% used (${pct(final.you)}% by you, ${pct(final.used - final.you)}% by Redline jobs), ${pct(left)}% expired at reset`
      : `${account.label}: ${pct(final.used)}% used (Redline's share not measured), ${pct(left)}% expired at reset`;
    let axes = '', side = '';
    if (!mini) {
      // A week gets a tick a day; a month (Cursor) a tick a week, by date.
      const days = span / 864e5, month = days > 10;
      const ticks = month ? Math.max(2, Math.round(days / 7)) : days > 3 ? Math.round(days) : (cw < 300 ? 2 : 4), every = cw < 300 && days > 3 && !month ? 2 : 1;
      for (let i = 0; i <= ticks; i++) {
        const t = i / ticks, showLabel = i === ticks || (i % every === 0 && ticks - i >= every), at = new Date(start + t * span);
        const text = i === ticks ? 'reset' : month ? date(at) : days > 3 ? at.toLocaleDateString('en-US', { weekday: 'short' }) : at.toLocaleString('en-US', { month: 'short', day: 'numeric', hour: 'numeric' });
        axes += `<line x1="${x(t)}" x2="${x(t)}" y1="${T}" y2="${T + ch}" stroke="${COLOR.grid}"/>` +
          (showLabel ? `<text x="${x(t)}" y="${height - 6}" class="axis" text-anchor="${i === 0 ? 'start' : i === ticks ? 'end' : 'middle'}">${esc(text)}</text>` : '');
      }
      axes += [0, .5, 1].map(v => `<text x="${L - 6}" y="${y(v) + 3}" class="axis" text-anchor="end">${v * 100}%</text>`).join('');
      const bx = L + cw + 10, bw = 14, labelHeight = 26;
      // Top to bottom: expired, Redline jobs, used by you. Each label sits at
      // its segment's middle but is pushed down to keep clear of the one
      // above, so a thin slice never puts two labels on top of each other.
      const segments = measured ? [
        [final.used, 1, HATCH, 'expired at reset', COLOR.lostText],
        [final.you, final.used, COLOR.redline, 'Redline jobs', COLOR.redline],
        [0, final.you, COLOR.you, 'used by you', COLOR.youText],
      ] : [
        [final.used, 1, HATCH, 'expired at reset', COLOR.lostText],
        [0, final.used, COLOR.total, 'used in total', COLOR.muted],
      ];
      let nextTop = -Infinity;
      for (const [v0, v1, fill, text, color] of segments) {
        const top = y(v1), bottom = y(v0);
        side += `<rect x="${bx}" y="${top}" width="${bw}" height="${Math.max(0, bottom - top)}" fill="${fill}"/>`;
        if (v1 - v0 <= .015) continue;
        const labelTop = Math.max((top + bottom) / 2 - 8, nextTop);
        nextTop = labelTop + labelHeight;
        side += `<text x="${bx + bw + 7}" y="${labelTop + 12}" fill="${color}" class="side-value">${pct(v1 - v0)}%</text><text x="${bx + bw + 7}" y="${labelTop + 23}" class="side-label">${text}</text>`;
      }
    }
    const gap = x(1);
    return `<svg class="eff-fill" width="${width}" height="${height}" viewBox="0 0 ${width} ${height}" ${mini ? 'aria-hidden="true" focusable="false"' : `role="img" aria-label="${esc(label)}"`}>
      ${axes}
      <line x1="${L}" x2="${L + cw}" y1="${y(1)}" y2="${y(1)}" stroke="${COLOR.lostText}" stroke-dasharray="4 3" opacity=".7"/>
      ${mini ? '' : `<text x="${L + 4}" y="${y(1) - 4}" class="limit">100% of ${unit === 'mo' ? 'monthly' : 'weekly'} allowance</text>`}
      ${measured ? `<path d="${area(p => p.you, () => 0)}" fill="${COLOR.you}" opacity=".9"/>
      <path d="${area(p => p.used, p => p.you)}" fill="${COLOR.redline}"/>` : `<path d="${area(p => p.used, () => 0)}" fill="${COLOR.total}" opacity=".9"/>`}
      ${mini ? `<rect x="${gap - 3}" y="${y(1)}" width="3" height="${Math.max(0, y(final.used) - y(1))}" fill="${HATCH}"/>`
        : `<rect x="${gap - 1}" y="${y(1)}" width="2" height="${Math.max(0, y(final.used) - y(1))}" fill="#f0524d"/>
         ${left > .08 ? `<text x="${gap - 8}" y="${(y(1) + y(final.used)) / 2 + 4}" class="never" text-anchor="end">${pct(left)}% never used ↘</text>` : ''}`}
      ${side}</svg>`;
  }

  // History: one bar per window on a real time axis, bottom-up you, Redline,
  // lost; an early reset gets an amber tick.
  function timeline(account, width, height, showEarly) {
    const windows = account.history || [];
    if (!windows.length || width <= 0) return '';
    const labelH = 16, ch = height - labelH;
    const t0 = new Date(windows[0].started_at).getTime(), t1 = new Date(windows[windows.length - 1].ended_at).getTime(), span = Math.max(1, t1 - t0);
    const x = at => (new Date(at).getTime() - t0) / span * width;
    const bars = windows.map(window => {
      const x0 = x(window.started_at), x1 = x(window.ended_at), bw = Math.max(1.5, x1 - x0 - (x1 - x0 > 8 ? 2 : .6));
      const measured = known(window.redline), used = Math.min(1, window.used), redline = measured ? Math.min(used, window.redline) : 0, you = used - redline;
      return `<g><title>${esc(`${date(window.started_at)} – ${date(window.ended_at)}${window.kind === 'early' ? ' (early reset)' : ''}: ${pct(used)}% used, ${pct(1 - used)}% lost${known(window.redline) ? `, ${pct(redline)}% by Redline jobs` : ''}`)}</title>
        <rect x="${x0}" y="${ch * (1 - you)}" width="${bw}" height="${ch * you}" fill="${measured ? COLOR.you : COLOR.total}" data-part="${measured ? 'you' : 'used'}"/>
        <rect x="${x0}" y="${ch * (1 - used)}" width="${bw}" height="${ch * redline}" fill="${COLOR.redline}"/>
        <rect x="${x0}" y="0" width="${bw}" height="${ch * (1 - used)}" fill="${HATCH}"/>
        ${window.kind === 'early' && showEarly ? `<rect class="early-tick" x="${x0}" y="-3" width="${bw}" height="2" fill="${COLOR.early}"/>` : ''}</g>`;
    }).join('');
    const months = [];
    for (let d = new Date(new Date(t0).getFullYear(), new Date(t0).getMonth() + 1, 1); d.getTime() < t1; d = new Date(d.getFullYear(), d.getMonth() + 1, 1)) months.push(d);
    const labels = months.map(month => `<text x="${x(month)}" y="${height - 3}" class="axis" text-anchor="middle">${month.toLocaleDateString('en-US', { month: 'short' })}</text>`).join('');
    const summary = `${account.label}: ${account.windows} window${account.windows === 1 ? '' : 's'}, ${pct(account.used)}% used on average, ${amount(account.lost, account.unit)} lost${known(account.redline) ? `, ${amount(account.redline, account.unit)} used by Redline jobs` : ''}`;
    return `<svg class="eff-timeline" width="${width}" height="${height + 3}" viewBox="0 -3 ${width} ${height + 3}" role="img" aria-label="${esc(summary)}">${bars}${labels}</svg>`;
  }

  // Many accounts over a range: account × calendar week, colored by allowance
  // lost that week. The leaderboard below carries the numbers.
  function heatmap(list, width) {
    const week = 7 * 864e5;
    const ends = list.flatMap(account => account.history.map(window => new Date(window.ended_at).getTime()));
    const first = new Date(Math.min(...ends)), last = Math.max(...ends);
    // Calendar weeks in the viewer's time zone, Monday first; built from
    // local dates so daylight-saving changes don't shift the boundaries.
    const weekStart = i => new Date(first.getFullYear(), first.getMonth(), first.getDate() - ((first.getDay() + 6) % 7) + 7 * i).getTime();
    const start = weekStart(0);
    let weeks = 1;
    while (weekStart(weeks) <= last) weeks++;
    const labelW = 132, numW = 54, gridW = Math.max(60, width - labelW - numW - 12 - 24), gap = weeks > 60 ? 1 : 3;
    const cw = Math.max(1, (gridW - gap * (weeks - 1)) / weeks);
    const color = value => { const t = Math.min(1, value / .6); return `rgb(${Math.round(46 + 194 * t)},${Math.round(110 - 28 * t)},${Math.round(80 - 3 * t)})`; };
    const row = account => {
      const cells = Array.from({ length: weeks }, (_, i) => {
        const from = weekStart(i), to = weekStart(i + 1), x = i * (cw + gap);
        const windows = account.history.filter(window => { const at = new Date(window.ended_at).getTime(); return at >= from && at < to; });
        if (!windows.length) return `<rect x="${x}" width="${cw}" height="22" rx="4" fill="#171b1f"/>`;
        const lost = windows.reduce((sum, window) => sum + window.lost, 0), redline = windows.reduce((sum, window) => sum + (window.redline || 0), 0);
        return `<g><title>${esc(`${account.label}, week of ${date(from)}: ${windows.length} reset${windows.length > 1 ? 's' : ''}, ${pct(lost)}% of a ${account.unit === 'mo' ? 'month' : 'week'} lost${redline > .005 ? ', Redline jobs ran' : ''}`)}</title>
          <rect x="${x}" width="${cw}" height="22" rx="${Math.min(4, cw / 3)}" fill="${color(lost)}"/>
          ${redline > .005 && cw >= 9 ? `<circle cx="${x + cw - 5.5}" cy="5.5" r="2.5" fill="#fff" opacity=".9"/>` : ''}
          ${windows.length > 1 && cw >= 12 ? `<text x="${x + 3}" y="19" class="count">${windows.length}</text>` : ''}</g>`;
      }).join('');
      return `<div class="eff-hm-row" role="row" data-eff-row><div class="eff-acct" role="rowheader">${logo(account, true)}${accountLink(account, 'heat', `<strong>${esc(account.label)}</strong>`)}</div>
        <svg width="${gridW}" height="22" viewBox="0 0 ${gridW} 22" aria-hidden="true" focusable="false">${cells}</svg>
        <b class="num ${tone(account.used)}" role="cell">${pct(account.used)}%</b><span class="eff-chev-cell" aria-hidden="true">${CHEVRON}</span></div>`;
    };
    const axis = Array.from({ length: weeks }, (_, i) => {
      const at = new Date(weekStart(i));
      return at.getDate() <= 7 && cw * 7 > 24 ? `<text x="${i * (cw + gap)}" y="10" class="axis">${at.toLocaleDateString('en-US', { month: 'short' })}</text>` : '';
    }).join('');
    return `<div class="eff-hm" role="table" aria-label="Allowance lost each calendar week, per account">${list.map(row).join('')}
      <div class="eff-hm-row axis-row" aria-hidden="true"><span></span><svg width="${gridW}" height="14" viewBox="0 0 ${gridW} 14">${axis}</svg><span class="axis-used">used</span><span></span></div></div>`;
  }

  function rankedTable(list, unit, lastWindow, mini) {
    return `<div class="eff-table-wrap"><table class="eff-table">
      <thead><tr><th><span class="sr-only">Rank</span></th><th>Account</th><th class="bar-col">${lastWindow ? 'Last window' : 'Average window'}</th><th class="num">Used</th><th class="num">Lost</th><th class="num">Redline</th>${lastWindow && mini ? '<th>Over the window</th>' : ''}<th class="num">${lastWindow ? 'Ended' : 'Windows'}</th><th class="chev-col"></th></tr></thead>
      <tbody>${list.map((account, index) => `<tr data-account="${esc(account.provider_account_id)}" data-eff-row>
        <td class="rank">${index + 1}</td>
        <td><div class="eff-acct">${logo(account)}<div>${accountLink(account, 'ranked', `<strong>${esc(account.label)}</strong>`)}<small>${unit === 'mo' ? 'monthly' : 'weekly'} · ${esc(providerName(account.provider))}</small></div></div></td>
        <td class="bar-col"><div class="eff-bar">${stack(account.used, rlShare(account), known(account.redline))}</div></td>
        <td class="num ${tone(account.used)}" data-col="used">${pct(account.used)}%</td>
        <td class="num" data-col="lost">${lastWindow ? `${pct(1 - account.used)}%` : amount(account.lost, unit)}</td>
        <td class="num" data-col="redline">${redlineCell(account.redline, lastWindow, unit)}</td>
        ${lastWindow && mini ? `<td class="mini-col">${fillChart({ ...account, unit }, 130, 34, true)}</td>` : ''}
        <td class="num muted">${lastWindow ? `${date(account.last_window.ended_at)}${account.last_window.kind === 'early' ? ' <span class="eff-pill">early</span>' : ''}`
          : `${account.windows}${account.early_windows ? ` <span class="eff-pill">${account.early_windows} early</span>` : ''}`}</td>
        <td class="chev-col" aria-hidden="true">${CHEVRON}</td></tr>`).join('')}</tbody></table></div>`;
  }

  // Narrow screens: one plain row per account, as in the mobile mockup.
  function leaderboard(list, unit, lastWindow) {
    return `<ol class="eff-board">${list.map((account, index) => `<li data-account="${esc(account.provider_account_id)}">${accountLink(account, 'board', `<div class="top"><span class="rank">${index + 1}</span>${logo(account)}<div><strong>${esc(account.label)}</strong>
      <small>${lastWindow ? `ended ${date(account.last_window.ended_at)}${account.last_window.kind === 'early' ? ' · early' : ''} · ` : ''}${amount(account.lost, unit)} lost${known(account.redline) && account.redline >= .005 ? ` · <span class="good">+${amount(account.redline, unit).replace(` ${unit}`, '')} Redline</span>` : ''}</small></div>
      <b class="num ${tone(account.used)}">${pct(account.used)}%</b>${CHEVRON}</div><div class="eff-bar">${stack(account.used, rlShare(account), known(account.redline))}</div>`, 'eff-board-link')}</li>`).join('')}</ol>`;
  }

  function hero(group, list) {
    const last = state.range === 'last', unit = group.unit, totals = group.totals, digits = last ? 2 : 1;
    const used = `<div class="panel eff-stat big"><span class="label">Allowance used · ${rangeLabel(state.range, unit)}</span><b>${pct(totals.used)}%</b>
      <small>${last ? (list.length > 1 ? `across ${list.length} accounts’ latest windows` : `window ended ${date(list[0].last_window.ended_at)}`)
        : `across ${totals.windows} window${totals.windows === 1 ? '' : 's'}${totals.early_windows ? ` (${totals.early_windows} ended by an early reset)` : ''}`}</small></div>`;
    const lost = `<div class="panel eff-stat lost"><span class="label">Lost at reset</span><b>${fixed(totals.lost, digits)}<small>${unit}</small></b><small>${longUnit(unit)} of paid allowance that expired unused</small></div>`;
    const redline = known(totals.redline)
      ? `<div class="panel eff-stat rec"><span class="label">Used by Redline jobs</span><b>${fixed(totals.redline, digits)}<small>${unit}</small></b><small>allowance Redline put to work that would otherwise have expired${coverage(list) ? ` · ${coverage(list)}` : ''}</small></div>`
      : `<div class="panel eff-stat rec unknown"><span class="label">Used by Redline jobs</span><b>—</b><small>Not measured yet: Redline needs a calibrated allowance to price its jobs.</small></div>`;
    let fourth;
    if (list.length > 1) {
      const best = list[0];
      fourth = `<span class="label">Most efficient</span><b class="name">${esc(best.label)}</b><small>${pct(best.used)}% used · ${amount(best.lost, unit)} lost</small>`;
    } else {
      const account = list[0];
      const lifetime = state.range === 'all' ? null : findAccount(allTime, account.provider_account_id)?.account;
      if (lifetime) {
        const delta = Math.round((account.used - lifetime.used) * 100);
        fourth = `<span class="label">Vs. its all-time average</span><b class="name">${delta >= 0 ? '▲' : '▼'} ${Math.abs(delta)} pts</b><small>all-time average is ${pct(lifetime.used)}% used</small>`;
      } else {
        fourth = `<span class="label">Account</span><b class="name">${esc(account.label)}</b><small>${account.windows} window${account.windows === 1 ? '' : 's'} · ${esc(providerName(account.provider))}</small>`;
      }
    }
    return `<div class="eff-hero">${used}${lost}${redline}<div class="panel eff-stat">${fourth}</div></div>`;
  }

  // Narrow screens: one compact card, as in the mobile mockup and the Android
  // tab, so the ranking starts on the first screen.
  function summary(group, list) {
    const last = state.range === 'last', unit = group.unit, totals = group.totals, digits = last ? 2 : 1, scope = coverage(list);
    const figure = (label, value, cls) => `<div class="eff-figure"><span class="label">${label}</span><b class="${cls}">${value}</b></div>`;
    return `<div class="panel eff-summary"><span class="label">Weekly allowance used · ${rangeLabel(state.range, unit)}</span><b class="eff-summary-used">${pct(totals.used)}%</b>
      <div class="eff-summary-row">${figure('Lost', `${fixed(totals.lost, digits)} ${unit}`, 'bad')}${figure('Redline', known(totals.redline) ? `+${fixed(totals.redline, digits)} ${unit}` : '—', known(totals.redline) ? 'good' : 'eff-unknown')}${figure(last ? 'Accounts' : 'Windows', last ? list.length : totals.windows, '')}</div>
      ${scope ? `<small>Redline use ${scope}; — means not measured yet.</small>` : !known(totals.redline) ? '<small>— Redline use isn’t measured until an account has a calibrated allowance.</small>' : ''}</div>`;
  }

  // Claims recovery only when Redline's share was measured and non-zero.
  function callout(group) {
    const { redline } = group.totals, unit = group.unit, digits = state.range === 'last' ? 2 : 1, scope = coverage(group.accounts);
    if (!known(redline) || redline <= .005) return '';
    // Compare with what was lost on the same (measured) accounts only.
    const lost = group.accounts.filter(account => known(account.redline)).reduce((sum, account) => sum + account.lost, 0);
    const share = redline / (redline + lost || 1);
    const measured = group.accounts.filter(account => known(account.redline)).length, period = state.range === 'last' ? 'in the last window' : state.range === 'all' ? 'over all time' : `over the ${rangeLabel(state.range, unit)}`;
    // A partial measurement puts its scope inside the claim itself.
    const one = measured === 1;
    const claim = `${scope ? `On the ${one ? 'one account' : `${measured} accounts`} it can measure, Redline` : 'Redline'} recovered ${pct(share)}% of the allowance that was going to expire`;
    const without = scope ? `Without queued jobs ${one ? 'that account' : 'those accounts'} would have lost about ${fixed(redline + lost, digits)} ${longUnit(unit)}, not ${fixed(lost, digits)}.`
      : `Without queued jobs about ${fixed(redline + lost, digits)} ${longUnit(unit)} would have been lost, not ${fixed(lost, digits)}.`;
    return `<div class="eff-callout"><div class="big">+${fixed(redline, digits)} ${unit}</div><p><b>${claim}</b> ${period}. ${without}</p></div>`;
  }

  const accountHead = (account, unit, detail, list) => `<div class="eff-acct">${logo(account)}<div>${list ? accountLink(account, list, `<strong>${esc(account.label)}</strong>`) : `<strong>${esc(account.label)}</strong>`}<small>${unit === 'mo' ? 'monthly' : 'weekly'} · ${esc(providerName(account.provider))}${detail}</small></div></div>`;

  function weeklyBody(group, width, narrow) {
    const list = group.accounts.map(account => ({ ...account, unit: group.unit })), n = list.length, last = state.range === 'last';
    const inner = width - (narrow ? 34 : 42), earlyOn = state.early && !last;
    if (last && n <= 2) {
      const single = n === 1 && !narrow;
      const cards = list.map(account => {
        const w = single || narrow ? inner : Math.floor((width - 14) / 2) - 42;
        const detail = single ? ` · ${date(account.last_window.started_at)} – ${date(account.last_window.ended_at)}` : ` · ended ${date(account.last_window.ended_at)}${account.last_window.kind === 'early' ? ' (early)' : ''}`;
        return `<article class="panel eff-card" data-account="${esc(account.provider_account_id)}"><div class="eff-card-head">${accountHead(account, group.unit, detail, 'cards')}<div class="eff-figure"><b class="${tone(account.used)}">${pct(account.used)}%</b><small>used · ${pct(1 - account.used)}% lost</small></div></div>
          ${single ? '<p class="eff-note">How the week’s allowance filled up. Whatever is still empty at the reset expires.</p>' : ''}
          ${fillChart(account, w, single ? 260 : narrow ? 190 : 200, false)}${single ? legend(false, unmeasured(list), noneMeasured(list)) : ''}</article>`;
      }).join('');
      return n === 1 && !narrow ? cards : `<div class="eff-grid2">${cards}</div>${legend(false, unmeasured(list), noneMeasured(list))}`;
    }
    if (last) {
      return `<section class="panel eff-ranked" aria-labelledby="eff-ranked-title"><div class="eff-card-head"><h2 id="eff-ranked-title">Ranked by allowance used</h2>${narrow ? '' : legend(false, unmeasured(list), noneMeasured(list))}</div>
        ${narrow ? leaderboard(list, group.unit, true) + legend(false, unmeasured(list), noneMeasured(list)) : rankedTable(list, group.unit, true, true)}</section>`;
    }
    if (n <= 2) {
      return list.map(account => `<article class="panel eff-card" data-account="${esc(account.provider_account_id)}"><div class="eff-card-head">${accountHead(account, group.unit, ` · ${account.windows} window${account.windows === 1 ? '' : 's'}${account.early_windows ? ` · ${account.early_windows} ended early` : ''}`, 'cards')}
        <div class="eff-figures"><div class="eff-figure"><b class="${tone(account.used)}">${pct(account.used)}%</b><small>used</small></div><div class="eff-figure"><b class="bad">${fixed(account.lost, 1)}</b><small>${longUnit(group.unit)} lost</small></div><div class="eff-figure"><b class="${known(account.redline) ? 'good' : 'eff-unknown'}">${known(account.redline) ? fixed(account.redline, 1) : '—'}</b><small>${longUnit(group.unit)} by Redline</small></div></div></div>
        ${timeline(account, inner, narrow ? (n === 1 ? 150 : 110) : (n === 1 ? 230 : 150), state.early)}</article>`).join('') + timelineLegend(earlyOn, list);
    }
    if (narrow) {
      return `<section class="panel eff-ranked" aria-labelledby="eff-board-title"><div class="eff-card-head"><h2 id="eff-board-title">Leaderboard</h2><span class="eff-note">avg used</span></div>${leaderboard(list, group.unit, false)}${legend(false, unmeasured(list), noneMeasured(list))}</section>`;
    }
    return `<section class="panel eff-heat" aria-labelledby="eff-heat-title"><div class="eff-card-head"><div><h2 id="eff-heat-title">Every week, every account</h2><p class="eff-sub">Each cell is a calendar week · greener = less lost · a number means several resets that week · white dot = Redline jobs ran</p></div>
        <div class="eff-legend"><span><i class="heat0"></i>0% lost</span><span><i class="heat30"></i>30%</span><span><i class="heat60"></i>60%+</span></div></div>${heatmap(list, inner)}</section>
      <section class="panel eff-ranked" aria-labelledby="eff-board-title"><div class="eff-card-head"><h2 id="eff-board-title">Leaderboard · ${rangeLabel(state.range, group.unit)}</h2>${legend(false, unmeasured(list), noneMeasured(list))}</div>${rankedTable(list, group.unit, false, false)}</section>`;
  }

  function monthlySection(group, width, narrow) {
    if (!group) return '';
    const list = group.accounts.map(account => ({ ...account, unit: 'mo' })), totals = group.totals, last = state.range === 'last';
    const inner = width - (narrow ? 34 : 42);
    const figures = `<div class="eff-figures left"><div class="eff-figure"><b class="${tone(totals.used)}">${pct(totals.used)}%</b><small>used</small></div><div class="eff-figure"><b class="bad">${fixed(totals.lost, 2)} mo</b><small>lost</small></div><div class="eff-figure"><b class="${known(totals.redline) ? 'good' : 'eff-unknown'}">${known(totals.redline) ? `+${fixed(totals.redline, 2)} mo` : '—'}</b><small>by Redline</small></div></div>`;
    const content = last ? (narrow ? leaderboard(list, 'mo', true) : rankedTable(list, 'mo', true, true))
      : list.map(account => `<div class="eff-monthly-row" data-eff-row><div class="eff-monthly-account">${accountHead(account, 'mo', ` · ${account.windows} month${account.windows === 1 ? '' : 's'}`, 'monthly')}${CHEVRON}</div>${timeline(account, inner, 90, false)}</div>`).join('');
    // Bars (last window) follow each account; timelines follow their windows.
    const key = last ? legend(false, unmeasured(list), noneMeasured(list)) : timelineLegend(false, list);
    return `<section id="eff-monthly" class="eff-section" aria-labelledby="eff-monthly-title"><div class="eff-section-title"><h2 id="eff-monthly-title">Monthly quotas${state.range === 'last' ? '' : ` · ${rangeLabel(state.range, 'mo')}`}</h2><span class="eff-note">Measured against each account’s monthly allowance, kept out of the weekly totals above.</span></div>
      <div class="panel"><div class="eff-card-head">${figures}${narrow ? '' : key}</div>${content}${narrow ? key : ''}</div></section>`;
  }

  // ---------- account detail ----------
  // One account in the single-account design: hero, the last window's
  // fill-up chart, then its history (all time when the range is the last window).
  const backLink = () => `<a class="eff-back" href="${esc(urlFor({ ...state, account: null }))}" data-eff-back><span aria-hidden="true">←</span> All accounts</a>`;
  function detailBody(found, width, narrow) {
    const { group, account } = found, unit = group.unit, last = state.range === 'last', monthly = unit === 'mo';
    const inner = width - (narrow ? 34 : 42), lw = account.last_window;
    const scope = { unit, accounts: [account], totals: { windows: account.windows, early_windows: account.early_windows, used: account.used, lost: account.lost, redline: account.redline } };
    const fill = `<article class="panel eff-card eff-detail-card" aria-labelledby="eff-fill-title"><div class="eff-card-head"><div><h2 id="eff-fill-title">${last ? 'Last window' : 'Latest window'} · ${date(lw.started_at)} – ${date(lw.ended_at)}${lw.kind === 'early' ? ' <span class="eff-pill">early reset</span>' : ''}</h2>
        <p class="eff-sub">How the ${monthly ? 'month' : 'week'}’s allowance filled up. Whatever is still empty at the reset expires.</p></div>
        <div class="eff-figure"><b class="${tone(lw.used)}">${pct(lw.used)}%</b><small>used · ${pct(1 - lw.used)}% lost</small></div></div>
        ${fillChart(account, inner, narrow ? 200 : 250, false)}${legend(false, !known(lw.redline), !known(lw.redline))}</article>`;
    return hero(scope, [account]) + callout(scope) + fill + detailHistory(account, inner, narrow);
  }
  function detailHistory(account, inner, narrow) {
    const last = state.range === 'last', unit = account.unit;
    const head = text => `<div class="eff-card-head"><div><h2 id="eff-history-title">History · ${rangeLabel(last ? 'all' : state.range, unit)}</h2><p class="eff-sub">${text}</p></div>`;
    const wrap = content => `<article class="panel eff-card eff-detail-card" aria-labelledby="eff-history-title">${content}</article>`;
    const intro = `One bar per completed window, oldest first${last ? ', since tracking began (not only the last window)' : ''}. The hatched top of each bar expired at its reset.`;
    let history = account;
    if (last) {
      if (allTimeState !== 'ready') {
        return wrap(`${head(intro)}</div>${allTimeState === 'failed'
          ? '<p class="eff-note" role="status">The all-time history couldn’t be loaded. <button class="quiet-button" type="button" data-eff-retry>Try again</button></p>'
          : '<div class="eff-history-skeleton skeleton-line" role="status" aria-label="Loading history"></div>'}`);
      }
      const found = findAccount(allTime, account.provider_account_id);
      if (!found) return wrap(`${head(intro)}</div><p class="eff-note">No other completed windows for this account.</p>`);
      history = found.account;
    }
    const figures = `<div class="eff-figures"><div class="eff-figure"><b class="${tone(history.used)}">${pct(history.used)}%</b><small>avg used</small></div><div class="eff-figure"><b class="bad">${fixed(history.lost, 1)}</b><small>${longUnit(unit)} lost</small></div><div class="eff-figure"><b class="${known(history.redline) ? 'good' : 'eff-unknown'}">${known(history.redline) ? fixed(history.redline, 1) : '—'}</b><small>${longUnit(unit)} by Redline</small></div></div>`;
    const count = `${history.windows} window${history.windows === 1 ? '' : 's'}${history.early_windows ? ` · ${history.early_windows} ended by an early reset` : ''}`;
    return wrap(`${head(`${intro} ${count}.`)}${figures}</div>${timeline(history, inner, narrow ? 150 : 210, state.early)}${timelineLegend(state.early && history.early_windows > 0, [history])}`);
  }
  // The account isn't in this report: say so and offer the way back.
  function detailMissing() {
    const known = findAccount(allTime, state.account), label = known?.account.label;
    const scope = state.range === 'last' ? 'yet' : `in the ${rangeLabel(state.range, known?.group.unit)}`;
    return `<div class="panel eff-message empty" role="status"><h2>Nothing to show for this account</h2><p>${label ? esc(label) : 'This account'} has no completed window ${scope}${state.early ? '' : ' (early resets are hidden)'}. Pick a longer range, or go back to all accounts.</p>${backLink()}</div>`;
  }

  function message(kind, heading, text, retry) {
    return `<div class="panel eff-message ${kind}" role="${kind === 'error' ? 'alert' : 'status'}"><h2>${heading}</h2><p>${text}</p>${retry ? '<button class="quiet-button" type="button" data-eff-retry>Try again</button>' : ''}</div>`;
  }

  // ---------- render ----------
  function render() {
    const width = body.clientWidth || 1200, narrow = width < 680;
    lastWidth = width;
    const accounts = (report?.groups || []).reduce((sum, group) => sum + group.accounts.length, 0);
    const found = state.account && report && !loading ? findAccount(report, state.account) : null;
    syncHeading();
    body.setAttribute('aria-busy', String(loading));
    announce(loading ? 'Loading efficiency…' : failure ? 'Efficiency failed to load.'
      : state.account ? (found ? `${found.account.label}, ${rangeLabel(state.range, found.group.unit)}: ${pct(found.account.used)}% used.` : `This account has no completed window in the ${rangeLabel(state.range)}.`)
      : accounts ? `Efficiency for the ${rangeLabel(state.range)} loaded: ${accounts} account${accounts === 1 ? '' : 's'}.` : `No completed windows in the ${rangeLabel(state.range)}.`);
    if (loading) {
      body.innerHTML = `<div class="eff-loading" role="status"><div class="eff-hero">${'<div class="panel eff-stat skeleton-line"></div>'.repeat(4)}</div><div class="panel eff-skeleton skeleton-line"></div><p class="eff-note">Reading every completed window… this can take a few seconds on a long history.</p></div>`;
      return;
    }
    if (failure) {
      body.innerHTML = failure.status === 404
        ? message('error', 'Efficiency needs a newer Redline service', 'This Redline service doesn’t report allowance efficiency yet. Update Redline and restart the service, then reload this page.', false)
        : message('error', 'Couldn’t load efficiency', `The efficiency report failed to load: ${esc(failure.message)}.`, true);
      return;
    }
    if (state.account) {
      body.innerHTML = found ? detailBody(found, width, narrow) : detailMissing();
      return;
    }
    const weekly = weeklyGroup(), monthly = monthlyGroup();
    if (!weekly && !monthly) {
      body.innerHTML = message('empty', 'No completed windows yet', state.range === 'last'
        ? 'Windows appear here after Redline observes an account’s first weekly reset. Leave Redline running through a reset and this page fills in.'
        : `No window ended in the ${rangeLabel(state.range)}${state.early ? '' : ' (early resets are hidden)'}. Windows appear here after Redline observes an account’s first weekly reset.`, false);
      return;
    }
    body.innerHTML = (weekly ? (narrow ? summary(weekly, weekly.accounts) : hero(weekly, weekly.accounts)) + callout(weekly) + weeklyBody(weekly, width, narrow) : '') + monthlySection(monthly, width, narrow);
  }

  // Shared hatch for "lost at reset"; kept rendered (not display:none) so
  // patterns resolve in every browser.
  document.body.insertAdjacentHTML('beforeend', `<svg class="eff-defs" width="0" height="0" aria-hidden="true" focusable="false"><defs>
    <pattern id="eff-hatch" width="6" height="6" patternUnits="userSpaceOnUse" patternTransform="rotate(45)"><rect width="6" height="6" fill="#a8322f"/><rect width="3" height="6" fill="#f0524d"/></pattern></defs></svg>`);
  syncControls();
  document.addEventListener('DOMContentLoaded', load);
})();
