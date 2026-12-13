# Claude Code plugin

Redline ships a Claude Code plugin that wraps the existing local stdio MCP
server (`redline mcp`) and adds skills for capacity checks, safe job queueing,
and setup. It is **not** submitted to Anthropic’s plugin directory from this
repository; use it locally, then submit later if you choose.

## Paths

| Path | Role |
|---|---|
| [`plugins/redline/`](../plugins/redline/) | Plugin root for `claude --plugin-dir` |
| [`plugins/redline/.claude-plugin/plugin.json`](../plugins/redline/.claude-plugin/plugin.json) | Manifest |
| [`plugins/redline/.claude-plugin/icon.png`](../plugins/redline/.claude-plugin/icon.png) | Square app icon (1024×1024 PNG from macOS `AppIcon.icns`) |
| [`plugins/redline/.mcp.json`](../plugins/redline/.mcp.json) | `redline mcp` stdio config |
| [`plugins/redline/skills/`](../plugins/redline/skills/) | `/redline:check-capacity`, `/redline:queue-job`, `/redline:setup` |
| [`.claude-plugin/marketplace.json`](../.claude-plugin/marketplace.json) | Optional local marketplace catalog (repo root) |

See [`plugins/redline/README.md`](../plugins/redline/README.md) for layout
rationale and full local-test commands.

## Quick local test (macOS)

Assumes `redline` and `claude` are installed, and the Redline service is
running.

```bash
claude plugin validate ./plugins/redline
claude --plugin-dir ./plugins/redline
```

Then in the session: `/mcp`, `/redline:setup`, `/redline:check-capacity`.

Without the plugin, the same MCP server registers as:

```bash
claude mcp add --scope user redline -- redline mcp
```

## Relationship to `docs/mcp.md`

The plugin does not add MCP tools. Tool names, annotations, bounds, and the
agent safety contract remain those documented in [MCP and agent access](mcp.md)
and implemented in `internal/mcpserver`.
