import { expect, it } from "vitest";
import {
  helperCommand,
  RELEASES_URL,
  GETTING_STARTED_URL,
  HELPER_GUIDE_URL,
} from "./setup";
it("generates registration instructions for this browser without accepting shell text", () => {
  expect(helperCommand("chrome", "a".repeat(32))).toContain(
    "--extension-id " + "a".repeat(32),
  );
  expect(helperCommand("firefox", "redline-session-helper@redline.local")).toBe(
    "npm run install:host -- --browser firefox --config /absolute/path/redline.yaml",
  );
  for (const id of [
    "",
    "*",
    "a".repeat(32) + "; echo bad",
    "$(id)",
    "z".repeat(32),
  ])
    expect(() => helperCommand("chrome", id)).toThrow("Invalid Chrome");
});
it("links only to the official fixed Redline install and documentation destinations", () => {
  for (const value of [RELEASES_URL, GETTING_STARTED_URL, HELPER_GUIDE_URL]) {
    const url = new URL(value);
    expect(url.protocol).toBe("https:");
    expect(url.hostname).toBe("github.com");
    expect(url.pathname.startsWith("/croutoncreations/redline/")).toBe(true);
    expect(url.search).toBe("");
    expect(url.hash).toBe("");
  }
});

it("uses Chromium registration when requested and still validates its extension ID", () => {
  expect(helperCommand("chromium", "a".repeat(32))).toContain(
    "--browser chromium --extension-id " + "a".repeat(32),
  );
  for (const invalid of ["*", "z".repeat(32), "a".repeat(32) + "; echo bad"])
    expect(() => helperCommand("chromium", invalid)).toThrow(
      "Invalid Chrome extension ID",
    );
});
