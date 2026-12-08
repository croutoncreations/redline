# Redline for Raycast

Capture coding-agent work before you forget it, review what finished, and check your remaining AI allowance without leaving your launcher.

## Install Redline first

This extension requires [Redline](https://github.com/croutoncreations/redline), a local service that watches your Codex and Claude allowances and schedules queued jobs when capacity is available. The extension does not install or run coding agents itself.

1. [Download the signed Redline macOS app](https://github.com/croutoncreations/redline/releases/latest), or install it with Homebrew:

   ```bash
   brew install --cask croutoncreations/tap/redline
   ```

2. Launch **Redline** from Applications. Follow its setup guide to connect an account and create an execution profile for a repository. Keep Redline running. Automatic dispatch stays off until you enable it.
3. Install this extension using the developer instructions below. It has not been published to the Raycast Store yet.
4. Open **Queue Redline Job**, **Search Redline Jobs**, or **Redline Status**. A standard Redline installation connects automatically.

Every command includes installation links, the Homebrew command, and connection troubleshooting when it cannot connect. See Redline's [five-minute setup guide](https://github.com/croutoncreations/redline/blob/main/docs/getting-started.md).

## Commands

### Queue Redline Job

Type instructions and explicitly choose an execution profile. The profile shows the repository, harness, model, and provider account. The last successfully used profile is remembered, but it is always visible; the extension never guesses your active editor's repository.

The job name defaults to the first line of instructions. Jobs are one-off, priority 50, and use the **Behind Pace** tier unless you choose another tier. **Save disabled as a draft** keeps a job from running until you enable it in Redline.

**Queueing an enabled job makes it eligible for scheduling. It may start immediately when automatic dispatch is enabled and capacity is available.** Redline owns admission, reserves, and dispatch; the extension never forces a run. A failed or timed-out save is not automatically retried. Check the queue before submitting again if the outcome is uncertain.

You can pass instructions through the command's optional text argument or a deeplink argument. Optional **Selected Text** prefill is off by default; enable it in preferences if desired. Selection access may require Accessibility permission for your launcher. Typing and pasting always work.

### Search Redline Jobs

Search current job definitions and the latest 100 runs by job name, profile, account, run ID, and result summary. Filter queued, running, completed, failed, or disabled work. Press Enter on a result to **Open Job in Redline** or **Open Run in Redline**, directly at that job's management dialog or that run's result and logs. Result previews, summaries, delivery links, and bounded stdout/stderr tails remain available in the action menu.

These links require a Redline service with dashboard permalink support. Clean links use `/#/jobs/<encoded-job-id>` and `/#/runs/<encoded-run-id>` on the configured service. Run links also fetch older runs outside the dashboard's recent-history list. Links do not change job settings or dispatch work; opening a completed run marks it read, just like opening it from the dashboard. The native app's internal run window is separate; links open the web dashboard in your browser.

### Redline Status

Check per-account allowance and reset times, active runs, and the latest scheduler explanation. Stale values are labeled as last known; signed-out accounts do not show an old balance. Monthly subscription windows and promotional API-credit balances use their own labels. Other purchased credit is shown separately and is not scheduled.

Pause/resume applies to the selected provider's automatic dispatch. Pausing does not stop a running agent, and resuming a provider does not turn on the global scheduler. Status and search refresh every 20 seconds while open; there is no background polling, separate menu-bar monitor, or duplicate notification stream.

## Connection preferences

| Preference          | Default / meaning                                                                                                          |
| ------------------- | -------------------------------------------------------------------------------------------------------------------------- |
| Redline Service URL | `http://127.0.0.1:7436`; only HTTP loopback addresses are accepted                                                         |
| API Token File      | Blank uses `~/Library/Application Support/Redline/api-token`; custom installations use the file beside their configuration |
| Selected Text       | Off; optionally prefill new instructions with selected text                                                                |

The extension reads the local owner credential for each request, including after token rotation. It never reads Claude/Codex credentials or Redline's database. It does not copy the credential into extension storage or send it to remote services; HTTP redirects are refused. **Open Redline Dashboard** uses the same local cookie bootstrap as the native app and `redline dashboard`: the local URL contains the credential briefly and Redline redirects to a clean URL. Do not share or log that transient URL.

For legacy/custom configuration locations, explicitly set **API Token File**. A missing token means Redline has not been started yet, the file cannot be read, or a different configuration is in use. HTTP 401/403 usually means the URL and token file do not belong to the same running instance. Remote/Tailscale/relay connections are outside this first version's scope.

## Build and develop

Requires Node.js 22 or later, npm, and Raycast on macOS.

```bash
cd raycast-extension
npm ci
npm run check
npm run dev
```

`npm run dev` registers the three commands in Raycast. Stop the watcher with Ctrl-C when finished; the commands remain installed. `npm run build` creates a standalone built extension in `dist/` without importing it into your host launcher.

To exercise the actual Go API without provider credentials or quota:

```bash
# From the repository root:
go build -o /tmp/redline-raycast-smoke ./cmd/redline
cd raycast-extension
REDLINE_BIN=/tmp/redline-raycast-smoke npm run test:service
```

The service smoke test uses a temporary synthetic demo, then closes it and removes only its own temporary state. Unit tests additionally cover authentication, redirects, timeouts, draft creation, and allowance edge cases.

## Tinycast

The same extension build was tested in Tinycast 0.17.0 on macOS 26.6.2; no Raycast account is needed to use it there. First enable **Settings → Extensions → Enable extensions**. Build with `npm run build`, then choose **Install → Add from folder** on that page and select `raycast-extension/dist/`. Alternatively, import it after registering it with Raycast. Set connection preferences in Tinycast separately. macOS may ask Tinycast for Local Network access on the first connection.

Core commands use common List, Form, Detail, ActionPanel, preferences, local storage, and Node file APIs. See [Tinycast's compatibility documentation](https://tinycast.dev/docs/extensions/compatibility/) and [installation instructions](https://tinycast.dev/docs/extensions/installing/). See `docs/raycast.md` in the repository for the tested application versions and known limits.
