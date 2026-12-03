# Raycast and Tinycast

Redline's optional launcher extension provides **Queue Redline Job**, **Search Redline Jobs**,
and **Redline Status**. It connects to the existing service on this Mac and leaves scheduling
and agent execution with Redline.

## Start with Redline

The extension needs Redline installed and running. [Download the signed macOS app](https://github.com/croutoncreations/redline/releases/latest), or run:

```bash
brew install --cask croutoncreations/tap/redline
```

Launch Redline, connect an account, and create an execution profile for your repository.
Automatic dispatch stays off until you enable it. See [Getting started](getting-started.md).
If you do not have Redline yet, every disconnected extension command presents these steps,
download links, and the install command before any job can be saved.

## Install the extension

This initial version is built from source and has not been published to the Raycast Store.
From a checkout of this repository, with Node.js 22 or later and npm installed:

```bash
cd raycast-extension
npm ci
npm run dev
```

The development command registers the three commands in Raycast. Stop it with Ctrl-C when
finished; the commands remain available. To build without registering on the host, use
`npm run build` instead.

For Tinycast, first turn on **Settings → Extensions → Enable extensions**. Build the extension,
then choose **Install → Add from folder** on that page and select the generated
`raycast-extension/dist/` folder. A Raycast account is not required for Tinycast. Preferences
are configured independently in each launcher. macOS may ask Tinycast for Local Network
access on its first connection.

## Connect

Standard app installations connect automatically to `http://127.0.0.1:7436`, using
`~/Library/Application Support/Redline/api-token`. If you use a custom configuration location,
set **API Token File** to the `api-token` beside that configuration. If you changed the service's
port, set **Redline Service URL** to match. Enter the file path, never a provider credential.

The first version supports local HTTP loopback services. For remote access, continue using
Redline's [mobile dashboard](mobile.md) or other supported clients.

## Use

- **Queue Redline Job:** type instructions and select an execution profile showing the
  repository and harness. The last successful profile is remembered. Job names are optional;
  a one-off job uses priority 50 and the Behind Pace tier by default. Disabled drafts wait for
  you to enable them in Redline. An enabled job may start immediately if automatic dispatch is
  on and admission rules permit it.
- **Search Redline Jobs:** search job definitions and the latest 100 runs, filter by state,
  read result summaries, open delivery links, and inspect recent logs. Press Enter to open the
  exact job's management dialog or run's result and logs in the browser dashboard. Open Redline for full
  history and editing.
- **Redline Status:** inspect remaining allowance, reset times, active runs, and the reason
  Redline is waiting or running. Pause/resume affects one provider's automatic dispatch;
  it does not stop an active run or enable the global scheduler.

Search and status refresh every 20 seconds while open. Selected-text prefill is optional and
off by default. Enable it in extension preferences; the launcher may need Accessibility
permission. Typed and pasted instructions work without selection access.

## Verification

Run `npm run check` in `raycast-extension/` for type checks, unit tests, lint, and build.
Run the actual service contract smoke test as described in the
[extension README](../raycast-extension/README.md#build-and-develop).

Native verification on December 2, 2026 used a disposable Tart workspace through MacBroker:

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

The same build uses common Raycast APIs in both launchers. Tinycast 0.17's HTTP bridge does not
forward fetch redirect/abort options, so the extension uses macOS's built-in `/usr/bin/curl`
with a bounded timeout and no redirects. Credentials and request bodies travel over stdin,
not process arguments; user curl configuration and proxies are disabled for these local calls.
The extension does not access provider credentials, the database, or the macOS Keychain.

See [Tinycast compatibility](https://tinycast.dev/docs/extensions/compatibility/) for the
launcher's broader limits. Compatibility with this extension is checked independently of
that general API list.
