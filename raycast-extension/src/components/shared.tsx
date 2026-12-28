import {
  Action,
  ActionPanel,
  Detail,
  Icon,
  open,
  openExtensionPreferences,
  showToast,
  Toast,
  Keyboard,
} from "@raycast/api";
import { RedlineError } from "../lib/client";
import { getClient } from "../lib/connection";

export const INSTALL_URL =
  "https://github.com/croutoncreations/redline#install";
export const GUIDE_URL =
  "https://github.com/croutoncreations/redline/blob/main/docs/getting-started.md";

export async function reportError(
  error: unknown,
  title = "Redline could not complete this action",
) {
  await showToast({
    style: Toast.Style.Failure,
    title,
    message:
      error instanceof Error
        ? error.message
        : "Open Redline and check the service.",
  });
}

async function openApp() {
  try {
    await open("/Applications/Redline.app");
  } catch {
    await showToast({
      style: Toast.Style.Failure,
      title: "Install Redline first",
      message:
        "Choose Download Redline for the signed app or Homebrew instructions.",
    });
  }
}

export function DashboardAction({
  target,
}: {
  target?: { kind: "jobs" | "runs"; id: string };
} = {}) {
  return (
    <Action
      title={
        target
          ? `Open ${target.kind === "jobs" ? "Job" : "Run"} in Redline`
          : "Open Redline Dashboard"
      }
      icon={Icon.AppWindow}
      onAction={async () => {
        try {
          await getClient().openDashboard(open, target);
        } catch (error) {
          await reportError(error);
        }
      }}
    />
  );
}

export function RefreshAction({ reload }: { reload: () => Promise<unknown> }) {
  return (
    <Action
      title="Refresh"
      icon={Icon.ArrowClockwise}
      shortcut={Keyboard.Shortcut.Common.Refresh}
      onAction={() => void reload()}
    />
  );
}

export function ConnectionScreen({
  error,
  reload,
  isLoading = false,
}: {
  error: Error;
  reload: () => Promise<unknown>;
  isLoading?: boolean;
}) {
  const tokenMissing = error instanceof RedlineError && error.issue === "token";
  const title = tokenMissing
    ? "Get Started with Redline"
    : "Connect to Redline";
  return (
    <Detail
      navigationTitle={title}
      isLoading={isLoading}
      markdown={`# ${title}

Redline watches your AI subscription allowances and runs queued coding-agent jobs when you have capacity to spare. This extension connects to Redline on this Mac.

**${error.message}**

## New to Redline?

**1. Install Redline.** [Download the signed app or see installation instructions](${INSTALL_URL}). You can also use Homebrew:

\`\`\`bash
brew install --cask croutoncreations/tap/redline
\`\`\`

**2. Launch Redline** from Applications and finish its setup: connect an account and create an execution profile for your repository.

**3. Return here** and choose **Retry Connection**. Automatic dispatch stays off until you enable it in Redline.

## Already installed?

Update Redline and leave it running. This extension requires a service with a private launcher socket. Earlier releases cannot connect. In this extension's preferences, match the **Service URL** and **API Token File** to that service.

The standard token file is \`~/Library/Application Support/Redline/api-token\`. Custom installations keep \`api-token\` beside their selected configuration. Enter its path, never a Claude or Codex credential.

[Read the five-minute setup guide](${GUIDE_URL}).`}
      actions={
        <ActionPanel>
          {tokenMissing && (
            <Action.OpenInBrowser
              title="Download Redline"
              url={INSTALL_URL}
              icon={Icon.Download}
            />
          )}
          <Action
            title="Retry Connection"
            icon={Icon.ArrowClockwise}
            onAction={() => void reload()}
          />
          <Action
            title="Open Redline App"
            icon={Icon.AppWindow}
            onAction={openApp}
          />
          <Action
            title="Open Extension Preferences"
            icon={Icon.Gear}
            onAction={openExtensionPreferences}
          />
          {!tokenMissing && (
            <Action.OpenInBrowser
              title="Download Redline"
              url={INSTALL_URL}
              icon={Icon.Download}
            />
          )}
          <Action.OpenInBrowser title="Read Setup Guide" url={GUIDE_URL} />
          <Action.CopyToClipboard
            title="Copy Install Command"
            content="brew install --cask croutoncreations/tap/redline"
          />
        </ActionPanel>
      }
    />
  );
}

export function NoProfiles({ reload }: { reload: () => Promise<unknown> }) {
  return (
    <Detail
      navigationTitle="Create an Execution Profile"
      markdown={`# Choose where your jobs run

Redline is connected, but it has no execution profiles yet. A profile selects the repository, agent harness, model, and workspace isolation for a job.

1. Choose **Open Redline Dashboard** and create an execution profile.
2. Return here and refresh. Your profile will appear in **Queue Redline Job**.

[Follow the setup guide](${GUIDE_URL}).`}
      actions={
        <ActionPanel>
          <DashboardAction />
          <RefreshAction reload={reload} />
          <Action.OpenInBrowser title="Read Setup Guide" url={GUIDE_URL} />
        </ActionPanel>
      }
    />
  );
}
