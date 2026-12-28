# Raycast and Tinycast

Redline's optional launcher extension provides **Queue Redline Job**, **Search Redline Jobs**,
and **Redline Status**. It connects to the existing service on this Mac and leaves scheduling
and agent execution with Redline.

## Start with Redline

**Requires an updated Redline service with a private launcher socket.** Releases through
v0.1.14 cannot connect. Until a release includes this change, [build from source](../CONTRIBUTING.md)
using the same checkout as the extension. Once available, [download the signed macOS app](https://github.com/croutoncreations/redline/releases/latest), or run:

```bash
brew install --cask croutoncreations/tap/redline
```

Launch Redline, connect an account, and create an execution profile for your repository.
Automatic dispatch stays off until you enable it. See [Getting started](getting-started.md).
If you do not have Redline yet, every disconnected extension command presents these steps,
download links, and the install command before any job can be saved.

## Install the extension

This initial version is built from source and has not been published to the Raycast Store.
From a checkout of this repository, with Node.js 22.14 or later and npm installed:

```bash
cd raycast-extension
npm ci
npm run dev
```

The development command registers the three commands and three AI tools in Raycast. Stop it with Ctrl-C when
finished; the commands remain available. To build without registering on the host, use
`npm run build` instead.

**Tinycast compatibility** — Tinycast 0.22.0 supports the three launcher commands. Its in-app notice warns that the next update will remove Raycast extensions. Back up your extension settings before upgrading.

For Tinycast, first turn on **Settings → Extensions → Enable extensions**. Build the extension,
then choose **Install → Add from folder** on that page and select the generated
`raycast-extension/dist/` folder. A Raycast account is not required for Tinycast. Preferences
are configured independently in each launcher. macOS may ask Tinycast for Local Network
access on its first connection.

## Connect

The default dashboard URL is `http://127.0.0.1:7436`. The extension sends API requests
only through `.launcher/<port>.sock` in the configuration directory. It never sends the
owner token over TCP. The default token path is
`~/Library/Application Support/Redline/api-token`. If you use a custom configuration location,
set **API Token File** to the `api-token` beside that configuration. If you changed the service's
port, set **Redline Service URL** to match. Enter the file path, never a provider credential.

The service must listen on loopback. Keep the configuration directory owned by your
user and closed to writes by other users. Redline creates a private `.launcher` directory
(mode `0700`). If the socket cannot be created, the service logs a warning and the extension
stays disconnected. For a long custom path, try a shorter configuration directory because
macOS limits Unix socket path lengths. For remote access, continue using
Redline's [mobile dashboard](mobile.md) or other supported clients.

## Use

- **Queue Redline Job:** type instructions and select an execution profile showing the
  repository and harness. The last successful profile is remembered. Job names are optional;
  a one-off job uses priority 50 and the Behind Pace tier by default. Disabled drafts wait for
  you to enable them in Redline. An enabled job may start immediately if automatic dispatch is
  on and admission rules permit it.
- **Search Redline Jobs:** search job definitions and the latest 100 runs, filter by state,
  read result summaries, open delivery links, and inspect recent logs. Press Return to open the exact job
  or run in the web dashboard. Opening or reloading a link preserves unread activity.
  Select **Mark as Read** on the linked run to acknowledge it. Opening a run directly
  from Activity continues to mark it read.
- **Redline Status:** inspect remaining allowance, reset times, active runs, and the reason
  Redline is waiting or running. Pause/resume affects one provider's automatic dispatch;
  it does not stop an active run or enable the global scheduler.

Search and status refresh every 20 seconds while open. Selected-text prefill is optional and
off by default. Enable it in extension preferences; the launcher may need Accessibility
permission. Typed and pasted instructions work without selection access.

## Optional Raycast AI

With Raycast AI available, open Raycast Settings and search for **Redline**. Turn on **Allow read-only access for Raycast AI**, then launch **Ask Redline** or mention **@redline** in AI Chat. Access is off by default. The three regular commands work without it.

| Tool | Try asking | What it reads |
| --- | --- | --- |
| Check Status | “Which accounts are waiting, and why?” | Allowances, active run counts and existing decisions for up to 20 accounts. Stale readings are last known. |
| Find Work | “Find the release notes job and its latest run.” | Up to five jobs and five runs by title, state, profile or ID. Only the latest 100 runs are searched. |
| Prepare Draft | “Which profiles can I use for a disabled draft?” | Up to ten profile and account ID pairs, with instructions for saving manually. |

When a tool runs, Raycast AI receives the matching metadata, including IDs, scheduling details, job titles and run start times. Titles can include the first line of a job’s instructions. The tools leave out separate prompt fields, summaries, logs, repository settings and credentials. They cannot save a draft, change jobs, mark results read, or evaluate the scheduler. To save, review the profile and repository in **Queue Redline Job**, check **Save disabled as a draft**, then choose **Save Disabled Draft**.

This preference only controls the built-in Redline tools. A separately connected Redline MCP server has its own permissions and may allow writes. In Tinycast, use the three regular commands.

## Dashboard handoff

For a local authenticated service, the launcher posts to `/v1/dashboard/launch` using its
owner bearer. The browser opens `/launch` with a 30-second, single-use code and optional
target in the fragment. The page clears the fragment, redeems the code in a same-origin
POST, then replaces the page with `/#/jobs/<encoded-id>` or `/#/runs/<encoded-id>`.
The owner token stays out of the URL. A browser with a valid device cookie keeps its session.
Demo services skip authentication. A client must never fall back to putting a bearer in a URL.
A new browser profile or cleared cookies can create a new **Launcher browser** device.
This session can manage jobs and view results. By default, it cannot change Mac alerts
or enable automatic use of banked resets. For full local settings, choose **Open in Browser**
in the Redline menu bar app or run `redline dashboard`.
Use `redline devices list` and `redline devices revoke DEVICE_ID` to remove unused sessions.

## Verification

Run `npm run check` in `raycast-extension/` for type checks, unit tests, lint, and build.
To test the actual Go API from the repository root, build the service and run the extension
against a temporary synthetic demo. This requires no provider credentials or agent quota.

```bash
go build -o /tmp/redline-raycast-smoke ./cmd/redline
REDLINE_BIN=/tmp/redline-raycast-smoke npm --prefix raycast-extension run test:service
```

On December 27, 2026, all three commands in Tinycast 0.22.0 on a disposable macOS
26.6.2 VM received successful authenticated responses over the private socket. Temporary
diagnostics verified the requests and the status refresh. This check did not exercise
the UI or a native Raycast session.

### Historical coverage before the private socket requirement

On December 26, 2026, a disposable MacBroker Tart VM on macOS 26.6.2 ran Raycast
2.15.0.0 with Pro and Tinycast 0.22.0. Both launchers displayed status and the queue
form and opened the selected job and run in Safari. Tinycast saved a disabled demo draft
and showed in-launcher previews with v0.1.14. Raycast AI respected the default-off
preference. After opt-in it matched demo allowances, decisions, job and run IDs, treated
stale readings as last known, and provided manual draft steps with the correct profile and
account IDs. The AI checks left the demo queue and run history unchanged.

On December 12, 2026, a fresh Tart VM through MacBroker ran Raycast 2.16.2.0 and
Tinycast 0.19.1 against a synthetic demo. Both opened selected job settings and completed
run artifacts in Safari, displayed provider status, and loaded the queue form. Tinycast
activates a result with a single click. In Raycast, the disconnected view showed setup
instructions and the service URL preference connected to the custom demo port.
The three [Store screenshots](../raycast-extension/metadata/) use Raycast's Capture Window
command with synthetic data.

The extension passed 22 unit tests and service checks against the source build and
v0.1.13. A separate Chromium test opened nine links concurrently against an authenticated
service from a signed-out browser. All nine reached the intended target, the browser
created one device session, and replaying a launch code failed.

### Earlier native coverage

The broader December 2, 2026 checks used a separate disposable Tart VM through MacBroker.

| Component | Tested version |
| --- | --- |
| macOS | 26.6.2, Apple Silicon |
| Raycast | 2.15.0.0, signed into the dedicated testing account |
| Tinycast | 0.17.0, installed independently from the same built folder |
| Node.js in the guest | 22.23.5 |
| Released Redline service contract | v0.1.13 (official archive checksum verified) |

Both launchers passed native checks for the installation guide, connection preferences,
explicit profile selection, disabled drafts, enabled queueing, remembered profiles, Unicode
command arguments, search, result previews, delivery-link opening, bounded logs, and
provider pause/resume. Writes were read back from Redline's actual Go API. Stale allowance
was also observed and correctly labeled. The ordinary Go service was separately checked for
unauthenticated 401 responses and authenticated owner access with automatic dispatch off.
The empty-profile setup guide and authenticated dashboard opening were also exercised in
Raycast against the ordinary service. All 18 client/presentation tests passed on Node 22 in
the guest, and the service contract smoke test passed against both the source build and
the currently released v0.1.13 binary.

The populated scenes use synthetic demo data: no real provider credentials, production queues,
or coding-agent quota are needed. The tests do not establish support for older macOS versions,
Intel Macs, or future launcher releases. Optional selected-text prefill was not exercised
natively; typed/pasted input and command arguments were tested. Full agent execution and
remote connections remain the existing Redline service's responsibility.

The extension uses common Raycast APIs in both launchers. Tinycast 0.17's HTTP bridge does not
forward fetch redirect/abort options, so the extension uses macOS's built-in `/usr/bin/curl`
with a bounded timeout and no redirects. Credentials and request bodies travel over stdin,
not process arguments; user curl configuration and proxies are disabled for these local calls.
The extension does not access provider credentials, the database, or the macOS Keychain.

See [Tinycast compatibility](https://tinycast.dev/docs/extensions/compatibility/) for the
launcher's broader limits. Compatibility with this extension is checked independently of
that general API list.
