- **Grok Bot** is a first-class harness (`harness_type: grok-bot`) that dispatches async jobs to
  Growth Bot’s automation webhook, waits for an authenticated
  `POST /v1/external/grok-bot/callback` (or optional `callback_store` HTTP poll), and times out
  if nothing returns. Runtime connections use `runtime: grok-bot` / `transport: webhook` with
  env or `0600` file Bearer credentials (never YAML). Webhook, callback, and status URLs must be
  HTTPS except on loopback. See [docs/grok-bot.md](docs/grok-bot.md) and
  `examples/grok-bot-profile.yaml`. Local MacBook smoke-test steps with cloudflared,
  dispatch/callback JSON schemas, credential setup (`GROK_BOT_WEBHOOK_TOKEN`), and how to read a
  dispatch `wait` response are in that guide.
