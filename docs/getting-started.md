# Getting started with Redline

Redline watches the remaining allowance on your Codex and Claude subscriptions and releases
deferred jobs when your usage falls behind the selected policy. Automatic dispatch starts off, so
installing Redline cannot spend subscription capacity by itself.

## 1. Install the app

Redline requires macOS 13 or later and supports Apple Silicon and Intel Macs.

1. Download the latest `Redline-…-universal.dmg` and matching `.sha256` from
   [GitHub Releases](https://github.com/croutoncreations/redline/releases/latest).
2. Optionally verify the download:

   ```bash
   cd ~/Downloads
   shasum -a 256 -c Redline-*.dmg.sha256
   ```

3. Open the DMG, drag **Redline** to **Applications**, and launch it.
4. Choose whether Redline should launch when you log in. You can change this later under
   **App Setup…** in the menu-bar app.

On first launch, Redline opens the dashboard and a four-step setup guide. The guide is safe to
skip: a **Getting started** checklist remains on the dashboard and resumes at the first incomplete
step.

Release builds are signed by Crouton Creations and notarized by Apple. Do not bypass Gatekeeper or
remove quarantine attributes to install Redline.

Prefer help from an agent? Paste the bounded prompt in [Agent-assisted install](agent-install.md)
into a trusted local coding agent.

## 2. Confirm usage monitoring

The setup guide checks each supported account in three distinct stages: CLI installation, agent
sign-in, and subscription-usage access. If a CLI or login is missing, it provides the install link
or terminal command needed to continue. Codex and Claude should then show a weekly percentage and
reset time. When a five-hour limit exists, Redline shows that too.

- Redline reuses a healthy local OpenUsage API when one is already running.
- Otherwise it uses its built-in read-only collectors.
- A provider card explains which source is active and how close that account is to releasing work.
- If credentials have expired, Redline pauses that provider and offers the appropriate login
  command instead of failing every queued job.

Usage monitoring does not enable automatic dispatch.

If a ChatGPT Pro/Business or Claude subscription grants you monthly API credit, you can add it
as its own account with `redline account add-openai-credits` or `add-claude-credits`; see
[API credits](scheduling.md#openai-api-credits).

## 3. Create an execution profile

Continue to **Workspace** in the first-run guide. Redline preselects the account, directly
compatible installed harness, and discovered model when possible. It also defaults to an isolated
Git worktree. Choose a profile name, repository path, and base branch. You can edit the result
later under **Profiles**. For local Git worktrees, Redline checks the repository directory and
base branch before saving; correct the field if the path is missing, is not a Git checkout, or
has no commit yet.

The fields mean:

- **Provider account** selects the allowance to protect.
- **Harness** selects Codex CLI, Claude Code, Pi, Hermes, or a custom command.
- **Model** is discovered from the selected harness when possible.
- **Workspace** should normally be an isolated DevX session or Git worktree for code-changing jobs.
- **Repository** identifies the project the agent should work in.

Redline does not install or authenticate harnesses. Confirm the selected CLI already works
interactively before asking it to run unattended.

## 4. Add a small first job

The last guide step creates the first job. Give it a name and bounded prompt, then review its
account, harness, model, workspace, cadence, and activation state. Because this is a job you
explicitly chose to create, it is saved **enabled**. The global scheduler is still off on a stock
installation, so the job waits until you deliberately enable scheduling.

Later, choose **+ New job** to add another job from an editable prompt preset or from scratch. New
jobs default to **Enabled after creation**; clear that option when you intentionally want to save a
disabled draft. A good first job is bounded, reviewable, and safe to repeat, such as closing one
high-risk test gap.

The **Run when** setting controls how much spare capacity must accumulate:

- **Standard surplus** runs earliest.
- **High surplus** waits for a larger weekly surplus.
- **Near expiry** waits until capacity is likely to expire.
- **Firesale (lots expiring)** only unlocks when the policy's firesale trigger fires.

Priority only orders jobs that are already eligible. For recurring jobs, set a minimum interval and
optionally require the repository to change before another run.

## 5. Enable dispatch deliberately

Review the queue and profiles, then choose **Enable scheduling…** in the dashboard’s
**Scheduler off** banner. The instructions show the actual configuration file used by the running
service and a restart command for its listen address. Set `scheduler.enabled` to `true` in that
file and save it. For the menu-bar app, quit Redline from its menu and reopen it. For a CLI
service, stop its terminal process with Ctrl+C and use the displayed restart command. If Redline
is managed by launchd or another service manager, restart it through that manager. Opening these
instructions does not enable scheduling. Start with the **Standard** policy. The provider card
explains the latest
`WAIT` or `RUN` decision and estimates when the next tier will become eligible if usage does not
change.

Redline admits one job at a time by default. Once admitted, a task runs to completion; Redline does
not kill it at an arbitrary runtime limit.

Enable macOS alerts from **Notifications…** to see starts, completions, failures, and links to the
persisted Activity result. You can pause a provider at any time without interrupting a job that is
already running.

## Where data lives

The standard installation stores its configuration, API token, SQLite database, and run artifacts
under:

```text
~/Library/Application Support/Redline/      # macOS
~/.config/redline/                          # Linux (CLI / headless)
%AppData%\redline\                          # Windows (CLI / headless)
```

The HTTP API listens only on `127.0.0.1` and requires a local credential. Redline does not proxy it
to the network.

Next: [Troubleshooting](troubleshooting.md) · [MCP and agent access](mcp.md)

### Browser extension for API credit sessions

The macOS app bundles the browser session helper. In the extension’s **First-time
setup**, choose **Open Redline settings**, enable browser integration, and click
**Connect**. The link fills in this browser’s extension ID. You can also open
**Browser Extension…** from the Redline menu. Integration starts off and only
approved extension IDs can connect; turn it off or remove an approval on that page
to revoke access. No terminal commands are needed to connect the macOS helper.
See the [extension guide](../browser-extension/README.md) for installing the
extension itself and advanced Linux/source setup.
