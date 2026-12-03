import { getPreferenceValues } from "@raycast/api";
import { RedlineClient } from "./client";

export interface ExtensionPreferences {
  apiUrl?: string;
  tokenFile?: string;
  useSelection?: boolean;
}

export function getClient(): RedlineClient {
  return new RedlineClient(getPreferenceValues<ExtensionPreferences>());
}
