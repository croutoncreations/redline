# Redline Claude Code plugin

Claude Code plugin for [Redline](https://croutonhq.com/redline): a **local,
budget-aware job dispatcher** that puts expiring Claude and Codex subscription
capacity (5-hour and weekly windows, firesale, reserves, and fail-closed
scheduling) to work on queued agent jobs.

This package does **not** submit Redline to Anthropic’s plugin directory. It is
meant for local testing and a future, deliberate marketplace submission.

## Layout

```text
plugins/redline/                 ← plugin root (--plugin-dir points here)
  .claude-plugin/plugin.json     ← manifest (name, description, keywords, …)
  .claude-plugin/icon.png        ← 1024² app icon (from macOS AppIcon.icns)
  .mcp.json                      ← stdio MCP: `redline mcp`
  skills/
    check-capacity/SKILL.md      ← /redline:check-capacity
    queue-job/SKILL.md           ← /redline:queue-job
    setup/SKILL.md               ← /redline:setup
  README.md
```

The repository also ships `.claude-plugin/marketplace.json` at the **repo root**
so you can add this checkout as a local marketplace later. That catalog is not
published externally.

### Why this layout

- Matches Anthropic’s official plugin conventions: `plugin.json` and the listing
  `icon.png` live under `.claude-plugin/`; skills and `.mcp.json` sit at the
  plugin root.
- Keeps the Go service tree clean: the plugin is a dedicated subdirectory, so
  `claude --plugin-dir ./plugins/redline` loads exactly one plugin.
- A root `marketplace.json` (without a root `plugin.json`) follows the
  `claude-plugins-official` pattern and stays ready for self-hosted install
  without making the entire Redline repo a plugin.

## Prerequisites

1. Redline installed (`brew install --cask croutoncreations/tap/redline` or the
   CLI formula / release archive).
2. Redline **service** running (menu-bar app or `redline serve`).
3. `redline` on your `PATH`, or update `.mcp.json` to the bundled absolute path
   `/Applications/Redline.app/Contents/Resources/bin/redline`.

The MCP process is a thin authenticated client of the loopback HTTP API
(`http://127.0.0.1:7436` by default). Only `redline serve` owns SQLite.

## Local test with Claude Code (macOS)

From a checkout of this repository:

```bash
# Validate manifest, skills frontmatter, and .mcp.json (Claude Code ≥ 2.1.281)
claude plugin validate ./plugins/redline

# Optional: treat warnings as failures
claude plugin validate ./plugins/redline --strict

# One session with the plugin loaded
claude --plugin-dir ./plugins/redline
```

Inside the session:

```text
/plugin                          # confirm redline is loaded
/mcp                             # confirm plugin:redline:redline is connected
/redline:setup                   # verify install + service
/redline:check-capacity          # overview + WAIT/RUN/UNKNOWN explanation
/redline:queue-job               # queue deferred work (asks before mutating)
```

Equivalent MCP registration without the plugin (already documented in
`docs/mcp.md`):

```bash
claude mcp add --scope user redline -- redline mcp
```

### Optional local marketplace (still not public)

```bash
claude plugin marketplace add /absolute/path/to/redline
claude plugin install redline@redline
```

## What the plugin exposes

| Component | Role |
|---|---|
| MCP `redline` | All tools from `redline mcp` (overview, provider status/capacity, tasks, profiles, Hermes runtime/contexts, runs/events/logs, provider control, scheduler evaluate/dispatch). Read-only tools are the default surface; mutating tools are annotated. |
| `check-capacity` | Capacity and scheduler explanation; never dispatches. |
| `queue-job` | User-gated task/profile management for spare-capacity work. |
| `setup` | Install and MCP connectivity checklist with safe defaults. |

Tool names and behaviors are defined in `internal/mcpserver` and documented in
`docs/mcp.md`. The plugin does not invent CLI flags or MCP tools.

## Copy sources

Plugin description and skill framing are drawn from:

- Product positioning: https://croutonhq.com/redline (“Never waste your AI
  subscription quota”, local-only, reserve, firesale, explained decisions)
- Repository `README.md`, `llms.txt`, `docs/mcp.md`, `docs/scheduling.md`,
  `docs/agent-install.md`

## Automated checks in this repo

```bash
go test ./internal/claudeplugin ./internal/mcpserver
```

`internal/claudeplugin` validates the plugin and marketplace JSON, skill
frontmatter, and that skill-mentioned MCP tools exist in `internal/mcpserver`.
`internal/mcpserver` includes a stdio test that builds `redline` and speaks MCP.
