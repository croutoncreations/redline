#!/usr/bin/env bash
set -euo pipefail

repository_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
target="${1:-simulator}"
case "${target}" in
  simulator)
    destination='generic/platform=iOS Simulator'; sdk=iphonesimulator
    signing_flags=(CODE_SIGNING_ALLOWED=YES CODE_SIGN_IDENTITY=-)
    ;;
  device)
    destination='generic/platform=iOS'; sdk=iphoneos
    signing_flags=(CODE_SIGNING_ALLOWED=NO)
    ;;
  *) printf 'Usage: %s [simulator|device]\n' "$0" >&2; exit 1 ;;
esac
command -v xcodegen >/dev/null || { printf 'Install XcodeGen: brew install xcodegen\n' >&2; exit 1; }
cd "${repository_root}"
# Always rebuild the core: a stale native binding otherwise silently omits fields.
./scripts/build-mobile-core.sh ios
cd mobile/ios
xcodegen generate
xcodebuild -project Redline.xcodeproj -scheme Redline -configuration Debug \
  -sdk "${sdk}" -destination "${destination}" -derivedDataPath .build-xcode \
  "${signing_flags[@]}" build
# Device mode validates compilation only; installing on hardware requires the
# developer to choose their signing team in Xcode.
