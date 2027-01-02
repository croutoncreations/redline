- Paired devices no longer receive Grok Bot remote identifiers, callback
  summaries, failure text, logs, or run-event payloads when that connection's
  `callback_store` holds a secret. The owner API still returns the stored run
  history.
