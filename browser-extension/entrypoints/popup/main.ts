import { browser } from "wxt/browser";
import {
  suggestedID,
  type Account,
  type Candidate,
  type State,
  type Vendor,
} from "../../lib/protocol";
import { RELEASES_URL } from "../../lib/setup";
import "./style.css";

const el = <T extends HTMLElement = HTMLElement>(id: string) =>
  document.getElementById(id) as T;
let current: State | undefined;
let renderedCandidates: string | undefined;
let renderedAccounts: string | undefined;
let requesting = false;

const labels: Record<Account["status"], string> = {
  valid: "Connected",
  saved: "Not checked",
  missing: "Sign-in needed",
  expired: "Session expired",
  locked: "Keychain locked",
  unavailable: "Store unavailable",
  unverified: "Couldn’t verify",
};
const vendorName = (v: Vendor) => (v === "openai" ? "OpenAI" : "Claude");
const dashboardName = (v: Vendor) =>
  v === "openai" ? "OpenAI Platform" : "Claude Console";

function node<K extends keyof HTMLElementTagNameMap>(
  tag: K,
  text = "",
  className = "",
) {
  const item = document.createElement(tag);
  if (text) item.textContent = text;
  if (className) item.className = className;
  return item;
}
function button(
  text: string,
  className: string,
  click: () => void,
  label?: string,
) {
  const item = node("button", text, className);
  item.type = "button";
  if (label) item.setAttribute("aria-label", label);
  item.onclick = click;
  return item;
}
function head(
  title: string,
  meta: string,
  status: string,
  tone: string,
  vendor: Vendor,
) {
  const wrap = node("div", "", "card-head");
  const titles = node("div", "", "title");
  titles.append(node("strong", title));
  if (meta) titles.append(node("span", meta, "meta"));
  const identity = node("div", "", "identity");
  const logo = node("img");
  logo.src = `/providers/${vendor === "anthropic" ? "claude" : "openai"}.svg`;
  logo.alt = `${vendorName(vendor)} logo`;
  logo.width = logo.height = 24;
  logo.className = `provider-logo ${vendor}`;
  identity.append(logo, titles);
  wrap.append(identity, node("span", status, `status ${tone}`));
  return wrap;
}

function candidateCard(c: Candidate) {
  const matched = c.matches.length > 0;
  const card = node("article", "", `card candidate${matched ? " match" : ""}`);
  card.setAttribute("aria-label", c.name || c.organization);
  card.append(
    head(
      c.name || c.organization,
      `${dashboardName(c.vendor)} organization`,
      matched ? "Ready" : "New",
      matched ? "ready" : "new",
      c.vendor,
    ),
    node("code", c.organization, "org"),
  );
  if (matched) {
    c.matches.forEach((id, index) => {
      const account = current?.accounts.find((a) => a.id === id);
      const name = account?.label || id;
      card.append(
        button(
          `Save session to ${name}`,
          index === 0 ? "primary" : "secondary",
          () => void send({ action: "save", id, candidate: c.token }),
        ),
      );
    });
    return card;
  }
  card.append(
    node(
      "p",
      "This organization isn’t in Redline yet. Add it as a new credit account?",
    ),
  );
  const form = node("form");
  const idLabel = node("label", "Account ID");
  const id = node("input");
  id.value = suggestedID(c);
  id.required = true;
  id.maxLength = 63;
  id.pattern = "[a-z0-9][a-z0-9._-]{0,62}";
  id.autocomplete = "off";
  id.spellcheck = false;
  idLabel.append(node("small", "Lowercase letters, digits, . _ -"), id);
  const nameLabel = node("label", "Label ");
  nameLabel.append(node("small", "Optional · no email addresses"));
  const name = node("input");
  name.maxLength = 60;
  name.autocomplete = "off";
  nameLabel.append(name);
  const submit = node("button", "Add account & save session", "primary");
  submit.type = "submit";
  form.append(idLabel, nameLabel, submit);
  form.onsubmit = (event) => {
    event.preventDefault();
    void send({
      action: "add",
      id: id.value,
      label: name.value,
      candidate: c.token,
    });
  };
  card.append(form);
  return card;
}

function accountCard(account: Account) {
  const card = node("li", "", "card account");
  const meta = [vendorName(account.vendor), account.id];
  if (account.disabled) meta.push("disabled");
  card.append(
    head(
      account.label || account.id,
      meta.join(" · "),
      labels[account.status] ?? account.status,
      account.status,
      account.vendor,
    ),
    node(
      "code",
      account.organization ||
        "Default organization — set organization_id before linking",
      "org",
    ),
  );
  if (account.external)
    card.append(
      node(
        "p",
        "Managed by session_key_file — update it in your secret manager.",
      ),
    );
  else if (account.status !== "valid" && account.status !== "locked")
    card.append(
      button(
        "Sign in ↗",
        "secondary",
        () => void send({ action: "begin", vendor: account.vendor }),
        `Sign in to ${dashboardName(account.vendor)} for ${account.label || account.id}`,
      ),
    );
  return card;
}

