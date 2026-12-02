import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { HOST, type State } from "../lib/protocol";

function event() {
  const listeners: ((...args: any[]) => any)[] = [];
  return {
    listeners,
    addListener: vi.fn((fn: (...args: any[]) => any) => listeners.push(fn)),
  };
}
const mock = vi.hoisted(() => ({ browser: {} as any }));
vi.mock("wxt/browser", () => ({ browser: mock.browser }));
let capture: any;
let messages: any[];
let port: any;
let reply: (request: any) => any;
let nativeHandler: (...args: any[]) => any;
const candidate = {
  token: "opaque",
  vendor: "openai",
  organization: "org-work",
  name: "Work",
  matches: ["work"],
};
const sender = {
  id: "extension-id",
  url: "chrome-extension://extension-id/popup.html",
};
async function flush() {
  for (let i = 0; i < 12; i++)
    await new Promise((resolve) => setTimeout(resolve, 0));
}
async function command(message: object) {
  return structuredClone(await nativeHandler(message, sender)) as State;
}

beforeEach(async () => {
  vi.resetModules();
  capture = undefined;
  messages = [];
  reply = (request) =>
    request.action === "list"
      ? []
      : request.action === "inspect"
        ? [candidate]
        : "Saved";
  port = {
    onMessage: event(),
    onDisconnect: event(),
    disconnect: vi.fn(),
    postMessage: vi.fn((request: any) => {
      messages.push(request);
      queueMicrotask(async () => {
        try {
          port.onMessage.listeners[0]({ ok: true, data: await reply(request) });
        } catch (error) {
          port.onMessage.listeners[0]({
            ok: false,
            error: String(error),
            code: (error as { code?: string }).code,
          });
        }
      });
    }),
  };
  Object.assign(mock.browser, {
    runtime: {
      id: "extension-id",
      getURL: (path: string) => `chrome-extension://extension-id${path}`,
      connectNative: vi.fn(() => port),
      onMessage: event(),
    },
    storage: {
      session: {
        get: vi.fn(async () => ({ capture })),
        set: vi.fn(async (value: any) => {
          capture = value.capture;
        }),
        remove: vi.fn(async () => {
          capture = undefined;
        }),
      },
    },
    action: { setBadgeText: vi.fn(), setBadgeBackgroundColor: vi.fn() },
    alarms: { create: vi.fn(), clear: vi.fn(), onAlarm: event() },
    cookies: {
      getAllCookieStores: vi.fn(async () => [{ id: "0", tabIds: [42] }]),
      get: vi.fn(async () => null),
      onChanged: event(),
    },
    tabs: {
      update: vi.fn(async () => ({})),
      create: vi.fn(async () => ({ id: 42 })),
      get: vi.fn(async () => ({
        id: 42,
        url: "https://platform.openai.com/settings",
      })),
      onUpdated: event(),
      onRemoved: event(),
    },
    webRequest: { onBeforeSendHeaders: event() },
  });
  vi.stubGlobal("defineBackground", (setup: () => void) => setup());
  await import("../entrypoints/background");
  nativeHandler = mock.browser.runtime.onMessage.listeners[0];
});
afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

