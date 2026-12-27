function windowArc(data, r, stroke) {
  const circle = (color, dash = "100 0", start = 0) =>
    `<circle cx="50" cy="50" r="${r}" fill="none" stroke="${color}" stroke-width="${stroke}" pathLength="100" stroke-dasharray="${dash}" transform="rotate(${start * 3.6 - 90} 50 50)"/>`;
  let svg = circle("#30373e");
  if (!data) return svg;
  const { left, mark, state, fill } = data;
  const solid = state === "spare" ? mark : left;
  if (solid) svg += circle(fill, solid + " 100");
  if (state === "spare" || state === "behind") {
    const delta = Math.abs(left - mark),
      start = Math.min(mark, left);
    const color = state === "spare" ? "#62c9d0" : "#ff635e";
    const stripes = Math.max(1, Math.round(delta * r * 0.015));
    const d = delta / (stripes * 2);
    svg +=
      circle(color + "35", delta + " 100", start) +
      circle(
        color,
        Array(stripes)
          .fill(d + " " + d)
          .join(" ") + " 0 100",
        start,
      );
  }
  if (state !== "unknown") {
    svg += `<g transform="rotate(${mark * 3.6} 50 50)"><path d="M50 ${50 - r - stroke / 2 - 1}v${stroke + 2}" stroke="#0d0f12" stroke-width="4"/><path d="M50 ${50 - r - stroke / 2 - 1}v${stroke + 2}" stroke="white" stroke-width="2"/></g>`;
  }
  return svg;
}
function ringKey(weeklyOnly = false) {
  const windows = weeklyOnly ? "<span>◎ Weekly</span>" : "<span>◎ Weekly outside</span><span>⊙ 5h inside</span>";
  return `<div class="ringKey">${windows}<span><i></i>Even pace</span><span><i class="spare"></i>Spare</span><span><i class="behind"></i>Behind</span></div>`;
}
function capacityRing(week, session, weeklyOnly) {
  const describe = (d) =>
    d ? d.left + "% left, " + d.label + ", " + d.reset : "unavailable";
  const label = weeklyOnly ? "Weekly" : "5h " + (session ? session.left + "%" : "—");
  const detail = weeklyOnly ? "" : ". Five hour " + describe(session);
  return `<svg class="quotaRing" role="img" aria-label="Weekly ${describe(week)}${detail}" viewBox="0 0 100 100">
${windowArc(week, 43, 8.5)}${weeklyOnly ? "" : windowArc(session, 32, 6.5)}
<text x="50" y="51" text-anchor="middle" font-size="21" font-weight="680" fill="${week?.left < 35 ? week.fill : "#f2f0ed"}">${week ? week.left + "%" : "—"}</text>
<text x="50" y="66" text-anchor="middle" font-size="11.5" fill="${session?.left < 35 ? session.fill : "#b3bbc3"}">${label}</text></svg>`;
}

