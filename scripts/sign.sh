#!/bin/sh
# Signs an app bundle for development: the team's Apple Development certificate, with the
# hardened runtime that the Developer ID export (scripts/devid.sh) keeps. Without one in the
# keychain it signs ad hoc, and the macOS permissions have to be granted again after each build.
# Usage: scripts/sign.sh <bundle.app>
set -eu
. "$(dirname "$0")/identity.sh"
bundle=$1
# The team's Apple Development certificate: its subject's OU is the team. It is named by its
# SHA-1 hash, since a renewed certificate and the one it replaces share the name. RFC 2253
# output reads the same from the system's LibreSSL and from OpenSSL.
kind="Apple Development"
dev=$(security find-identity -v -p codesigning | sed -n "s/^ *[0-9]*) \([0-9A-F]\{40\}\) \"$kind[^\"]*\"$/\1/p" | while read -r hash; do
	security find-certificate -a -Z -p -c "$kind" | awk -v h="$hash" '/^SHA-1 hash:/ { on = ($3 == h); next } on' |
		openssl x509 -noout -subject -nameopt RFC2253 | grep -q -E "[ =,]OU=$UCU_TEAM_ID(,|$)" && echo "$hash"
done | head -1)
if [ -z "$dev" ]; then
	echo "sign: no $kind certificate of team $UCU_TEAM_ID in the keychain; signing ad hoc" >&2
	codesign --force -s - "$bundle"
	exit 0
fi
codesign --force --options runtime --timestamp=none -s "$dev" "$bundle"