describe("scoped capture and native messaging", () => {
  it("requires our own popup and never starts capture on its own", async () => {
    expect(
      nativeHandler(
        { action: "begin", vendor: "openai" },
        { ...sender, url: "https://platform.openai.com/" },
      ),
    ).toBeUndefined();
    expect(mock.browser.tabs.create).not.toHaveBeenCalled();
    expect(messages).toEqual([]);
  });
  it("captures only the armed OpenAI tab and stores only metadata", async () => {
    await command({ action: "begin", vendor: "openai" });
    expect(mock.browser.runtime.connectNative).toHaveBeenCalledWith(HOST);
    const listener = mock.browser.webRequest.onBeforeSendHeaders.listeners[0];
    const request = {
      tabId: 7,
      url: "https://api.openai.com/v1/dashboard/billing/credit_grants",
      requestHeaders: [
        { name: "Authorization", value: "Bearer sess-SYNTHETIC" },
        { name: "OpenAI-Organization", value: "org-work" },
      ],
    };
    listener(request);
    await flush();
    expect(messages.some((m) => m.action === "inspect")).toBe(false);
    listener({ ...request, tabId: 42 });
    await flush();
    expect(messages.find((m) => m.action === "inspect")).toMatchObject({
      key: "sess-SYNTHETIC",
      organization: "org-work",
    });
    const state = await command({ action: "state" });
    expect(state.candidates).toEqual([candidate]);
    expect(state.capture?.tabId).toBe(42);
    expect(
      messages.some((m) => m.action === "save" || m.action === "add"),
    ).toBe(false);
    expect(
      JSON.stringify(mock.browser.storage.session.set.mock.calls),
    ).not.toContain("sess-SYNTHETIC");
    expect(JSON.stringify(state)).not.toContain("sess-SYNTHETIC");
  });
  it("stops capture on cancellation, tab close and expiry", async () => {
    await command({ action: "begin", vendor: "openai" });
    await command({ action: "cancel" });
    expect((await command({ action: "state" })).capture).toBeUndefined();
    await command({ action: "begin", vendor: "openai" });
    mock.browser.tabs.onRemoved.listeners[0](42);
    await flush();
    expect((await command({ action: "state" })).capture).toBeUndefined();
    await command({ action: "begin", vendor: "openai" });
    const expires = (await command({ action: "state" })).capture!.expires;
    vi.spyOn(Date, "now").mockReturnValue(expires + 1);
    mock.browser.alarms.onAlarm.listeners[0]({ name: "capture-expiry" });
    await flush();
    expect((await command({ action: "state" })).capture).toBeUndefined();
  });
  it("reads Console cookies only from the armed tab cookie store", async () => {
    mock.browser.tabs.get.mockResolvedValue({
      id: 42,
      url: "https://platform.claude.com/settings",
    });
    mock.browser.cookies.get.mockResolvedValue({
      secure: true,
      value: "sk-ant-sid-SYNTHETIC",
    });
    await command({ action: "begin", vendor: "anthropic" });
    expect(mock.browser.cookies.get).toHaveBeenCalledWith({
      url: "https://platform.claude.com/settings",
      name: "sessionKey",
      storeId: "0",
    });
    expect(messages.find((m) => m.action === "inspect")).toMatchObject({
      vendor: "anthropic",
      key: "sk-ant-sid-SYNTHETIC",
    });
    expect(messages.some((m) => m.action === "save")).toBe(false);
  });
  it("forwards save/add only on an explicit popup request with a current handle", async () => {
    await observeOpenAI();
    await command({
      action: "add",
      candidate: candidate.token,
      id: "new",
      label: "Work",
    });
    expect(messages.find((message) => message.action === "add")).toEqual({
      action: "add",
      candidate: candidate.token,
      id: "new",
      label: "Work",
    });
  });
});

