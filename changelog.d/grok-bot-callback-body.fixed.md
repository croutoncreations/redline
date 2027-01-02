- The public Grok Bot callback rejects an unknown token before reading the request body and
  bounds how long a callback body may take to arrive, so a client on the temporary tunnel
  cannot hold the connection open.
