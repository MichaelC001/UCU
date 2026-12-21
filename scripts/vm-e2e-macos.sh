#!/bin/sh
# Unattended isolated macOS VM e2e runner using Tart (Apple Silicon Virtualization).
# Prebuilds ucu, e2e.test, and Swift fixtures on the host so the guest VM needs neither
# Go nor Xcode Command Line Tools. Clones an existing local Tart image (APFS CoW),
# pre-provisions the ephemeral clone's offline TCC.db before boot (so no SIP disable or
# interactive prompt is required), boots completely headless (--no-graphics), runs inside
# the guest's Aqua GUI session with UCU_E2E_FOCUS=1 and strict 8-check sentinel, never
# touches the host display/focus/HID, and deletes the clone on exit.
#
# Usage:
#   scripts/vm-e2e-macos.sh [--base <image>] [--run <regex>] [--allow-pull] [--dry-run]
#
# Environment:
#   UCU_VM_BASE    Base Tart image name (default: auto-select local golden-gate / tahoe)
#   UCU_VM_HOME    Optional TART_HOME override (must be outside Documents; gets .metadata_never_index)
#   UCU_VM_USER    Guest SSH user (default: admin)
#   UCU_VM_PASS    Guest SSH password (default: admin)
set -eu

REPO_ROOT=$(cd "$(dirname "$0")/.." && pwd)
BASE="${UCU_VM_BASE:-}"
RUN_REGEX="${RUN:-^(TestSentinelBackgroundChecks|TestSentinelDualUseTyping|TestBackgroundHoverAX|TestCoveredPopupSilentSelect|TestUnownedPopupHostLookup|TestDocumentDirtyAfterAXWrite|TestDocumentDirtyAfterTypeText|TestDocumentDirtyUntitledUnsaved|TestDocumentDirtyMultiWindow|TestSetValueSingleLineCommitsWithoutSubmit|TestSetValueSwiftUIBinding|TestSetValueFormattedFieldNoSecondOverwrite|TestSetValueValidatedFieldRefusingEndEditingReportsUncertain|TestDocumentWindowMaxLengthFieldNoDeletion)$}"
ALLOW_PULL=0
DRY_RUN=0
GUEST_USER="${UCU_VM_USER:-admin}"
GUEST_PASS="${UCU_VM_PASS:-admin}"

while [ $# -gt 0 ]; do
	case "$1" in
	--base) BASE=$2; shift 2 ;;
	--run) RUN_REGEX=$2; shift 2 ;;
	--allow-pull) ALLOW_PULL=1; shift ;;
	--dry-run) DRY_RUN=1; shift ;;
	-h|--help)
		sed -n '2,20p' "$0"
		exit 0
		;;
	*) echo "unknown option: $1" >&2; exit 2 ;;
	esac
done

if ! command -v tart >/dev/null 2>&1; then
	echo "vm-e2e-macos: tart is not installed (brew install cirruslabs/cli/tart)" >&2
	exit 1
fi

