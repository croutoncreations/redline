<h1 align="center">Redline</h1>

<p align="center"><strong>Never waste your AI subscription quota again.</strong></p>

<p align="center">
Redline watches your Codex and Claude allowances and dispatches queued agent jobs when there's
capacity to spare - with an explanation for every decision.
</p>

<p align="center">
  <a href="https://github.com/croutoncreations/redline/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/croutoncreations/redline?style=flat-square"></a>
  <a href="https://github.com/croutoncreations/redline/releases/latest"><img alt="macOS 13+" src="https://img.shields.io/badge/macOS-13%2B-black?style=flat-square"></a>
  <a href="https://github.com/croutoncreations/redline/actions/workflows/ci.yml"><img alt="CI" src="https://img.shields.io/github/actions/workflow/status/croutoncreations/redline/ci.yml?branch=main&style=flat-square"></a>
  <a href="LICENSE"><img alt="Apache 2.0" src="https://img.shields.io/badge/license-Apache--2.0-blue?style=flat-square"></a>
</p>

<p align="center">
  <img src="docs/assets/promo/redline-loop.gif" width="900" alt="Redline's weekly allowance bar: 71% of the week has elapsed but only 28% of the allowance is used, so 43% spare capacity triggers RUN and dispatches a queued job">
</p>

<p align="center">
  <a href="https://croutonhq.com/redline"><strong>Product page and setup guide</strong></a>
  ·
  <a href="https://croutoncreations.com/brand/redline/redline-promo-1080p.mp4"><strong>▶ Watch the 1-minute video</strong></a>
  ·
  <a href="https://croutoncreations.com/blog/introducing-redline?utm_source=redline&utm_medium=github&utm_campaign=redline"><strong>Read why I built it</strong></a>
</p>

