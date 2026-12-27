#!/usr/bin/env bash
set -euo pipefail

repository_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
simulator_id="${1:-${IOS_SIMULATOR_ID:-}}"
if [[ -z "${simulator_id}" ]]; then
  printf 'Usage: %s <booted iOS simulator UUID>\nList devices: xcrun simctl list devices available\n' "$0" >&2
  exit 1
fi
cd "${repository_root}"
command -v xcodegen >/dev/null || { printf 'Install XcodeGen: brew install xcodegen\n' >&2; exit 1; }
# A leftover fixture would answer the health check for a fixture that failed to bind.
if curl --silent --max-time 1 http://127.0.0.1:17446/fixture/health >/dev/null 2>&1; then
  printf 'Port 17446 is already serving a fixture. Stop it first.\n' >&2; exit 1
fi
mkdir -p .artifacts
evidence_dir="$(mktemp -d "${repository_root}/.artifacts/ios-tests.XXXXXX")"
fixture_pid=''
cleanup() {
  if [[ -n "${fixture_pid}" ]]; then
    kill "${fixture_pid}" 2>/dev/null || true
    wait "${fixture_pid}" 2>/dev/null || true
  fi
}
trap cleanup EXIT
go test ./mobile/core/...
go build -o "${evidence_dir}/desktop-fixture" ./tests/ios/fixture
"${evidence_dir}/desktop-fixture" > "${evidence_dir}/fixture.log" 2>&1 &
fixture_pid=$!
fixture_ready=false
for _ in {1..100}; do
  if ! kill -0 "${fixture_pid}" 2>/dev/null; then cat "${evidence_dir}/fixture.log" >&2; exit 1; fi
  if grep -q 'Synthetic iOS fixture ready' "${evidence_dir}/fixture.log" && \
      curl --fail --silent http://127.0.0.1:17446/fixture/health >/dev/null; then
    fixture_ready=true; break
  fi
  sleep 0.1
done
if [[ "${fixture_ready}" != true ]]; then printf 'Synthetic desktop fixture did not start.\n' >&2; exit 1; fi
./scripts/build-mobile-core.sh ios
cd mobile/ios
swift test
xcodegen generate
xcodebuild -project Redline.xcodeproj -scheme Redline \
  -destination "platform=iOS Simulator,id=${simulator_id}" -derivedDataPath .build-xcode \
  -parallel-testing-enabled NO -resultBundlePath "${evidence_dir}/tests.xcresult" \
  CODE_SIGNING_ALLOWED=YES CODE_SIGN_IDENTITY=- test
printf '\nTest evidence: %s/tests.xcresult\n' "${evidence_dir}"
