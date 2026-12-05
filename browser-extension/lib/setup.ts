// Public, fixed destinations only. No credentials or local configuration are
// embedded in onboarding links or install commands.
export const RELEASES_URL =
  "https://github.com/croutoncreations/redline/releases/latest";
export const GETTING_STARTED_URL =
  "https://github.com/croutoncreations/redline/blob/main/docs/getting-started.md";
export const HELPER_GUIDE_URL =
  "https://github.com/croutoncreations/redline/blob/main/browser-extension/README.md";
export const CLI_INSTALL_URL =
  "https://github.com/croutoncreations/redline/blob/main/README.md#cli-and-headless-service-macos-linux-windows";
export type Connection =
  "checking" | "ready" | "helper-unavailable" | "config-unavailable";
export function helperCommand(
  browserName: string,
  extensionID: string,
): string {
  const base = "npm run install:host -- --browser ";
  if (browserName === "firefox")
    return base + "firefox --config /absolute/path/redline.yaml";
  if (!/^[a-p]{32}$/.test(extensionID))
    throw new Error("Invalid Chrome extension ID");
  return (
    base +
    `${browserName === "chromium" ? "chromium" : "chrome"} --extension-id ${extensionID} --config /absolute/path/redline.yaml`
  );
}

export function browserSettingsURL(
  browserName: string,
  extensionID: string,
): string {
  if (!["chrome", "chromium", "firefox"].includes(browserName))
    throw new Error("Unsupported browser");
  if (
    browserName === "firefox"
      ? extensionID !== "redline-session-helper@redline.local"
      : !/^[a-p]{32}$/.test(extensionID)
  )
    throw new Error("Invalid extension ID");
  const query = new URLSearchParams({
    browser: browserName,
    extension_id: extensionID,
  });
  return `redline://settings/browser-extension?${query}`;
}
