#!/usr/bin/env bash
set -euo pipefail

# archive/export are local. Only the explicit upload action submits to Apple.
repository_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
action="${1:-preflight}"
case "${action}" in preflight|archive|export|upload) ;; *) printf 'Usage: %s [preflight|archive|export|upload]\n' "$0" >&2; exit 1 ;; esac
release_version="${REDLINE_IOS_VERSION:-1.0.0}"
release_build="${REDLINE_IOS_BUILD_NUMBER:-}"
release_team="${REDLINE_IOS_TEAM_ID:-VALSDN267N}"
demo_endpoint="${REDLINE_IOS_DEMO_SESSION_URL-}"
archive_path="${REDLINE_IOS_ARCHIVE_PATH:-${repository_root}/dist/ios/Redline.xcarchive}"
export_path="${REDLINE_IOS_EXPORT_PATH:-${repository_root}/dist/ios/export}"
export_options="${repository_root}/dist/ios/ExportOptions.plist"
signing_args=()
authentication_args=()
if [[ -n "${REDLINE_ASC_KEY_PATH:-}${REDLINE_ASC_KEY_ID:-}${REDLINE_ASC_ISSUER_ID:-}" ]]; then
  : "${REDLINE_ASC_KEY_PATH:?Provide the App Store Connect key path}"
  : "${REDLINE_ASC_KEY_ID:?Provide the App Store Connect key ID}"
  : "${REDLINE_ASC_ISSUER_ID:?Provide the App Store Connect issuer ID}"
  [[ -f "${REDLINE_ASC_KEY_PATH}" ]] || { printf 'App Store Connect key file is missing.\n' >&2; exit 1; }
  authentication_args=(-authenticationKeyPath "${REDLINE_ASC_KEY_PATH}" -authenticationKeyID "${REDLINE_ASC_KEY_ID}" -authenticationKeyIssuerID "${REDLINE_ASC_ISSUER_ID}")
fi
if [[ -n "${REDLINE_IOS_APP_PROFILE:-}${REDLINE_IOS_EXTENSION_PROFILE:-}" ]]; then
  : "${REDLINE_IOS_APP_PROFILE:?Provide both app and notification extension profiles}"
  : "${REDLINE_IOS_EXTENSION_PROFILE:?Provide both app and notification extension profiles}"
  signing_args=(CODE_SIGN_STYLE=Manual "CODE_SIGN_IDENTITY=Apple Distribution" "REDLINE_IOS_APP_PROFILE=${REDLINE_IOS_APP_PROFILE}" "REDLINE_IOS_EXTENSION_PROFILE=${REDLINE_IOS_EXTENSION_PROFILE}")
else
  signing_args=(CODE_SIGN_STYLE=Automatic)
fi
# Validate the archived value on upload even when the build environment differs.
if [[ "$action" == upload ]]; then
  demo_endpoint="$(/usr/libexec/PlistBuddy -c 'Print :RedlineDemoSessionURL' "$archive_path/Products/Applications/Redline.app/Info.plist")"
fi
python3 - "${release_version}" "${release_build}" "${release_team}" "${demo_endpoint}" <<'PY'
import ipaddress,re,sys,urllib.parse
version,build,team,endpoint=sys.argv[1:]
if not re.fullmatch(r'(0|[1-9][0-9]{0,3})\.(0|[1-9][0-9]{0,3})\.(0|[1-9][0-9]{0,3})',version): raise SystemExit('Use a three-part numeric release version, e.g. 1.0.0.')
if not re.fullmatch(r'[1-9][0-9]{0,8}',build): raise SystemExit('Set REDLINE_IOS_BUILD_NUMBER to an increasing positive integer (up to 9 digits).')
if not re.fullmatch(r'[A-Z0-9]{10}',team): raise SystemExit('Invalid Apple team identifier.')
if not endpoint: sys.exit(0)
url=urllib.parse.urlsplit(endpoint)
if url.scheme!='https' or not url.hostname or url.username or url.password or url.query or url.fragment or url.path!='/v1/mobile/demo/session': raise SystemExit('Use an HTTPS hosted demo session endpoint.')
host=url.hostname.rstrip('.')
reserved=('localhost','local','invalid','test','example','example.com','example.net','example.org')
try:
 address=ipaddress.ip_address(host)
