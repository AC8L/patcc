#!/usr/bin/env bash
# Installs what build.sh needs into a fresh build system. This is the one
# list of those packages.
#
# Usage: prepare.sh [--check | --to-run] TARGET
#
# With --check, which is for macOS only, it installs nothing: it fails and
# names the tools that are missing, with the command that installs them.
#
# With --to-run, which is for linux/amd64 and linux/arm64 only, it makes the
# system that the programs are tried in and not the one that builds them: it
# installs what an operator must have there, which is ALSA's library for XARA,
# and nothing else.
#
# For Linux and Windows, run it as root in a throwaway container of
# debian:11, or for windows/arm64 of debian:13; build.sh says how.
# Debian 11 is past its end of life: its security updates have left the
# usual mirrors. So the packages come from archive.debian.org, which keeps
# every old release and no longer changes this one. apt checks Debian's
# signature on them. The system's own list of sources is left alone.
#
# For linux/arm it also makes a compiler for the first Raspberry Pi: Debian's
# own compiler for 32-bit Arm, told to make ARMv6 code, with the C library
# and the compiler's runtime of Raspberry Pi OS 11 (raspbian.sh) in place of
# Debian's, which are ARMv7. ALSA's library, which XARA is linked against, is
# that of Raspberry Pi OS too. The tools are named arm-raspbian-linux-gnueabihf-gcc
# and so on. For the other targets the system builds for its own processor.
#
# Programs for Windows on x86 are built in the same Debian, with its MinGW-w64
# compiler.
#
# That compiler makes nothing for Windows on Arm. So for windows/arm64 fetch.sh
# puts llvm-mingw, a ready-made compiler of the list, into /opt/llvm-mingw, and
# its C tools get links in /usr/local/bin. The compiler finds its own folder
# through such a link. Its programs are for x86-64 Linux and need a newer
# system than Debian 11, so this target wants an x86-64 Debian 13. The packages
# come from the mirrors that the system's own list names: Debian 13 is still
# there. At the end the compiler is started once, so that one that does not run
# here stops the build at this place.
#
# For macOS, run it on a Mac that has Xcode's command line tools and Homebrew.
# It installs those of the tools that are missing, with Homebrew.
#
# It fails on another system than the one that TARGET needs, and for a TARGET
# it cannot prepare for.

set -euo pipefail

die() {
	echo "prepare.sh: $*" >&2
	exit 1
}

check=
to_run=
case ${1-} in
--check)
	check=1
	shift
	;;
--to-run)
	to_run=1
	shift
	;;
esac
[ $# -eq 1 ] || die "usage: prepare.sh [--check | --to-run] TARGET"
here=$(cd "$(dirname "$0")" && pwd)
target=$1

if [ -n "$to_run" ]; then
	case $target in
	linux/amd64 | linux/arm64) ;;
	*) die "--to-run is for linux/amd64 and linux/arm64 only" ;;
	esac
fi

case $target in
darwin/arm64 | darwin/amd64)
	[ "$(uname -s)" = Darwin ] || die "prepares for $target on macOS only"
	xcrun --find clang >/dev/null 2>&1 ||
		die "Xcode's command line tools are not here; install them with: xcode-select --install"
	missing=
	# Each tool, and the package of Homebrew that has it.
	for pair in autoconf:autoconf automake:automake glibtoolize:libtool jq:jq pkg-config:pkgconf; do
		command -v "${pair%:*}" >/dev/null 2>&1 || missing="$missing ${pair#*:}"
	done
	# The list is several words.
	if [ -n "$check" ]; then
		[ -z "$missing" ] || die "tools are missing; with Homebrew, install them with: brew install$missing"
		exit 0
	fi
	# shellcheck disable=SC2086
	[ -z "$missing" ] || brew install $missing
	# What builds: Homebrew and the runner's Xcode change now and then.
	xcrun clang --version
	autoconf --version | sed -n 1p
	automake --version | sed -n 1p
	glibtoolize --version | sed -n 1p
	exit 0
	;;
esac

