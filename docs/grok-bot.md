# Grok Bot (Growth Bot webhook) integration

Redline can dispatch deferred research or small tasks to **Grok Bot** (Growth Bot’s
automation webhook) when you have surplus weekly Grok Bot quota. Redline owns admission,
run history, and completion bookkeeping; Growth Bot owns the remote agent run.

Grok Bot weekly usage is still shown on Cursor account cards. Automatic scheduling still
uses Cursor’s monthly model pools only — dispatch Grok Bot jobs manually (or from a
profile whose provider account you admit by hand) so surplus weekly quota is spent on
purpose.

## How completion reaches a local MacBook

Growth Bot runs in Cursor’s cloud and cannot POST to `localhost`. Redline therefore:

1. POSTs the Growth Bot webhook with an optional `callback_url` built from the runtime
   connection’s `callback_base_url`.
2. Listens on `POST /v1/external/grok-bot/callback`, authenticated only by a **per-job**
   Bearer `callback_token` (not the Redline API token).
3. Blocks the harness goroutine (Hermes-style) until that callback arrives, an optional
   `callback_store` HTTP status URL reports a terminal status, or `timeout_seconds` elapses.

For a laptop smoke test, expose Redline with a temporary tunnel and set
`callback_base_url` to that public origin (no path). Example with cloudflared:

```bash
cloudflared tunnel --url http://127.0.0.1:7436
# → https://<random>.trycloudflare.com
```

The callback path deliberately skips Redline’s Tailscale trusted-host gate so ephemeral
tunnel hostnames work. Only a pending high-entropy callback token is accepted. The token
is checked before a callback slot is reserved. An unknown token is rejected and the
connection is closed without reading the body, so those requests cannot occupy the pool.
At most 16 accepted callback bodies are read at once, each within a short deadline. A
pending token may hold only one of those reads, so a replayed token cannot fill the pool.
One runtime connection may hold at most 15 of those reads, so another connection's
callback can still be admitted. A request that arrives when those slots are full, when
that connection is already at its limit, or while that token is already being read, is
refused without reading the body. Any
other request that reaches the same tunnel is refused by the host check. Those refusals
also read the body only under that deadline and a separate in-flight limit, and they
close the connection when the limit is full. A refusal keeps its in-flight slot until
the request body is closed. A body that passes the read limit closes the connection.

## Connect

Create a runtime connection (`runtime: grok-bot`, `transport: webhook`), an agent
context bound to it, and an execution profile with `harness_type: grok-bot` and
`workspace_provider: runtime-owned`. The dashboard profile editor can do the same:
choose Grok Bot, pick an existing Grok Bot connection, and save. The editor keeps
the workspace managed by Grok Bot.

Webhook Bearer credentials follow the Hermes pattern: `credential_source` is
`environment` or `file` (mode `0600`). Never put the token in YAML, run events, or logs.

| Field | Meaning |
| --- | --- |
| `url` | Growth Bot webhook URL (required; configurable per connection). HTTPS, or HTTP only on a loopback host |
| `credential_ref` | Env var name or path to a `0600` file with the Bearer token / JSON `{"bearer_token":"…"}` |
| `callback_base_url` | Public origin for callbacks (e.g. `https://….trycloudflare.com`). No path, query, or fragment. Required unless `callback_store` sets `kind` `http` and an HTTPS `status_url` |
| `timeout_seconds` | Wait bound that starts before the webhook is sent, so a slow dispatch leaves less time for the callback (default 3600) |
| `callback_store` | Opaque JSON object forwarded to Growth Bot; if `kind` is `http` and `status_url` is set, Redline also polls that URL. Remote status URLs must be HTTPS. The status JSON must include the same `job_id`. The first poll runs while the webhook acknowledgement is still outstanding, and a callback is handled while a poll is in flight. A webhook HTTP 5xx or transport error keeps waiting for the callback, a poll, or the timeout. Webhook and status redirects are not followed. Paired devices can list the connection, but the API omits `callback_store` for them because it may contain a status URL or other completion secret. MCP list, get, create, and update results also omit `callback_store` |

## Dispatch and callback schemas

**Dispatch `POST` to the webhook** (`Content-Type: application/json`,
`Authorization: Bearer <webhook token>`):

```json
{
  "job_id": "<redline run id>",
  "task": "<prompt>",
  "context": {},
  "callback_url": "<callback_base_url>/v1/external/grok-bot/callback",
  "callback_token": "<per-job bearer>",
  "callback_store": {}
}
```

**Immediate response:** HTTP 2xx with `{"success":true,"runUuid":"…"}`.

**Callback `POST` from Growth Bot** to `callback_url` with
`Authorization: Bearer <callback_token>`:

```json
{
  "job_id": "<same redline run id>",
  "status": "completed" | "failed" | "blocked",
  "summary": "…"
}
```

Redline responds `{"success":true}`. `completed` finishes the run successfully;
`failed` and `blocked` fail it (blocked surfaces in the harness failure text). Missing
callbacks past `timeout_seconds` fail the run as timed out.

## Local MacBook smoke test

Use a DevX session worktree (or any checkout of this branch) so the smoke test does not touch the
installed Redline service. If the menu-bar app is already listening on `7436`, run this source
build on `17436` and point the tunnel and CLI at that port.

