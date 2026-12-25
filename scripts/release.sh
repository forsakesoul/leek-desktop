#!/bin/bash
# Builds and checks the files of a release from a clean clone, and stops before
# the draft release: release.sh [--trial] <commit>. See docs/release.md.
#
#   PULSE_UPDATE_KEY      the file holding the updates' private key
#   PULSE_SIGN_IDENTITY   the Developer ID Application identity
#   PULSE_NOTARY_PROFILE  the notarytool keychain profile
#
# --trial needs none of them, and makes nothing that may be published.
set -euo pipefail
set +x

slug=forsakesoul/leek-desktop
die() { echo "release: $*" >&2; exit 1; }

trial=
if [ "${1:-}" = --trial ]; then trial=1; shift; fi
[ $# = 1 ] || die "usage: release.sh [--trial] <full commit SHA>"
commit=$1
[[ $commit =~ ^[0-9a-f]{40}$ ]] || die "give the full commit SHA"

# Only the build gets the key.
unset MYGO_UPDATER_PRIVATE_KEY
if [ -n "$trial" ]; then
	unset PULSE_UPDATE_KEY PULSE_SIGN_IDENTITY PULSE_NOTARY_PROFILE
else
	: "${PULSE_UPDATE_KEY:?}" "${PULSE_SIGN_IDENTITY:?}" "${PULSE_NOTARY_PROFILE:?}"
	[ -r "$PULSE_UPDATE_KEY" ] || die "cannot read the file of PULSE_UPDATE_KEY"
	export PULSE_SIGN_IDENTITY PULSE_NOTARY_PROFILE
fi

work=$(mktemp -d "${TMPDIR:-/tmp}/pulse-release.XXXXXX")
src=$work/src out=$work/out dist=$work/dist
mkdir -p "$out" "$dist"
git clone -q "https://github.com/$slug" "$src"
cd "$src"
git checkout -q --detach "$commit"
[ "$(git rev-parse HEAD)" = "$commit" ] || die "not the commit asked for"
git merge-base --is-ancestor "$commit" origin/main || die "the commit is not on main"

json() { plutil -extract "$1" raw -o - "$2"; }
version=$(json version mygo.json)
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "version $version is not x.y.z"

mygo=$(go tool -n mygo)
targets="darwin-arm64 darwin-amd64 windows-amd64"
# The display name. The names inside the downloads stay Pulse.
shown=Probelet
build=("$mygo" build -platform darwin/arm64,darwin/amd64,windows/amd64 -skip-dmg -skip-installer -o "$out")
if [ -n "$trial" ]; then
	"${build[@]}" >"$work/build.log" 2>&1 || die "build failed, see $work/build.log"
else
	public=$(json updates.publicKey mygo.json) || die "mygo.json has no updates.publicKey"
	json macos.signCommand mygo.json >/dev/null || die "mygo.json has no macos.signCommand: nothing would be notarized"
	# The last half of an Ed25519 private key is its public key. Signed with
	# another, no installed app would take the update.
	[ "$(base64 -D <"$PULSE_UPDATE_KEY" | tail -c 32 | base64)" = "$public" ] ||
		die "the private key is not the one of updates.publicKey"
	MYGO_UPDATER_PRIVATE_KEY="$(cat "$PULSE_UPDATE_KEY")" "${build[@]}" >"$work/build.log" 2>&1 ||
		die "build failed, see $work/build.log"
fi

# The files downloaded by hand say their version: two of them side by side
# can be told apart.
download_name() {
	case $1 in
	darwin-arm64) echo "$shown-$version-macos-apple-silicon.dmg" ;;
	darwin-amd64) echo "$shown-$version-macos-intel.dmg" ;;
	windows-amd64) echo "$shown-$version-windows-x64.zip" ;;
	esac
}

mounted= attached=
unmount() {
	# mounted is noted before it is: there may be nothing there yet, and
	# then a failure says nothing.
	if [ -n "$mounted" ] && ! hdiutil detach -quiet "$mounted" 2>/dev/null &&
		! hdiutil detach -quiet -force "$mounted" 2>/dev/null && [ -n "$attached" ]; then
		echo "release: warning: still mounted at $mounted" >&2
	fi
	mounted= attached=
}
trap unmount EXIT

# What codesign and notarytool say of a failure may name the signer and the
# profile, so it goes to a file.
notarize_image() {
	codesign --force --timestamp --sign "$PULSE_SIGN_IDENTITY" "$1" 2>"$work/sign.log" ||
		die "cannot sign the image, see $work/sign.log"
	xcrun notarytool submit "$1" --keychain-profile "$PULSE_NOTARY_PROFILE" --wait --output-format json \
		>"$work/result.json" 2>"$work/notary.log" || die "notarization failed, see $work/notary.log"
	status=$(json status "$work/result.json")
	[ "$status" = Accepted ] || die "notarization: $status, submission $(json id "$work/result.json")"
	xcrun stapler staple -q "$1" || die "cannot staple the image"
}