You're paying for a Codex or Claude subscription. Every five hours or every week, your quota
resets - and whatever you didn't use is gone. Redline watches those allowances and lets you queue
up the work that's always on your backlog: test gaps, refactors, dependency bumps, doc sweeps. When
you're comfortably behind on usage or running out of time before a reset, Redline fires up one of
those jobs using your coding agent of choice (Codex CLI, Claude Code, Pi, whatever you've got).

Jobs are called *tasks* in the CLI and API; the dashboard and this page say *job*.

## Why Redline

- **Every decision is explained.** Each cycle records `RUN`, `WAIT`, or fail-closed `UNKNOWN`
  with the reasoning, so you always know why a job did or did not start.
- **Safe by default.** Automatic dispatch is off until you turn it on. A configured reserve (a
  slice of each 5-hour window) is held back for your interactive work until the last hour before a
  reset, when what is left would be lost anyway. You can change that hour or turn it off. Stale
  telemetry means *wait*, never *run*.
- **Use it before you lose it.** Firesale accelerates queued work near a reset, and opt-in
  redemption uses expiring banked resets before they lapse.
- **Spends expiring API credits too.** The monthly API credit a ChatGPT Pro/Business or Claude
  subscription grants to a linked API organization expires unused. Redline shows the balance and
  its expiry, and starts queued jobs on it before it lapses, only while it is above a floor you
  set; purchased credit is never counted. A running job isn't stopped, so use a spend-limited
  project or workspace key as the hard cap. See [API credits](docs/scheduling.md#openai-api-credits).
- **[Muse personal assistant](docs/profiles-and-tasks.md#muse-personal-assistant)** (opt-in beta).
  Track weekly usage and send scheduled prompts to separate side chats.
  **Requires [`muse-cli`](https://github.com/nikships/muse-cli)** installed and signed in
  on the computer running Redline.
- **Works with your agents.** Codex CLI, Claude Code, Cursor CLI, Antigravity CLI, Pi, Hermes, or
  any command. Redline does not replace your harness; it decides when to launch it.
- **Isolated by design.** Jobs run in Git worktrees or DevX sessions, and completed runs keep
  their result, artifacts, and logs so unattended work does not disappear.
- **Local only.** A loopback service, a SQLite file, and your existing CLI logins. No cloud, no
  account, no telemetry.

## Install

### macOS app (recommended)

Requires macOS 13 or later. Universal binary, signed and notarized.

```bash
brew install --cask croutoncreations/tap/redline
```

Or [download the DMG](https://github.com/croutoncreations/redline/releases/latest), drag
**Redline** to Applications, and launch it. The menu-bar app bundles the service, dashboard, and
CLI; a four-step guide walks you through connecting an account, creating a profile, and queueing a
first job. Automatic dispatch stays off until you enable it.

→ [Getting started in five minutes](docs/getting-started.md)

### CLI and headless service (macOS, Linux, Windows)

Run Redline without the menu-bar app - on a Linux box that dispatches overnight, for example.

```bash
brew install croutoncreations/tap/redline          # macOS / Linux
# or, with Go installed:
go install github.com/croutoncreations/redline/cmd/redline@latest
```

Add the directory printed by `go env GOBIN` to your `PATH`. If it prints nothing,
`go install` uses `$(go env GOPATH)/bin` by default.

Or grab a prebuilt archive from [Releases](https://github.com/croutoncreations/redline/releases/latest).
Linux and Windows builds are exercised in CI; Windows is newer and less battle-tested, so please
[report anything odd](https://github.com/croutoncreations/redline/issues).

Start from the `config.example.yaml` that matches your release. The copy on `main` can contain
settings that the released binary rejects. The release archives include a matching copy (on
Windows, copy it from the zip to `redline.yaml`), or download the one for the latest release:

```bash
release=$(curl -fsSLI -o /dev/null -w '%{url_effective}' https://github.com/croutoncreations/redline/releases/latest)
curl -fsSLo redline.yaml "https://raw.githubusercontent.com/croutoncreations/redline/${release##*/}/config.example.yaml"
# edit providers and policy, then:
redline --config redline.yaml serve   # leave running; in another terminal:
redline --config redline.yaml dashboard # opens and authenticates your browser
redline status --provider codex-main
```

If `serve` stops with `relay state directory permissions ... are invalid` (release 0.1.14 and
earlier, common on Linux where new folders are group-writable), run `chmod go-w .` in that
directory and start it again.

The dashboard needs the `api-token` that `serve` creates beside `redline.yaml`. Run one of these
from that directory to sign the browser in once (the bare URL returns `401`):

```bash
open "http://127.0.0.1:7436/?access_token=$(<api-token)"        # macOS
xdg-open "http://127.0.0.1:7436/?access_token=$(<api-token)"    # Linux
```

```powershell
Start-Process "http://127.0.0.1:7436/?access_token=$((Get-Content api-token -Raw).Trim())"   # Windows
```

If port `7436` is already taken (for example by the macOS app), start `serve` with
`--listen 127.0.0.1:17436` and pass `--api http://127.0.0.1:17436` to the other commands.
Also replace `7436` with `17436` in the browser sign-in commands above.

→ [CLI reference](docs/cli.md) · [Run as a launchd service](docs/launchd.md)

<details>
<summary><strong>Install with your coding agent</strong></summary>

Paste this into a trusted local coding agent. It installs the signed release, keeps safe defaults,
discovers your existing harnesses, and proposes a couple of editable starter jobs without enabling
automatic dispatch on its own.

```text
Help me install and configure Redline from the official Crouton Creations release:
https://github.com/croutoncreations/redline/releases/latest

Before changing anything, confirm this Mac meets the published requirements and show me the release
version and signing identity you intend to install. Download the notarized DMG and its SHA-256 file,
verify the checksum, copy Redline.app into /Applications, and launch it. Do not bypass Gatekeeper,
disable quarantine, install an unsigned build, or replace an existing configuration without asking.

In Redline, leave automatic dispatch disabled while we configure it. Check which of Codex CLI,
Claude Code, Cursor CLI, Antigravity CLI, Pi, DevX, and Hermes are already installed; do not install or authenticate another
tool without asking. Reuse OpenUsage if its loopback API is healthy, otherwise let Redline use its
native collectors.

Walk me through creating one isolated execution profile for a repository I choose. Then suggest two
small, reviewable starter jobs based on that repository and my available harnesses. Show me each
editable prompt, provider, model, dispatch tier, recurrence, workspace behavior, and any command it
could execute. Ask before saving jobs and again before enabling automatic dispatch. Finish by
showing current allowance status, why the scheduler is waiting or running, where Redline stores its
configuration/database/logs, and how to pause all providers.
```

See [Agent-assisted install](docs/agent-install.md) for what the agent must not do.

</details>

### Claude Duet (opt-in beta, macOS only)

Requires the native Claude Duet Mac app and Accessibility access. Standalone CLI builds also need Xcode Command Line Tools.
**Keep Duet running with Tasks and the Claude Duet usage detail open.** You can hide it
with ⌘H. Jobs may use regular plan limits or paid credits when promotional credit runs out.
[Opt in and configure Duet](docs/profiles-and-tasks.md#claude-duet-on-macos).

## How it works

```text
  Monitor            Decide                 Dispatch              Review
  ───────            ──────                 ────────              ──────
  5-hour + weekly    policy + pace gap  →   next eligible job  →  result, artifacts,
  allowance per      RUN / WAIT / UNKNOWN   in an isolated        logs, lifecycle
  account            (explained)            workspace             events
```

1. **Monitor.** Redline reads the same 5-hour and weekly windows your CLIs see, reusing a local
   [OpenUsage](https://www.openusage.ai/) API when one is running or collecting natively
   when it is not.
2. **Decide.** A policy compares remaining allowance to remaining time. If you have more allowance
   left than an even burn pace would predict (the *pace gap*) by more than the policy's trigger,
   and the reserve is still intact, the provider is eligible. In the last
   hour before a 5-hour or weekly reset, Redline
   [releases the reserve](docs/scheduling.md#releasing-the-reserve-before-a-reset) rather than let
   it lapse.
3. **Dispatch.** Jobs unlock by tier (*behind pace* → *well behind* → *capacity likely to expire*),
   then by priority. Redline claims the job, prepares an isolated worktree or DevX session, and
   launches the *harness* - the coding-agent CLI the job's execution profile names. One job at a
   time unless you say otherwise.
4. **Review.** Completed runs keep a concise result, delivery artifacts (such as a draft PR link),
   bounded output, and a lifecycle timeline - in the dashboard, the menu bar, the CLI, or over MCP.

<table>
  <tr>
    <td width="50%" align="center"><strong>Claude - WAIT</strong></td>
    <td width="50%" align="center"><strong>Claude - RUN (near expiry)</strong></td>
  </tr>
  <tr>
    <td><img src="docs/assets/launch/claude-wait-dark.png" alt="Claude WAIT decision with explanation"></td>
    <td><img src="docs/assets/launch/claude-near-expiry-dark.png" alt="Claude near-expiry RUN decision with explanation"></td>
  </tr>
</table>

<details>
<summary>More decision examples (Codex and Claude: WAIT, RUN, near expiry, UNKNOWN)</summary>

| Codex WAIT | Codex RUN |
|---|---|
| ![Codex WAIT decision](docs/assets/launch/codex-wait-dark.png) | ![Codex RUN decision](docs/assets/launch/codex-run-dark.png) |

| Codex near expiry | Codex UNKNOWN |
|---|---|
| ![Codex near-expiry RUN decision](docs/assets/launch/codex-near-expiry-dark.png) | ![Codex UNKNOWN decision caused by stale telemetry](docs/assets/launch/codex-unknown-dark.png) |

| Claude RUN | Claude UNKNOWN |
|---|---|
| ![Claude RUN decision](docs/assets/launch/claude-run-dark.png) | ![Claude UNKNOWN decision caused by stale telemetry](docs/assets/launch/claude-unknown-dark.png) |

</details>

→ [Scheduling and the allowance model](docs/scheduling.md) explains policies, tiers, calibration,
and the token-capacity estimates in depth.

**Choose when Claude's 5-hour window resets.** The optional
[window primer](docs/scheduling.md#window-primer) sends a small Claude message at the times you
pick, or right after every reset, so the window starts on your schedule instead of whenever you
happen to begin. Choose a Claude Code or Antigravity partner account under **Settings → Window primer**. It skips when a window is already open and checks that the new one opened.

## Give your agent access

Redline ships an MCP server so Codex, Claude Code, or Pi can check allowance, inspect the queue,
add jobs, and ask *why is the scheduler waiting?* without leaving the conversation.

```bash
# Claude Code
claude mcp add --scope user redline -- redline mcp

# Codex CLI
codex mcp add redline -- redline mcp
```

### Claude Code plugin (local)

A Claude Code plugin packages the same `redline mcp` server with skills for capacity checks,
queueing spare-capacity jobs, and setup. It is checked into this repo for local use and is **not**
submitted to Anthropic’s directory from here.

```bash
claude plugin validate ./plugins/redline
claude --plugin-dir ./plugins/redline
```

In the session: `/mcp`, then `/redline:setup`, `/redline:check-capacity`, or `/redline:queue-job`.

→ [Claude Code plugin](docs/claude-code-plugin.md) · [plugin README](plugins/redline/README.md)

Use `/Applications/Redline.app/Contents/Resources/bin/redline` if the CLI is not on your `PATH`.
If your `redline.yaml` is not in the [standard location](docs/getting-started.md#where-data-lives),
as after the headless steps above, register `redline --config /absolute/path/redline.yaml mcp`
after the `--` instead (add `--api` if you changed the port). Otherwise tool calls fail with `401`.
Read-only tools are the default; the single dispatch tool is annotated as mutating so hosts can
gate it.

→ [MCP and agent guide](docs/mcp.md) - tool reference, Pi bridge setup, and a suggested agent
instruction.

## More screenshots

<details>
<summary>Menu bar, active work, completed runs, and configuration</summary>

<table>
  <tr>
    <td width="35%" align="center"><strong>Native quick panel</strong></td>
    <td width="65%" align="center"><strong>Active work</strong></td>
  </tr>
  <tr>
    <td align="center"><img src="docs/assets/launch/redline-native-quick-panel-running.png" width="300" alt="Native Redline quick panel showing provider allowance, one running job, queue, and recent work"></td>
    <td><img src="docs/assets/launch/redline-active-work-dark.png" alt="Redline dashboard showing a running job and recently completed work"></td>
  </tr>
</table>

<p align="center">
  <img src="docs/assets/launch/redline-completed-run-detail-dark.png" width="900" alt="Completed Redline run with result summary, test evidence, formatted output, and a draft pull request link">
</p>

<table>
  <tr>
    <td width="50%" align="center"><strong>Job configuration</strong></td>
    <td width="50%" align="center"><strong>Execution profile</strong></td>
  </tr>
  <tr>
    <td><img src="docs/assets/launch/redline-job-configuration-dark.png" alt="Redline job editor with task prompt, provider, priority, recurrence, and dispatch tier"></td>
    <td><img src="docs/assets/launch/redline-execution-profile-dark.png" alt="Redline execution profile editor with harness, model, repository, workspace isolation, and lifecycle settings"></td>
  </tr>
</table>

All screenshots come from Redline's isolated synthetic demo mode and contain no personal
repositories, paths, credentials, or live allowance data.

</details>

## Green Lane Shadow Check

The `green-lane-shadow` check runs on every PR to simulate auto-merge decisions **without actually merging anything**. It evaluates six rules (size, test repro, CI status, cross-vendor review, duplicate detection, denied paths) and posts a clear "would merge" or "would not merge" verdict as a GitHub check run.

**This is shadow mode only.** The check is report-only and will never merge, approve, or modify settings. It helps validate the auto-merge design before the full infrastructure (trusted dispatcher, reviewer Apps, gate App, provenance verification) is built.

See [docs/green-lane-shadow.md](docs/green-lane-shadow.md) for:
- Complete rule descriptions
- How to read the output
- Pre-enable checklist
- Current limitations

## Documentation

| Using Redline | Reference |
|---|---|
| [Getting started](docs/getting-started.md) | [CLI](docs/cli.md) |
| [Execution profiles and tasks](docs/profiles-and-tasks.md) | [HTTP API](docs/api.md) |
| [Scheduling and the allowance model](docs/scheduling.md) | [Architecture](docs/architecture.md) |
| [Runs, logs, and notifications](docs/runs-and-notifications.md) | [Hermes integration](docs/hermes.md) |
| [Public reset-signal preview](docs/reset-signal-preview.md) | [Scheduling and allowance model](docs/scheduling.md) |
| [MCP and agent access](docs/mcp.md) · [Claude Code plugin](docs/claude-code-plugin.md) | [Native macOS app](docs/native-macos.md) |
| [Raycast extension](raycast-extension/README.md) | [Raycast and Tinycast setup](docs/raycast.md) |
| [Mobile dashboard](docs/mobile.md) · [launchd](docs/launchd.md) | [Outcome metrics](docs/launch-metrics.md) |
| [Troubleshooting](docs/troubleshooting.md) | [Changelog](CHANGELOG.md) · [Releasing](docs/releasing.md) |
| [Agent-assisted install](docs/agent-install.md) | [LLM and coding-agent index](llms.txt) |

## Contributing

Bug reports and pull requests are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md) for building
from source, running the Go, Playwright, and Swift test suites, and packaging the macOS app.
Please report security vulnerabilities privately; see [SECURITY.md](SECURITY.md).

## License

Apache License 2.0 - see [LICENSE](LICENSE).

---

<p align="center">
<sub>Built by <a href="https://www.croutoncreations.com/?utm_source=redline&utm_medium=github&utm_campaign=redline">Crouton Creations</a>.
<a href="https://buttondown.com/croutoncreations?utm_source=redline&utm_medium=github&utm_campaign=redline">Get new open-source tools and builder notes</a> when they ship.</sub>
</p>
