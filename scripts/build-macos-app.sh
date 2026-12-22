#!/usr/bin/env bash
set -euo pipefail

repository_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
source "${repository_root}/scripts/lib/macos-signing.sh"
output_root="${REDLINE_APP_OUTPUT_DIR:-${repository_root}/dist}"
app_path="${output_root}/Redline.app"
version="${REDLINE_VERSION:-0.1.0}"
build_number="${REDLINE_BUILD_NUMBER:-1}"
requested_sign_identity="${REDLINE_SIGN_IDENTITY:-auto}"
sign_identity="$(resolve_redline_sign_identity "${requested_sign_identity}")"
sparkle_feed_url="${REDLINE_SPARKLE_FEED_URL:-}"
sparkle_public_key="${REDLINE_SPARKLE_PUBLIC_KEY:-}"
temporary_root="$(mktemp -d "${TMPDIR:-/tmp}/redline-macos-build.XXXXXX")"
trap 'rm -rf "${temporary_root}"' EXIT

if [[ ! "${version}" =~ ^[0-9]+(\.[0-9]+){1,2}$ ]]; then
  printf 'REDLINE_VERSION must contain two or three numeric components (for example 1.2.0).\n' >&2
  exit 1
fi
if [[ ! "${build_number}" =~ ^[1-9][0-9]*$ ]]; then
  printf 'REDLINE_BUILD_NUMBER must be a positive integer.\n' >&2
  exit 1
fi
if [[ -n "${sparkle_feed_url}" || -n "${sparkle_public_key}" ]]; then
  if [[ -z "${sparkle_feed_url}" || -z "${sparkle_public_key}" ]]; then
    printf 'REDLINE_SPARKLE_FEED_URL and REDLINE_SPARKLE_PUBLIC_KEY must be set together.\n' >&2
    exit 1
  fi
  if [[ "${sparkle_feed_url}" != https://* ]]; then
    printf 'REDLINE_SPARKLE_FEED_URL must use HTTPS.\n' >&2
    exit 1
  fi
  if [[ "${sparkle_feed_url}" != *.xml || "${sparkle_feed_url}" == *\?* || "${sparkle_feed_url}" == *\#* ]]; then
    printf 'REDLINE_SPARKLE_FEED_URL must end in .xml without a query or fragment.\n' >&2
    exit 1
  fi
  public_key_bytes="${temporary_root}/sparkle-public-key"
  if ! printf '%s' "${sparkle_public_key}" | base64 -D > "${public_key_bytes}" 2>/dev/null ||
     [[ "$(wc -c < "${public_key_bytes}" | tr -d ' ')" != "32" ]]; then
    printf 'REDLINE_SPARKLE_PUBLIC_KEY must be a base64-encoded 32-byte Ed25519 public key.\n' >&2
    exit 1
  fi
fi
if [[ -n "${REDLINE_BUILD_ARCH:-}" ]]; then
  build_arch="${REDLINE_BUILD_ARCH}"
elif [[ "$(/usr/sbin/sysctl -n hw.optional.arm64 2>/dev/null || true)" == "1" ]]; then
  build_arch="arm64"
else
  build_arch="$(uname -m)"
fi

case "${build_arch}" in
  arm64) go_arch="arm64" ;;
  x86_64) go_arch="amd64" ;;
  universal) go_arch="" ;;
  *) printf 'Unsupported build architecture: %s\n' "${build_arch}" >&2; exit 1 ;;
esac

# Keep Swift, cgo objects and the external linker aligned with LSMinimumSystemVersion.
# Explicit cgo flags also keep the target in the Go build cache key.
export MACOSX_DEPLOYMENT_TARGET=13.0
export CGO_CFLAGS="${CGO_CFLAGS:--O2 -g} -mmacosx-version-min=${MACOSX_DEPLOYMENT_TARGET}"
export CGO_LDFLAGS="${CGO_LDFLAGS:--O2 -g} -mmacosx-version-min=${MACOSX_DEPLOYMENT_TARGET}"

swift_arch_args=(--arch "${build_arch}")
if [[ "${build_arch}" == "universal" ]]; then
  swift_arch_args=(--arch arm64 --arch x86_64)
