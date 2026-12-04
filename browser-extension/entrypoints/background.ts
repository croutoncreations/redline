import { browser } from "wxt/browser";
import {
  HOST,
  DASHBOARDS,
  isVendor,
  isConsoleURL,
  openAISession,
  type State,
  type Capture,
  type Candidate,
  type Account,
  type Vendor,
} from "../lib/protocol";

export default defineBackground(() => {
  const state: State = {
    connection: "checking",
    accounts: [],
    candidates: [],
    busy: false,
    message: "",
    error: "",
  };
  let port: ReturnType<typeof browser.runtime.connectNative> | undefined;
  let waiting:
    | { resolve: (value: unknown) => void; reject: (error: Error) => void }
    | undefined;
  let queue: Promise<unknown> = Promise.resolve();
  let observedFingerprint = "";
  let revision = 0;
  let operations = 0;
  function startWork() {
    operations++;
    state.busy = true;
  }
  function endWork() {
    operations--;
    state.busy = operations > 0;
  }
  const restored = browser.storage.session
    .get<{ capture?: Capture }>("capture")
    .then(({ capture }) => {
      if (capture && capture.expires > Date.now()) state.capture = capture;
      else void browser.storage.session.remove("capture");
    });

  class NativeError extends Error {
    constructor(
      message: string,
      readonly code: string,
    ) {
      super(message);
    }
  }
  function connectionFailure(error: unknown) {
    if (!(error instanceof NativeError)) return;
    if (error.code === "config_unavailable")
      state.connection = "config-unavailable";
    else if (error.code === "host_unavailable")
      state.connection = "helper-unavailable";
  }
  function connect() {
    if (port) return port;
    const connected = browser.runtime.connectNative(HOST);
    port = connected;
    connected.onMessage.addListener((reply) => {
      if (port !== connected) return;
      const current = waiting;
      waiting = undefined;
      if (!current) return;
      if (reply?.ok) current.resolve(reply.data);
      else
        current.reject(
          new NativeError(
            reply?.error || "The local helper rejected the request.",
            reply?.code || "request_failed",
          ),
        );
    });
    connected.onDisconnect.addListener(() => {
      if (port !== connected) return;
      // Read lastError so Chrome does not print it; never forward native details.
      void browser.runtime.lastError;
      port = undefined;
      state.connection = "helper-unavailable";
      waiting?.reject(
        new NativeError(
          "Couldn’t reach the Redline local helper.",
          "host_unavailable",
        ),
      );
      waiting = undefined;
      state.candidates = [];
      badge();
    });
    return port;
  }
  function native<T>(request: object, timeoutMs = 55_000): Promise<T> {
    const task = queue
      .catch(() => undefined)
      .then(
        () =>
          new Promise<T>((resolve, reject) => {
            const timer = setTimeout(() => {
              waiting = undefined;
              const expiredPort = port;
              port = undefined;
              expiredPort?.disconnect();
              state.candidates = [];
              badge();
              reject(new Error("The local helper timed out. Try again."));
            }, timeoutMs);
            waiting = {
              resolve: (value) => {
                clearTimeout(timer);
                resolve(value as T);
              },
              reject: (error) => {
                clearTimeout(timer);
                reject(error);
              },
            };
            try {
              connect().postMessage(request);
            } catch {
              state.connection = "helper-unavailable";
              waiting?.reject(
                new NativeError(
                  "Couldn’t start the Redline local helper.",
                  "host_unavailable",
                ),
              );
              waiting = undefined;
            }
          }),
      );
    queue = task;
    return task;
  }
  function badge() {
    void browser.action.setBadgeBackgroundColor({ color: "#b72f42" });
    void browser.action.setBadgeText({
      text: state.candidates.length
        ? String(state.candidates.length)
        : state.capture
          ? "…"
          : "",
    });
  }
  async function stop() {
    revision++;
    state.capture = undefined;
    observedFingerprint = "";
    state.candidates = [];
    await browser.storage.session.remove("capture");
    await browser.alarms.clear("capture-expiry");
    badge();
  }
  function invalidateCandidates(message: string) {
    revision++;
    observedFingerprint = "";
    state.candidates = [];
    state.message = message;
    state.error = "";
    badge();
  }
  async function fingerprint(key: string, organization: string) {
    const digest = await crypto.subtle.digest(
      "SHA-256",
      new TextEncoder().encode(key + "\0" + organization),
    );
    return Array.from(new Uint8Array(digest), (byte) =>
      byte.toString(16).padStart(2, "0"),
    ).join("");
  }
  async function inspect(
    key: string,
    organization = "",
    expectedCapture = state.capture,
    expectedRevision = revision,
    force = false,
  ) {
    if (
      !expectedCapture ||
      state.capture !== expectedCapture ||
      revision !== expectedRevision ||
      expectedCapture.expires <= Date.now()
    )
      return;
    const identity = await fingerprint(key, organization);
    if (state.capture !== expectedCapture || revision !== expectedRevision)
      return;
    if (!force && identity === observedFingerprint) return;
    invalidateCandidates("Verifying the current dashboard account…");
    observedFingerprint = identity;
    const current = revision;
    startWork();
    try {
      // Queue invalidation before verification so an old handle is unusable even
      // when a changed login fails verification. No raw key is persisted.
      await native({ action: "discard" });
      if (current !== revision || state.capture !== expectedCapture) return;
      const candidates = await native<Candidate[]>({
        action: "inspect",
        vendor: expectedCapture.vendor,
        key,
        organization,
      });
      if (current !== revision || state.capture !== expectedCapture) return;
      state.candidates = candidates;
      state.message =
        "Dashboard verified. Review the current organization to save its session.";
    } catch (error) {
      connectionFailure(error);
      if (current === revision) {
        observedFingerprint = "";
        state.error = (error as Error).message;
      }
    } finally {
      endWork();
      badge();
    }
  }
  async function consoleCookie(force = false) {
    await restored;
    const capture = state.capture;
    const current = revision;
    if (
      !capture ||
      capture.vendor !== "anthropic" ||
      capture.expires <= Date.now()
    )
      return;
    const tab = await browser.tabs.get(capture.tabId).catch(() => undefined);
    if (
      !tab?.url ||
      !isConsoleURL(tab.url) ||
      state.capture !== capture ||
      current !== revision
    )
      return;
    const cookie = await browser.cookies.get({
      url: tab.url,
      name: "sessionKey",
      storeId: capture.storeId,
    });
    if (state.capture !== capture || current !== revision) return;
    if (cookie?.secure && cookie.value.startsWith("sk-ant-sid")) {
      await inspect(cookie.value, "", capture, current, force);
    } else if (state.candidates.length || observedFingerprint) {
      invalidateCandidates(
        "Signed out. Sign in to the dashboard account you want to connect.",
      );
      await native({ action: "discard" });
    }
  }
  async function refreshAccounts() {
    const previous = new Map(
      state.accounts.map((account) => [account.id, account]),
    );
    const incoming = await native<Account[]>({ action: "list" });
    state.connection = "ready";
    state.accounts = incoming.map((account) => {
      const old = previous.get(account.id);
      // Preserve checked statuses while the new checks run, but only for the
      // same credential source and organization. Missing keys win immediately.
      return account.status === "saved" &&
        old &&
        old.vendor === account.vendor &&
        old.organization === account.organization &&
        old.external === account.external
        ? { ...account, status: old.status }
        : account;
    });
    for (const account of incoming) {
      if (account.status !== "saved") continue;
      const status = await native<Account["status"]>({
        action: "check",
        id: account.id,
      });
      const current = state.accounts.find(
        (row) =>
          row.id === account.id &&
          row.vendor === account.vendor &&
          row.organization === account.organization,
      );
      if (current) current.status = status;
    }
  }
  async function begin(vendor: Vendor) {
    await stop();
    state.candidates = [];
    await native({ action: "discard" }); // Fail before opening a login if not installed.
    const tab = await browser.tabs.create({ url: "about:blank" });
    if (tab.id === undefined) throw new Error("Could not open the dashboard.");
    const stores = await browser.cookies.getAllCookieStores();
    const store = stores.find((store) => store.tabIds.includes(tab.id!));
    if (!store)
      throw new Error(
        "Cannot access this browser cookie store. Use a regular browser window.",
      );
    state.capture = {
      vendor,
      tabId: tab.id,
      storeId: store.id,
      expires: Date.now() + 10 * 60_000,
    };
    await browser.storage.session.set({ capture: state.capture }); // Metadata only, never a credential.
    await browser.alarms.create("capture-expiry", {
      when: state.capture.expires,
    });
    await browser.tabs.update(tab.id, { url: DASHBOARDS[vendor] });
    state.message =
      vendor === "openai"
        ? "Sign in, select the organization, then open Credit grants. Reopen this popup to review the session."
        : "Sign in to the Claude Console. Reopen this popup to review the session.";
    badge();
    await consoleCookie();
  }
  browser.cookies.onChanged.addListener((change) => {
    void restored
      .then(async () => {
        const capture = state.capture;
        if (
          !capture ||
          capture.vendor !== "anthropic" ||
          change.cookie.name !== "sessionKey" ||
          change.cookie.storeId !== capture.storeId ||
          ![
            "claude.com",
            "platform.claude.com",
            "anthropic.com",
            "console.anthropic.com",
          ].includes(change.cookie.domain.replace(/^\./, ""))
        )
          return;
        if (change.removed) {
          invalidateCandidates(
            "Signed out. Sign in to the dashboard account you want to connect.",
          );
          await native({ action: "discard" });
        } else {
          await consoleCookie();
        }
      })
      .catch(() => {
        state.error = "Could not read the Console session. Retry capture.";
      });
  });
  browser.tabs.onUpdated.addListener((id, change) => {
    void restored.then(() => {
      const capture = state.capture;
      if (id !== capture?.tabId) return;
      // A full OpenAI navigation can be a logout/login. Invalidate its old
      // choice until a new credit-grants request proves the current identity.
      if (capture.vendor === "openai" && change.status === "loading") {
        invalidateCandidates(
          "Waiting for the current OpenAI organization. Open Credit grants after signing in.",
        );
        void native({ action: "discard" }).catch(() => {});
      }
      if (change.status === "complete") void consoleCookie().catch(() => {});
    });
  });
  browser.tabs.onRemoved.addListener((id) => {
    void restored.then(() => {
      if (id === state.capture?.tabId) {
        void stop()
          .then(() => native({ action: "discard" }))
          .catch(() => {});
      }
    });
  });
  browser.alarms.onAlarm.addListener((alarm) => {
    if (alarm.name !== "capture-expiry") return;
    void restored.then(async () => {
      if (!state.capture || state.capture.expires > Date.now()) return;
      await stop();
      await native({ action: "discard" }).catch(() => {});
      state.message = "Capture window expired. Connect again when ready.";
    });
  });
  browser.webRequest.onBeforeSendHeaders.addListener(
    (details) => {
      // Listener is synchronous so event observation starts at worker startup.
      void restored
        .then(async () => {
          const capture = state.capture;
          if (
            !capture ||
            capture.vendor !== "openai" ||
            details.tabId !== capture.tabId ||
            capture.expires <= Date.now()
          )
            return;
          const current = revision;
          const tab = await browser.tabs
            .get(details.tabId)
            .catch(() => undefined);
          if (
            !tab?.url ||
            new URL(tab.url).origin !== "https://platform.openai.com"
          )
            return;
          const session = openAISession(
            details.url,
            details.requestHeaders ?? [],
          );
          if (session)
            await inspect(session.key, session.organization, capture, current);
        })
        .catch(() => {
          state.error =
            "Could not capture this dashboard request. Retry capture.";
        });
    },
    { urls: ["https://api.openai.com/v1/dashboard/billing/credit_grants*"] },
    ["requestHeaders"],
  );

  browser.runtime.onMessage.addListener((message, sender) => {
    // No content scripts or external messages; only our own popup may command the host.
    if (
      sender.id !== browser.runtime.id ||
      sender.url !== browser.runtime.getURL("/popup.html")
    )
      return;
    return (async () => {
      await restored;
      if (message?.action === "state") return state;
      // Capture and mutations share one UI operation at a time.
      if (state.busy) return state;
      state.error = "";
      startWork();
      try {
        switch (message?.action) {
          case "refresh":
            if (!state.capture) state.message = "";
            await refreshAccounts();
            break;
          case "unlock":
            // This explicit batch request may display macOS authentication UI.
            // The native response is already checked: do not read every item again.
            state.accounts = await native<Account[]>(
              { action: "unlock" },
              185_000,
            );
            state.connection = "ready";
            state.message = state.accounts.some(
              (account) => account.status === "locked",
            )
              ? "Keychain access was not granted for every account. Unlock again when you’re ready."
              : "Saved sessions checked.";
            break;
          case "begin":
            if (!isVendor(message.vendor))
              throw new Error("Unknown dashboard.");
            await begin(message.vendor);
            break;
          case "retry":
            await consoleCookie(true);
            break;
          case "cancel":
            await stop();
            await native({ action: "discard" });
            state.candidates = [];
            state.message = "Capture dismissed.";
            break;
          case "save":
          case "add":
            if (
              typeof message.candidate !== "string" ||
              typeof message.id !== "string"
            )
              throw new Error("Choose an account first.");
            // Resample Console login immediately before using a handle, including
            // when its cookie changed while this popup was closed.
            await consoleCookie();
            if (
              !state.candidates.some(
                (candidate) => candidate.token === message.candidate,
              )
            )
              throw new Error(
                "The dashboard account changed or the capture expired. Review the current organization before saving.",
              );
            state.message = await native<string>(
              {
                action: message.action,
                candidate: message.candidate,
                id: message.id,
                label: typeof message.label === "string" ? message.label : "",
              },
              185_000,
            );
            state.candidates = state.candidates.filter(
              (c) => c.token !== message.candidate,
            );
            await refreshAccounts();
            badge();
            break;
          default:
            throw new Error("Unknown action.");
        }
      } catch (error) {
        connectionFailure(error);
        state.error = (error as Error).message;
      } finally {
        endWork();
      }
      return state;
    })();
  });
});
