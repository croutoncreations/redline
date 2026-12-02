// @vitest-environment jsdom
import { readFileSync } from "node:fs";
import { beforeEach, afterEach, expect, it, vi } from "vitest";
import type { State } from "../lib/protocol";
const mock = vi.hoisted(() => ({ send: vi.fn() }));
vi.mock("wxt/browser", () => ({
  browser: {
    runtime: {
      sendMessage: mock.send,
      getURL: (path: string) => `chrome-extension://${"a".repeat(32)}${path}`,
    },
  },
}));
const state: State = {
  accounts: [
    {
      id: "work",
      label: "Work",
      vendor: "openai",
      organization: "org-work",
      status: "expired",
      external: false,
      disabled: false,
    },
  ],
  candidates: [
    {
      token: "opaque",
      name: "<script>unsafe()</script>",
      vendor: "anthropic",
      organization: "a1111111-1111-4111-8111-111111111111",
      matches: [],
    },
  ],
  busy: false,
  message: "Review the organization.",
  error: "",
};
beforeEach(async () => {
  vi.resetModules();
  vi.useFakeTimers();
  document.documentElement.innerHTML = readFileSync(
    "entrypoints/popup/index.html",
    "utf8",
  );
  mock.send.mockReset();
  mock.send.mockResolvedValue(structuredClone(state));
  await import("../entrypoints/popup/main");
  await vi.advanceTimersByTimeAsync(0);
});
afterEach(() => {
  vi.clearAllTimers();
  vi.useRealTimers();
});
it("renders account state, unknown organization consent and safe text", () => {
  expect(document.getElementById("accounts")!.textContent).toContain(
    "Session expired",
  );
  expect(document.getElementById("review")!.hidden).toBe(false);
  expect(document.querySelector("#candidates script")).toBeNull();
  expect(document.getElementById("candidates")!.textContent).toContain(
    "<script>unsafe()</script>",
  );
  expect(mock.send).toHaveBeenCalledTimes(1);
});
it("preserves edits during polling and adds only after form submission", async () => {
  const id = document.querySelector("input")!;
  id.value = "chosen-id";
  await vi.advanceTimersByTimeAsync(1100);
  expect(document.querySelector("input")!.value).toBe("chosen-id");
  document
    .querySelector("form")!
    .dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
  await vi.advanceTimersByTimeAsync(0);
  expect(mock.send).toHaveBeenCalledWith({
    action: "add",
    id: "chosen-id",
    label: "",
    candidate: "opaque",
  });
});
async function show(next: State) {
  mock.send.mockResolvedValue(structuredClone(next));
  await vi.advanceTimersByTimeAsync(1000);
}
it("offers a primary save for matching organizations", async () => {
  await show({
    ...state,
    candidates: [{ ...state.candidates[0]!, matches: ["work"] }],
  });
  const save = [...document.querySelectorAll("#candidates button")].find(
    (b) => b.textContent === "Save session to Work",
  ) as HTMLButtonElement;
  expect(save.className).toContain("primary");
  expect(document.querySelector("#candidates form")).toBeNull();
  save.click();
  await vi.advanceTimersByTimeAsync(0);
  expect(mock.send).toHaveBeenCalledWith({
    action: "save",
    id: "work",
    candidate: "opaque",
  });
});
it("separates waiting from ready-to-review while capture stays active", async () => {
  const capture = {
    vendor: "openai" as const,
    tabId: 1,
    storeId: "0",
    expires: Date.now() + 5 * 60_000,
  };
  await show({ ...state, candidates: [], capture });
  expect(document.getElementById("progress")!.hidden).toBe(false);
  expect(document.getElementById("review")!.hidden).toBe(true);
  expect(document.getElementById("retry")!.hidden).toBe(true);
  await show({ ...state, capture });
  expect(document.getElementById("progress")!.hidden).toBe(true);
  expect(document.getElementById("review")!.hidden).toBe(false);
  expect(document.getElementById("capture-hint")!.textContent).toContain(
    "switch accounts",
  );
});
it("keeps focus and the same buttons across polls and busy states", async () => {
  const signIn = document.querySelector<HTMLButtonElement>("#accounts button")!;
  signIn.focus();
  await show({ ...state, busy: true });
  expect(signIn.getAttribute("aria-disabled")).toBe("true");
  expect(document.activeElement).toBe(signIn);
  await show(state);
  expect(document.querySelector("#accounts button")).toBe(signIn);
  expect(signIn.hasAttribute("aria-disabled")).toBe(false);
  expect(document.activeElement).toBe(signIn);
});
it("shows the latest message inside the waiting panel, not a second banner", async () => {
  await show({
    ...state,
    candidates: [],
    message: "Session saved.",
    capture: {
      vendor: "anthropic",
      tabId: 1,
      storeId: "0",
      expires: Date.now() + 60_000,
    },
  });
  expect(document.getElementById("message")!.hidden).toBe(true);
  expect(document.getElementById("progress-text")!.textContent).toContain(
    "Session saved.",
  );
});

