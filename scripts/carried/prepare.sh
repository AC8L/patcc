#!/usr/bin/env bash
# Installs what build.sh needs into a fresh build system. This is the one
# list of those packages.
#
# Usage: prepare.sh
#
# Run it as root in a throwaway container of debian:11; build.sh says how.
# Debian 11 is past its end of life: its security updates have left the
# usual mirrors. So the packages come from archive.debian.org, which keeps
# every old release and no longer changes this one. apt checks Debian's
# signature on them. The system's own list of sources is left alone.
#
# It fails on another system than Debian 11.

set -euo pipefail

die() {
	echo "prepare.sh: $*" >&2
	exit 1
}

# Nothing here that Hamlib would pick up and link in when it finds it, such
# as the -dev packages of readline, libxml2, INDI or libusb.
packages="autoconf automake binutils bzip2 ca-certificates curl gcc git jq libc6-dev libtool make pkg-config"

system=$(. /etc/os-release 2>/dev/null && echo "$ID $VERSION_ID") || system="an unknown system"
[ "$system" = "debian 11" ] || die "knows Debian 11 only, and this is $system"

sources=$(mktemp)
trap 'rm -f "$sources"' EXIT
cat >"$sources" <<'LIST'
deb http://archive.debian.org/debian bullseye main
deb http://archive.debian.org/debian bullseye-updates main
deb http://archive.debian.org/debian-security bullseye-security main
LIST
chmod 644 "$sources" # apt reads it as a user of its own

apt() {
	DEBIAN_FRONTEND=noninteractive apt-get -q \
		-o Dir::Etc::SourceList="$sources" -o Dir::Etc::SourceParts=- \
		-o Acquire::Retries=3 "$@"
}
apt update
# The list is several words.
# shellcheck disable=SC2086
apt install -y --no-install-recommends $packages