for target in $targets; do
	stage=$work/stage/$target check=$work/check/$target from=$work/from/$target
	mkdir -p "$stage" "$check" "$from"
	archive=$out/$target/pulse-$version-$target.tar.gz

	# The download is what the update installs, unpacked from its archive.
	if [ -f "$archive" ]; then
		tar -xzf "$archive" -C "$from"
	else
		[ -n "$trial" ] || die "$target has no update archive"
		case $target in
		darwin-*) ditto "$out/$target/Pulse.app" "$from/Pulse.app" ;;
		*) cp -R "$out/$target/." "$from/" ;;
		esac
	fi
	download=$dist/$(download_name "$target")
	case $target in
	darwin-*)
		ditto "$from/Pulse.app" "$stage/Pulse.app"
		ln -s /Applications "$stage/Applications"
		hdiutil create -quiet -volname "$shown $version" -srcfolder "$stage" -fs HFS+ -format UDZO "$download" ||
			die "$target: cannot make the image"
		[ -n "$trial" ] || notarize_image "$download"
		;;
	*)
		cp -R "$from" "$stage/Pulse"
		(cd "$stage" && zip -qrX "$download" Pulse)
		;;
	esac

	echo "== $target"
	case $target in
	darwin-*)
		mounted=$check
		hdiutil attach -quiet -readonly -nobrowse -mountpoint "$check" "$download" || die "$target: cannot mount the image"
		attached=1
		app=$check/Pulse.app
		diff -r "$from/Pulse.app" "$app" || die "$target: the image differs from the archive"
		[ "$(readlink "$check/Applications")" = /Applications ] || die "$target: no way to Applications"
		echo "$(diskutil info "$check" | sed -n 's/^ *Volume Name: *//p'): $(ls "$check" | tr '\n' ' ')"
		for lang in en zh-Hans; do
			[ "$(json CFBundleDisplayName "$app/Contents/Resources/$lang.lproj/InfoPlist.strings")" = "$shown" ] ||
				die "$target: no display name in $lang"
		done
		[ "$(json LSHasLocalizedDisplayName "$app/Contents/Info.plist")" = true ] || die "$target: the display name is not used"
		codesign --verify --deep --strict "$app" || die "$target: bad signature"
		[ "$(json CFBundleShortVersionString "$app/Contents/Info.plist")" = "$version" ] || die "$target: wrong version"
		arch=arm64
		[ "$target" = darwin-arm64 ] || arch=x86_64
		[ "$(lipo -archs "$app/Contents/MacOS/Pulse")" = "$arch" ] || die "$target: wrong architecture"
		if [ -z "$trial" ]; then
			# The details name the signer, and are not printed.
			details=$(codesign -dvv "$app" 2>&1)
			grep -q '^Authority=Developer ID Application' <<<"$details" || die "$target: not signed with a Developer ID"
			grep -q 'flags=.*runtime' <<<"$details" || die "$target: no hardened runtime"
			xcrun stapler validate -q "$app" || die "$target: not stapled"
			spctl --assess --type execute "$app" || die "$target: Gatekeeper refuses it"
			xcrun stapler validate -q "$download" || die "$target: the image is not stapled"
			spctl --assess --type open --context context:primary-signature "$download" ||
				die "$target: Gatekeeper refuses the image"
		fi
		unmount
		;;
	*)
		unzip -q "$download" -d "$check"
		diff -r "$from" "$check/Pulse" || die "$target: the zip differs from the archive"
		[ -z "$(find "$check/Pulse" -name '*.lproj')" ] || die "$target: carries the Mac's names"
		file "$check/Pulse/Pulse.exe" | grep -q 'PE32+.*x86-64' || die "$target: wrong architecture"
		[ -f "$check/Pulse/.mygo-files" ] || [ -n "$trial" ] || die "$target: no .mygo-files"
		;;
	esac

	if [ -f "$archive" ]; then
		manifest=$out/$target/update-$target.json
		[ "$(json version "$manifest")" = "$version" ] || die "$target: manifest version"
		[ "$(json size "$manifest")" = "$(stat -f %z "$archive")" ] || die "$target: manifest size"
		[ "$(json url "$manifest")" = "https://github.com/$slug/releases/download/v$version/$(basename "$archive")" ] ||
			die "$target: manifest address"
		cp "$archive" "$manifest" "$dist/"
	fi
	echo ok
done

cd "$dist"
shasum -a 256 ./*
if [ -n "$trial" ]; then
	echo
	echo "TRIAL: unsigned and unnotarized, not to be published. In $dist"
	exit 0
fi
[ "$(ls | wc -l | tr -d ' ')" = 9 ] || die "not the 9 files of a release"
cat <<NEXT

Checked. In $dist
Nothing is published yet. Next, a draft with all 9 files:
  gh release create v$version --repo $slug --target $commit --draft --title $version --notes '' "$dist"/*
NEXT