[ -z "$check" ] || die "--check is for macOS only"

# Nothing here that Hamlib would pick up and link in when it finds it, such
# as the -dev packages of readline, libxml2, INDI or libusb. That of ALSA is for
# XARA; Hamlib does not look for it.
packages="autoconf automake binutils bzip2 ca-certificates curl gcc git jq libc6-dev libtool make pkg-config"
case $target in
linux/amd64 | linux/arm64) packages="$packages libasound2-dev patch xz-utils" ;;
linux/arm) packages="$packages gcc-arm-linux-gnueabihf patch xz-utils" ;;
windows/amd64) packages="$packages gcc-mingw-w64-x86-64" ;;
windows/386) packages="$packages gcc-mingw-w64-i686" ;;
# The libraries are those that llvm-mingw's programs load. patch is for the
# changes to a source that the list has for this target.
windows/arm64) packages="$packages libstdc++6 libzstd1 patch xz-utils zlib1g" ;;
*) die "cannot prepare for $target" ;;
esac
[ -z "$to_run" ] || packages=libasound2

system=$(. /etc/os-release 2>/dev/null && echo "$ID $VERSION_ID") || system="an unknown system"
wanted=11
[ "$target" != windows/arm64 ] || wanted=13
[ "$system" = "debian $wanted" ] || die "prepares for $target on Debian $wanted only, and this is $system"
if [ "$target" = windows/arm64 ]; then
	[ "$(uname -m)" = x86_64 ] || die "llvm-mingw is here for x86-64 Linux only, and this is $(uname -m)"
fi

sources=$(mktemp)
trap 'rm -f "$sources"' EXIT
cat >"$sources" <<'LIST'
deb http://archive.debian.org/debian bullseye main
deb http://archive.debian.org/debian bullseye-updates main
deb http://archive.debian.org/debian-security bullseye-security main
LIST
chmod 644 "$sources" # apt reads it as a user of its own

from=(-o Dir::Etc::SourceList="$sources" -o Dir::Etc::SourceParts=-)
[ "$target" != windows/arm64 ] || from=()
apt() {
	DEBIAN_FRONTEND=noninteractive apt-get -q "${from[@]}" -o Acquire::Retries=3 "$@"
}
apt update
# The list is several words.
# shellcheck disable=SC2086
apt install -y --no-install-recommends $packages

if [ "$target" = windows/arm64 ]; then
	bash "$here/fetch.sh" llvm-mingw /opt/llvm-mingw
	for tool in ar as dlltool gcc ld nm objcopy objdump ranlib strip windres; do
		ln -s "/opt/llvm-mingw/bin/aarch64-w64-mingw32-$tool" "/usr/local/bin/aarch64-w64-mingw32-$tool"
	done
	aarch64-w64-mingw32-gcc --version
	exit 0
fi

[ "$target" = linux/arm ] || exit 0

root=/opt/raspberry-pi-os-11
bash "$here/raspbian.sh" "$root" libasound2 libasound2-dev libc6 libc6-dev libgcc-10-dev libgcc-s1 linux-libc-dev
# A link to a whole path, such as libdl.so, would lead out of the folder.
find "$root" -type l -lname '/*' | while IFS= read -r link; do
	ln -sfn "$root$(readlink "$link")" "$link"
done

theirs=arm-linux-gnueabihf
ours=arm-raspbian-linux-gnueabihf
for tool in ar nm objcopy objdump ranlib readelf strip; do
	ln -s "/usr/bin/$theirs-$tool" "/usr/local/bin/$ours-$tool"
done
# The options are those that Raspberry Pi OS's own compiler was set up with.
# -B puts its runtime before the one that came with Debian's compiler.
cat >"/usr/local/bin/$ours-gcc" <<EOF
#!/bin/sh
exec /usr/bin/$theirs-gcc -march=armv6 -mfpu=vfp -mfloat-abi=hard -marm \\
	--sysroot=$root -B$root/usr/lib/gcc/$theirs/10 "\$@"
EOF
chmod 755 "/usr/local/bin/$ours-gcc"
