# Install Redline First

This extension connects to the local [Redline app](https://github.com/croutoncreations/redline#install), which watches your AI subscription allowances and schedules queued coding-agent jobs.

1. [Download the signed macOS app](https://github.com/croutoncreations/redline/releases/latest), or run:

   ```bash
   brew install --cask croutoncreations/tap/redline
   ```

2. Launch Redline from Applications. Connect an account and create an execution profile for your repository. Automatic dispatch stays off until you enable it.
3. Open any Redline command in your launcher. Standard installations connect automatically.

For a custom installation, set **Redline Service URL** to its HTTP loopback address and **API Token File** to the `api-token` file beside its configuration. The standard path is `~/Library/Application Support/Redline/api-token`. Enter the path, never the token or a provider credential.

Read the [five-minute setup guide](https://github.com/croutoncreations/redline/blob/main/docs/getting-started.md).
