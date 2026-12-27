import { getPreferenceValues } from "@raycast/api";
import { runReadTool, type RedlineReader } from "./ai";
import { RedlineClient } from "./client";

export interface ExtensionPreferences {
  apiUrl?: string;
  tokenFile?: string;
  useSelection?: boolean;
  allowAI?: boolean;
}

export function getClient(): RedlineClient {
  return new RedlineClient(getPreferenceValues<ExtensionPreferences>());
}

export function withAI<T>(read: (reader: RedlineReader) => Promise<T>) {
  return runReadTool(getPreferenceValues<ExtensionPreferences>(), read);
}
