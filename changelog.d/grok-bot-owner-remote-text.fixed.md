- Paired devices no longer receive Grok Bot remote identifiers, callback
  summaries, failure text, logs, or run-event payloads for a run whose
  `callback_store` held a secret. Clearing that store later does not show the
  earlier result. The owner API still returns the stored run history.