fi
swift build --package-path "${repository_root}/macos" -c release "${swift_arch_args[@]}"
swift_bin_path="$(swift build --package-path "${repository_root}/macos" -c release "${swift_arch_args[@]}" --show-bin-path)"
# Bake the same version metadata GoReleaser stamps into the standalone CLI so
# `redline version` from the app bundle matches the release it shipped in.
version_package="github.com/croutoncreations/redline/internal/version"
git_commit="$(git -C "${repository_root}" rev-parse --short HEAD 2>/dev/null || printf unknown)"
# Stamp the commit time, not the wall clock, so rebuilding one revision yields
# the same binary (matches GoReleaser's {{ .CommitDate }}).
build_date="$(TZ=UTC git -C "${repository_root}" log -1 --format=%cd --date=format-local:%Y-%m-%dT%H:%M:%SZ 2>/dev/null || true)"
build_date="${build_date:-unknown}"
go_ldflags="-s -w -X ${version_package}.Version=${version} -X ${version_package}.Commit=${git_commit} -X ${version_package}.Date=${build_date}"
if [[ "${build_arch}" == "universal" ]]; then
  CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 CC="clang -arch arm64" go build -trimpath -ldflags "${go_ldflags}" -o "${temporary_root}/redline-arm64" "${repository_root}/cmd/redline"
  CGO_ENABLED=1 GOOS=darwin GOARCH=amd64 CC="clang -arch x86_64" go build -trimpath -ldflags "${go_ldflags}" -o "${temporary_root}/redline-x86_64" "${repository_root}/cmd/redline"
  lipo -create \
    "${temporary_root}/redline-arm64" \
    "${temporary_root}/redline-x86_64" \
    -output "${temporary_root}/redline"
else
  CGO_ENABLED=1 GOOS=darwin GOARCH="${go_arch}" CC="clang -arch ${build_arch}" go build -trimpath -ldflags "${go_ldflags}" -o "${temporary_root}/redline" "${repository_root}/cmd/redline"
fi

if [[ -e "${app_path}" ]]; then
  rm -rf "${app_path}"
fi
sparkle_framework="${repository_root}/macos/.build/artifacts/sparkle/Sparkle/Sparkle.xcframework/macos-arm64_x86_64/Sparkle.framework"
if [[ ! -d "${sparkle_framework}" ]]; then
  printf 'Sparkle framework is missing; run swift package --package-path macos resolve.\n' >&2
  exit 1
fi
mkdir -p "${app_path}/Contents/MacOS" "${app_path}/Contents/Resources/bin" "${app_path}/Contents/Frameworks"
cp "${swift_bin_path}/RedlineMenuBar" "${app_path}/Contents/MacOS/RedlineMenuBar"
cp "${temporary_root}/redline" "${app_path}/Contents/Resources/bin/redline"
# Bundle a native helper so dashboard polling never invokes a compiler.
duet_helper="${app_path}/Contents/MacOS/RedlineDuet"
build_duet() {
  xcrun swiftc -target "$1-apple-macosx${MACOSX_DEPLOYMENT_TARGET}" "${repository_root}/internal/duet/bridge.swift" -o "$2"
}
if [[ "${build_arch}" == universal ]]; then
  build_duet arm64 "${temporary_root}/duet-arm64"
  build_duet x86_64 "${temporary_root}/duet-x86_64"
  lipo -create "${temporary_root}/duet-arm64" "${temporary_root}/duet-x86_64" -output "${duet_helper}"
else
  build_duet "${build_arch}" "${duet_helper}"
fi
ditto "${sparkle_framework}" "${app_path}/Contents/Frameworks/Sparkle.framework"
if [[ "${build_arch}" != "universal" ]]; then
  while IFS= read -r -d '' candidate; do
    if ! file "${candidate}" | grep -q 'Mach-O'; then
      continue
    fi
    slices="$(lipo -archs "${candidate}")"
    if [[ " ${slices} " == *" ${build_arch} "* && "${slices}" != "${build_arch}" ]]; then
      thinned="${temporary_root}/$(basename "${candidate}").${RANDOM}.thin"
      lipo -thin "${build_arch}" "${candidate}" -output "${thinned}"
      chmod "$(stat -f '%Lp' "${candidate}")" "${thinned}"
      mv "${thinned}" "${candidate}"
    fi
  done < <(find "${app_path}/Contents/Frameworks/Sparkle.framework" -type f -print0)
fi
cp "${repository_root}/macos/Sources/RedlineMenuBar/Resources/claude.svg" "${app_path}/Contents/Resources/claude.svg"
cp "${repository_root}/macos/Sources/RedlineMenuBar/Resources/AppIcon.icns" "${app_path}/Contents/Resources/AppIcon.icns"
cp "${repository_root}/config.example.yaml" "${app_path}/Contents/Resources/config.example.yaml"
cp "${repository_root}/macos/.build/artifacts/sparkle/Sparkle/LICENSE" "${app_path}/Contents/Resources/Sparkle-LICENSE"

