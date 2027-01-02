- MCP runtime-connection tools omit `callback_store` from list, get, create, and
  update results, because that object may contain a status URL or another
  completion secret.
