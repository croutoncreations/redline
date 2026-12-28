# Redline for Raycast

**Requires the [Redline Mac app](https://github.com/croutoncreations/redline/releases/latest) with private launcher socket support.** Update Redline before using this extension. All three commands work without Raycast AI.

Have Claude Code or Codex quota left before your next reset? Queue a code review, a bug hunt, or a test run. Turn on automatic dispatch to let Redline use spare capacity. Redline tracks usage limits and keeps a reserve for your own work until shortly before your quota resets.

## Get started

1. [Download Redline](https://github.com/croutoncreations/redline/releases/latest) or run `brew install --cask croutoncreations/tap/redline`.
2. Open Redline from Applications and keep it running. Follow the [setup guide](https://github.com/croutoncreations/redline/blob/main/docs/getting-started.md) to connect an account and create an execution profile. A profile tells Redline which coding agent and repository to use.
3. [Install the Raycast extension from source](https://github.com/croutoncreations/redline/blob/main/docs/raycast.md#install-the-extension) if you haven’t already. From the repository root, run `cd raycast-extension && npm ci && npm run dev`.
4. Open **Redline Status** in Raycast. Look for your account. Remaining quota appears after the first usage reading. Automatic dispatch is off by default.

## Queue Redline Job

Enter instructions such as “Add regression tests for the settings parser.” Choose an execution profile and check the repository and account. The form remembers the last profile you used to save a job. To prefill instructions from a selection, enable **Selected Text** in preferences. This may require Accessibility access.

For a first try, check **Save disabled as a draft** and choose **Save Disabled Draft**. The job waits until you enable it in Redline.

**An enabled job can start immediately** if automatic dispatch is on and capacity is available. If a save times out, check the queue before trying again.

## Redline Status

Check how much quota remains, when your limits reset, how many runs are active, and when Redline last decided to run or wait. Stale readings are labeled as last known. You can pause automatic dispatch for one account without stopping active runs. Resuming an account leaves the global scheduler setting unchanged.

## Search Redline Jobs

Search jobs and the latest 100 runs by name, ID, profile, account, or result summary. Filter by state to find failed runs, then open the action menu to inspect logs, copy a summary, or follow a delivery link.

Press **Return** to open the selected job or run in the Redline dashboard. Opening or reloading a run link preserves its unread status. Choose **Mark as Read** in the linked view to acknowledge a result. Opening a run directly from Activity still marks it read.

## Ask Redline with Raycast AI

AI access is **off by default**. To opt in, search Raycast Settings for **Redline** and turn on **Allow read-only access for Raycast AI**. Open **Ask Redline** or mention `@redline` in AI Chat.

| Tool | Try asking |
| --- | --- |
| Check Status | “How much weekly quota do I have left?” |
| Find Work | “Find the release notes job and its latest run.” |
| Prepare Draft | “Which profiles can I use for a disabled draft?” |

These tools can read status, search recent work, and explain how to save a draft. They cannot save, start, or change jobs. Review the profile and save the draft yourself in **Queue Redline Job**.

Raycast AI can receive account and profile IDs, allowances, scheduling details, job titles, job and run IDs, states, and start times. **Job titles can include the first line of your instructions.** The tools omit separate prompt fields, summaries, logs, repository settings, and credentials. A separately configured Redline MCP server has its own permissions and may allow writes.

## Connection help

The extension uses a private socket beside your Redline configuration. Earlier releases without the socket cannot connect. If a command shows setup instructions, open the Redline app and try again. For a custom installation, check the extension preferences.

- **Redline Service URL** defaults to `http://127.0.0.1:7436`. Only local HTTP loopback addresses are supported.
- **API Token File** defaults to `~/Library/Application Support/Redline/api-token`. Enter the path to the file beside your Redline configuration. Never paste a token or provider credential.

To sign in or manage Mac notifications and automatic use of banked resets, choose **Open in Browser** in the Redline menu bar app. A new launcher session has limited settings access. Secure links expire after 30 seconds. Open the result again to get a fresh link.
