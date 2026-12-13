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
tunnel hostnames work. Only a pending high-entropy callback token is accepted.

## Connect

Create a runtime connection (`runtime: grok-bot`, `transport: webhook`), an agent
context bound to it, and an execution profile with `harness_type: grok-bot` and
`workspace_provider: runtime-owned`.

Webhook Bearer credentials follow the Hermes pattern: `credential_source` is
`environment` or `file` (mode `0600`). Never put the token in YAML, run events, or logs.

| Field | Meaning |
| --- | --- |
| `url` | Growth Bot webhook URL (required; configurable per connection) |
| `credential_ref` | Env var name or path to a `0600` file with the Bearer token / JSON `{"bearer_token":"…"}` |
| `callback_base_url` | Public origin for callbacks (e.g. `https://….trycloudflare.com`) |
| `timeout_seconds` | Wait bound after dispatch (default 3600) |
| `callback_store` | Opaque JSON forwarded to Growth Bot; if `kind` is `http` and `status_url` is set, Redline also polls that URL for the callback JSON shape |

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

## Related

- [Execution profiles and tasks](profiles-and-tasks.md)
- [Hermes integration](hermes.md) (same remote wait pattern)
- Example: [`examples/grok-bot-profile.yaml`](../examples/grok-bot-profile.yaml)