async function observeOpenAI() {
  await command({ action: "begin", vendor: "openai" });
  mock.browser.webRequest.onBeforeSendHeaders.listeners[0]({
    tabId: 42,
    url: "https://api.openai.com/v1/dashboard/billing/credit_grants",
    requestHeaders: [
      { name: "Authorization", value: "Bearer sess-SYNTHETIC" },
      { name: "OpenAI-Organization", value: "org-work" },
    ],
  });
  await vi.waitFor(async () =>
    expect((await command({ action: "state" })).candidates).toHaveLength(1),
  );
}
const cc = {
  token: "cc-handle",
  vendor: "anthropic",
  organization: "a1111111-1111-4111-8111-111111111111",
  name: "CC org",
  matches: ["cc-org"],
};
const personal = {
  token: "personal-handle",
  vendor: "anthropic",
  organization: "b2222222-2222-4222-8222-222222222222",
  name: "Personal",
  matches: ["personal"],
};
function consoleSetup() {
  mock.browser.tabs.get.mockResolvedValue({
    id: 42,
    url: "https://platform.claude.com/settings",
  });
  mock.browser.cookies.get.mockResolvedValue({
    secure: true,
    value: "sk-ant-sid-CC-SYNTHETIC",
  });
  reply = (request) =>
    request.action === "inspect"
      ? [request.key.includes("PERSONAL") ? personal : cc]
      : request.action === "list"
        ? []
        : "Saved";
}
function cookieEvent(removed: boolean) {
  mock.browser.cookies.onChanged.listeners[0]({
    removed,
    cookie: {
      name: "sessionKey",
      storeId: "0",
      domain: "platform.claude.com",
    },
  });
}
describe("session refresh regression", () => {
  it("rechecks every saved session after a save and preserves checked states during the checks", async () => {
    const accounts = ["work", "other"].map((id) => ({
      id,
      label: id,
      vendor: "openai",
      organization: `org-${id}`,
      status: "saved",
      external: false,
      disabled: false,
    }));
    let saved = false;
    let release: (value: string) => void = () => {};
    const firstCheck = new Promise<string>((resolve) => {
      release = resolve;
    });
    let block = true;
    reply = (request) => {
      if (request.action === "list") return structuredClone(accounts);
      if (request.action === "inspect") return [candidate];
      if (request.action === "save") {
        saved = true;
        return "Session saved.";
      }
      if (request.action === "check") {
        if (saved && block) {
          block = false;
          return firstCheck;
        }
        return "valid";
      }
      return "Saved";
    };
    await command({ action: "refresh" });
    await observeOpenAI();
    const saving = command({
      action: "save",
      id: "work",
      candidate: candidate.token,
    });
    await vi.waitFor(() =>
      expect(
        messages.filter((message) => message.action === "check"),
      ).toHaveLength(3),
    );
    const interim = await command({ action: "state" });
    expect(interim.accounts.map((account) => account.status)).toEqual([
      "valid",
      "valid",
    ]);
    release("valid");
    expect((await saving).accounts.map((account) => account.status)).toEqual([
      "valid",
      "valid",
    ]);
    expect(
      messages
        .filter((message) => message.action === "check")
        .map((message) => message.id),
    ).toEqual(["work", "other", "work", "other"]);
  });
});
describe("switching the dashboard login", () => {
  it("invalidates CC org on logout and offers the personal account without a page or popup reload", async () => {
    consoleSetup();
    expect(
      (await command({ action: "begin", vendor: "anthropic" })).candidates,
    ).toEqual([cc]);
    mock.browser.cookies.get.mockResolvedValue(null);
    cookieEvent(true);
    await flush();
    let state = await command({ action: "state" });
    expect(state.candidates).toEqual([]);
    expect(state.capture?.vendor).toBe("anthropic");
    mock.browser.cookies.get.mockResolvedValue({
      secure: true,
      value: "sk-ant-sid-PERSONAL-SYNTHETIC",
    });
    cookieEvent(false);
    await vi.waitFor(async () =>
      expect((await command({ action: "state" })).candidates).toEqual([
        personal,
      ]),
    );
    state = await command({
      action: "save",
      candidate: cc.token,
      id: "cc-org",
    });
    expect(state.error).toContain("account changed");
    expect(messages.some((message) => message.action === "save")).toBe(false);
  });
  it("drops an in-flight CC result when the cookie changes before verification completes", async () => {
    consoleSetup();
    let releaseOld: (value: object[]) => void = () => {};
    let releaseNew: (value: object[]) => void = () => {};
    const oldResult = new Promise<object[]>((resolve) => {
      releaseOld = resolve;
    });
    const newResult = new Promise<object[]>((resolve) => {
      releaseNew = resolve;
    });
    reply = (request) =>
      request.action === "inspect"
        ? request.key.includes("PERSONAL")
          ? newResult
          : oldResult
        : "Saved";
    const beginning = command({ action: "begin", vendor: "anthropic" });
    await vi.waitFor(() =>
      expect(messages.some((message) => message.action === "inspect")).toBe(
        true,
      ),
    );
    mock.browser.cookies.get.mockResolvedValue({
      secure: true,
      value: "sk-ant-sid-PERSONAL-SYNTHETIC",
    });
    cookieEvent(false);
    await flush();
    releaseOld([cc]);
    await beginning;
    await vi.waitFor(() =>
      expect(
        messages.filter((message) => message.action === "inspect"),
      ).toHaveLength(2),
    );
    expect((await command({ action: "state" })).candidates).toEqual([]);
    releaseNew([personal]);
    await vi.waitFor(async () =>
      expect((await command({ action: "state" })).candidates).toEqual([
        personal,
      ]),
    );
  });
  it("does not recreate review handles for unchanged cookies during polling", async () => {
    consoleSetup();
    await command({ action: "begin", vendor: "anthropic" });
    mock.browser.tabs.onUpdated.listeners[0](42, { status: "complete" });
    cookieEvent(false);
    await flush();
    expect(
      messages.filter((message) => message.action === "inspect"),
    ).toHaveLength(1);
    expect((await command({ action: "state" })).candidates).toEqual([cc]);
  });
  it("resamples a changed Console cookie before sending any save", async () => {
    consoleSetup();
    await command({ action: "begin", vendor: "anthropic" });
    mock.browser.cookies.get.mockResolvedValue({
      secure: true,
      value: "sk-ant-sid-PERSONAL-SYNTHETIC",
    });
    const state = await command({
      action: "save",
      id: "cc-org",
      candidate: cc.token,
    });
    expect(state.candidates).toEqual([personal]);
    expect(state.error).toContain("account changed");
    expect(messages.some((message) => message.action === "save")).toBe(false);
  });
  it("ignores session cookie changes from another browser store or unrelated domain", async () => {
    consoleSetup();
    await command({ action: "begin", vendor: "anthropic" });
    for (const cookie of [
      { name: "sessionKey", storeId: "other", domain: "platform.claude.com" },
      { name: "sessionKey", storeId: "0", domain: "unrelated.example" },
    ])
      mock.browser.cookies.onChanged.listeners[0]({ removed: true, cookie });
    await flush();
    expect((await command({ action: "state" })).candidates).toEqual([cc]);
  });
});

