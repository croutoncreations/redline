#!/usr/bin/env bash
set -euo pipefail

app_path="${1:?Pass the packaged Redline.app path}"
helper="${app_path}/Contents/Resources/bin/redline-browser-host"
test -x "${helper}"
test "$(plutil -extract CFBundleURLTypes.0.CFBundleURLSchemes.0 raw "${app_path}/Contents/Info.plist")" = redline
codesign --verify --strict "${helper}"
for architecture in $(lipo -archs "${helper}"); do
  otool -arch "${architecture}" -L "${helper}" | grep -F '/System/Library/Frameworks/Security.framework/' >/dev/null
  # A framed discard does not load a config, read a Keychain item, or access the network.
  response="$(printf '\024\000\000\000{"action":"discard"}' | /usr/bin/arch -"${architecture}" "${helper}" --config /nonexistent/redline-browser-test.yaml | tail -c +5)"
  [[ "${response}" == '{"ok":true}' ]]
done
printf 'Bundled browser helper passed URL scheme, signing, architecture and native-protocol checks.\n'