swift_arch="$(lipo -archs "${app_path}/Contents/MacOS/RedlineMenuBar")"
service_arch="$(lipo -archs "${app_path}/Contents/Resources/bin/redline")"
architecture_matches() {
  local actual="$1"
  if [[ "${build_arch}" == "universal" ]]; then
    [[ " ${actual} " == *" arm64 "* && " ${actual} " == *" x86_64 "* ]]
  else
    [[ "${actual}" == "${build_arch}" ]]
  fi
}
if ! architecture_matches "${swift_arch}" || ! architecture_matches "${service_arch}"; then
  printf 'Architecture mismatch: app=%s service=%s expected=%s\n' "${swift_arch}" "${service_arch}" "${build_arch}" >&2
  exit 1
fi
for required_arch in ${service_arch}; do
  if ! otool -arch "${required_arch}" -L "${app_path}/Contents/Resources/bin/redline" | grep -F '/System/Library/Frameworks/Security.framework/' >/dev/null; then
    printf 'Embedded service slice %s is missing Security.framework linkage.\n' "${required_arch}" >&2
    exit 1
  fi
done
while IFS= read -r -d '' candidate; do
  if file "${candidate}" | grep -q 'Mach-O'; then
    candidate_arch="$(lipo -archs "${candidate}")"
    if ! architecture_matches "${candidate_arch}"; then
      printf 'Architecture mismatch in bundled component: %s has %s expected %s\n' \
        "${candidate}" "${candidate_arch}" "${build_arch}" >&2
      exit 1
    fi
  fi
done < <(find "${app_path}" -type f -print0)

info_plist="${app_path}/Contents/Info.plist"
plutil -create xml1 "${info_plist}"
plutil -insert CFBundleDevelopmentRegion -string en "${info_plist}"
plutil -insert CFBundleDisplayName -string Redline "${info_plist}"
plutil -insert CFBundleExecutable -string RedlineMenuBar "${info_plist}"
plutil -insert CFBundleIdentifier -string ai.redline.mac "${info_plist}"
plutil -insert CFBundleIconFile -string AppIcon "${info_plist}"
plutil -insert CFBundleInfoDictionaryVersion -string 6.0 "${info_plist}"
plutil -insert CFBundleName -string Redline "${info_plist}"
plutil -insert CFBundlePackageType -string APPL "${info_plist}"
plutil -insert CFBundleShortVersionString -string "${version}" "${info_plist}"
plutil -insert CFBundleVersion -string "${build_number}" "${info_plist}"
plutil -insert LSMinimumSystemVersion -string "${MACOSX_DEPLOYMENT_TARGET}" "${info_plist}"
plutil -insert LSUIElement -bool true "${info_plist}"
plutil -insert NSAppTransportSecurity -xml '<dict><key>NSAllowsLocalNetworking</key><true/></dict>' "${info_plist}"
plutil -insert NSHumanReadableCopyright -string "Copyright © 2026 Redline" "${info_plist}"
if [[ -n "${sparkle_feed_url}" ]]; then
  plutil -insert SUFeedURL -string "${sparkle_feed_url}" "${info_plist}"
  plutil -insert SUPublicEDKey -string "${sparkle_public_key}" "${info_plist}"
  plutil -insert SUEnableAutomaticChecks -bool true "${info_plist}"
fi

sign_options=(--force --options runtime --sign "${sign_identity}")
if [[ "${sign_identity}" == "-" ]]; then
  if [[ "${requested_sign_identity}" == "auto" ]]; then
    printf 'Warning: no Developer ID Application identity found; using an ad-hoc signature. macOS permissions may be requested again after rebuilding.\n' >&2
  fi
  sign_options+=(--timestamp=none)
else
  sign_options+=(--timestamp)
fi

# Preserve Sparkle helper entitlements while signing all nested code with the
# same identity as Redline. Then seal the embedded service and outer app.
codesign "${sign_options[@]}" --deep --preserve-metadata=entitlements "${app_path}/Contents/Frameworks/Sparkle.framework"
codesign "${sign_options[@]}" "${app_path}/Contents/Resources/bin/redline"
codesign "${sign_options[@]}" "${duet_helper}"
if [[ "${sign_identity}" == "-" ]]; then
  local_entitlements="${temporary_root}/Redline.local.entitlements"
  plutil -create xml1 "${local_entitlements}"
  /usr/libexec/PlistBuddy -c 'Add :com.apple.security.cs.disable-library-validation bool true' "${local_entitlements}"
  codesign "${sign_options[@]}" --entitlements "${local_entitlements}" "${app_path}"
else
  codesign "${sign_options[@]}" "${app_path}"
fi
plutil -lint "${info_plist}"
codesign --verify --deep --strict "${app_path}"
if ! otool -l "${app_path}/Contents/MacOS/RedlineMenuBar" | grep -F '@executable_path/../Frameworks' >/dev/null; then
  printf 'RedlineMenuBar is missing its bundled-framework runtime search path.\n' >&2
  exit 1
fi

printf '%s\n' "Built ${app_path} (version ${version}, build ${build_number}, architecture ${build_arch})"
