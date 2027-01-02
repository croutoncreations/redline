- MCP run, event, log, and overview tools no longer return Grok Bot remote
  identifiers, summaries, failure text, logs, or event payloads for a run whose
  `callback_store` held a secret. The owner API still returns the stored values.