it("renders local provider logos for accounts and captured organizations", () => {
  const account = document.querySelector<HTMLImageElement>(
    "#accounts .provider-logo",
  )!;
  const candidate = document.querySelector<HTMLImageElement>(
    "#candidates .provider-logo",
  )!;
  expect(account.getAttribute("src")).toBe("/providers/openai.svg");
  expect(account.alt).toBe("OpenAI logo");
  expect(candidate.getAttribute("src")).toBe("/providers/claude.svg");
  expect(candidate.alt).toBe("Claude logo");
});
it("shows a nonblocking unlock panel and account metadata without prompting", async () => {
  await show({
    ...state,
    candidates: [],
    accounts: [{ ...state.accounts[0]!, status: "locked" }],
  });
  expect(document.getElementById("keystore")!.hidden).toBe(false);
  expect(document.getElementById("accounts")!.textContent).toContain("Work");
  expect(document.getElementById("accounts")!.textContent).toContain(
    "Keychain locked",
  );
  expect(document.querySelector("#accounts button")).toBeNull();
  expect(
    mock.send.mock.calls.some(([request]) => request.action === "unlock"),
  ).toBe(false);
  document.getElementById("unlock")!.click();
  await vi.advanceTimersByTimeAsync(0);
  expect(mock.send).toHaveBeenCalledWith({ action: "unlock" });
});
it("hides the unlock panel when all sessions are already accessible", async () => {
  await show({
    ...state,
    accounts: [{ ...state.accounts[0]!, status: "valid" }],
  });
  expect(document.getElementById("keystore")!.hidden).toBe(true);
  expect(document.getElementById("accounts")!.textContent).toContain(
    "Connected",
  );
});

it("introduces Redline when the helper cannot be reached without claiming it is not installed", async () => {
  await show({
    ...state,
    connection: "helper-unavailable",
    error: "Couldn’t reach the Redline local helper.",
    candidates: [],
    accounts: [],
  });
  expect(document.getElementById("onboarding")!.hidden).toBe(false);
  expect(document.getElementById("onboarding")!.textContent).toContain(
    "Redline watches",
  );
  expect(document.getElementById("onboarding-detail")!.textContent).toContain(
    "may need",
  );
  expect(document.getElementById("error")!.hidden).toBe(true);
  expect(
    document.querySelector<HTMLAnchorElement>("#install-redline")!.href,
  ).toBe("https://github.com/croutoncreations/redline/releases/latest");
  expect(
    document.querySelector<HTMLAnchorElement>("#setup-helper")!.href,
  ).toContain("/setup.html");
});
it("gives configuration repair instructions for an existing helper and hides onboarding when connected", async () => {
  await show({ ...state, connection: "config-unavailable" });
  expect(document.getElementById("onboarding-detail")!.textContent).toContain(
    "helper is installed",
  );
  await show({ ...state, connection: "ready" });
  expect(document.getElementById("onboarding")!.hidden).toBe(true);
});