except ValueError:
 if '.' not in host or any(host==suffix or host.endswith('.'+suffix) for suffix in reserved):
  raise SystemExit('Use a public demo hostname.')
else:
 if not address.is_global: raise SystemExit('Use a public demo address.')

PY
command -v xcodegen >/dev/null || { printf 'Install XcodeGen first.\n' >&2; exit 1; }
xcodebuild -version
printf 'Preparing Redline iOS %s (%s), team %s\n' "${release_version}" "${release_build}" "${release_team}"
if [[ "${action}" == preflight ]]; then
  printf 'Configuration is valid. Verify signing and the store record before upload.\n'
  if [[ -z "$demo_endpoint" ]]; then echo "Built-in demo only"; else echo "Hosted demo enabled"; fi
  exit 0
fi
mkdir -p "${repository_root}/dist/ios"
if [[ "${action}" == archive ]]; then
  [[ ! -e "${archive_path}" ]] || { printf 'Archive already exists; choose a new REDLINE_IOS_ARCHIVE_PATH.\n' >&2; exit 1; }
  cd "${repository_root}"
  ./scripts/build-mobile-core.sh ios
  cd mobile/ios
  xcodegen generate
  xcodebuild -project Redline.xcodeproj -scheme Redline -configuration Release \
    -destination 'generic/platform=iOS' -archivePath "${archive_path}" \
    -allowProvisioningUpdates ${authentication_args[@]+"${authentication_args[@]}"} \
    "DEVELOPMENT_TEAM=${release_team}" "MARKETING_VERSION=${release_version}" \
    "CURRENT_PROJECT_VERSION=${release_build}" "REDLINE_DEMO_SESSION_URL=${demo_endpoint}" \
    "${signing_args[@]}" archive
  printf 'Created archive: %s\n' "${archive_path}"
  exit 0
fi
[[ -d "${archive_path}" ]] || { printf 'Archive not found. Run the archive action first.\n' >&2; exit 1; }
python3 - "${export_options}" "${release_team}" "${action}" <<'PY'
import os,plistlib,sys
path,team,action=sys.argv[1:]
options={'method':'app-store-connect','destination':'upload' if action=='upload' else 'export','teamID':team,'uploadSymbols':True,'manageAppVersionAndBuildNumber':False}
app,extension=os.getenv('REDLINE_IOS_APP_PROFILE'),os.getenv('REDLINE_IOS_EXTENSION_PROFILE')
if app and extension:
 options.update(signingStyle='manual',signingCertificate='Apple Distribution',provisioningProfiles={'com.croutoncreations.redline':app,'com.croutoncreations.redline.notifications':extension})
else: options['signingStyle']='automatic'
with open(path,'wb') as output: plistlib.dump(options,output)
PY
if [[ "${action}" == upload ]]; then
  # TestFlight can precede publication of the reviewed notice.
  if ! curl --fail --silent --show-error --location --max-time 15 https://croutoncreations.com/privacy/redline | grep -F 'Privacy Policy for Redline' >/dev/null; then
    echo "Warning: verify the public privacy notice before submitting for review." >&2
  fi
  if [[ -n "$demo_endpoint" ]]; then
    broker_health="${demo_endpoint%/session}/health"
    curl --fail --silent --show-error --max-time 15 "${broker_health}" >/dev/null
  fi
fi
xcodebuild -exportArchive -archivePath "${archive_path}" -exportPath "${export_path}" \
  -exportOptionsPlist "${export_options}" -allowProvisioningUpdates ${authentication_args[@]+"${authentication_args[@]}"}
