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

Open **Usage** to see every account. On subscription cards, the outer ring shows weekly
capacity remaining and the inner ring shows the five-hour window. The white marks show
even pacing. Select a card for reset times, the scheduler's decision, and account controls.
Choose **Bars** for a linear view. Antigravity lists Gemini and Claude & GPT separately.
Claude Duet shows its reported balance alongside the weekly allowance.

Open **Settings** to manage accounts, automatic scheduling, window primers and banked
resets. An enabled primer can spend allowance even while scheduling is off. The local
Mac dashboard also has [notification preferences](runs-and-notifications.md#notifications).
After a usage limit, **Queue** shows whether the job will resume the same session or
start over when capacity returns.

Usage monitoring does not enable automatic dispatch.

If a ChatGPT Pro/Business or Claude subscription grants you monthly API credit, you can add it
as its own account with `redline account add-openai-credits` or `add-claude-credits` (these need
a release newer than 0.1.13); see [API credits](scheduling.md#openai-api-credits).

## 3. Create an execution profile

Continue to **Workspace** in the first-run guide. Redline preselects the account, directly
compatible installed harness, and discovered model when possible. It also defaults to an isolated
Git worktree. Choose a profile name, repository path, and base branch. You can edit the result
later under **Profiles**. For local Git worktrees, Redline checks the repository directory and
base branch before saving; correct the field if the path is missing, is not a Git checkout, or
has no commit yet.

The fields mean:

- **Provider account** selects the allowance to protect.
- **Harness** selects Codex CLI, Claude Code, Cursor CLI, Antigravity CLI, Pi, Hermes, or a custom
  command. An Antigravity account runs only on Antigravity CLI, and Antigravity CLI only on an
  Antigravity account.
- **Model** is discovered from the selected harness when possible.
- **Workspace** should normally be an isolated DevX session or Git worktree for code-changing jobs.
- **Repository** identifies the project the agent should work in.

Redline does not install or authenticate harnesses. Confirm the selected CLI already works
interactively before asking it to run unattended.

## 4. Add a small first job

The last guide step creates the first job. Give it a name and bounded prompt, then review its
account, harness, model, workspace, cadence, and activation state. Because this is a job you
explicitly chose to create, it is saved **enabled**. For a first job with no other jobs or run history,
**Create job & enable scheduling** turns on automatic dispatch immediately. **Queue only**
keeps it off. If scheduling turns on while you are editing, review the updated choice before saving. If another job appears before the change takes effect, Redline saves your job
and asks you to review the queue. If scheduling is already on,
**Create enabled job** lets the job run as soon as your policy allows.

For later jobs, open **Queue** and type a prompt in **New job**. You can also search
**Templates** to insert editable instructions above your draft. Choose an execution
profile by name, repository, account, model, or harness. Select **Review job** to check
the schedule and priority. Templates can set a recurring schedule.

Clear **Enabled after creation** to save a disabled draft. A good first job is bounded,
reviewable, and safe to repeat, such as closing one high-risk test gap.

Search **Jobs** by name, ID, profile, account or status. Use `/` to focus search, `n` to
focus the new job prompt, and `[` and `]` to page through the queue. Open a failed job
and choose **Retry saved job** to put it back in the queue. If its account is paused,
Redline asks before resuming scheduling for that account.

To return to the original layout, choose **Switch to Classic**. Select **Use new dashboard**
to switch back. The browser remembers your choice. Both layouts manage the same jobs.

The **Run when** setting controls how much spare capacity must accumulate:

- **Standard surplus** runs earliest.
- **High surplus** waits for a larger weekly surplus.
- **Near expiry** waits until capacity is likely to expire.
- **Firesale (lots expiring)** only unlocks when the policy's firesale trigger fires.

Priority only orders jobs that are already eligible. For recurring jobs, set a minimum interval and
optionally require the repository to change before another run.

## 5. Enable dispatch deliberately

Review the queue and profiles. Choose **Enable scheduling…** in the dashboard and confirm.
You can also use the Mac menu, the mobile dashboard, the Android Capacity screen, or
`redline scheduler enable`. These controls apply immediately to all enabled jobs and save
the setting in the service configuration. To turn it off, open **Settings** (under **…** on Mac)
or run `redline scheduler disable`. Active runs continue.

If you edit `redline.yaml` by hand, quit Redline or stop the service first, then restart it
after saving. This prevents a simultaneous scheduling change from overwriting your edit.

Start with the **Standard** policy. The provider card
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

### Upgrading from 0.1.14

- **Check expiring resets before restarting.** A timing bug prevented automatic redemption.
  Accounts set to `banked_resets.on_expiry: redeem` can now spend a reset even with job
  scheduling off. Choose **Remind me** under **Settings → Banked resets** to decide each
  time. A saved dashboard choice takes priority over the account file.
- **Check disk space for interrupted jobs.** Redline keeps the workspace when Claude Code,
  Codex CLI or pi hits a usage limit. Automatic retries and handoff commands are opt-in
  [profile settings](profiles-and-tasks.md#runs-cut-off-by-a-usage-limit).
- **Review Android notifications.** New channels start enabled even if you muted the old
  **Jobs** or **Resets** channel.
- **Update the desktop before connecting an iPhone or iPad.** The new mobile clients require
  a compatible desktop.
- **Keep the account backups described below.** If you return to 0.1.14, restore the earlier
  files and remove `primer.failed` from `notifications.events` if present. That version
  rejects the event.

### Where accounts live

General settings are in `redline.yaml`. Accounts are in `accounts.yaml` beside it, which Redline
edits for you (`accounts_file:` in `redline.yaml` chooses another path).

Add, rename, switch off and remove accounts in the dashboard under **Settings > Accounts**, in the
Android app, or with `redline account`. Changes apply immediately. Switching an account off stops
new jobs, usage checks and automatic banked resets on it; running jobs finish. An account can't be
removed while an execution profile uses it or a job is running on it. API credits, Antigravity,
Claude Duet and Claude Code profile accounts are added with `redline account` on the computer
running Redline.

You can still add an account under `providers:` in `redline.yaml`. When the service next starts, it
moves accounts from there to `accounts.yaml` with all their settings, and removes the `providers:`
section. Everything else in `redline.yaml` stays as written, but comments inside that section are
kept only in the backup. Backups of both files are saved beside them, named
`redline.yaml.backup-<time>` and `accounts.yaml.backup-<time>`.

If the accounts can't be moved safely, neither file changes, Redline starts as before, and the
service log says why. Common reasons are two accounts reading the same login, or an account setting
this version doesn't know.

Before upgrading, give each config in the same folder its own `accounts_file:` path. Otherwise
they share one list of accounts. Redline skips the move when it detects a second config using the
same file. This check covers nearby regular YAML files up to 1 MiB, excluding `config.example.yaml`.
If several configs already use a shared accounts file, copy it to each chosen location before
restarting. Keep the original until you have verified all the accounts. If `redline.yaml` is a link to a file in another folder, set `accounts_file:` to an
absolute path; until you do, Redline leaves its accounts where they are.

To go back to a version of Redline that keeps accounts in `redline.yaml`, stop the service and
save a copy of the current files. Restore the backups from **before the first move**, using the
paths printed in the service log. If the accounts file did not exist then, move it aside. Check the
account list before enabling scheduling. Later account changes need to be reapplied manually. Without this, an older version stops
with an error if it can't read every account setting.

Next: [Troubleshooting](troubleshooting.md) · [MCP and agent access](mcp.md)
