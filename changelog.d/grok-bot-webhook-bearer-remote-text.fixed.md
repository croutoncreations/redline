- Paired devices and MCP tools no longer receive Grok Bot remote identifiers,
  summaries, failure text, logs, or event payloads. Every dispatch sends the
  webhook bearer, so that remote text stays with the owner even when
  `callback_store` is empty.
