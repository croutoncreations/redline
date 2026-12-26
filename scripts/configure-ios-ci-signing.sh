#!/usr/bin/env bash
set -euo pipefail

[[ "${GITHUB_ACTIONS:-}" == true ]] || { printf 'This credential setup is only for disposable GitHub Actions runners.\n' >&2; exit 1; }
: "${RUNNER_TEMP:?}"
: "${GITHUB_ENV:?}"
: "${IOS_CERTIFICATE_P12_B64:?Configure the existing Apple Distribution certificate}"
: "${IOS_CERTIFICATE_PASSWORD:?Configure its import password}"
: "${IOS_APP_PROFILE_B64:?Configure the app provisioning profile}"
: "${IOS_EXTENSION_PROFILE_B64:?Configure the notification extension provisioning profile}"
: "${APP_STORE_CONNECT_KEY_B64:?Configure the App Store Connect API key}"
signing_dir="$(mktemp -d "${RUNNER_TEMP}/redline-ios-signing.XXXXXX")"
export REDLINE_IOS_CI_SIGNING_DIR="${signing_dir}"
python3 <<'PY'
import base64,os,pathlib,plistlib,subprocess,datetime
root=pathlib.Path(os.environ['REDLINE_IOS_CI_SIGNING_DIR'])
for name,source in [('distribution.p12','IOS_CERTIFICATE_P12_B64'),('app.mobileprovision','IOS_APP_PROFILE_B64'),('extension.mobileprovision','IOS_EXTENSION_PROFILE_B64'),('AuthKey.p8','APP_STORE_CONNECT_KEY_B64')]:
 path=root/name
 path.write_bytes(base64.b64decode(os.environ[source],validate=True)); path.chmod(0o600)
team=os.environ.get('REDLINE_IOS_TEAM_ID','VALSDN267N')
profiles=[]
for file,bundle in [('app.mobileprovision','com.croutoncreations.redline'),('extension.mobileprovision','com.croutoncreations.redline.notifications')]:
 profile=plistlib.loads(subprocess.check_output(['security','cms','-D','-i',str(root/file)],stderr=subprocess.DEVNULL))
 if profile['TeamIdentifier'] != [team] or profile['Entitlements']['application-identifier'] != f'{team}.{bundle}': raise SystemExit('Provisioning profile does not match the Redline team and bundle ID.')
 if profile['Entitlements'].get('get-task-allow') or profile.get('ProvisionedDevices') or profile.get('ProvisionsAllDevices'): raise SystemExit('Use App Store distribution profiles, not development, ad hoc, or enterprise profiles.')
 if file=='app.mobileprovision' and profile['Entitlements'].get('aps-environment')!='production': raise SystemExit('The app distribution profile must include production Push Notifications.')
 groups=profile['Entitlements'].get('keychain-access-groups',[])
 if f'{team}.com.croutoncreations.redline' not in groups and f'{team}.*' not in groups: raise SystemExit('Provisioning profile does not allow the shared parent app Keychain group.')
 if profile['ExpirationDate'] <= datetime.datetime.now(datetime.timezone.utc).replace(tzinfo=None): raise SystemExit('Provisioning profile expired.')
 name=profile['Name']
 if '\n' in name or '\r' in name: raise SystemExit('Invalid profile name.')
 profiles.append(name)
 directory=pathlib.Path.home()/'Library/MobileDevice/Provisioning Profiles'; directory.mkdir(parents=True,exist_ok=True)
 target=directory/(profile['UUID']+'.mobileprovision')
 target.write_bytes((root/file).read_bytes()); target.chmod(0o600)
with open(os.environ['GITHUB_ENV'],'a') as output:
 output.write(f'REDLINE_IOS_APP_PROFILE={profiles[0]}\nREDLINE_IOS_EXTENSION_PROFILE={profiles[1]}\nREDLINE_ASC_KEY_PATH={root}/AuthKey.p8\nREDLINE_IOS_CI_SIGNING_DIR={root}\n')
PY
keychain_path="${signing_dir}/build.keychain-db"
keychain_password="$(openssl rand -hex 32)"
printf '::add-mask::%s\n' "${keychain_password}"
security create-keychain -p "${keychain_password}" "${keychain_path}"
security set-keychain-settings -lut 7200 "${keychain_path}"
security unlock-keychain -p "${keychain_password}" "${keychain_path}"
security import "${signing_dir}/distribution.p12" -P "${IOS_CERTIFICATE_PASSWORD}" -k "${keychain_path}" -T /usr/bin/codesign -T /usr/bin/security >/dev/null
security set-key-partition-list -S apple-tool:,apple:,codesign: -s -k "${keychain_password}" "${keychain_path}" >/dev/null
security list-keychains -d user -s "${keychain_path}" login.keychain-db
printf 'REDLINE_IOS_CI_KEYCHAIN=%s\n' "${keychain_path}" >> "${GITHUB_ENV}"
