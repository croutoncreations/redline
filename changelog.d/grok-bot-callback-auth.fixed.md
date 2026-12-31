- A Grok Bot callback with an unknown token is rejected before a callback slot is reserved.
  Those connections are closed without reading the body, so they cannot block a legitimate
  completion.
