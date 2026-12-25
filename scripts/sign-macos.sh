#!/bin/sh
# macos.signCommand of mygo.json: signs the app bundle given, and notarizes and
# staples it, before mygo makes the update archive of it.
#
#   PULSE_SIGN_IDENTITY   a Developer ID Application identity; ad hoc without
#   PULSE_NOTARY_PROFILE  a notarytool keychain profile; not notarized without
set -eu

# The build's environment has it, and nothing here needs it.
unset MYGO_UPDATER_PRIVATE_KEY

app=${1:?usage: sign-macos.sh App.app}
identity=${PULSE_SIGN_IDENTITY:-}
profile=${PULSE_NOTARY_PROFILE:-}

if ! command -v codesign >/dev/null 2>&1; then
	[ -z "$identity" ] || { echo "signing needs macOS" >&2; exit 1; }
	exit 0 # the Go linker's ad-hoc signature stays
fi
if [ -z "$identity" ]; then
	[ -z "$profile" ] || { echo "notarizing needs PULSE_SIGN_IDENTITY" >&2; exit 1; }
	codesign --force --sign - "$app"
	exit 0
fi
codesign --force --options runtime --timestamp --sign "$identity" "$app"
codesign --verify --strict "$app"
[ -n "$profile" ] || exit 0

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
ditto -c -k --keepParent "$app" "$work/app.zip"
xcrun notarytool submit "$work/app.zip" --keychain-profile "$profile" --wait --output-format json >"$work/result.json"
status=$(plutil -extract status raw -o - "$work/result.json")
if [ "$status" != Accepted ]; then
	echo "notarization: $status, submission $(plutil -extract id raw -o - "$work/result.json")" >&2
	exit 1
fi
xcrun stapler staple "$app"
xcrun stapler validate "$app"
