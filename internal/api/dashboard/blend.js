// Shared dashboard services call these hooks only in the new layout.
function createDashboardLayout() {
  const all = (s) => [...document.querySelectorAll(s)];
  const html = escapeHTML;
  const add = (parent, where, content) =>
    $(parent).insertAdjacentHTML(where, content);
  const click = (id, fn) => $(id).addEventListener("click", fn);
  const icons = {
    Queue: "M3 6h18M3 12h18M3 18h12",
    Usage: "M4 19V9m8 10V4m8 15v-7",
    Resets: "M20 11a8 8 0 1 0-2 6m2-12v6h-6",
    Activity: "M2 12h5l3-9 4 18 3-9h5",
    Decisions: "M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0M12 7v5l3 2",
    Efficiency: "M3 17l7-7 4 4 7-9m-6 0h6v6",
    Settings: "M4 7h6m4 0h6M4 17h10m4 0h2M10 5v4h4V5zM14 15v4h4v-4z",
    Profiles: "M3 7h18M3 17h18M8 4v6m8 4v6",
  };
  const icon = (k) =>
    `<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="${icons[k]}"/></svg>`;
  const pages = ["Queue", "Usage", "Resets", "Activity", "Decisions", "Efficiency"];
  const eff = location.pathname === "/efficiency";
  add(
    "body",
    "afterbegin",
    `<aside id="side"><nav aria-label="Dashboard pages">${pages.map((p) => `<a href="${p === "Efficiency" ? "/efficiency" : "/#" + p}" data-view="${p}">${icon(p)}${p}</a>`).join("")}<button id="profilesLink">${icon("Profiles")}Profiles</button></nav><div class="spacer"></div></aside>
<dialog id="accountSheet" aria-labelledby="accountName"><div class="dialog-head"><h2 id="accountName"></h2><button id="closeSheet" aria-label="Close">×</button></div><div id="account-error" role="alert" class="error-banner" hidden></div><div id="sheetBody"></div></dialog>`,
  );
  $("#side").prepend($(".brand"));
  const settings = $("#settings");
  settings.classList.remove("refresh");
  settings.innerHTML = icon("Settings") + "<span>Settings</span>";
  $("#side").append(settings, $("#layout-switch"));
  $("#scheduler-stop").insertAdjacentHTML(
    "afterend",
    '<button type="button" id="settingsEnable" class="quiet-button" hidden>Enable scheduling…</button>',
  );
  click("#settingsEnable", () => {
    $("#settings-dialog").close();
    showSchedulerSetup();
  });
  if (!eff) $(".brand").href = "#Queue";
  click("#profilesLink", () => $("#manage-profiles").click());
  add(
    ".topbar",
    "afterbegin",
    (eff ? '<span id="pageTitle"></span>' : '<h1 id="pageTitle"></h1>') +
      '<button type="button" id="scheduleState" aria-haspopup="dialog" title="Scheduling settings" disabled></button>',
  );
  click("#scheduleState", () => settings.click());
  add(
    ".summary-rail",
    "beforebegin",
    `
<form id="composeLive">
 <header><label for="draftPrompt">New job</label><button type="button" id="useTemplate" aria-haspopup="dialog"><svg viewBox="0 0 20 20" width="16" height="16" stroke="currentColor" fill="none" aria-hidden="true"><rect x="3" y="3" width="14" height="14" rx="2"/><path d="M3 8h14M9 8v9"/></svg>Templates</button></header>
 <section id="starter" hidden>
   <span><strong id="starterName"></strong><small id="starterTiming"></small></span>
   <button id="undoStarter" type="button">Undo template</button>
 </section>
 <textarea id="draftPrompt" rows="2" placeholder="Describe the work and how to verify it…" aria-label="New job prompt"></textarea>
 <footer><select id="quickProfile" aria-label="Execution profile"><option value="">Choose profile</option></select><button class="primary-button" type="submit">Review job →</button></footer>
</form>
<dialog id="templatePicker" aria-labelledby="templatesTitle"><header class="dialog-head"><h2 id="templatesTitle">Choose a template</h2><button type="button" aria-label="Close">×</button></header><input type="search" id="templateSearch" aria-label="Search templates" placeholder="Search templates…" autocomplete="off" autofocus><p id="templateHint"></p><div></div></dialog>
<section id="capacityView">
<div class="blendHead"><h2>Usage</h2><button class="quiet-button" id="manageAccounts">Manage accounts</button><div class="seg"><button data-style="rings">Rings</button><button data-style="bars">Bars</button></div></div>
<div id="ringLegend"></div><div id="families"></div>
</section>`,
  );
  add(
    ".queue-panel .section-head",
    "afterend",
    `<div id="filters"><input type="search" placeholder="Search jobs, IDs, profiles, statuses…" aria-label="Search jobs" id="query"><select id="statusFilter" aria-label="Job status"></select><select id="accountFilter" aria-label="Account"></select></div><div id="jobsLive"></div><div id="pagination"><button id="previous">← Previous</button><span></span><button id="next">Next →</button></div>`,
  );
  $(".queue-panel h1").outerHTML = "<h2>Jobs</h2>";
  $("#runs-list").parentElement.id = "activityView";
  $("#attempts-list").parentElement.id = "decisionView";
  let view = "Queue",
    page = 0,
    chart = "rings",
    selected = null;
  const expanded = new Set();
  const sheet = $("#accountSheet");
  function navigate() {
    view = eff
      ? "Efficiency"
      : pages.slice(0, -1).find((p) => location.hash.split("/")[0] === "#" + p) || "Queue";
    $("#pageTitle").textContent = view;
    document.title = view + " · Redline";
    all("a[data-view]").forEach((el) => {
      if (el.classList.toggle("active", el.dataset.view === view))
        el.setAttribute("aria-current", "page");
      else el.removeAttribute("aria-current");
    });
    for (const [selector, visible] of Object.entries({
      "#composeLive": view === "Queue",
      "#capacityView": ["Queue", "Usage"].includes(view),
      ".queue-panel": view === "Queue",
      "#activityView": view === "Activity",
      "#decisionView": view === "Decisions",
      ".lower-grid": ["Activity", "Decisions"].includes(view),
    }))
      $(selector).hidden = !visible;
    document.body.dataset.view = view;
    if (latestDashboard) capacity(latestDashboard);
    scrollTo(0, 0);
  }
  window.addEventListener("hashchange", navigate);
  navigate();
  const update = (el, markup) => {
    if (el._markup !== markup) {
      el.innerHTML = markup;
      el._markup = markup;
    }
  };
  function options(el, choices) {
    const old = el.value;
    update(
      el,
      choices
        .map(
          ([id, text]) => `<option value="${html(id)}">${html(text)}</option>`,
        )
        .join(""),
    );
    if ([...el.options].some((o) => o.value === old)) el.value = old;
  }
  function profileMatches(query) {
    const words = query.toLowerCase().trim().split(/\s+/);
    return profiles.filter((p) => {
      const text = [
        p.id,
        p.provider_account_id,
        p.repository,
        p.model,
        p.harness_type,
        p.workspace_provider,
      ]
        .join(" ")
        .toLowerCase();
      return words.every((w) => text.includes(w));
    });
  }

  // Keep the dashboard's native select as the committed value. A search is
  // transient until the user explicitly chooses a matching profile.
  function profilePicker(select) {
    const id = select.id + "Search";
    select.hidden = true;
    select.insertAdjacentHTML(
      "beforebegin",
      `<div class="profilePicker">
      <input type="text" role="combobox" aria-label="Search execution profiles" aria-autocomplete="list" aria-expanded="false" aria-controls="${id}List" autocomplete="off" spellcheck="false" id="${id}" placeholder="Search profiles…">
      <div id="${id}List" class="profileOptions" role="listbox" aria-label="Execution profiles" hidden></div>
    </div>`,
    );
    const input = $("#" + id),
      list = $("#" + id + "List");
    let matches = [],
      active = -1;
    function sync() {
      input.value = select.value;
      input.title = select.value
        ? select.selectedOptions[0].textContent
        : "Search by profile, account, model or repository";
    }
    function close() {
      list.hidden = true;
      input.setAttribute("aria-expanded", "false");
      input.removeAttribute("aria-activedescendant");
      sync();
    }
    function highlight(n) {
      if (!matches.length) {
        active = -1;
        input.removeAttribute("aria-activedescendant");
        return;
      }
      list.children[active]?.removeAttribute("aria-selected");
      active = (n + matches.length) % matches.length;
      const el = list.children[active];
      el.setAttribute("aria-selected", "true");
      input.setAttribute("aria-activedescendant", el.id);
      if (el.offsetTop < list.scrollTop) list.scrollTop = el.offsetTop;
      else if (
        el.offsetTop + el.offsetHeight >
        list.scrollTop + list.clientHeight
      )
        list.scrollTop = el.offsetTop + el.offsetHeight - list.clientHeight;
    }
    function show(query = "") {
      matches = profileMatches(query);
      if (query.trim()) {
        const q = query.trim().toLowerCase();
        const rank = (p) =>
          p.id.toLowerCase() === q
            ? 0
            : p.id.toLowerCase().startsWith(q)
              ? 1
              : 2;
        matches.sort((a, b) => rank(a) - rank(b));
      }
      list.innerHTML =
        matches
          .map((p, i) => {
            const repo = p.repository?.split(/[\\/]/).filter(Boolean).pop();
            const meta = [
              p.provider_account_id,
              p.model || p.harness_type,
              repo,
            ]
              .filter(Boolean)
              .join(" · ");
            return `<div role="option" id="${id}-${i}" data-index="${i}"><strong>${html(p.id)}${select.value === p.id ? " ✓" : ""}</strong><small>${html(meta)}</small></div>`;
          })
          .join("") || '<div role="status">No matching profiles</div>';
      list.hidden = false;
      input.setAttribute("aria-expanded", "true");
      list.scrollTop = 0;
      highlight(
        query
          ? 0
          : Math.max(
              0,
              matches.findIndex((p) => p.id === select.value),
            ),
      );
    }
    function choose(n) {
      const profile = matches[n];
      if (
        !profile ||
        !Array.from(select.options).some((o) => o.value === profile.id)
      )
        return;
      const changed = select.value !== profile.id;
      select.value = profile.id;
      close();
      input.select();
      if (changed) select.dispatchEvent(new Event("change", { bubbles: true }));
    }
    input.onfocus = () => input.select();
    input.onclick = () => {
      if (list.hidden) {
        input.select();
        show();
      }
    };
    input.oninput = () => show(input.value);
    input.onblur = close;
    input.onkeydown = (e) => {
      if (e.isComposing) return;
      if (e.key === "ArrowDown" || e.key === "ArrowUp") {
        e.preventDefault();
        if (list.hidden) show();
        else highlight(active + (e.key === "ArrowDown" ? 1 : -1));
      } else if (e.key === "Enter") {
        e.preventDefault();
        if (list.hidden) show();
        else choose(active);
      } else if (e.key === "Escape" && !list.hidden) {
        e.preventDefault();
        e.stopPropagation();
        close();
        input.select();
      }
    };
    list.onmousedown = (e) => e.preventDefault();
    list.onclick = (e) => {
      e.preventDefault();
      const el = e.target.closest("[data-index]");
      if (el) choose(Number(el.dataset.index));
    };
    select.addEventListener("change", sync);
    sync();
    return close;
  }
  const syncQuick = profilePicker($("#quickProfile"));
  const syncEditor = profilePicker($("#task-profile"));
  const cards = $("#profiles-list");
  cards.insertAdjacentHTML(
    "beforebegin",
    '<div class="profileDirectory"><input type="search" id="filterProfiles" placeholder="Filter profiles…" aria-label="Filter profiles"><p hidden>No matching profiles</p></div>',
  );
  const filter = $("#filterProfiles");
  filter.after(cards);
  function filterCards() {
    const matches = new Set(profileMatches(filter.value).map((p) => p.id));
    for (const card of cards.querySelectorAll("[data-profile]"))
      card.hidden = !matches.has(card.dataset.profile);
    $(".profileDirectory p").hidden = !profiles.length || matches.size > 0;
  }
  filter.oninput = filterCards;
  new MutationObserver(filterCards).observe(cards, { childList: true });
  $("#profiles-dialog").addEventListener("close", () => {
    filter.value = "";
    filterCards();
  });
  function fillProfiles() {
    options($("#quickProfile"), [
      ["", "Choose profile"],
      ...profiles.map((p) => [p.id, p.id + " · " + p.provider_account_id]),
    ]);
    syncQuick();
  }
  function error(msg) {
    $("#error-banner").hidden = false;
    $("#error-banner").textContent = msg;
  }

  $("#task-dialog").addEventListener("close", () => {
    reviewedDraft = null;
    fillProfiles();
  });

  const advanced = document.createElement("details");
  advanced.className = "moreJob";
  advanced.innerHTML =
    "<summary>Timing, priority & advanced options</summary><div></div>";
  for (const name of [
    "tier",
    "type",
    "interval",
    "firesale-interval",
    "priority",
    "prompt-file",
    "repo-change",
  ])
    advanced.lastChild.append($("#task-" + name).closest("label"));
  $("#task-schedule-field").before(advanced);
  $("#task-enabled-field").after($("#task-schedule-field"));
  $("#task-prompt").closest("label").before($("#task-name").closest("label"));
  const templateNote = document.createElement("small");
  templateNote.className = "field-note";
  advanced.before(templateNote);
  const workspaceAdvanced = $("#profile-form details.advanced-fields");
  if (workspaceAdvanced) {
    workspaceAdvanced.querySelector("summary").textContent =
      "Branch, cleanup & advanced commands";
    for (const id of [
      "profile-require-clean",
      "profile-cleanup",
      "profile-base-branch",
    ])
      workspaceAdvanced
        .querySelector(".advanced-grid")
        .prepend($("#" + id).closest("label"));
  }
  function taskOpened(id) {
    templateNote.hidden = true;
    advanced.open = Boolean(id && $("#task-prompt-file").value);
    syncEditor();

    $("#task-form .form-body").scrollTop = 0;
    $("#task-form .eyebrow").textContent = id ? "JOB · " + id : "NEW JOB";
    $("#task-dialog-title").textContent = id ? "Manage job" : "Review job";
    syncSummary();
  }
  function syncSummary() {
    const field = $("#task-tier");
    const recurring = $("#task-type").value === "recurring";
    const interval = $("#task-interval").value.trim();
    const firesale = $("#task-firesale-interval").value.trim();
    if (recurring || !$("#task-firesale-warning").hidden) advanced.open = true;
    advanced.firstChild.textContent =
      (field.selectedOptions[0]?.textContent || "Timing") +
      " · " +
      (recurring
        ? "Recurring · " +
          (interval || "Set interval") +
          (firesale ? " · Firesale " + firesale : "")
        : "Once") +
      " · P" +
      $("#task-priority").value +
      " · Options";
  }
  $("#task-form").addEventListener("change", syncSummary);
  $("#task-form").addEventListener("input", (e) => {
    if (advanced.contains(e.target)) syncSummary();
  });
  $("#task-form").addEventListener("focusin", (e) => {
    if (advanced.lastChild.contains(e.target)) advanced.open = true;
  });
  new MutationObserver(() => {
    if (!$("#task-form-error").hidden) advanced.open = true;
  }).observe($("#task-form-error"), { attributes: true });
  const draft = $("#draftPrompt");
  const efficiency = $('a[data-view="Efficiency"]');
  // Efficiency is a separate document. Keep an in-progress draft in its tab.
  efficiency.addEventListener("click", () => {
    efficiency.target = draft.value ? "_blank" : "_self";
  });
  const templateHistory = [];
  let starter = null;
  function timing(t) {
    return [
      t.type === "one_off" ? "Once" : "Recurring",
      t.type === "one_off" ? "" : duration(t.min_interval || 0),
      "Priority " + (t.priority ?? 50),
    ]
      .filter(Boolean)
      .join(" · ");
  }
  function showStarter(t) {
    starter = t;
    $("#starter").hidden = !t;
    $("#starterName").textContent = t?.name || "";
    $("#starterTiming").textContent = t ? timing(t) : "";
  }
  function setDraft(text) {
    draft.value = text;
    draft.focus();
    draft.setSelectionRange(0, 0);
    draft.scrollTop = 0;
  }
  function chooseStarter(t) {
    if (!t || t === starter) return;
    const previous = draft.value;
    let suffix = previous;
    if (starter) {
      // Preserve user additions after an intact starter. Never silently
      // discard changes made inside the prefilled instructions.
      if (previous.startsWith(starter.prompt)) {
        suffix = previous.slice(starter.prompt.length).replace(/^\n\n/, "");
      } else if (previous) {
        if (
          !confirm(
            "Replace the edited prompt with this template? Undo template will restore your current text.",
          )
        )
          return;
        suffix = "";
      }
    }
    templateHistory.push({ starter, text: previous });
    showStarter(t);
    setDraft([t.prompt, suffix].filter(Boolean).join("\n\n"));
  }
  click("#undoStarter", () => {
    const previous = templateHistory.at(-1);
    if (!previous) return;
    const current = draft.value;
    const intact = current.startsWith(starter.prompt);
    if (
      !intact &&
      current &&
      !confirm(
        "Undo this template and restore your previous draft? Your edits to the template will be discarded.",
      )
    )
      return;
    let restored = previous.text;
    if (intact) {
      const suffix = current.slice(starter.prompt.length).replace(/^\n\n/, "");
      if (!previous.starter) restored = suffix;
      else if (previous.text.startsWith(previous.starter.prompt))
        restored = [previous.starter.prompt, suffix]
          .filter(Boolean)
          .join("\n\n");
      else if (suffix)
        restored = [previous.text, suffix].filter(Boolean).join("\n\n");
    }
    templateHistory.pop();
    showStarter(previous.starter);
    setDraft(restored);
  });
  let reviewing = false;
  let reviewedDraft = null;
  async function review() {
    if (reviewing) return;
    reviewing = true;
    const submit = $("#composeLive [type=submit]");
    $("#composeLive").setAttribute("aria-busy", "true");
    submit.disabled = true;
    submit.textContent = "Loading…";
    const profile = $("#quickProfile").value;
    try {
      await loadProfiles(true);
      if (!profiles.length) return openOnboarding(3);
      if (profile && !profiles.some((p) => p.id === profile)) {
        fillProfiles();
        return error(
          "That profile is no longer available. Choose another profile.",
        );
      }
      await openTask("", profile);
      if (!$("#task-dialog").open) return;
      // The native template helper initializes timing and other job defaults.
      // Use the edited draft verbatim, even if the original text was removed.
      const prompt = draft.value;
      if (starter) {
        $("#task-template").value = starter.id;
        applyTaskTemplate();
        templateNote.textContent = $("#task-template-description").textContent;
        templateNote.hidden = false;
        syncSummary();
      } else if (prompt)
        // By code point: slicing UTF-16 units can cut an emoji in half.
        $("#task-name").value = Array.from(prompt.split("\n")[0]).slice(0, 72).join("");
      $("#task-prompt").value = prompt;
      reviewedDraft = { starter, text: draft.value };
      $("#task-name").focus();
    } catch (e) {
      error(e.message);
    } finally {
      reviewing = false;
      $("#composeLive").removeAttribute("aria-busy");
      submit.disabled = false;
      submit.textContent = "Review job →";
    }
  }
  $("#composeLive").onsubmit = (e) => {
    e.preventDefault();
    review();
  };
  const picker = $("#templatePicker");
  click("#templatePicker header button", () => picker.close());
  const searchTemplates = $("#templateSearch");
  function filterTemplates() {
    const words = searchTemplates.value.toLowerCase().trim().split(/\s+/);
    const choices = taskTemplates.filter((t) => {
      const text = [t.name, t.description, ...(t.requirements || [])]
        .join(" ")
        .toLowerCase();
      return words.every((word) => text.includes(word));
    });
    $("#templatePicker div").innerHTML =
      choices
        .map(
          (t) =>
            `<button type="button" data-choice="${html(t.id)}"><strong>${html(t.name)}${t === starter ? " ✓" : ""}</strong><small>${html(t.description || t.prompt)}</small><small class="templateTiming">${html(timing(t))}</small>${t.requirements?.length ? "<small>Requires " + html(t.requirements.join(" · ")) + "</small>" : ""}</button>`,
        )
        .join("") || '<p class="empty">No matching templates.</p>';
    picker.scrollTop = 0;
  }
  searchTemplates.oninput = filterTemplates;
  searchTemplates.onkeydown = (e) => {
    if (e.key === "Enter" && !e.isComposing) {
      e.preventDefault();
      $("#templatePicker [data-choice]")?.click();
    }
  };
  click("#useTemplate", async () => {
    try {
      await loadTaskTemplates();
      searchTemplates.value = "";
      $("#templateHint").textContent = starter
        ? "Choose a different starting prompt and job defaults."
        : draft.value
          ? "Template text will go above your draft. You can edit both together."
          : "Choose a starting prompt, then edit it in the composer.";
      filterTemplates();
      picker.showModal();
    } catch (e) {
      error(e.message);
    }
  });
  click("#templatePicker div", (e) => {
    const el = e.target.closest("button");
    if (!el) return;
    picker.close();
    chooseStarter(taskTemplates.find((t) => t.id === el.dataset.choice));
    draft.focus();
  });
  $("#draftPrompt").addEventListener("keydown", (e) => {
    if ((e.metaKey || e.ctrlKey) && e.key === "Enter") {
      e.preventDefault();
      $("#composeLive").requestSubmit();
    }
  });
  function taskCreated() {
    if (
      reviewedDraft?.text === draft.value &&
      reviewedDraft.starter === starter
    ) {
      draft.value = "";
      templateHistory.length = 0;
      showStarter(null);
      reviewedDraft = null;
    }
  }

  const pageSize = 25;
  function queue(tasks) {
    const now = Date.now();
    const counts = new Map();
    for (const t of tasks) counts.set(t.state, (counts.get(t.state) || 0) + 1);
    const held = tasks.filter((t) => resetHold(t, now)).length;
    const activeState = $("#statusFilter").value;
    if (held || activeState === "waiting_for_reset")
      counts.set("waiting_for_reset", held);
    if (activeState && !counts.has(activeState)) counts.set(activeState, 0);
    options($("#statusFilter"), [
      ["", "All states"],
      ...[...counts].map(([s, n]) => [
        s,
        (s === "waiting_for_reset" ? "Waiting for reset" : title(s)) +
          " (" +
          n +
          ")",
      ]),
    ]);
    options($("#accountFilter"), [
      ["", "All accounts"],
      ...latestDashboard.providers.map((p) => [
        p.id,
        p.label ? p.label + " · " + p.id : p.id,
      ]),
      ...[...new Set(tasks.map((t) => t.provider_account_id))]
        .filter((id) => id && !providerAccounts.includes(id))
        .map((id) => [id, id]),
    ]);
    const query = $("#query").value.toLowerCase().trim(),
      account = $("#accountFilter").value,
      state = $("#statusFilter").value;
    const filtered = tasks.filter(
      (t) =>
        (!account || t.provider_account_id === account) &&
        (!state ||
          (state === "waiting_for_reset"
            ? resetHold(t, now)
            : t.state === state)) &&
        (!query ||
          [
            t.id,
            t.name,
            t.state,
            t.execution_profile_id,
            t.provider_account_id,
            t.model,
            t.harness_type,
            t.dispatch_tier,
            dispatchTierLabel(t.dispatch_tier || "behind"),
          ]
            .join(" ")
            .toLowerCase()
            .includes(query)),
    );
    const n = filtered.length;
    page = Math.max(0, Math.min(page, Math.ceil(n / pageSize) - 1));
    const start = page * pageSize;
    $("#task-count").textContent =
      n === tasks.length
        ? n + (n === 1 ? " job" : " jobs")
        : n + " of " + tasks.length;
    for (const state of ["running", "failed", "disabled"]) {
      if (counts.get(state))
        $("#task-count").textContent += " · " + counts.get(state) + " " + state;
    }
    $("#task-count").classList.toggle(
      "count-attention",
      !!counts.get("failed"),
    );
    $("#previous").disabled = page === 0;
    $("#next").disabled = start + pageSize >= n;
    $("#pagination").hidden = n <= pageSize;
    $("#pagination span").textContent =
      start + 1 + "–" + Math.min(n, start + pageSize) + " of " + n;
    update(
      $("#jobsLive"),
      filtered
        .slice(start, start + pageSize)
        .map((t) => {
          const schedule = taskSchedule(t, now);
          const status = schedule.schedulerOff
            ? "Scheduler off"
            : schedule.retryNotBefore
              ? schedule.status
              : title(t.state);
          const waiting = schedule.retryNotBefore && !schedule.schedulerOff;
          const details = [
            t.id !== t.name ? t.id : "",
            t.provider_account_id,
            t.execution_profile_id,
            t.model || t.harness_type,
            schedule.recurrence,
            t.require_repo_change ? "Code changes only" : "",
          ]
            .filter(Boolean)
            .join(" · ");
          const tier = html(dispatchTierLabel(t.dispatch_tier || "behind"));
          return `<button class="jobLive${waiting ? " held" : ""}" title="${html(details)}" data-job="${html(t.id)}"><span class="sr-only">Manage </span><span class="priority">P${html(t.priority)}</span><span class="jobTitle"><strong>${html(t.name)}</strong><small>${html(details)}</small><small class="compactRule"><span>P${html(t.priority)} · </span>${tier}</small></span><span class="timeRule">${tier}</span>${statusBadge(schedule.statusClass, status, waiting)}<span>›</span></button>`;
        })
        .join("") || '<p class="empty">No matching jobs.</p>',
    );
  }

  for (const id of ["#query", "#accountFilter", "#statusFilter"])
    $(id).addEventListener("input", () => {
      page = 0;
      if (latestDashboard) queue(latestDashboard.tasks);
    });
  for (const [id, delta] of [
    ["#previous", -1],
    ["#next", 1],
  ])
    click(id, () => {
      page += delta;
      queue(latestDashboard.tasks);
      $("#filters").scrollIntoView({ block: "center" });
    });
  click("#jobsLive", (e) => {
    const el = e.target.closest("[data-job]");
    if (el) openTask(el.dataset.job);
  });
  const extra = (p) =>
    isAPICredits(p.provider) ||
    p.provider === "cursor" ||
    p.snapshot?.weekly?.period_seconds > 8 * 86400;
  function accountButton(p) {
    if (p.provider === "cursor") {
      const snap = p.snapshot;
      const m =
        !p.snapshot_stale && p.account_status !== "signed_out"
          ? snap?.weekly
          : null;
      const left =
        m && Number.isFinite(m.remaining)
          ? percent(m.remaining) + "% left"
          : "Unavailable";
      const value = m?.resets_at ? " · resets " + relative(m.resets_at) : "";
      return `<button type="button" data-account="${html(p.id)}" class="liveAccount balanceRow"><span class="ringCopy"><strong>${html(p.label || p.id)}</strong><small>Monthly · ${html(providerPressure(p).label + value)}</small></span><b>${left}</b><span>›</span></button>`;
    }
    const el = all("#usage-strip [data-provider-id]:not(.cursor-compact)").find(
      (el) => el.dataset.providerId === p.id,
    );
    const ring = chart === "rings" && !extra(p);
    const summary = ring
      ? null
      : el?.querySelector(".provider-trigger")?.cloneNode(true);
    if (summary) {
      if (antigravityPool(p))
        summary.querySelector(".provider-account").textContent =
          accountTitle(p);
      summary
        .querySelector(".provider-summary")
        ?.insertAdjacentHTML("beforeend", accountNotes(p));
    }
    const standard = summary?.innerHTML || html(p.id);
    return `<button type="button" data-account="${html(p.id)}" class="liveAccount ${ring ? "radial" : "linear"}">${ring ? ringSummary(p) : standard}<span aria-hidden="true">›</span></button>`;
  }
  function creditRow(p) {
    const balance = p.snapshot?.credits;
    const out = creditsSignedOut(p);
    const available = !out && !p.snapshot_stale && balance;
    const value = out
      ? "Session key needed"
      : !available
        ? "Unavailable"
        : cursorMoney(balance.promo_remaining) + " left";
    const expiry =
      available && balance.promo_remaining > 0 && balance.expires_at
        ? "Expires " + relative(balance.expires_at)
        : creditsPressure(p).label;
    return `<button type="button" data-account="${html(p.id)}" class="liveAccount balanceRow"><span class="ringCopy"><strong>${html(p.label || p.id)}</strong><small>${html(expiry)}</small></span><b>${html(value)}</b><span>›</span></button>`;
  }
  function providerSection(name, items, credits = []) {
    const icon = ["codex", "claude"].includes(name)
      ? `<img src="/assets/${name}.svg" alt="">`
      : "";
    const limit = view === "Usage" || expanded.has(name) ? items.length : 3;
    const ordered = [...items].sort(
      (a, b) => Number(!!b.snapshot_stale) - Number(!!a.snapshot_stale),
    );
    const header = items.length
      ? `<header>${icon}<strong>${html(providerName(name))}</strong><small>${items.length} account${items.length === 1 ? "" : "s"}</small></header>`
      : "";
    const balances = credits.length
      ? `<div class="issuer"><header>${items.length ? "" : icon}<strong>${html(providerName(credits[0].provider))}</strong><small>Promotional</small></header>${credits.map(creditRow).join("")}</div>`
      : "";
    return `<section class="accountGroup" data-family="${html(name)}">${header}
    ${ordered.slice(0, limit).map(accountButton).join("")}
    ${items.length > 3 && view !== "Usage" ? `<button class="moreAccounts" data-more="${html(name)}">${limit < items.length ? "Show all " + items.length + " accounts ↓" : "Show fewer ↑"}</button>` : ""}
    ${balances}</section>`;
  }
  // Grok's monthly account can schedule work. Bot usage, spend and balances
  // are a separate report and must never inherit the account controls.
  function grokSection(accounts, report) {
    if (!accounts.length && !report) return "";
    const meters = report?.meters || [];
    const stale = report && (!report.fetched_at || cursorStale(report));
    const usage = (label, group, rows) => {
      if (!rows.length) return "";
      const lines = rows
        .map((m) => {
          const amount = cursorDescribe(m, false)
            .slice(String(m.label).length)
            .trim();
          const value = stale ? "Was " + amount : amount;
          return `<span class="pool"><span>${html(m.label)}</span><b>${html(value)}</b></span>`;
        })
        .join("");
      const reset = rows[0].resets_at;
      const timing =
        !stale && reset && rows.every((m) => m.resets_at === reset)
          ? " · resets " + relative(reset)
          : "";
      const chartSvg =
        chart === "rings" && !stale ? grokRings(rows, group) : "";
      return `<button class="liveAccount grokUsage" data-cursor="${group}">${chartSvg}<span class="ringCopy"><strong>${html(label)}</strong>${lines}<small>${html((stale ? "Fresh usage required" : group === "weekly" ? "Usage only" : "Monthly") + timing)}</small></span><span>›</span></button>`;
    };
    const monthly = usage(
      "Grok models",
      "monthly",
      meters.filter((m) => m.group === "monthly"),
    );
    const weekly = usage(
      "Weekly",
      "weekly",
      meters.filter((m) => m.group === "weekly"),
    );
    return `<section class="accountGroup" data-family="cursor"><header><svg width="21" height="21" viewBox="0 0 1024 1024" aria-hidden="true"><path fill="currentColor" d="M 395.479 633.828 L 735.91 381.105 C 752.599 368.715 776.454 373.548 784.406 392.792 C 826.26 494.285 807.561 616.253 724.288 699.996 C 641.016 783.739 525.151 802.104 419.247 760.277 L 303.556 814.143 C 469.49 928.202 670.987 899.995 796.901 773.282 C 896.776 672.843 927.708 535.937 898.785 412.476 L 899.047 412.739 C 857.105 231.37 909.358 158.874 1016.4 10.6326 C 1018.93 7.11771 1021.47 3.60279 1024 0 L 883.144 141.651 V 141.212 L 395.392 633.916"/><path fill="currentColor" d="M 325.226 695.251 C 206.128 580.84 226.662 403.776 328.285 301.668 C 403.431 226.097 526.549 195.254 634.026 240.596 L 749.454 186.994 C 728.657 171.88 702.007 155.623 671.424 144.2 C 533.19 86.9942 367.693 115.465 255.323 228.382 C 147.234 337.081 113.244 504.215 171.613 646.833 C 215.216 753.423 143.739 828.818 71.7385 904.916 C 46.2237 931.893 20.6216 958.87 0 987.429 L 325.139 695.339"/></svg><strong>Grok</strong><small>Cursor${report ? " · " + html(cursorState(report).label) : ""}</small></header>
      ${accounts.map(accountButton).join("")}
      ${monthly}${weekly}
      ${report ? `<button type="button" data-cursor="all" class="moreAccounts">${!weekly ? "Grok Bot not reported · " : ""}Usage, spend & credits →</button>` : ""}</section>`;
  }
  function capacity(data) {
    all("[data-style]").forEach((b) => {
      b.setAttribute(
        "aria-pressed",
        b.classList.toggle("selected", b.dataset.style === chart),
      );
    });
    const groups = new Map(),
      credits = new Map();
    for (const p of data.providers) {
      const bucket = isAPICredits(p.provider) ? credits : groups;
      const name =
        bucket === credits
          ? isClaudeCredits(p.provider)
            ? "claude"
            : "codex"
          : p.provider;
      if (!bucket.has(name)) bucket.set(name, []);
      bucket.get(name).push(p);
    }
    const names = new Set([
      "codex",
      "claude",
      ...groups.keys(),
      ...credits.keys(),
    ]);
    names.delete("cursor");
    const sections = [...names]
      .filter((n) => groups.has(n) || credits.has(n))
      .map((n) => providerSection(n, groups.get(n) || [], credits.get(n)));
    const grok = grokSection(groups.get("cursor") || [], data.cursor_usage);
    const rings = data.providers.filter((p) => !extra(p));
    $("#ringLegend").hidden = chart !== "rings" || !rings.length;
    update($("#ringLegend"), ringKey(rings.every((p) => p.provider === "muse")));
    const cols = [[], []];
    sections.forEach((s, i) => cols[i % 2].push(s));
    if (grok) cols[sections.length === 1 ? 1 : 0].push(grok);
    update(
      $("#families"),
      cols
        .filter((c) => c.length)
        .map((c) => `<div class="accountColumn">${c.join("")}</div>`)
        .join("") || '<p class="empty">Waiting for account data.</p>',
    );
    for (const trigger of all(
      "#families [data-account],#families [data-cursor]",
    )) {
      trigger.setAttribute("aria-haspopup", "dialog");
      trigger.setAttribute("aria-controls", "accountSheet");
    }
  }
  function sheetContent() {
    const p = latestDashboard.providers.find((item) => item.id === selected);
    const card = p
      ? all("#usage-strip [data-provider-id]:not(.cursor-compact)").find(
          (c) => c.dataset.providerId === selected,
        )
      : selected === null
        ? $("#usage-strip .cursor-compact")
        : null;
    if (!card) {
      sheet.close();
      return;
    }
    const detail = card.querySelector(".provider-detail");
    if (!detail) return;
    const body = $("#sheetBody");
    $("#account-error").hidden = true;
    const switching = document.activeElement.matches(".switchAccount select");
    const scroll = body.scrollTop;
    const peers = p
      ? latestDashboard.providers.filter((item) => item.provider === p.provider)
      : [];
    const index = peers.indexOf(p);
    $("#accountName").textContent = p
      ? providerName(p.provider) + " · " + accountTitle(p)
      : "Grok · Cursor usage";
    const hero =
      p && !extra(p)
        ? `<div class="heroRing">${ringSummary(p, true)}</div>${ringKey(p.provider === "muse")}`
        : "";
    if (p) loadCapacityEvidence(card);
    body.innerHTML =
      (peers.length > 1
        ? `<div class="switchAccount"><button type="button" aria-label="Previous account" ${index === 0 ? "disabled" : ""}>‹</button><select aria-label="Select account">${peers.map((item) => `<option value="${html(item.id)}" ${item.id === selected ? "selected" : ""}>${html(accountTitle(item))}</option>`).join("")}</select><small>${index + 1} / ${peers.length}</small><button type="button" aria-label="Next account" ${index === peers.length - 1 ? "disabled" : ""}>›</button></div>`
        : "") + hero;
    if (peers.length > 1) {
      const jump = (id) => {
        restoreDetail();
        selected = id;
        sheetContent();
        body.scrollTop = 0;
        $("#sheetBody select").focus({ preventScroll: true });
      };
      $(".switchAccount select").onchange = (e) => jump(e.target.value);
      $(".switchAccount button:first-child").onclick = () =>
        jump(peers[index - 1].id);
      $(".switchAccount button:last-child").onclick = () =>
        jump(peers[index + 1].id);
    }
    body.append(detail);
    if (p?.banked_reset_settings) {
      const reset = document.createElement("button");
      reset.id = "accountReset";
      reset.className = "quiet-button";
      const rule = p.banked_reset_settings;
      reset.textContent =
        "Banked resets · " +
        (rule.on_expiry === "redeem" && !rule.automatic_available
          ? "Automatic use unavailable"
          : resetAction(rule)) +
        " ›";
      reset.onclick = () => openResetSettings(p.id);
      body.append(reset);
    }

    if (p) {
      const count = latestDashboard.tasks.filter(
        (t) => t.provider_account_id === p.id,
      ).length;
      body.insertAdjacentHTML(
        "beforeend",
        `<button class="quiet-button" id="seeJobs">View ${count} job${count === 1 ? "" : "s"} →</button> <button class="quiet-button" id="manageAccount">Manage account</button>`,
      );
      click("#manageAccount", () => {
        sheet.close();
        $("#settings-dialog").addEventListener("close", () => {
          const card = $(`#families [data-account="${CSS.escape(p.id)}"]`);
          (card || $("#manageAccounts")).focus();
        }, { once: true });
        showAccountSettings(p.id);
      });
      click("#seeJobs", () => {
        sheet.close();
        $("#query").value = "";
        $("#statusFilter").value = "";
        $("#accountFilter").value = p.id;
        page = 0;
        queue(latestDashboard.tasks);
        location.hash = "Queue";
        setTimeout(() => $("#filters").scrollIntoView({ block: "center" }), 30);
      });
    }
    if (switching) $(".switchAccount select")?.focus({ preventScroll: true });
    body.scrollTop = scroll;
  }
  function restoreDetail() {
    const card =
      selected === null
        ? $("#usage-strip .cursor-compact")
        : all("#usage-strip [data-provider-id]:not(.cursor-compact)").find(
            (c) => c.dataset.providerId === selected,
          );
    const detail = $("#sheetBody .provider-detail");
    if (card && detail && !card.querySelector(".provider-detail"))
      card.append(detail);
    $("#sheetBody").replaceChildren();
  }
  sheet.addEventListener("close", restoreDetail);
  click("#closeSheet", () => sheet.close());
  click("#capacityView", (e) => {
    const b = e.target.closest("button");
    if (!b) return;
    if (b.id === "manageAccounts") return showAccountSettings(null);
    if (b.hasAttribute("data-account") || b.hasAttribute("data-cursor")) {
      selected = b.dataset.account ?? null;
      sheetContent();
      sheet.showModal();
      if (b.dataset.cursor === "weekly" || b.dataset.cursor === "monthly") {
        $(
          "#sheetBody [data-testid=cursor-group-" + b.dataset.cursor + "]",
        )?.scrollIntoView({ block: "nearest" });
      }
      return;
    }
    if (b.dataset.style) chart = b.dataset.style;
    if (b.dataset.more) {
      const key = b.dataset.more;
      expanded.has(key) ? expanded.delete(key) : expanded.add(key);
    }
    // The redraw replaces the clicked toggle, so its replacement takes focus.
    if (latestDashboard) keepingFocus(() => capacity(latestDashboard));
  });
  // Refresh the report when its grace period expires between live events.
  function cursorExpired() {
    if (latestDashboard && !eff) {
      capacity(latestDashboard);
      if (sheet.open && selected === null) sheetContent();
    }
  }
  function beforeRender(data) {
    // Detach the open panel while the native dashboard wires fresh controls.
    const old = $("#sheetBody .provider-detail");
    const editing =
      sheet.open &&
      document.activeElement.matches(
        "#sheetBody [data-provider-policy],#sheetBody [data-provider-concurrency]",
      ) &&
      data.providers.some((p) => p.id === selected);
    if (old && !editing) old.remove();
    return editing;
  }
  let demoProfilesRequested = false;
  function afterRender(data, editing) {
    // Synthetic dashboards skip the first-run guide which normally loads profiles.
    if (!eff && data.demo?.synthetic && !demoProfilesRequested) {
      demoProfilesRequested = true;
      loadProfiles().catch((e) => {
        demoProfilesRequested = false;
        error(e.message);
      });
    }
    $("#settingsEnable").hidden = data.scheduler.enabled;
    $("#scheduleState").classList.toggle("enabled", data.scheduler.enabled);
    $("#scheduleState").disabled = false;
    $("#scheduleState").textContent = data.scheduler.enabled
      ? "Auto-run on"
      : "Auto-run off";
    if (!eff) capacity(data);
    const unread = data.unread_runs || 0;
    const activity = $("a[data-view=Activity]");
    activity.dataset.unread = unread ? String(unread) : "";
    activity.setAttribute("aria-label", unread ? `Activity, ${unread} unread` : "Activity");
    if (sheet.open && !editing) sheetContent();
  }
  document.addEventListener("keydown", (e) => {
    if (
      eff ||
      e.ctrlKey ||
      e.metaKey ||
      e.altKey ||
      $("dialog[open]") ||
      e.isComposing ||
      e.defaultPrevented ||
      e.target.isContentEditable ||
      e.target.matches("input,textarea,select")
    )
      return;
    if (e.key === "/" || e.key === "n") {
      e.preventDefault();
      const target = $(e.key === "/" ? "#query" : "#composeLive textarea");
      // The URL can already point at Activity while its hashchange is queued.
      // Return to Queue before focusing even if the old view is still visible.
      if (view !== "Queue" || (location.hash && location.hash !== "#Queue")) {
        window.addEventListener("hashchange", () => target.focus(), { once: true });
        location.hash = "Queue";
      } else target.focus();
    } else if (view === "Queue" && (e.key === "[" || e.key === "]")) {
      const button = $(e.key === "[" ? "#previous" : "#next");
      if (!$("#pagination").hidden && !button.disabled) {
        e.preventDefault();
        button.click();
      }
    }
  });
  return {
    profilesLoaded: fillProfiles,
    queue,
    beforeRender,
    afterRender,
    taskOpened,
    taskCreated,
    cursorExpired,
  };
}
