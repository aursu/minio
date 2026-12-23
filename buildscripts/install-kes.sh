#!/usr/bin/env bash
# Install KES (the MinIO key encryption service) at a pinned release, for the
# test scripts that run MinIO against a KES server in --dev mode.
#
# minio/kes is archived, so KES comes from the fork aursu/minio-kes
# (fork/notes/176-kes-from-fork.md): its signed release binary, checked
# with the fork's minisign key before it is installed. The signature's
# trusted comment must name this asset and this release, so another
# release's binary is refused too (fork/notes/226-kes-signed-release.md).
#
# Usage: install-kes.sh <kes-destination>
#
# Linux amd64 and arm64 only: the releases carry no other binary. A test
# that needs another KES on purpose sets KES_RELEASE_TAG.
set -euo pipefail

readonly DEFAULT_RELEASE_TAG="2025-03-12T09-35-18Z.aursu.1"
# The fork's release signing key (minisign key ID 2E3AFDFB5DE980EF), the one
# cmd/update.go holds as defaultMinisignPubkey.
readonly MINISIGN_PUBKEY="RWTvgOld+/06Lrk1N2l2Xl/dlFuXqfNFB94zvnrREww9vLNQix3OIt16"

KES_RELEASES_URL="${KES_RELEASES_URL:-https://github.com/aursu/minio-kes/releases/download}"
KES_RELEASE_TAG="${KES_RELEASE_TAG:-$DEFAULT_RELEASE_TAG}"

readonly REPO_ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"

WORK_DIR=""
cleanup() { [[ -z $WORK_DIR ]] || rm -rf "$WORK_DIR"; }
trap cleanup EXIT

die() {
	printf 'install-kes: %s\n' "$1" >&2
	exit 1
}

# Creates the parent directory, as callers install into e.g. $GOPATH/bin.
absolute_path() {
	local parent
	mkdir -p -- "$(dirname -- "$1")"
	parent="$(cd -- "$(dirname -- "$1")" && pwd)" || die "cannot enter $(dirname -- "$1")"
	printf '%s/%s\n' "$parent" "$(basename -- "$1")"
}

asset_name() {
	local os arch
	os="$(uname -s)"
	arch="$(uname -m)"
	case "$os/$arch" in
	Linux/x86_64) printf 'kes-linux-amd64\n' ;;
	Linux/aarch64 | Linux/arm64) printf 'kes-linux-arm64\n' ;;
	*) die "no signed KES release binary for $os/$arch; put a kes binary at the destination yourself" ;;
	esac
}

download() {
	curl -fsSL --retry 5 --retry-all-errors --retry-delay 2 -o "$2" "$1" ||
		die "cannot download $1"
}

main() {
	[[ $# -eq 1 ]] || die "usage: install-kes.sh <kes-destination>"
	local kes_destination asset
	kes_destination="$(absolute_path "$1")"
	asset="$(asset_name)"

	WORK_DIR="$(mktemp -d)"
	download "$KES_RELEASES_URL/$KES_RELEASE_TAG/$asset" "$WORK_DIR/kes.bin"
	download "$KES_RELEASES_URL/$KES_RELEASE_TAG/$asset.minisig" "$WORK_DIR/kes.bin.minisig"

	(cd "$REPO_ROOT" && go run buildscripts/minisign-verify.go "$MINISIGN_PUBKEY" \
		"$WORK_DIR/kes.bin" "$WORK_DIR/kes.bin.minisig" "$asset $KES_RELEASE_TAG") ||
		die "$asset of $KES_RELEASE_TAG failed the signature check; nothing installed"

	# Install under the final name only once verified, so a failure never
	# leaves a file the callers' "[ -f ./kes ]" check would take for an
	# installed binary.
	chmod +x "$WORK_DIR/kes.bin"
	mv -f -- "$WORK_DIR/kes.bin" "$kes_destination"

	printf 'install-kes: %s (%s, signature verified) -> %s\n' "$asset" "$KES_RELEASE_TAG" "$kes_destination"
}

main "$@"
