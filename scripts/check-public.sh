#!/bin/sh
# Refuses to publish anything personal: names, email addresses, home folders, certificate
# names, private keys. Personal strings this script cannot guess (the developer's name, their
# certificate, their machine) are listed one regular expression per line in
# .git/info/personal-patterns, which is never pushed; without that file nothing is published.
#
#   scripts/check-public.sh install           install the pre-push hook (all worktrees)
#   scripts/check-public.sh pre-push <remote>  the hook: refs to push on stdin
#   scripts/check-public.sh files <path>...    uncompressed files and app bundles, every byte
#   scripts/check-public.sh archive <path>...  compressed containers, after checking the payload
set -eu
. "$(dirname "$0")/identity.sh"

common=$(git rev-parse --path-format=absolute --git-common-dir)
personal="$common/info/personal-patterns"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# What looks personal, and the matches that are not.
cat > "$work/patterns" <<'EOF'
-----BEGIN [A-Z ]*PRIVATE KEY-----
/Users/[A-Za-z0-9._-]+
(Apple Development|Apple Distribution|iPhone Developer|Developer ID Application|Developer ID Installer): [^"(]*
(ghp|gho|ghs|github_pat)_[A-Za-z0-9_]{20,}
AKIA[0-9A-Z]{16}
EOF
# Compressed bytes can form random email-like text. The payload is scanned separately.
# Explicit personal addresses from personal-patterns are still checked in every mode.
if [ "${1:-}" != archive ]; then
	printf '%s\n' '[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}' >> "$work/patterns"
fi

# The company's own: its domain (the bundle id read backwards) and its Developer ID certificate.
domain=$(printf '%s\n' "$UCU_BUNDLE_ID" | awk -F. '{ print $2 "." $1 }' | sed 's/\./\\./g')
company=$(printf '%s\n' "$UCU_COMPANY" | sed 's/[][\.*^$+?(){}|]/\\&/g')
allowed="^/Users/(me|Shared)\$|@[0-9]+x\\.(png|jpg)\$|@(example\\.(com|org)|$domain|users\\.noreply\\.github\\.com|anthropic\\.com)\$|^Developer ID (Application|Installer): $company"

load_personal() {
	if [ ! -s "$personal" ]; then
		echo "check-public: $personal is missing; list the personal names, emails and paths there first" >&2
		exit 1
	fi
	if ! grep -v -E '^[[:space:]]*(#|$)' "$personal" >> "$work/patterns"; then
		echo "check-public: $personal lists nothing but comments; add the personal names, emails and paths" >&2
		exit 1
	fi
}

# scan <label> <file>: prints what looks personal; returns 1 when anything does.
scan() {
	hits=$(grep -n -o -E -f "$work/patterns" "$2" | while IFS=: read -r n match; do
		printf '%s\n' "$match" | grep -q -E "$allowed" || printf '%s: %s\n' "$n" "$match"
	done)
	if [ -n "$hits" ]; then
		printf '%s\n' "$hits" | sed "s|^|$1: line |" >&2
		return 1
	fi
}

check_commits() ( # <range...>: authors, messages, added lines, and the tree at the tip
	tip=$1
	shift
	found=0
	git log --format='%an <%ae>%n%cn <%ce>%n%B' "$@" > "$work/meta"
	scan "commit authors and messages" "$work/meta" || found=1
	# Exact public contact addresses from the dependency license notices.
	allowed="$allowed"'|^(dustin@spy\.net|mattn\.jp@gmail\.com|edsrzf@gmail\.com)$'
	git log -p --format= --no-ext-diff "$@" | grep '^+' > "$work/diff" || true
	scan "lines added by the commits" "$work/diff" || found=1
	hits=$(git grep -I -n -o -E -f "$work/patterns" "$tip" -- . | while IFS= read -r line; do
		match=$(printf '%s\n' "$line" | cut -d: -f4-)
		printf '%s\n' "$match" | grep -q -E "$allowed" || printf '%s\n' "$line" | cut -d: -f2- # path:line:match
	done)
	if [ -n "$hits" ]; then
		printf '%s\n' "$hits" | sed "s|^|files at $(git rev-parse --short "$tip"): |" >&2
		found=1
	fi
	return $found
)

case "${1:-}" in
install)
	hook="$common/hooks/pre-push"
	cat > "$hook" <<'EOF'
#!/bin/sh
# A push goes out only when scripts/check-public.sh passes it; a branch without the script is not pushed.
script="$(git rev-parse --show-toplevel)/scripts/check-public.sh"
if [ ! -x "$script" ]; then
	echo "pre-push: this branch has no scripts/check-public.sh, which checks a push for personal information" >&2
	exit 1
fi
exec "$script" pre-push "$@"
EOF
	chmod +x "$hook"
	echo "installed $hook"
	;;
pre-push)
	load_personal
	remote=${2:-origin}
	zero=0000000000000000000000000000000000000000
	failed=0
	while read -r _local_ref local_sha _remote_ref remote_sha; do
		[ "$local_sha" = "$zero" ] && continue # a deletion publishes nothing
		if [ "$remote_sha" = "$zero" ]; then
			set -- "$local_sha" --not --remotes="$remote"
		else
			set -- "$remote_sha..$local_sha"
		fi
		check_commits "$local_sha" "$@" || failed=1
	done
	if [ $failed = 1 ]; then
		echo "check-public: refused; take the above out of the commits (or out of $personal if it is not personal)" >&2
		exit 1
	fi
	;;
files|archive)
	mode=$1
	# Go binaries join adjacent string constants. These two printable runs are not addresses.
	allowed="$allowed"'|^\.@breakclassconst\.apng\.avif\.docx\.flac\.html\.jfif\.jpeg\.opus\.pptx\.text\.tiff\.wasm\.weba\.webm\.webp\.xlsx$|^%vinput_monitoring_watchUserNotificationCenterbrowser@openai-bundledcodex-integration\.jsonreflectlite\.Value\.Elemreflect\.Value\.MapIndexreflect\.MapIter\.SetKeyunexpected$'
	load_personal
	shift
	if [ $# = 0 ]; then
		echo "usage: scripts/check-public.sh $mode <path>..." >&2
		exit 2
	fi
	failed=0
	for path in "$@"; do
		if [ ! -e "$path" ]; then
			echo "check-public: $path does not exist" >&2
			exit 1
		fi
		# Every printable run of every file: strings(1) reads only a binary's sections, not
		# its code signature, where certificate names and entitlements are.
		find "$path" -type f -exec cat {} + | LC_ALL=C tr -c '[:print:]' '\n' | grep -E '.{4}' > "$work/strings" || true
		# Windows executable resources can store build paths as UTF-16LE.
		if [ "$mode" = archive ]; then
			find "$path" -type f -exec perl -0777 -ne 'while (/(?:[\x20-\x7e]\x00){4,}/g) { ($line = $&) =~ tr/\x00//d; print "$line\n" }' {} + >> "$work/strings"
		fi
		scan "$path" "$work/strings" || failed=1
	done
	[ $failed = 0 ] || { echo "check-public: refused" >&2; exit 1; }
	;;
*)
	sed -n '2,10p' "$0" >&2
	exit 2
	;;
esac
