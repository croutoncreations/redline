---
name: setup
description: Verify Redline is installed and reachable for Claude Code — service running, CLI on PATH, MCP stdio server connected. Use when the user asks to set up Redline, connect MCP, fix a disconnected Redline server, or install the macOS app with safe defaults.
disable-model-invocation: true
---

# Set up Redline for Claude Code

Redline is local-only: a loopback HTTP service, a SQLite database, and your
existing CLI logins. It watches subscription allowance locally. No cloud
account and no product telemetry.

## What “ready” means

1. **Service running** — macOS menu-bar app, or `redline --config … serve` for
   headless use. Default API: `http://127.0.0.1:7436`.
2. **CLI available** — `redline` on `PATH`, or the bundled binary:
   `/Applications/Redline.app/Contents/Resources/bin/redline`.
3. **MCP connected** — this plugin’s `.mcp.json` starts `redline mcp` (stdio
   client of the loopback API). In a Claude Code session, `/mcp` should show the
   Redline server connected. Restart the agent host after first registration.

## Install pointers (do not invent flags)

- Product page and setup: https://croutonhq.com/redline
- macOS app (recommended): `brew install --cask croutoncreations/tap/redline`
  or the notarized DMG from GitHub Releases.
- CLI: `brew install croutoncreations/tap/redline` or
  `go install github.com/croutoncreations/redline/cmd/redline@latest`
- Getting started: repository `docs/getting-started.md`
- MCP reference: repository `docs/mcp.md`
- Agent-assisted install prompt and hard “must not” rules:
  repository `docs/agent-install.md`

### Non-default API location

If the service uses another port or config path, the MCP process needs the same
flags the CLI uses **before** `mcp`, for example:

```bash
redline --config /path/to/redline.yaml --api http://127.0.0.1:17436 mcp
```

`REDLINE_API_TOKEN` can inject the token in supervised environments. Do not
print the token or open the authenticated dashboard URL in chat.

## Safe configuration habits

- Leave **automatic dispatch off** until profiles and queued jobs are reviewed.
- Ask before replacing an existing configuration, and before installing or
  authenticating another harness.
- Never bypass Gatekeeper, disable quarantine, or install an unsigned macOS
  build.
- Never request, print, or store account passwords or app-specific passwords.
- Never expose the loopback service beyond localhost.

## After setup

- Run `/redline:check-capacity` to explain current WAIT/RUN/UNKNOWN decisions.
- Run `/redline:queue-job` when the user wants backlog work to wait for spare
  capacity.
- Manual MCP registration without this plugin (equivalent stdio server):

```bash
claude mcp add --scope user redline -- redline mcp
```
