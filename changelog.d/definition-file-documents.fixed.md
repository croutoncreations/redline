- `redline task add --file` and `redline profile add --file` now refuse a file
  holding more than one YAML document, instead of creating the first, silently
  ignoring the rest and reporting success.
