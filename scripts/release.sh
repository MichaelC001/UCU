#!/bin/sh
# Builds a release: UCU.app signed with the team's Developer ID (hardened runtime, secure
# timestamp), notarized by Apple and stapled, in dist/UCU.zip and dist/UCU.dmg. The app checks
# GitHub's latest release of UCU_RELEASES for updates (internal/update, docs/updates.md).
# Also builds an unsigned Windows installer, dist/UCU-Setup-amd64.exe, with the same update
# feed (it notifies and downloads on click; it does not install on its own).
# With --publish it uploads all three to the GitHub release v<version> of UCU_RELEASES, with
# the section "## <version>" of CHANGELOG.md as its notes.
#
# The Developer ID signature comes from scripts/devid.sh, the same as `make install`.
#
# Needs, once per Mac:
#   - an Apple Development certificate of team UCU_TEAM_ID in the keychain, and that team's
#     Apple account signed in to Xcode;
#   - the team's notary credentials under the keychain profile UCU_NOTARY_PROFILE:
#     xcrun notarytool store-credentials <profile> ...;
#   - NSIS (brew install makensis), to build the Windows installer;
#   - .git/info/personal-patterns, for the check that nothing personal ships (check-public.sh).
# Publishing also needs the tag v<version> on the commit being built, pushed to UCU_RELEASES,
# and the version's notes in CHANGELOG.md.
#
# Usage: scripts/release.sh [--publish]
set -eu
cd "$(dirname "$0")/.."
. scripts/identity.sh
profile=${UCU_NOTARY_PROFILE:?the identity has no UCU_NOTARY_PROFILE}
version=$(make -s version)
publish=
case $# in
0) ;;
1) [ "$1" = --publish ] || { echo "usage: scripts/release.sh [--publish]" >&2; exit 2; }; publish=1 ;;
*) echo "usage: scripts/release.sh [--publish]" >&2; exit 2 ;;
esac
out=dist
if [ -z "$UCU_RELEASES" ]; then
	echo "release: UCU_RELEASES (owner/repo) is not set in the identity" >&2
	exit 1
fi
# The notes: the lines under "## <version>" up to the next version.
notes=$(awk -v v="## $version" '$0 == v { on = 1; next } /^## / { on = 0 } on' CHANGELOG.md | sed '/./,$!d')

if [ -n "$(git status --porcelain)" ]; then
	echo "release: commit or drop the changes first; a release is built from a commit" >&2
	exit 1
fi
# A published release holds what its tag holds: the tag on GitHub must name this commit.
if [ -n "$publish" ]; then
	if [ -z "$notes" ]; then
		echo "release: CHANGELOG.md has no notes under \"## $version\"" >&2
		exit 1
	fi
	head=$(git rev-parse HEAD)
	tagged=$(gh api "repos/$UCU_RELEASES/commits/v$version" --jq .sha 2>/dev/null) || tagged=
	if [ "$tagged" != "$head" ]; then
		echo "release: the tag v$version on $UCU_RELEASES names ${tagged:-no commit}, not this one ($head); tag and push it first" >&2
		exit 1
	fi
fi
make windows-release VERSION="$version"
xcrun notarytool history --keychain-profile "$profile" > /dev/null 2>&1 || {
	echo "release: no notary credentials under \"$profile\" (xcrun notarytool store-credentials $profile ...)" >&2
	exit 1
}
# Built without local paths in the binary, with the feed it checks for updates, and signed with
# the Developer ID; the signed app,
# the one that ships, is then checked for personal information.
make app VERSION="$version" LDFLAGS="-s -w -X ucu/internal/update.Feed=https://api.github.com/repos/$UCU_RELEASES/releases/latest"
scripts/devid.sh build/UCU.app
scripts/check-public.sh files build/UCU.app
rm -rf "$out"
mkdir -p "$out"
cp bin/UCU-Setup-amd64.exe "$out/UCU-Setup-amd64.exe"
app=build/UCU.app

notarize() {
	# A submission that fails still leaves its answer, printed below with Apple's log.
	xcrun notarytool submit "$1" --keychain-profile "$profile" --wait --output-format json > "$out/notary.json" || true
	if ! grep -q '"status" *: *"Accepted"' "$out/notary.json"; then
		cat "$out/notary.json" >&2
		id=$(sed -n 's/.*"id" *: *"\([^"]*\)".*/\1/p' "$out/notary.json" | head -1)
		[ -n "$id" ] && xcrun notarytool log "$id" --keychain-profile "$profile" >&2
		echo "release: notarization of $1 was not accepted" >&2
		exit 1
	fi
}
# stapler fetches the ticket from Apple's CloudKit; on 2026-12-17 that request timed out in
# four of five tries from this network, so it is tried for a few minutes before giving up.
staple() {
	for try in 1 2 3 4 5 6 7 8 9 10; do
		xcrun stapler staple "$1" && return
		sleep 20
	done
	echo "release: stapling $1 kept failing" >&2
	exit 1
}
# The app: notarized as a zip, stapled, zipped again so the download carries the ticket.
ditto -c -k --keepParent "$app" "$out/notarize.zip"
notarize "$out/notarize.zip"
staple "$app"
ditto -c -k --keepParent "$app" "$out/UCU.zip"
# The disk image, for people who download by hand: the app and a link to Applications. It is
# notarized and stapled; with no Developer ID key on this Mac it is not signed itself.
stage="$out/dmg"
mkdir -p "$stage"
ditto "$app" "$stage/UCU.app"
ln -s /Applications "$stage/Applications"
hdiutil create -volname UCU -srcfolder "$stage" -ov -format UDZO "$out/UCU.dmg" > /dev/null
notarize "$out/UCU.dmg"
staple "$out/UCU.dmg"

spctl --assess --type execute --verbose=2 "$app"
rm -rf "$out/notarize.zip" "$out/notary.json" "$stage"
echo "built UCU $version: $out/UCU.zip, $out/UCU.dmg, $out/UCU-Setup-amd64.exe"

if [ -n "$publish" ]; then
	printf '%s\n' "$notes" | gh release create "v$version" "$out/UCU.zip" "$out/UCU.dmg" "$out/UCU-Setup-amd64.exe" --repo "$UCU_RELEASES" \
		--title "UCU $version" --notes-file - --verify-tag
fi
