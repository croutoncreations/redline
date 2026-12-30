- Automatic scheduling no longer dispatches Grok Bot jobs. Those runs start only when an operator
  dispatches the task, matching the Grok Bot guide. A callback that arrives while the webhook
  acknowledgement is still stalled finishes the run immediately, and a callback accepted before a
  failed webhook acknowledgement is kept. Only the owner can change a Grok Bot callback origin or
  polling store, and a paired-device update cannot overwrite a concurrent owner change to those
  routes. A Grok Bot connection must set `callback_base_url` or an HTTP `callback_store` status URL.
  Status polling no longer blocks an arriving callback, the first poll runs immediately, and a
  polling-only run can recover a result after an unreadable webhook acknowledgement. Webhook
  redirects are refused, Hermes connections cannot store a Grok Bot completion destination, and a
  paired-device update cannot restore an older concurrency limit. Status polling starts before
  the webhook acknowledgement returns, a callback-only run keeps waiting after a webhook HTTP 5xx
  or transport error, and an overlapping runtime-connection update returns HTTP 409 instead of
  restoring an older callback destination.
