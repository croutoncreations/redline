# Claude Code status line for Redline

The optional `redline-claude-statusline` command reads one [Claude Code status line event](https://code.claude.com/docs/en/statusline) from standard input. It prints the five-hour and seven-day percentages used and saves the two windows for the local Redline service. It works without a listener, extra API calls or a background process.

Redline uses this reading for display while waiting for the first full usage snapshot. It stays marked stale for scheduling. Once a full sample exists, Redline keeps it, including model budgets and banked reset details. The helper does not replace the desktop's authenticated collector, authorize jobs or verify a redemption. A status line alone cannot determine either available grants or a model-specific allowance.

## Setup for one Claude Code profile

Build the helper from the repository root and choose a private directory outside your projects. For example, on macOS or Linux run

```sh
mkdir -p "$HOME/.local/bin"
mkdir -m 700 "$HOME/.redline-status"
go build -o "$HOME/.local/bin/redline-claude-statusline" ./cmd/redline-claude-statusline
```

Merge this field into the profile’s Claude Code settings. Replace `/Users/example` throughout with your absolute home directory. Keep a copy of any existing status line command so you can restore it.

```json
{
  "statusLine": {
    "type": "command",
    "command": "\"/Users/example/.local/bin/redline-claude-statusline\" --file \"/Users/example/.redline-status/claude.json\""
  }
}
```

Add the following fields to the corresponding Redline provider entry and restart the service.

```yaml
provider: claude
usage_source: native
claude_status_line_file: /Users/example/.redline-status/claude.json
```

For multiple accounts, give each profile its own file and launch Claude Code with its own `CLAUDE_CONFIG_DIR`. Set the same absolute directory in that account’s `claude_config_dir` field. Leave that field out for the default login. The helper binds each file to a fingerprint of the profile path. It cannot detect a change of login inside one profile. If you change logins, close sessions for that profile and choose a fresh file in both settings.

## What to expect

Claude Code supplies the windows when available. A successful event prints a line like `5h 12% · 7d 56% used`. The helper keeps only usage percentages, reset times, the local observation time and the profile fingerprint. It discards working directories, session IDs and transcript paths. The file is private on Unix. On Windows use a directory with access restricted to your user.

Claude Code can redraw its status line without receiving new usage. Identical windows keep their first observation time. Redline rejects expired windows, future observations and readings older than `max_snapshot_age` (15 minutes by default). Missing windows, invalid percentages and gateway spend limits cannot produce a new reading. A failed command leaves the previous file unchanged until its reading expires.

These two windows alone cannot establish model-specific limits, extra usage or banked resets. Other configured collection paths may still access provider services. To stop using the helper, remove `claude_status_line_file`, restart Redline and restore the previous status line setting.

## iPhone and iPad

The mobile usage screen reads this file through the paired Mac, even when a full desktop sample exists. The mobile route never substitutes an authenticated Claude snapshot. The card disappears if the reading is missing, incomplete or expired. Open Claude Code and use the configured profile to refresh the status line. The card does not authorize jobs or expose account controls, credit grants or banked resets.

This changes what the phone receives. It does not disable the Mac’s separately configured monitoring or change the permissions of older clients.
