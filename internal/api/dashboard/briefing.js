// Shared desktop/mobile briefing. A visit is acknowledged only after its
// rendered snapshot is visible; live events never advance this snapshot.
(() => {
  const esc = value => String(value ?? '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
  const TTL = 30 * 60 * 1000;
  const empty = () => ({headline:'No new outcomes yet',summary:[],counts:{},needs_you:[],outcomes:[],background:{},omitted_counts:{}});
  const time = value => {
    const date = new Date(value);
    return Number.isFinite(date.getTime()) ? date.toLocaleString(undefined, {month:'short',day:'numeric',hour:'numeric',minute:'2-digit'}) : '';
  };
  const artifactLinks = artifacts => (artifacts || []).filter(a => /^https?:\/\//i.test(a.url || '')).map(a => `<a href="${esc(a.url)}" target="_blank" rel="noreferrer">${esc(a.label || 'Artifact')} ↗</a>`).join('');
  function evidence(job) {
    const warnings = (job.warnings || []).map(w => `<li>${esc(w)}</li>`).join('');
    return `<details class="briefing-job"><summary>${esc(job.task_name || job.task_id)} <span>${esc(({completed:'Completed',needs_you:'Needs you',running:'Continuing',waiting:'Queued or waiting for capacity',stopped:'Stopped'})[job.status] || job.status)}${job.attempts > 1 ? ` · ${job.attempts} attempts` : ''}</span></summary><div class="briefing-job-body">${job.summary ? `<p>Job reports: ${esc(job.summary)}</p>` : ''}${warnings ? `<ul class="briefing-warnings">${warnings}</ul>` : ''}<div class="briefing-links">${job.run_id ? `<button type="button" data-briefing-run="${esc(job.run_id)}">Open run details</button>` : ''}${artifactLinks(job.artifacts)}</div></div></details>`;
  }
  function create({root, request, scope = () => location.origin, onRun, onInbox, isActive = () => true, onSnapshot = () => {}}) {
    const meta = root.querySelector('[data-briefing-meta]'), content = root.querySelector('[data-briefing-content]'), error = root.querySelector('[data-briefing-error]'), refresh = root.querySelector('[data-briefing-refresh]');
    let snapshot = null, busy = false, ackBusy = false, acknowledged = false, ackFailed = false, timer = null, intersects = false, generation = 0, expiresAt = 0, note = '', cacheScope = '';
    const prefix = () => `redline.briefing.v1:${scope()}:`;
    const key = () => `${prefix()}${cacheScope}`;
    function cached() {
      if (!cacheScope) return null;
      try { const value = JSON.parse(sessionStorage.getItem(key())); return value?.expiresAt > Date.now() && value.data?.briefing ? value : null; } catch (_) { return null; }
    }
    function store() {
      if (!acknowledged || !snapshot || !cacheScope) return;
      try { sessionStorage.setItem(key(), JSON.stringify({expiresAt, data:snapshot})); } catch (_) {}
    }
    function showError(message) { error.textContent = message; error.hidden = !message; }
    function render(data) {
      snapshot = data; onSnapshot(data);
      const b = data.briefing || empty(), counts = b.counts || {}, background = b.background || {};
      const attention = b.needs_you || [], outcomes = b.outcomes || [];
      const omitted = Object.entries(b.omitted_counts || {}).filter(([,count]) => count > 0).map(([status,count]) => `${count} ${status.replaceAll('_',' ')}`).join(', ');
      meta.textContent = [time(data.generated_at) ? `As of ${time(data.generated_at)}` : 'Since your previous visit', note].filter(Boolean).join(' · ');
      const attentionText = counts.needs_you ? `${counts.needs_you} job${counts.needs_you === 1 ? ' needs' : 's need'} attention` : 'Nothing needs your attention';
      content.innerHTML = `<div class="briefing-overview"><h3>${esc(b.headline || 'No new outcomes yet')}</h3>${(b.summary || []).slice(0,3).map((line,index) => `<p>${esc(line)}${b.summary_sources?.[index]?.run_id ? ` <button type="button" data-briefing-run="${esc(b.summary_sources[index].run_id)}">Source run →</button>` : ''}</p>`).join('')}</div><section class="briefing-attention${counts.needs_you ? ' has-attention' : ''}" aria-label="Needs you"><h3>Needs you</h3><p>${esc(attentionText)}.${data.attention_checked_at ? ` Checked ${esc(time(data.attention_checked_at))}.` : ''}</p>${attention.map(job => `<article><h4>${esc(job.task_name || job.task_id)}</h4><p>${esc(job.reason || job.summary || 'This job stopped with an error. Open its run details to decide what to do next.')}</p>${evidence(job)}</article>`).join('')}</section>${outcomes.length ? `<details class="briefing-evidence"><summary>Evidence · ${outcomes.length} job${outcomes.length === 1 ? '' : 's'}</summary>${outcomes.map(evidence).join('')}</details>` : ''}${omitted ? `<p class="briefing-background">Additional outcomes summarized: ${esc(omitted)}. Individual details are omitted here.</p>` : ''}<div class="briefing-background">${background.in_progress ? `<p>${background.in_progress} run${background.in_progress === 1 ? '' : 's'} in progress.</p>` : ''}${counts.waiting ? `<p>${counts.waiting} job${counts.waiting === 1 ? '' : 's'} queued or waiting for capacity.</p>` : ''}${background.open_followups ? `<p><button type="button" data-briefing-inbox>${background.open_followups} optional suggestion${background.open_followups === 1 ? '' : 's'} in Inbox →</button></p>` : ''}</div>`;
      content.querySelectorAll('[data-briefing-run]').forEach(button => button.addEventListener('click', () => onRun?.(button.dataset.briefingRun)));
      content.querySelectorAll('[data-briefing-inbox]').forEach(button => button.addEventListener('click', () => onInbox?.()));
      intersects = false; observer.disconnect(); observer.observe(content.querySelector('.briefing-overview'));
    }
    function visible() {
      if (!intersects || document.visibilityState !== 'visible' || !isActive() || root.hidden) return false;
      // Observer delivery can lag a scroll or layout change. Recheck geometry
      // at the acknowledgement deadline instead of trusting its cached ratio.
      const overview = content.querySelector('.briefing-overview');
      const rect = overview?.getBoundingClientRect();
      if (!rect || rect.width <= 0 || rect.height <= 0 || getComputedStyle(overview).visibility !== 'visible') return false;
      const width = Math.max(0, Math.min(rect.right, document.documentElement.clientWidth) - Math.max(rect.left, 0));
      const height = Math.max(0, Math.min(rect.bottom, document.documentElement.clientHeight) - Math.max(rect.top, 0));
      return width * height >= rect.width * rect.height * 0.5;
    }
    async function acknowledge() {
      if (!snapshot || acknowledged || ackBusy || ackFailed || !visible()) return;
      const data = snapshot, epoch = generation;
      if (!(data.through_sequence > (data.checked_through || 0))) { acknowledged = true; store(); return; }
      ackBusy = true; refresh.disabled = true;
      try {
        await request('/v1/digest/check', {method:'POST',body:JSON.stringify({through_sequence:data.through_sequence, ...(data.cache_scope ? {cache_scope:data.cache_scope} : {})})});
        if (epoch !== generation || snapshot !== data) return;
        acknowledged = true; showError(''); store();
      } catch (err) {
        if (epoch !== generation) return;
        if (err.status === 401) { clear(); showError('Sign in again to load your briefing.'); }
        else { ackFailed = true; showError('Could not save this visit. Your briefing is still here. Refresh briefing to retry.'); }
      } finally { ackBusy = false; refresh.disabled = busy; }
    }
    function visibilityChanged() {
      clearTimeout(timer); timer = null;
      if (visible() && snapshot && !acknowledged && !ackFailed && !busy) timer = setTimeout(acknowledge,1000);
    }
    function currentAttention(base, fresh) {
      const old = base.briefing || empty(), next = fresh.briefing || empty();
      const ready = old.total_jobs ? `${old.total_jobs} job result${old.total_jobs === 1 ? '' : 's'} ready.` : '';
      const needs = next.counts?.needs_you || 0;
      const attention = needs ? `${needs} job${needs === 1 ? ' needs' : 's need'} your attention.` : '';
      const headline = [ready,attention].filter(Boolean).join(' ') || 'No new results since your last visit.';
      const runs = new Map([...(base.runs || []), ...(fresh.runs || [])].map(run => [run.id,run]));
      return {...base, attention_checked_at:fresh.generated_at, runs:[...runs.values()], briefing:{...old, headline, needs_you:next.needs_you || [], background:next.background || {}, counts:{...old.counts, needs_you:next.counts?.needs_you || 0, waiting:next.counts?.waiting || 0, running:next.counts?.running || 0}, omitted_counts:{...old.omitted_counts, needs_you:next.omitted_counts?.needs_you || 0}}};
    }
    async function load({refresh:explicit = false} = {}) {
      if (busy || ackBusy) return false;
      busy = true; refresh.disabled = true; clearTimeout(timer);
      const epoch = generation;
      try {
        // Always authenticate a live response before reading session storage.
        const fresh = await request('/v1/digest');
        if (epoch !== generation) return false;
        if (snapshot && snapshot.cache_scope !== fresh.cache_scope) clear();
        cacheScope = fresh.cache_scope || '';
        showError(''); ackFailed = false;
        const saved = !snapshot && !explicit ? cached() : null;
        if (saved) {
          expiresAt = saved.expiresAt; acknowledged = true; note = fresh.briefing?.total_jobs > 0 ? 'Saved for this visit · New results available — Refresh briefing' : 'Saved for this visit';
          render(currentAttention(saved.data, fresh)); store();
        } else if (explicit && snapshot && !(fresh.briefing?.total_jobs > 0)) {
          note = 'No newer results';
          // Preserve the useful narrative, but failures may have recovered.
          acknowledged = acknowledged || snapshot.through_sequence <= (fresh.checked_through || 0);
          render(currentAttention(snapshot, fresh)); store();
        } else {
          expiresAt = Date.now() + TTL; note = ''; acknowledged = false;
          render(fresh);
        }
        return true;
      } catch (err) {
        if (epoch !== generation) return false;
        if (err.status === 401) clear();
        showError(`Could not load briefing: ${err.message}. Try Refresh briefing.`);
        return false;
      } finally { busy = false; refresh.disabled = false; visibilityChanged(); }
    }
    function clear() {
      generation++; clearTimeout(timer); timer = null;
      try { for (const item of Object.keys(sessionStorage)) if (item.startsWith(prefix())) sessionStorage.removeItem(item); } catch (_) {}
      snapshot = null; acknowledged = false; ackFailed = false; onSnapshot(null);
      content.replaceChildren(); meta.textContent = 'Briefing unavailable';
    }
    const observer = new IntersectionObserver(entries => { intersects = entries.some(entry => entry.isIntersecting && entry.intersectionRatio >= 0.5); visibilityChanged(); }, {threshold:0.5});
    // A modal can obscure an intersecting panel without scrolling it away.
    new MutationObserver(visibilityChanged).observe(document.body, {subtree:true, attributes:true, attributeFilter:['open']});
    document.addEventListener('visibilitychange', visibilityChanged);
    window.addEventListener('pageshow', visibilityChanged);
    refresh.addEventListener('click', () => load({refresh:true}));
    return {load, visibilityChanged, clear};
  }
  window.RedlineBriefing = {create};
})();
