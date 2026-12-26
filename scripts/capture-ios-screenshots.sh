#!/usr/bin/env bash
set -euo pipefail

# Captures App Store screenshots from the offline demo (synthetic data only)
# on fresh simulators with a clean status bar. See docs/app-store/screenshots.md.
#   ./scripts/capture-ios-screenshots.sh [iphone|ipad|all]

repository_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
which_sets="${1:-all}"
command -v xcodegen >/dev/null || { printf 'Install XcodeGen: brew install xcodegen\n' >&2; exit 1; }
command -v jq >/dev/null || { printf 'Install jq: brew install jq\n' >&2; exit 1; }
cd "${repository_root}"
./scripts/build-mobile-core.sh ios
cd mobile/ios
xcodegen generate
output_root="${repository_root}/.artifacts/app-store-screenshots"
runtime="$(xcrun simctl list runtimes iOS -j | jq -r '[.runtimes[] | select(.isAvailable)] | last | .identifier')"
created=()
cleanup() { for id in "${created[@]+"${created[@]}"}"; do xcrun simctl delete "${id}" >/dev/null 2>&1 || true; done; }
trap cleanup EXIT

capture() {
  local set="$1" pattern="$2"
  local device simulator result
  # Newest model: device types are not listed in release order.
  device="$(xcrun simctl list devicetypes -j | jq -r --arg p "${pattern}" '[.devicetypes[] | select(.name | test($p))] | max_by(.name | [scan("[0-9]+") | tonumber]) | .identifier')"
  [[ -n "${device}" && "${device}" != null ]] || { printf 'No simulator type matches %s\n' "${pattern}" >&2; exit 1; }
  simulator="$(xcrun simctl create "redline-screenshots-${set}" "${device}" "${runtime}")"
  created+=("${simulator}")
  xcrun simctl boot "${simulator}"
  xcrun simctl bootstatus "${simulator}" -b >/dev/null
  xcrun simctl status_bar "${simulator}" override --time 9:41 --dataNetwork wifi --wifiMode active \
    --wifiBars 3 --cellularMode active --cellularBars 4 --batteryState charged --batteryLevel 100
  result="$(mktemp -d)/screenshots.xcresult"
  TEST_RUNNER_REDLINE_SCREENSHOTS=1 xcodebuild -project Redline.xcodeproj -scheme Redline \
    -destination "platform=iOS Simulator,id=${simulator}" -derivedDataPath .build-xcode \
    -only-testing:RedlineUITests/RedlineScreenshotTests -resultBundlePath "${result}" \
    CODE_SIGNING_ALLOWED=YES CODE_SIGN_IDENTITY=- test
  local exported; exported="$(mktemp -d)"
  xcrun xcresulttool export attachments --path "${result}" --output-path "${exported}" >/dev/null
  rm -rf "${output_root:?}/${set}"; mkdir -p "${output_root}/${set}"
  # Attachments are named "<order>-<scene>"; keep only App Store scenes.
  jq -r '.[].attachments[] | "\(.exportedFileName)\t\(.suggestedHumanReadableName)"' "${exported}/manifest.json" |
    while IFS=$'\t' read -r file name; do
      scene="${name%%_*}"
      [[ "${scene}" =~ ^[0-9]{2}- ]] && cp "${exported}/${file}" "${output_root}/${set}/${scene}.png"
    done
  printf '%s screenshots: %s\n' "${set}" "${output_root}/${set}"
}

case "${which_sets}" in
  iphone) capture iphone '^iPhone [0-9]+ Pro Max$' ;;
  ipad) capture ipad '^iPad Pro 13-inch' ;;
  all) capture iphone '^iPhone [0-9]+ Pro Max$'; capture ipad '^iPad Pro 13-inch' ;;
  *) printf 'Usage: %s [iphone|ipad|all]\n' "$0" >&2; exit 1 ;;
esac
