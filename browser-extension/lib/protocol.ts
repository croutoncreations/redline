import type { Connection } from "./setup";
export type Vendor = "openai" | "anthropic";
export interface Account {
  id: string;
  label: string;
  vendor: Vendor;
  organization: string;
  status:
    | "saved"
    | "valid"
    | "missing"
    | "expired"
    | "locked"
    | "unavailable"
    | "unverified";
  external: boolean;
  disabled: boolean;
}
export interface Candidate {
  token: string;
  vendor: Vendor;
  organization: string;
  name: string;
  matches: string[];
}
export interface Capture {
  vendor: Vendor;
  tabId: number;
  storeId: string;
  expires: number;
}
export interface State {
  connection?: Connection;
  accounts: Account[];
  candidates: Candidate[];
  capture?: Capture;
  busy: boolean;
  message: string;
  error: string;
}
export const HOST = "ai.redline.session_helper";
export const DASHBOARDS: Record<Vendor, string> = {
  anthropic: "https://platform.claude.com/settings/billing",
  openai:
    "https://platform.openai.com/settings/organization/billing/credit-grants",
};
export function isVendor(value: unknown): value is Vendor {
  return value === "openai" || value === "anthropic";
}
export function openAISession(
  url: string,
  headers: { name: string; value?: string }[],
): { key: string; organization: string } | undefined {
  const parsed = new URL(url);
  if (
    parsed.origin !== "https://api.openai.com" ||
    parsed.pathname !== "/v1/dashboard/billing/credit_grants"
  )
    return;
  const header = (name: string) =>
    headers.find((h) => h.name.toLowerCase() === name)?.value ?? "";
  const auth = header("authorization");
  const organization = header("openai-organization");
  if (
    !/^Bearer sess-[^\s;\x00]+$/i.test(auth) ||
    !/^org-[A-Za-z0-9_-]{1,64}$/.test(organization)
  )
    return;
  return { key: auth.slice(7), organization };
}
export function isConsoleURL(url: string): boolean {
  try {
    return [
      "https://platform.claude.com",
      "https://console.anthropic.com",
    ].includes(new URL(url).origin);
  } catch {
    return false;
  }
}
export function suggestedID(c: Candidate): string {
  return `${c.vendor}-${c.organization.replace(/^org-/, "").slice(0, 12)}`.toLowerCase();
}
