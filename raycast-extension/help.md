# Install Redline First

The [Redline Mac app](https://github.com/croutoncreations/redline#install) tracks Claude Code and Codex usage limits and can run queued jobs when you have quota to spare. Install a version with private launcher socket support and keep it running while you use these commands. Earlier versions cannot connect.

1. [Download the signed macOS app](https://github.com/croutoncreations/redline/releases/latest), or run:

   ```bash
   brew install --cask croutoncreations/tap/redline
   ```

2. Launch Redline from Applications. Connect an account and create an execution profile for your repository. Automatic dispatch stays off until you enable it.
3. Open **Redline Status** to check your connection and remaining quota. Standard installations connect automatically.

For a custom installation, set **Redline Service URL** to its HTTP loopback address and **API Token File** to the `api-token` file beside its configuration. The standard path is `~/Library/Application Support/Redline/api-token`. Enter the path, never the token or a provider credential.

Read the [five-minute setup guide](https://github.com/croutoncreations/redline/blob/main/docs/getting-started.md).

## Dashboard links

Opening a run link preserves its unread status. Choose **Mark as Read** to acknowledge it. To manage Mac notifications or automatic use of banked resets, choose **Open in Browser** from the Redline menu bar app.

## Optional Raycast AI

Check Status, Find Work, and Prepare Draft are read-only. To use them, turn on **Allow read-only access for Raycast AI** in the Redline extension preferences, then mention **@redline**. Raycast AI can receive account and profile IDs, allowances, scheduling details, job titles (sometimes the first line of your instructions), job and run IDs, states, and start times. The tools omit logs, summaries, repository paths, and credentials.

Prepare Draft explains the manual steps. Open **Queue Redline Job** to review the repository and profile and save the job yourself. The regular commands work with AI access off.
