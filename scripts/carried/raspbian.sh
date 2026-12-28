#!/usr/bin/env bash
# Fetches packages of Raspberry Pi OS 11 (32-bit) and unpacks them into a
# folder.
#
# Usage: raspbian.sh ROOT PACKAGE...
#
# Raspberry Pi OS for the 32-bit Pis is Raspbian: Debian built again for
# ARMv6 with hardware floating point, which every Pi has. Debian's own armhf
# packages are ARMv7. The packages are unpacked, not installed: none of their
# scripts runs, and the packages that they depend on are not fetched. ROOT
# must be absent or an empty folder.
#
# The packages come from Raspbian's archive, or from the server where
# Raspbian moves its old releases. apt checks the archive's signature, with
# the one key whose SHA-256 is below.
#
# It fails when the key is another one, when neither server has the signed
# release, and when a package is not in it.
#
# Needs a Debian or Ubuntu system, with apt, curl and sha256sum. It changes
# nothing on that system.

set -euo pipefail

die() {
	echo "raspbian.sh: $*" >&2
	exit 1
}

[ $# -ge 2 ] || die "usage: raspbian.sh ROOT PACKAGE..."
root=$1
shift
if [ -e "$root" ]; then
	[ -d "$root" ] && [ -z "$(ls -A "$root")" ] || die "$root is there already and is not an empty folder"
fi

servers="https://archive.raspbian.org http://legacy.raspbian.org"
# The file raspbian.public.key, with which Raspbian's releases are checked. Its
# fingerprint is A0DA 38D0 D76E 8B5D 6388  7281 9165 938D 90FD DD2E.
signer_sha256=ca59cd4f2bcbc3a1d41ba6815a02a8dc5c175467a59bd87edeac458f4a5345de

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# fetch SERVER PACKAGE... puts the packages into $work/packages.
fetch() {
	server=$1
	shift
	rm -rf "$work/apt" "$work/packages"
	mkdir -p "$work/apt/state/lists/partial" "$work/apt/cache/archives/partial" "$work/packages"
	: >"$work/apt/status"
	curl -fsSL --retry 3 -o "$work/apt/key.asc" "$server/raspbian.public.key" || return 1
	got=$(sha256sum <"$work/apt/key.asc")
	got=${got%% *}
	[ "$got" = "$signer_sha256" ] || die "the SHA-256 of $server/raspbian.public.key is $got, not $signer_sha256"
	echo "deb [arch=armhf signed-by=$work/apt/key.asc] $server/raspbian bullseye main" >"$work/apt/sources.list"

	# All that apt reads and writes is in the folder, so that neither this
	# system's own sources and keys nor its packages count.
	options=(-q -o APT::Architecture=armhf -o APT::Architectures=armhf
		-o Dir::State="$work/apt/state" -o Dir::State::status="$work/apt/status"
		-o Dir::Cache="$work/apt/cache"
		-o Dir::Etc::SourceList="$work/apt/sources.list" -o Dir::Etc::SourceParts=-
		-o Dir::Etc::Trusted=- -o Dir::Etc::TrustedParts=-
		-o APT::Sandbox::User="$(id -un)" -o Acquire::Languages=none -o Acquire::Retries=3)
	apt-get "${options[@]}" update && (cd "$work/packages" && apt-get "${options[@]}" download "$@")
}

fetched=
for server in $servers; do
	if fetch "$server" "$@"; then
		fetched=yes
		break
	fi
	echo "raspbian.sh: cannot get the packages from $server" >&2
done
[ -n "$fetched" ] || die "no server has them"

mkdir -p "$root"
for package in "$work"/packages/*.deb; do
	dpkg-deb -x "$package" "$root"
done