1. Open a worktree of this branch and copy the example config. Uncomment a `cursor-main` account
   in `redline.yaml` so the profile's `provider_account_id` exists. The commented example pins
   `usage_source: openusage`; start OpenUsage first, or set `usage_source` to `native` or `auto`,
   so the later usage refresh can record a fresh Cursor snapshot. Manual dispatch still requires
   that snapshot.

```bash
# From an existing Redline checkout, or from a DevX session worktree:
git fetch origin cursor/grok-bot-webhook-runner-7bf3
# FETCH_HEAD is the commit just fetched, including in a single-branch clone.
git worktree add --detach ../redline-grok-bot FETCH_HEAD
cd ../redline-grok-bot
cp config.example.yaml redline.yaml
mkdir -p /tmp/redline-grok-bot
```

2. Put the Growth Bot webhook Bearer token in the **service** environment (never in YAML):

```bash
export GROK_BOT_WEBHOOK_TOKEN='…'
# Isolate this service's scratch directories from an installed Redline that
# sweeps stale redline-* temp dirs after 24 hours.
export TMPDIR=/tmp/redline-grok-bot
go run ./cmd/redline --config redline.yaml serve --listen 127.0.0.1:17436
```

   The source build writes `api-token` beside `redline.yaml`. The installed app's token is
   `~/Library/Application Support/Redline/api-token`.

3. In another terminal, expose that loopback listener and note the `https://….trycloudflare.com`
   origin:

```bash
cloudflared tunnel --url http://127.0.0.1:17436
```

4. Create the runtime connection, agent context, profile, and smoke task. Replace
   `https://TUNNEL.trycloudflare.com` with the cloudflared origin (no path). The webhook URL below
   is Growth Bot's current automation URL; change `url` if you are targeting a different webhook.

```bash
# The service and tunnel occupy the earlier terminals. Start this one in the worktree.
cd ../redline-grok-bot
API=http://127.0.0.1:17436
TOKEN="$(<api-token)"
# The CLI prefers REDLINE_API_TOKEN when that variable is already set.
export REDLINE_API_TOKEN="$TOKEN"

curl -sS -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{
    "id": "grok-main",
    "runtime": "grok-bot",
    "transport": "webhook",
    "url": "https://api2.cursor.sh/automations/webhook/f615ca62-3c5d-5c61-a166-b68f69a2b306",
    "credential_source": "environment",
    "credential_ref": "GROK_BOT_WEBHOOK_TOKEN",
    "callback_base_url": "https://TUNNEL.trycloudflare.com",
    "timeout_seconds": 1800
  }' "$API/v1/runtime-connections"

curl -sS -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"id":"grok-default","runtime_connection_id":"grok-main","session_mode":"isolated"}' \
  "$API/v1/agent-contexts"

go run ./cmd/redline --config redline.yaml --api "$API" profile add --file examples/grok-bot-profile.yaml
go run ./cmd/redline --config redline.yaml --api "$API" task add --file examples/grok-bot-smoke-task.yaml
go run ./cmd/redline --config redline.yaml --api "$API" usage refresh --provider cursor-main
go run ./cmd/redline --config redline.yaml --api "$API" task dispatch grok-bot-smoke
```

   The CLI prints the dispatch JSON. Check `result.decision`. `WAIT` means no run
   was created: read `result.reason`, fix that condition, and dispatch again.
   Admission can wait for Cursor usage, an unknown login, or a full concurrency
   limit. An admitted dispatch includes a `run` object. If the provider is paused,
   `task dispatch` prints a `409` `provider is paused` error instead of JSON;
   resume the provider and dispatch again.

5. The dispatch call returns as soon as admission succeeds; the run stays `running` until Growth
   Bot POSTs `completed`, `failed`, or `blocked` to
   `https://TUNNEL.trycloudflare.com/v1/external/grok-bot/callback`, a configured status URL
   reports that result, or `timeout_seconds` elapses. Credential loading fails the run before
   the webhook is sent. A webhook HTTP 4xx fails the run immediately. A webhook
   error stores the HTTP status and omits the remote response body. Remote run
   identifiers and callback summaries have `callback_store` secrets removed before they
   are stored in run history, including a capability token in a status URL path and
   JSON-escaped, percent-encoded, HTML-escaped, and base64 copies of those secrets.
   Every dispatch sends the webhook bearer. Paired devices and MCP tools do not
   receive that run's remote identifier, callback summary, failure text, Grok Bot
   logs, or run-event payloads, including when `callback_store` is empty.
   Clearing or changing `callback_store` later does not show an earlier
   owner-only result to a paired device or an MCP client. The owner API still
   returns the stored values. A webhook HTTP 5xx or transport error keeps the run waiting,
   because Growth Bot may already have started the work.
   A local failure or timeout does not cancel that remote work. Check the remote job before
   dispatching the task again.
   Inspect the run with
   `go run ./cmd/redline --config redline.yaml --api "$API" run list` and
   `go run ./cmd/redline --config redline.yaml --api "$API" run logs <run-id>`.
   A successful smoke test shows `GROK_BOT_SMOKE_OK` in the callback summary.

## Related

- [Execution profiles and tasks](profiles-and-tasks.md)
- [Hermes integration](hermes.md) (same remote wait pattern)
- Example: [`examples/grok-bot-profile.yaml`](../examples/grok-bot-profile.yaml)
