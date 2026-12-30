# Read Codex usage through the CLI

Redline can ask the local [Codex App Server](https://developers.openai.com/codex/app-server/) for ChatGPT usage. This is optional. Install a current Codex CLI on the desktop, run `codex login` for your ChatGPT account and ensure the Redline service can find `codex` on its PATH. Add these fields to the matching Redline account and restart the service.

```yaml
provider: codex
usage_source: native
codex_app_server: true
```

Without `codex_home`, this follows the active login in `~/.codex`. New native Codex accounts added through the API use App Server. Existing accounts keep their collector.

For another account, sign in with a separate CLI home and set `codex_home` to its absolute directory path on that account alongside the fields above. For example, use `CODEX_HOME=/Users/me/.codex-work codex login` and `codex_home: /Users/me/.codex-work`. Each directory must represent a distinct login. Redline checks the home returned by the CLI before reading the profile or redeeming a credit. Only the codex-cli harness can run jobs for a custom home. API keys and additional OpenUsage cards cannot select an App Server login.

Android and iOS use App Server readings for native Codex quota, reset credits and expiry alerts. An OpenUsage card can supply window readings, but any supplementary private reset details stay on the desktop. Old native readings have no trustworthy collector marker and remain in desktop history only. Automatic redemption follows the account settings on the Mac.

Before changing the collector, check for any unconfirmed redemption and resolve it with the original configuration. Live reload blocks a switch for 24 hours after an unresolved request. Even after a restart, Redline refuses to retry through a different collector. Restore the original collector and login to resolve a pending request. Before switching logins, pause work for the old login and review which jobs and reset settings should follow the switch.

Redline starts a short-lived `codex app-server --listen stdio://` process. It requests `account/read` without proactive refresh, then `account/rateLimits/read`. The CLI manages its own sign-in. Redline keeps the usage windows and reported reset information. It discards account metadata and command diagnostics from these responses.

## What to expect

- The Codex bucket must contain a weekly window. A five-hour window is optional. Missing, expired or unsupported windows hold dispatch. Other model pools and workspace credit balances do not count towards this allowance.
- If the CLI omits permission for ordinary usage, Redline marks the snapshot stale even when the percentages appear healthy. Update the CLI and check the active workspace. A known exhausted window can still show its banked resets.
- The available reset count can exceed the number of reported details. A missing count stays unknown. Expiry dates cover only the reported available credits. Redline never invents a reset ID.
- A reset request needs the specific credit ID and an account identity from the CLI. A different account cannot replay a pending request. A dry run checks account access without consuming a credit.

If the CLI cannot start, sign-in changes, a workspace check fails or the server returns an invalid response, check the service environment and run `codex login status` as the desktop user. The collector does not retry through a private usage endpoint. Remove `codex_app_server` to return to the previous source configuration.