it("invalidates an OpenAI choice on navigation and tracks the next login in the same tab", async () => {
  await observeOpenAI();
  mock.browser.tabs.onUpdated.listeners[0](42, { status: "loading" });
  await flush();
  expect((await command({ action: "state" })).candidates).toEqual([]);
  const replacement = {
    ...candidate,
    token: "new-login",
    organization: "org-personal",
    matches: ["personal"],
  };
  reply = (request) => (request.action === "inspect" ? [replacement] : "Saved");
  mock.browser.webRequest.onBeforeSendHeaders.listeners[0]({
    tabId: 42,
    url: "https://api.openai.com/v1/dashboard/billing/credit_grants",
    requestHeaders: [
      { name: "Authorization", value: "Bearer sess-PERSONAL-SYNTHETIC" },
      { name: "OpenAI-Organization", value: "org-personal" },
    ],
  });
  await vi.waitFor(async () =>
    expect((await command({ action: "state" })).candidates).toEqual([
      replacement,
    ]),
  );
});

it("checks readable accounts and never starts an unlock automatically", async () => {
  const rows = [
    {
      id: "locked",
      label: "Locked",
      vendor: "anthropic",
      organization: "org-locked",
      status: "locked",
      external: false,
      disabled: false,
    },
    {
      id: "ready",
      label: "Ready",
      vendor: "openai",
      organization: "org-ready",
      status: "saved",
      external: false,
      disabled: false,
    },
  ];
  reply = (request) =>
    request.action === "list" ? structuredClone(rows) : "valid";
  const state = await command({ action: "refresh" });
  expect(state.accounts.map((account) => account.status)).toEqual([
    "locked",
    "valid",
  ]);
  expect(
    messages
      .filter((message) => message.action === "check")
      .map((message) => message.id),
  ).toEqual(["ready"]);
  expect(messages.some((message) => message.action === "unlock")).toBe(false);
});
it("unlocks only from an explicit request and uses the already-checked response", async () => {
  const rows = [
    {
      id: "work",
      label: "Work",
      vendor: "openai",
      organization: "org-work",
      status: "valid",
      external: false,
      disabled: false,
    },
  ];
  reply = (request) => (request.action === "unlock" ? rows : []);
  const state = await command({ action: "unlock" });
  expect(state.accounts).toEqual(rows);
  expect(messages.map((message) => message.action)).toEqual(["unlock"]);
});

it("distinguishes missing configuration and recovers onboarding after a successful retry", async () => {
  reply = () => {
    throw Object.assign(new Error("Missing configuration"), {
      code: "config_unavailable",
    });
  };
  expect((await command({ action: "refresh" })).connection).toBe(
    "config-unavailable",
  );
  reply = () => [];
  expect((await command({ action: "refresh" })).connection).toBe("ready");
});
it("shows helper setup after a native disconnect instead of failing silently", async () => {
  await command({ action: "refresh" });
  port.onDisconnect.listeners[0]();
  expect((await command({ action: "state" })).connection).toBe(
    "helper-unavailable",
  );
});

it("does not restore a completed capture after its dashboard tab is closed mid-verification", async () => {
  consoleSetup();
  let release: (value: object[]) => void = () => {};
  const pending = new Promise<object[]>((resolve) => {
    release = resolve;
  });
  reply = (request) => (request.action === "inspect" ? pending : "Saved");
  const beginning = command({ action: "begin", vendor: "anthropic" });
  await vi.waitFor(() =>
    expect(messages.some((message) => message.action === "inspect")).toBe(true),
  );
  mock.browser.tabs.onRemoved.listeners[0](42);
  await flush();
  release([cc]);
  await beginning;
  await flush();
  const state = await command({ action: "state" });
  expect(state.capture).toBeUndefined();
  expect(state.candidates).toEqual([]);
});

it.each(["save", "add"])(
  "allows time for Keychain approval during %s without reporting a premature timeout",
  async (action) => {
    await observeOpenAI();
    vi.useFakeTimers();
    let release: (value: string) => void = () => {};
    const approval = new Promise<string>((resolve) => {
      release = resolve;
    });
    reply = (request) =>
      request.action === action
        ? approval
        : request.action === "list"
          ? []
          : "Saved";
    const pending = command({ action, id: "work", candidate: candidate.token });
    await vi.advanceTimersByTimeAsync(60_000);
    const waiting = await command({ action: "state" });
    expect(waiting.busy).toBe(true);
    expect(waiting.error).toBe("");
    release("Session saved after approval.");
    await vi.advanceTimersByTimeAsync(0);
    expect((await pending).message).toBe("Session saved after approval.");
  },
);