function render(state: State) {
  current = state;
  const setupNeeded =
    state.connection === "helper-unavailable" ||
    state.connection === "config-unavailable";
  el("onboarding").hidden = !setupNeeded;
  setText(
    "onboarding-detail",
    state.connection === "config-unavailable"
      ? "The local helper is installed, but its Redline configuration could not be loaded. Open Redline once to complete setup, or update the helper’s configuration path."
      : "We couldn’t reach the local helper. Redline may need to be installed, or this browser’s helper connection may need setup.",
    false,
  );
  el<HTMLAnchorElement>("install-redline").href = RELEASES_URL;
  el<HTMLAnchorElement>("setup-helper").href =
    browser.runtime.getURL("/setup.html");
  el<HTMLAnchorElement>("setup-guide").href =
    browser.runtime.getURL("/setup.html");
  const waiting = !!state.capture && !state.candidates.length;
  const locked = state.accounts.filter(
    (account) => account.status === "locked",
  ).length;
  el("keystore").hidden = locked === 0;
  setText(
    "keystore-description",
    `${locked === 1 ? "One account needs" : `${locked} accounts need`} Keychain access to check saved sessions. Your accounts stay listed below; opening this popup won’t prompt.`,
    false,
  );

  // Rebuild lists only when their data changes, so polling keeps focus,
  // hover and in-progress form edits intact.
  const accountsKey = JSON.stringify(state.accounts);
  if (accountsKey !== renderedAccounts) {
    el("accounts").replaceChildren(...state.accounts.map(accountCard));
    renderedAccounts = accountsKey;
  }
  el("accounts-empty").hidden = state.accounts.length > 0;
  const candidatesKey = JSON.stringify(
    state.candidates.map((c) => [c.token, c.matches]),
  );
  if (candidatesKey !== renderedCandidates) {
    el("candidates").replaceChildren(...state.candidates.map(candidateCard));
    renderedCandidates = candidatesKey;
  }

  // While waiting, the latest message (sign-in instruction or a save result)
  // lives inside the waiting panel instead of a second banner above it.
  setText("message", waiting ? "" : state.message);
  setText("error", setupNeeded ? "" : state.error);
  el("progress").hidden = !waiting;
  if (state.capture) {
    const minutes = Math.max(
      1,
      Math.ceil((state.capture.expires - Date.now()) / 60_000),
    );
    const name = dashboardName(state.capture.vendor);
    setText("progress-title", `Watching ${name}`, false);
    setText(
      "progress-text",
      `${
        state.message ||
        `Sign in or switch accounts in the ${name} tab${
          state.capture.vendor === "openai" ? ", then open Credit grants" : ""
        }.`
      } Capture stops in ${minutes} min.`,
      false,
    );
    setText(
      "capture-hint",
      state.candidates.length
        ? `Still watching ${name} — switch accounts there to capture another organization.`
        : "",
    );
  } else setText("capture-hint", "");
  el("retry").hidden = state.capture?.vendor !== "anthropic";
  el("review").hidden = !state.candidates.length;

  // aria-disabled keeps the focused control focused across busy toggles;
  // send() ignores clicks while a request is in flight.
  const blocked = state.busy || requesting;
  document.querySelectorAll<HTMLButtonElement>("button").forEach((b) => {
    if (blocked) b.setAttribute("aria-disabled", "true");
    else b.removeAttribute("aria-disabled");
  });
  setText("refresh", state.busy ? "Working…" : "Check sessions", false);
}
/** Writes only on change (no churn for screen readers); hides empty banners. */
function setText(id: string, text: string, hideEmpty = true) {
  const item = el(id);
  if (item.textContent !== text) item.textContent = text;
  if (hideEmpty) item.hidden = !text;
}

async function send(message: object) {
  if (requesting || current?.busy) return;
  requesting = true;
  if (current) render(current);
  try {
    render((await browser.runtime.sendMessage(message)) as State);
  } catch {
    if (current)
      current.error =
        "Extension worker unavailable. Reload the extension and try again.";
    else
      setText(
        "error",
        "Extension worker unavailable. Reload the extension and try again.",
      );
  } finally {
    requesting = false;
    if (current) render(current);
  }
}

el("refresh").onclick = () => void send({ action: "refresh" });
el("unlock").onclick = () => void send({ action: "unlock" });
el("anthropic").onclick = () =>
  void send({ action: "begin", vendor: "anthropic" });
el("openai").onclick = () => void send({ action: "begin", vendor: "openai" });
el("retry").onclick = () => void send({ action: "retry" });
el("cancel").onclick = el("dismiss").onclick = () =>
  void send({ action: "cancel" });
void send({ action: "state" }).then(() => {
  if (
    current &&
    !current.busy &&
    !current.capture &&
    !current.candidates.length
  )
    void send({ action: "refresh" });
});
setInterval(() => {
  void browser.runtime
    .sendMessage({ action: "state" })
    .then((value) => render(value as State))
    .catch(() => {});
}, 1000);
