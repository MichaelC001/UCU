#!/bin/sh
# Unattended isolated macOS VM e2e runner using Tart (Apple Silicon Virtualization).
# Reuses an already-pulled local Tart image (APFS copy-on-write clone, ~1-3 GB transient
# delta) and deletes the clone on exit. Never pulls a multi-GB image unless --allow-pull
# is explicitly passed, and never stores VM files under Documents or Spotlight-indexed paths.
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
RUN_REGEX="${RUN:-^(TestSentinelBackgroundChecks|TestSentinelDualUseTyping|TestBackgroundHoverAX|TestCoveredPopupSilentSelect|TestUnownedPopupHostLookup|TestDocumentDirtyAfterAXWrite|TestSetValueSingleLineCommitsWithoutSubmit)$}"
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
		sed -n '2,16p' "$0"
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
	echo "  clone name: $CLONE (APFS CoW, ~1-3 GB transient delta, deleted on exit)"
	echo "  TART_HOME:  ${TART_HOME:-$HOME/.tart}"
	echo "  repo mount: $REPO_ROOT (read-only)"
	echo "  test regex: $RUN_REGEX"
	exit 0
fi

VM_PID=""
cleanup() {
	if [ -n "$VM_PID" ]; then
		kill "$VM_PID" 2>/dev/null || true
	fi
	tart stop "$CLONE" >/dev/null 2>&1 || true
	tart delete "$CLONE" >/dev/null 2>&1 || true
}
trap cleanup EXIT INT TERM

echo "vm-e2e-macos: cloning $BASE -> $CLONE..."
tart clone "$BASE" "$CLONE"

echo "vm-e2e-macos: booting $CLONE headless with read-only repo share..."
tart run "$CLONE" --no-graphics --dir="ucu:${REPO_ROOT}:ro" >/tmp/"$CLONE".vm.log 2>&1 &
VM_PID=$!

IP=""
for _ in $(seq 1 60); do
	IP=$(tart ip "$CLONE" 2>/dev/null || true)
	[ -n "$IP" ] && break
	sleep 2
done
if [ -z "$IP" ]; then
	echo "vm-e2e-macos: VM failed to obtain IP address" >&2
	exit 1
fi
echo "vm-e2e-macos: guest IP $IP"

ssh_guest() {
	if command -v sshpass >/dev/null 2>&1; then
		SSHPASS="$GUEST_PASS" sshpass -e ssh -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null "$GUEST_USER@$IP" "$@"
	else
		ssh -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null "$GUEST_USER@$IP" "$@"
	fi
}

for _ in $(seq 1 30); do
	ssh_guest "true" >/dev/null 2>&1 && break
	sleep 2
done

# Run the isolated suite in guest /tmp (outside Documents), pre-granting TCC for the built
# test binary when SIP/TCC allows, and enforcing both UCU_E2E_FOCUS=1 and strict 8-check sentinel.
ssh_guest "sh -eu" <<EOF
WORK=\$(mktemp -d /tmp/ucu-vm-run-XXXXXX)
trap 'rm -rf "\$WORK"' EXIT
cp -R "/Volumes/My Shared Files/ucu" "\$WORK/repo"
cd "\$WORK/repo"
mkdir -p "\$WORK/bin"
GOARCH=arm64 GOFLAGS=-trimpath CGO_ENABLED=1 go build -o "\$WORK/bin/ucu" ./cmd/ucu
# Pre-authorize Accessibility, Screen Recording, and Input Monitoring in guest user TCC if writable.
if command -v sqlite3 >/dev/null 2>&1; then
	for svc in kTCCServiceAccessibility kTCCServiceScreenCapture kTCCServiceListenEvent; do
		sudo sqlite3 "/Library/Application Support/com.apple.TCC/TCC.db" \
			"INSERT OR REPLACE INTO access (service,client,client_type,auth_value,auth_reason,auth_version) VALUES ('\$svc','\$WORK/bin/ucu',1,2,4,1);" 2>/dev/null || true
	done
fi
UCU_E2E_BIN="\$WORK/bin/ucu" \
UCU_E2E_FOCUS=1 \
UCU_E2E_STRICT_SENTINEL=1 \
GOARCH=arm64 GOFLAGS=-trimpath CGO_ENABLED=1 \
go test -v -tags e2e -timeout 15m ./test/e2e -run '${RUN_REGEX}'
EOF