// The UI only explains pace. Eligibility always comes from Redline.
function liveWindow(window, period, now) {
  if (!window || !Number.isFinite(window.remaining)) return null;
  const left = percent(window.remaining);
  const ms = Date.parse(window.resets_at) - now;
  const valid = Number.isFinite(ms) && Date.parse(window.resets_at) > 0;
  const mark = valid
    ? 100 - percent(1 - ms / (1000 * (window.period_seconds || period)))
    : null;
  const gap = left - mark;
  const state =
    !valid || mark >= 100
      ? "unknown"
      : mark === 0
        ? "even"
        : gap >= 15
          ? "spare"
          : gap < -5
            ? "behind"
            : "even";
  const label = {
    unknown: "Pace unknown",
    even: "On pace",
    behind: -gap + " pts behind",
    spare: gap + " pts spare",
  }[state];
  const m = Math.ceil(ms / 60000);
  const reset = !valid
    ? "No reset time"
    : ms <= 0
      ? "Reset due"
      : m >= 1440
        ? Math.floor(m / 1440) + "d " + Math.floor((m % 1440) / 60) + "h"
        : m >= 60
          ? Math.floor(m / 60) + "h " + (m % 60) + "m"
          : m + "m";
  return {
    left,
    mark,
    state,
    label,
    reset,
    fill: left < 15 ? "#ff7b72" : left < 35 ? "#efbd62" : "#72d9a4",
  };
}
function windowsFor(p) {
  const snap = p.snapshot;
  if (
    !snap ||
    p.snapshot_stale ||
    signedOut(p) ||
    p.account_status === "signed_out"
  )
    return [null, null];
  const now = Date.parse(latestDashboard.generated_at);
  const week = snap.weekly_unavailable
    ? null
    : liveWindow(snap.weekly, 604800, now);
  const short = snap.short_window_not_started
    ? {
        left: 100,
        state: "unknown",
        reset: "First use",
        label: "Not started",
        fill: "#72d9a4",
      }
    : snap.short_window_unavailable
      ? null
      : liveWindow(snap.short, 18000, now);
  return [week, short];
}
function paceLine(label, d) {
  return `<span class="paceLine"><span>${label}</span>${d ? `<span class="${d.state}">${d.label}</span><span>↻ ${d.reset}</span>` : "<span>Unavailable</span>"}</span>`;
}
function accountTitle(p) {
  const pool = antigravityPool(p);
  const name = p.label || p.id;
  return pool && pool !== name ? name + " · " + pool : name;
}
function accountNotes(p) {
  const balance =
    p.display_balance &&
    !(p.label || "").includes(p.display_balance) &&
    !p.snapshot_stale &&
    !signedOut(p) &&
    p.account_status !== "signed_out" &&
    p.snapshot?.weekly
      ? `<small class="duetBalance">${escapeHTML(p.display_balance)}</small>`
      : "";
  const primer =
    p.primer_error || p.primer?.supported === false
      ? '<small class="behind">Primer unavailable</small>'
      : p.primer?.settings?.enabled
        ? '<small class="primerOn">Window primer on</small>'
        : "";
  return balance + primer;
}
function ringSummary(p, large = false) {
  const [week, short] = windowsFor(p);
  const pressure = providerPressure(p);
  const name = accountTitle(p);
  const warning = p.snapshot_stale || p.account_status === "signed_out";
  const login = loginCommand(p.provider);
  const status =
    signedOut(p) || p.account_status === "signed_out"
      ? login
        ? "Signed out · run " + login
        : p.provider === "duet"
          ? "Open Duet’s Usage settings"
          : "Signed out"
      : pressure.label;
  const weekly =
    p.snapshot?.weekly_unavailable && !warning
      ? '<span class="paceLine"><span>Weekly</span><span>Not reported</span></span>'
      : paceLine("Weekly", week);
  const weeklyOnly = p.provider === "muse";
  const info =
    week || short
      ? weekly +
        (weeklyOnly ? "" : short || p.snapshot?.short || p.snapshot?.short_window_unavailable
          ? paceLine("5-hour", short)
          : '<span class="paceLine"><span>5-hour</span><span>No 5h limit</span></span>')
      : `<small class="behind loginHint">${escapeHTML(status)}</small>`;
  return `${capacityRing(week, short, weeklyOnly)}<span class="ringCopy"><strong title="${escapeHTML(name)}">${escapeHTML(name)}</strong>${info}${accountNotes(p)}${large ? "" : pendingResetNote(p)}${large ? "" : `<small>${escapeHTML([p.snapshot?.plan, !week && !short ? "" : p.paused ? "Paused" : p.active_runs ? p.active_runs + " running" : pressure.label].filter(Boolean).join(" · "))}</small>`}</span>`;
}

// Same order as the labeled model pool rows. No denominator means no ring.
function grokRings(rows, group) {
  const windows = rows
    .filter((m) => cursorLimit(m) && Number.isFinite(m.used))
    .slice(0, 3)
    .map((m) =>
      liveWindow(
        {
          remaining: Math.max(0, 1 - m.used / m.limit),
          resets_at: m.resets_at,
          period_seconds: m.window_seconds,
        },
        group === "weekly" ? 604800 : 2592000,
        Date.parse(latestDashboard.generated_at),
      ),
    );
  if (!windows.length) return "";
  return `<svg class="quotaRing" viewBox="0 0 100 100" aria-hidden="true">${windows.map((w, i) => windowArc(w, 43 - i * 10, 7)).join("")}
 <text x="50" y="55" text-anchor="middle" font-size="17" font-weight="650" fill="currentColor">${windows[0].left}%</text></svg>`;
}
