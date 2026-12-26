#!/usr/bin/env bash
set -euo pipefail

repository_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
simulator_id="${1:-${IOS_SIMULATOR_ID:-}}"
[[ -n "${simulator_id}" ]] || { printf 'Usage: %s <dedicated Redline simulator UUID>\n' "$0" >&2; exit 1; }
cd "${repository_root}"
[[ -x relay/node_modules/.bin/wrangler ]] || { printf 'Run npm ci in relay/ first.\n' >&2; exit 1; }
mkdir -p .artifacts
evidence_dir="$(mktemp -d "${repository_root}/.artifacts/ios-hosted-tests.XXXXXX")"
xcrun simctl list devices available -j > "${evidence_dir}/simulators.json"
python3 - "${simulator_id}" "${evidence_dir}/simulators.json" <<'PY'
import json,sys
devices=[d for rows in json.load(open(sys.argv[2]))['devices'].values() for d in rows]
assert any(d['udid']==sys.argv[1] and d['name'].startswith('Redline') for d in devices), 'Use a dedicated Redline simulator; this test installs a disposable test CA there.'
PY
pids=()
cleanup() {
  for pid in "${pids[@]}"; do kill "${pid}" 2>/dev/null || true; done
  for pid in "${pids[@]}"; do wait "${pid}" 2>/dev/null || true; done
}
trap cleanup EXIT
public_key="$(node --input-type=module - "${evidence_dir}/test-seed" <<'JS'
import { TEST_ISSUER_PRIVATE_KEY_PKCS8_B64, TEST_ISSUER_PUBLIC_KEY_B64 } from './relay/test/fixtures/entitlement-vector.js';
import { writeFileSync } from 'node:fs';
writeFileSync(process.argv[2], Buffer.from(TEST_ISSUER_PRIVATE_KEY_PKCS8_B64, 'base64').subarray(-32).toString('base64'), {mode:0o600});
console.log(TEST_ISSUER_PUBLIC_KEY_B64);
JS
)"
WRANGLER_SEND_METRICS=false relay/node_modules/.bin/wrangler dev --config relay/wrangler.toml \
  --local --ip 127.0.0.1 --port 18788 --persist-to "${evidence_dir}/relay-state" \
  --var ALLOW_UNENTITLED:false --var "ENTITLEMENT_PUBLIC_KEY:${public_key}" > "${evidence_dir}/relay.log" 2>&1 &
pids+=("$!")
ready=false
for _ in {1..200}; do
  kill -0 "${pids[0]}" 2>/dev/null || { cat "${evidence_dir}/relay.log" >&2; exit 1; }
  if curl --fail --silent http://127.0.0.1:18788/health >/dev/null; then ready=true; break; fi
  sleep 0.1
done
[[ "${ready}" == true ]] || { printf 'Local relay did not start.\n' >&2; exit 1; }
go build -o "${evidence_dir}/hosted-fixture" ./tests/ios/hostedfixture
go build -o "${evidence_dir}/desktop-fixture" ./tests/ios/fixture
"${evidence_dir}/desktop-fixture" > "${evidence_dir}/desktop.log" 2>&1 &
pids+=("$!")
"${evidence_dir}/hosted-fixture" --certificate-dir "${evidence_dir}" \
  --signing-seed-file "${evidence_dir}/test-seed" > "${evidence_dir}/broker.log" 2>&1 &
pids+=("$!")
ready=false
for _ in {1..150}; do
  kill -0 "${pids[2]}" 2>/dev/null || { cat "${evidence_dir}/broker.log" >&2; exit 1; }
  kill -0 "${pids[1]}" 2>/dev/null || { cat "${evidence_dir}/desktop.log" >&2; exit 1; }
  if [[ -f "${evidence_dir}/test-ca.pem" ]] && \
      curl --fail --silent --cacert "${evidence_dir}/test-ca.pem" https://redline.localhost:17447/health >/dev/null; then ready=true; break; fi
  sleep 0.1
done
[[ "${ready}" == true ]] || { printf 'HTTPS hosted fixture did not start.\n' >&2; exit 1; }
# No host trust settings are changed. The CA private key exists only in this
# disposable process and expires; never use these test keys on a public relay.
xcrun simctl keychain "${simulator_id}" add-root-cert "${evidence_dir}/test-ca.pem"
./scripts/build-mobile-core.sh ios
cd mobile/ios
swift test
xcodegen generate
xcodebuild -project Redline.xcodeproj -scheme Redline \
  -destination "platform=iOS Simulator,id=${simulator_id}" -derivedDataPath .build-xcode \
  -parallel-testing-enabled NO -resultBundlePath "${evidence_dir}/tests.xcresult" \
  REDLINE_DEMO_SESSION_URL=https://redline.localhost:17447/v1/mobile/demo/session \
  CODE_SIGNING_ALLOWED=YES CODE_SIGN_IDENTITY=- test
printf '\nHosted beta test evidence: %s/tests.xcresult\n' "${evidence_dir}"
