#!/usr/bin/env bash
set -euo pipefail

project_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$project_dir"

: "${API:?DevX must provide an API port}"

umask 077
mkdir -p .redline
chmod 700 .redline

# The service moves accounts out of its config file, so run an ignored copy
# rather than the tracked one.
if [[ ! -f .devx/redline.yaml ]]; then
  cp .devx/redline.dev.yaml .devx/redline.yaml
fi

exec go run ./cmd/redline \
  --config .devx/redline.yaml \
  serve \
  --listen "127.0.0.1:${API}"
