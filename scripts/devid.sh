#!/bin/sh
# Replaces a bundle signed by scripts/sign.sh with the team's Developer ID signature (hardened
# runtime, secure timestamp): the signature of the download, so an installed build keeps the
# macOS permissions granted to any other.
#
# The team's Developer ID certificate is cloud-managed, so no Mac holds its private key: the
# bundle is wrapped in an Xcode archive and exported for Developer ID, and Xcode has Apple sign
# it through the Apple account signed in to Xcode (needs the network).
# Usage: scripts/devid.sh <bundle.app>
set -eu
. "$(dirname "$0")/identity.sh"
bundle=$1
dev=$(codesign -dvv "$bundle" 2>&1 | sed -n 's/^Authority=\(Apple Development.*\)/\1/p')
if [ -z "$dev" ]; then
	echo "devid: $bundle is not signed with the team's Apple Development certificate (scripts/sign.sh)" >&2
	exit 1
fi
version=$(defaults read "$(cd "$(dirname "$bundle")" && pwd)/$(basename "$bundle")/Contents/Info" CFBundleShortVersionString)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/UCU.xcarchive/Products/Applications"
ditto "$bundle" "$work/UCU.xcarchive/Products/Applications/UCU.app"
cat > "$work/UCU.xcarchive/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>ApplicationProperties</key><dict>
    <key>ApplicationPath</key><string>Applications/UCU.app</string>
    <key>Architectures</key><array><string>arm64</string></array>
    <key>CFBundleIdentifier</key><string>$UCU_BUNDLE_ID</string>
    <key>CFBundleShortVersionString</key><string>$version</string>
    <key>CFBundleVersion</key><string>$version</string>
    <key>SigningIdentity</key><string>$dev</string>
    <key>Team</key><string>$UCU_TEAM_ID</string>
  </dict>
  <key>ArchiveVersion</key><integer>2</integer>
  <key>CreationDate</key><date>$(date -u +%Y-%m-%dT%H:%M:%SZ)</date>
  <key>Name</key><string>UCU</string>
  <key>SchemeName</key><string>UCU</string>
</dict></plist>
PLIST
cat > "$work/export.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>method</key><string>developer-id</string>
  <key>teamID</key><string>$UCU_TEAM_ID</string>
  <key>signingStyle</key><string>automatic</string>
</dict></plist>
PLIST
xcodebuild -exportArchive -archivePath "$work/UCU.xcarchive" -exportOptionsPlist "$work/export.plist" \
	-exportPath "$work/export" -allowProvisioningUpdates > "$work/export.log" 2>&1 || {
	cat "$work/export.log" >&2
	echo "devid: the Developer ID export failed" >&2
	exit 1
}
info=$(codesign -dvv "$work/export/UCU.app" 2>&1)
for want in "Authority=Developer ID Application" "(runtime)" "Timestamp="; do
	case $info in *"$want"*) ;; *)
		echo "devid: the exported app's signature lacks $want" >&2
		exit 1
		;;
	esac
done
codesign --verify --deep --strict "$work/export/UCU.app"
# The development build is replaced only once the export is in place beside it.
ditto "$work/export/UCU.app" "$bundle.devid"
rm -rf "$bundle"
mv "$bundle.devid" "$bundle"
