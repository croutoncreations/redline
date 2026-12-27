# Redline for Raycast

Capture coding-agent work before you forget it, review what finished, and check your remaining AI allowance without leaving your launcher.

## Install Redline first

This extension requires [Redline](https://github.com/croutoncreations/redline), a local service that watches your Codex and Claude allowances and schedules queued jobs when capacity is available. The extension does not install or run coding agents itself.

1. [Download the signed Redline macOS app](https://github.com/croutoncreations/redline/releases/latest), or install it with Homebrew:

   ```bash
   brew install --cask croutoncreations/tap/redline
   ```

2. Launch **Redline** from Applications. Follow its setup guide to connect an account and create an execution profile for a repository. Keep Redline running. Automatic dispatch stays off until you enable it.
3. For a development build, follow [Build and develop](#build-and-develop). Skip this step if you already installed the extension.
4. Open **Queue Redline Job**, **Search Redline Jobs**, or **Redline Status**. A standard Redline installation connects automatically.

Every command includes installation links, the Homebrew command, and connection troubleshooting when it cannot connect. See Redline's [five-minute setup guide](https://github.com/croutoncreations/redline/blob/main/docs/getting-started.md).

## Commands

### Queue Redline Job

Type instructions and explicitly choose an execution profile. The profile shows the repository, harness, model, and provider account. The last successfully used profile is remembered, but it is always visible; the extension never guesses your active editor's repository.

The job name defaults to the first line of instructions. Jobs are one-off, priority 50, and use the **Behind Pace** tier unless you choose another tier. **Save disabled as a draft** keeps a job from running until you enable it in Redline.

**Queueing an enabled job makes it eligible for scheduling. It may start immediately when automatic dispatch is enabled and capacity is available.** Redline owns admission, reserves, and dispatch; the extension never forces a run. A failed or timed-out save is not automatically retried. Check the queue before submitting again if the outcome is uncertain.

You can pass instructions through the command's optional text argument or a deeplink argument. Optional **Selected Text** prefill is off by default; enable it in preferences if desired. Selection access may require Accessibility permission for your launcher. Typing and pasting always work.

### Search Redline Jobs

Search job definitions and the latest 100 runs by job name, profile, account, run ID, or result summary. Filter by state. The action menu includes result previews, summaries, delivery links, and the last 16 KiB of each log stream.

Press **Enter** to open the selected job or run. On Redline v0.1.13 and other versions without secure launcher links, Enter opens the preview in Raycast. **Open Redline Dashboard** opens the local dashboard. If it asks you to sign in, choose **Open Dashboard** in the Redline menu bar app.

When Redline supports secure launcher links, Enter opens the exact job settings or run result in your browser. Opening a completed or failed run in the dashboard marks it read. You can still preview it in Raycast without marking it read.

### Redline Status

Check per-account allowance and reset times, active runs, and the latest scheduler explanation. Stale values are labeled as last known; signed-out accounts do not show an old balance. Monthly subscription windows and promotional API-credit balances use their own labels. Other purchased credit is shown separately and is not scheduled.

Pause/resume applies to the selected provider's automatic dispatch. Pausing does not stop a running agent, and resuming a provider does not turn on the global scheduler. Status and search refresh every 20 seconds while open; there is no background polling, separate menu-bar monitor, or duplicate notification stream.

## Optional Raycast AI

With Raycast AI available, open Raycast Settings and search for **Redline**. Turn on **Allow read-only access for Raycast AI**, then launch **Ask Redline** or mention **@redline** in AI Chat. Access is off by default. The three regular commands work without it.

| Tool | Try asking | What it reads |
| --- | --- | --- |
| Check Status | “Which accounts are waiting, and why?” | Allowances, active run counts and existing decisions for up to 20 accounts. Stale readings are last known. |
| Find Work | “Find the release notes job and its latest run.” | Up to five jobs and five runs by title, state, profile or ID. Only the latest 100 runs are searched. |
| Prepare Draft | “Which profiles can I use for a disabled draft?” | Up to ten profile and account ID pairs, with instructions for saving manually. |

When a tool runs, Raycast AI receives the matching metadata, including IDs, scheduling details, job titles and run start times. Titles can include the first line of a job’s instructions. The tools leave out separate prompt fields, summaries, logs, repository settings and credentials. They cannot save a draft, change jobs, mark results read, or evaluate the scheduler. To save, review the profile and repository in **Queue Redline Job**, check **Save disabled as a draft**, then choose **Save Disabled Draft**.

This preference only controls the built-in Redline tools. A separately connected Redline MCP server has its own permissions and may allow writes. In Tinycast, use the three regular commands.

## Connection preferences

| Preference          | Default / meaning                                                                                                          |
| ------------------- | -------------------------------------------------------------------------------------------------------------------------- |
| Redline Service URL | `http://127.0.0.1:7436`; only HTTP loopback addresses are accepted                                                         |
| API Token File      | Blank uses `~/Library/Application Support/Redline/api-token`; custom installations use the file beside their configuration |
| Selected Text       | Off; optionally prefill new instructions with selected text                                                                |
| Raycast AI | Off by default. Enables the three read-only tools described above. |

The extension reads Redline’s local API token for each request, including after rotation. It never reads provider credentials or the database. It keeps the owner token out of browser URLs, extension storage, and process arguments.

For authenticated launcher links, Redline issues a single-use code that expires after 30 seconds. The browser removes the code from the URL and exchanges it locally, reusing a valid browser session when available. Open the result again if a link expires. A new browser profile or cleared cookies can create another **Launcher browser** device. Use `redline devices list` and `redline devices revoke DEVICE_ID` to remove unused sessions.

The extension uses macOS’s built-in `/usr/bin/curl` because Tinycast 0.17 does not reliably enforce fetch redirect and cancellation options. Both launchers use the same loopback-only transport with a timeout, response size limit, and redirects, proxies, and user curl configuration disabled. The extension passes the credential and request body through standard input without invoking a shell.

For legacy/custom configuration locations, explicitly set **API Token File**. A missing token means Redline has not been started yet, the file cannot be read, or a different configuration is in use. HTTP 401/403 usually means the URL and token file do not belong to the same running instance. Remote/Tailscale/relay connections are outside this first version's scope.

## Build and develop

From a checkout of the [Redline repository](https://github.com/croutoncreations/redline), use Node.js 22 or later, npm, and Raycast on macOS.

```bash
cd raycast-extension
npm ci
npm run check
npm run dev
```

`npm run dev` registers the three commands and three AI tools in Raycast. Stop the watcher with Ctrl-C when finished; the commands remain installed. `npm run build` creates a standalone built extension in `dist/` without importing it into your host launcher.

To exercise the actual Go API without provider credentials or quota:

```bash
# From the repository root:
go build -o /tmp/redline-raycast-smoke ./cmd/redline
cd raycast-extension
REDLINE_BIN=/tmp/redline-raycast-smoke npm run test:service
```

The service smoke test uses a temporary synthetic demo, then closes it and removes only its own temporary state. Unit tests additionally cover authentication, redirects, timeouts, draft creation, and allowance edge cases.

## Tinycast

**Tinycast compatibility** — Tinycast 0.22.0 supports the three launcher commands. Its in-app notice warns that the next update will remove Raycast extensions. Back up your extension settings before upgrading.

Tinycast users can install the built extension without a Raycast account. First enable **Settings → Extensions → Enable extensions**. Build with `npm run build`, then choose **Install → Add from folder** on that page and select `raycast-extension/dist/`. Alternatively, import it after registering it with Raycast. Set connection preferences in Tinycast separately. macOS may ask Tinycast for Local Network access on the first connection.

Core commands use common List, Form, Detail, ActionPanel, preferences, local storage, and Node file APIs. See [Tinycast's compatibility documentation](https://tinycast.dev/docs/extensions/compatibility/) and [installation instructions](https://tinycast.dev/docs/extensions/installing/). See [the launcher guide](https://github.com/croutoncreations/redline/blob/main/docs/raycast.md) for the tested application versions and known limits.