if [ -n "${UCU_VM_HOME:-}" ]; then
	case "$UCU_VM_HOME" in
	*/Documents|*/Documents/*)
		echo "vm-e2e-macos: refusing UCU_VM_HOME inside Documents ($UCU_VM_HOME)" >&2
		exit 1
		;;
	esac
	mkdir -p "$UCU_VM_HOME"
	touch "$UCU_VM_HOME/.metadata_never_index"
	# Reuse already-pulled OCI image cache from default ~/.tart/cache when present.
	if [ ! -e "$UCU_VM_HOME/cache" ] && [ -d "$HOME/.tart/cache" ]; then
		ln -s "$HOME/.tart/cache" "$UCU_VM_HOME/cache"
	fi
	export TART_HOME="$UCU_VM_HOME"
fi

# Pick an already-present image first so no multi-GB download happens unexpectedly.
if [ -z "$BASE" ]; then
	for cand in \
		"ghcr.io/cirruslabs/macos-golden-gate-vanilla:latest" \
		"ghcr.io/cirruslabs/macos-tahoe-vanilla:latest" \
		"tahoe"
	do
		if tart list --quiet | grep -Fxq "$cand"; then
			BASE="$cand"
			break
		fi
	done
fi

if [ -z "$BASE" ]; then
	echo "vm-e2e-macos: no local Tart macOS image found." >&2
	echo "Install or specify one (~28-35 GB download) with --base <image> --allow-pull." >&2
	exit 1
fi

if ! tart list --quiet | grep -Fxq "$BASE"; then
	if [ "$ALLOW_PULL" != "1" ]; then
		echo "vm-e2e-macos: image '$BASE' is not cached locally (~28-35 GB download); re-run with --allow-pull after confirming disk space." >&2
		exit 1
	fi
	echo "vm-e2e-macos: pulling $BASE..."
	tart pull "$BASE"
fi

CLONE="ucu-e2e-$(date +%s)-$$"
if [ "$DRY_RUN" = "1" ]; then
	echo "vm-e2e-macos dry-run:"
	echo "  base image: $BASE"
	echo "  clone name: $CLONE (APFS CoW, offline TCC provisioning, deleted on exit)"
	echo "  TART_HOME:  ${TART_HOME:-$HOME/.tart}"
	echo "  host build: ucu + e2e.test + prebuilt Swift fixtures"
	echo "  test regex: $RUN_REGEX"
	exit 0
fi

avail_kb() {
	df -k "${TART_HOME:-$HOME/.tart}" | awk 'NR==2 {print $4}'
}

BUNDLE=$(mktemp -d /tmp/ucu-vm-bundle-XXXXXX)
MNT=$(mktemp -d "${TART_HOME:-/tmp}/ucu-mnt-XXXXXX")
DEV=""
VM_PID=""
cleanup() {
	if [ -n "$VM_PID" ]; then
		kill "$VM_PID" 2>/dev/null || true
	fi
	tart stop "$CLONE" >/dev/null 2>&1 || true
	diskutil unmount force "$MNT" >/dev/null 2>&1 || true
	if [ -n "$DEV" ]; then
		diskutil eject "$DEV" >/dev/null 2>&1 || hdiutil detach "$DEV" -force >/dev/null 2>&1 || true
	fi
	tart delete "$CLONE" >/dev/null 2>&1 || true
	rm -rf "$BUNDLE" "$MNT" "/tmp/$CLONE.vm.log"
}
trap cleanup EXIT INT TERM

echo "vm-e2e-macos: prebuilding arm64 ucu, e2e.test, and Swift fixtures on host..."
mkdir -p "$BUNDLE/bin" "$BUNDLE/fixtures"
(
	cd "$REPO_ROOT"
	GOARCH=arm64 GOFLAGS=-trimpath CGO_ENABLED=1 CC="clang -arch arm64" \
		CGO_CFLAGS="-O2 -g -mmacosx-version-min=14.0" CGO_LDFLAGS="-mmacosx-version-min=14.0" \
		go build -o "$BUNDLE/bin/ucu" ./cmd/ucu
	GOARCH=arm64 GOFLAGS=-trimpath CGO_ENABLED=1 CC="clang -arch arm64" \
		CGO_CFLAGS="-O2 -g -mmacosx-version-min=14.0" CGO_LDFLAGS="-mmacosx-version-min=14.0" \
		go test -c -tags e2e -o "$BUNDLE/e2e.test" ./test/e2e
)
cp -R "$REPO_ROOT/test/e2e/fixtures/web" "$BUNDLE/web"

FIXTURE_CACHE="$HOME/Library/Caches/ucu-vm-fixtures"
mkdir -p "$FIXTURE_CACHE"
build_fixture() {
	name=$1
	src=$2
	hash=$(cat "$REPO_ROOT/test/e2e/fixtures/$src" "$REPO_ROOT/test/e2e/fixtures/window.swift" | shasum -a 256 | awk '{print substr($1,1,16)}')
	cached="$FIXTURE_CACHE/$name-$hash.app"
	app="$BUNDLE/fixtures/$name.app"
	if [ -d "$cached" ]; then
		cp -R "$cached" "$app"
		return
	fi
	tmpf=$(mktemp -d "$BUNDLE/.build-XXXXXX")
	built="$tmpf/$name.app"
	mkdir -p "$built/Contents/MacOS"
	cat > "$built/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>
<key>CFBundleExecutable</key><string>$name</string><key>CFBundleIdentifier</key><string>local.ucu.e2e.$(printf '%s' "$name" | tr '[:upper:]' '[:lower:]')</string>
<key>CFBundleName</key><string>$name</string><key>CFBundlePackageType</key><string>APPL</string>
<key>NSPrincipalClass</key><string>NSApplication</string>
<key>NSAppTransportSecurity</key><dict><key>NSAllowsLocalNetworking</key><true/></dict></dict></plist>
PLIST
	cp "$REPO_ROOT/test/e2e/fixtures/$src" "$tmpf/main.swift"
	swiftc -O "$tmpf/main.swift" "$REPO_ROOT/test/e2e/fixtures/window.swift" -o "$built/Contents/MacOS/$name"
	codesign -s - --force "$built" >/dev/null 2>&1 || true
	rm -rf "$FIXTURE_CACHE/$name-"*.app
	cp -R "$built" "$cached"
	cp -R "$built" "$app"
	rm -rf "$tmpf"
}

for spec in \
	"UcuWatch:watch.swift" \
	"EvalCalc:calc.swift" \
	"EvalNotes:notes.swift" \
	"EvalHover:hover.swift" \
	"EvalPopup:popup.swift" \
	"EvalDoc:doc.swift"
do
	build_fixture "${spec%%:*}" "${spec#*:}"
done

BEFORE_KB=$(avail_kb)
echo "vm-e2e-macos: cloning $BASE -> $CLONE..."
tart clone "$BASE" "$CLONE"

# Offline-provision the ephemeral clone's disk image before boot: stage test payload at a
# fixed path and seed Accessibility, Screen Recording, PostEvent, and ListenEvent into the
# guest's system TCC.db without modifying the host or disabling SIP.
GUEST_DIR="/Users/$GUEST_USER/ucu-e2e"
IMG="${TART_HOME:-$HOME/.tart}/vms/$CLONE/disk.img"
echo "vm-e2e-macos: offline-provisioning test payload and guest TCC.db on clone..."
DEV=$(diskutil image attach --noMount "$IMG" 2>&1 | grep -oE '/dev/disk[0-9]+' | head -n1)
SYN=$(diskutil list "$DEV" | awk '/Apple_APFS Container /{print $4; exit}')
DATA_SLICE=$(diskutil list "$SYN" | awk '/APFS Volume.*Data/{print $NF; exit}')
if [ -z "$DATA_SLICE" ]; then
	echo "vm-e2e-macos: could not locate APFS Data volume in cloned disk image" >&2
	exit 1
fi
diskutil mount -nobrowse -mountPoint "$MNT" "/dev/$DATA_SLICE" >/dev/null

STAGE="$MNT$GUEST_DIR"
rm -rf "$STAGE"
mkdir -p "$STAGE/bin" "$STAGE/repo/test/e2e/fixtures"
cp "$BUNDLE/bin/ucu" "$STAGE/bin/ucu"
cp "$BUNDLE/e2e.test" "$STAGE/e2e.test"
cp -R "$BUNDLE/fixtures" "$STAGE/fixtures"
cp -R "$BUNDLE/web" "$STAGE/repo/test/e2e/fixtures/web"
chmod +x "$STAGE/bin/ucu" "$STAGE/e2e.test"

cat > "$STAGE/run-aqua.sh" <<AQUAEOF
#!/bin/sh
set -eu
RUN_REGEX="\$1"
cd "$GUEST_DIR/repo/test/e2e"
export UCU_E2E_BIN="$GUEST_DIR/bin/ucu"
export UCU_E2E_FIXTURES_DIR="$GUEST_DIR/fixtures"
export UCU_E2E_FOCUS=1
export UCU_E2E_STRICT_SENTINEL=1
echo "guest-aqua: macOS \$(sw_vers -productVersion) (\$(sw_vers -buildVersion))"
"$GUEST_DIR/bin/ucu" doctor 2>&1 || true
"$GUEST_DIR/bin/ucu" stop >/dev/null 2>&1 || true
exec "$GUEST_DIR/e2e.test" -test.v -test.timeout 15m -test.run "\$RUN_REGEX"
AQUAEOF
chmod +x "$STAGE/run-aqua.sh"

TCC_DB="$MNT/Library/Application Support/com.apple.TCC/TCC.db"
if [ -w "$TCC_DB" ]; then
	NOW_TS=$(date +%s)
	seed_tcc() {
		client=$1
		ctype=$2
		for svc in kTCCServiceAccessibility kTCCServicePostEvent kTCCServiceListenEvent kTCCServiceScreenCapture; do
			sqlite3 "$TCC_DB" "INSERT OR REPLACE INTO access (service,client,client_type,auth_value,auth_reason,auth_version,indirect_object_identifier_type,indirect_object_identifier,flags,last_modified) VALUES ('$svc','$client',$ctype,2,4,1,0,'UNUSED',0,$NOW_TS);"
		done
	}
	seed_tcc "$GUEST_DIR/bin/ucu" 1
	seed_tcc "$GUEST_DIR/e2e.test" 1
	seed_tcc "/usr/libexec/sshd-keygen-wrapper" 1
	seed_tcc "/usr/bin/sudo" 1
	seed_tcc "/bin/sh" 1
	seed_tcc "local.ucu.e2e.ucuwatch" 0
else
	echo "vm-e2e-macos: warning: guest TCC.db at $TCC_DB is not writable" >&2
fi

diskutil unmount "$MNT" >/dev/null
diskutil eject "$DEV" >/dev/null
DEV=""

echo "vm-e2e-macos: booting $CLONE headless (--no-graphics)..."
tart run "$CLONE" --no-graphics >/tmp/"$CLONE".vm.log 2>&1 &
VM_PID=$!

IP=""
for _ in $(seq 1 60); do
	IP=$(tart ip "$CLONE" 2>/dev/null || true)
	[ -n "$IP" ] && break
	sleep 2
done
if [ -z "$IP" ]; then
	echo "vm-e2e-macos: VM failed to obtain IP address" >&2
	cat "/tmp/$CLONE.vm.log" >&2 || true
	exit 1
fi
echo "vm-e2e-macos: guest IP $IP"

ssh_guest() {
	cmd=$1
	if command -v sshpass >/dev/null 2>&1; then
		SSHPASS="$GUEST_PASS" sshpass -e ssh -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=20 "$GUEST_USER@$IP" "$cmd"
	elif command -v expect >/dev/null 2>&1; then
		GUEST_PASS_ENV="$GUEST_PASS" GUEST_TARGET="$GUEST_USER@$IP" GUEST_CMD="$cmd" expect -c '
			set timeout 960
			log_user 1
			spawn ssh -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=20 -o PreferredAuthentications=password,keyboard-interactive $env(GUEST_TARGET) $env(GUEST_CMD)
			expect {
				-re "(?i)password:" { send -- "$env(GUEST_PASS_ENV)\r"; exp_continue }
				eof
			}
			catch wait result
			exit [lindex $result 3]
		'
	else
		ssh -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=20 "$GUEST_USER@$IP" "$cmd"
	fi
}

READY=0
for _ in $(seq 1 40); do
	if ssh_guest "test -x '$GUEST_DIR/run-aqua.sh'" >/dev/null 2>&1; then
		READY=1
		break
	fi
	sleep 2
done
if [ "$READY" != "1" ]; then
	echo "vm-e2e-macos: guest SSH did not become ready" >&2
	exit 1
fi

# Give WindowServer and loginwindow a moment to finish Aqua login after boot.
ssh_guest "for i in \$(seq 1 20); do pgrep -x Dock >/dev/null && break; sleep 1; done" >/dev/null 2>&1 || true

set +e
ssh_guest "printf '%s\n' '$GUEST_PASS' | sudo -S launchctl asuser \$(id -u) sudo -u '$GUEST_USER' '$GUEST_DIR/run-aqua.sh' '$RUN_REGEX'"
RUN_EC=$?
set -e

PEAK_KB=$(avail_kb)
DELTA_MB=$(( (BEFORE_KB - PEAK_KB) / 1024 ))
echo "vm-e2e-macos: transient disk delta while VM running = ${DELTA_MB} MB (clone will now be deleted)"
exit "$RUN_EC"
