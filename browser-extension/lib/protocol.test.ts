import { describe, expect, it } from "vitest";
import { isConsoleURL, openAISession, suggestedID } from "./protocol";
const url = "https://api.openai.com/v1/dashboard/billing/credit_grants";
const headers = [
  { name: "AUTHORIZATION", value: "Bearer sess-SYNTHETIC" },
  { name: "OpenAI-Organization", value: "org-work" },
];
describe("OpenAI session capture", () => {
  it("extracts only a dashboard session with explicit org identity", () => {
    expect(openAISession(url, headers)).toEqual({
      key: "sess-SYNTHETIC",
      organization: "org-work",
    });
  });
  it("rejects other origins, paths, API keys, missing orgs and malformed values", () => {
    for (const badURL of [
      "https://evil.example/v1/dashboard/billing/credit_grants",
      url + "/other",
      url.replace("https:", "http:"),
    ])
      expect(openAISession(badURL, headers)).toBeUndefined();
    for (const key of [
      "Bearer sk-SYNTHETIC",
      "Bearer sess-one;other",
      "Bearer sess-one\n",
    ]) {
      expect(
        openAISession(url, [
          { name: "authorization", value: key },
          headers[1]!,
        ]),
      ).toBeUndefined();
    }
    expect(openAISession(url, [headers[0]!])).toBeUndefined();
    expect(
      openAISession(url, [
        headers[0]!,
        { name: "openai-organization", value: "../bad" },
      ]),
    ).toBeUndefined();
  });
});
it("restricts Console origins and produces valid suggested IDs", () => {
  expect(isConsoleURL("https://platform.claude.com/settings")).toBe(true);
  expect(isConsoleURL("https://console.anthropic.com/settings")).toBe(true);
  expect(isConsoleURL("https://platform.claude.com.evil.example/")).toBe(false);
  expect(isConsoleURL("javascript:alert(1)")).toBe(false);
  expect(
    suggestedID({
      token: "opaque",
      vendor: "openai",
      organization: "org-ABC123",
      name: "",
      matches: [],
    }),
  ).toBe("openai-abc123");
});
